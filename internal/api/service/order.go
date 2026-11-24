package service

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"strconv"
	"strings"
	"time"

	"cex-backend/internal/engine"
	"cex-backend/internal/money"
	"cex-backend/internal/mq"
	"cex-backend/internal/persistence"
	"cex-backend/internal/websocket"

	"gorm.io/gorm"
)

var ErrOrderCreateCommitUnknown = errors.New("订单创建事务 COMMIT 结果未知")

func getBaseAsset(symbol string) string {
	parts := strings.Split(symbol, "/")
	if len(parts) > 0 {
		return parts[0]
	}
	return symbol
}

func getQuoteAsset(symbol string) string {
	parts := strings.Split(symbol, "/")
	if len(parts) > 1 {
		return parts[1]
	}
	return "USDT"
}

type OrderService struct {
	eng            *engine.Engine
	repo           *persistence.TradeRepo
	ledger         *persistence.LedgerRepo
	hub            *websocket.Hub
	balanceRepo    *persistence.BalanceRepo
	db             *gorm.DB
	outboxRepo     *persistence.OutboxRepo
	settlementRepo *persistence.SettlementRepo
	kafkaTopic     string

	// tradingGate 是全局交易就绪门控。新建时默认关闭，
	// 只有启动恢复全部通过后才会开放。
	tradingGate *TradingGate

	// commitTxHook 仅供测试模拟 COMMIT 返回错误（包括“已提交但返回错误”）。
	commitTxHook func(*gorm.DB) error
}

func NewOrderService(
	eng *engine.Engine,
	repo *persistence.TradeRepo,
	ledger *persistence.LedgerRepo,
	hub *websocket.Hub,
	balanceRepo *persistence.BalanceRepo,
	db *gorm.DB,
	outboxRepo *persistence.OutboxRepo,
) *OrderService {
	topic := os.Getenv("KAFKA_TOPIC")
	if topic == "" {
		topic = "cex.order.events"
	}
	return &OrderService{
		eng:            eng,
		repo:           repo,
		ledger:         ledger,
		hub:            hub,
		balanceRepo:    balanceRepo,
		db:             db,
		outboxRepo:     outboxRepo,
		settlementRepo: persistence.NewSettlementRepo(db),
		kafkaTopic:     topic,
		tradingGate:    NewTradingGate(),
	}
}

// TradingGate 返回全局交易就绪门控。
func (s *OrderService) TradingGate() *TradingGate {
	if s.tradingGate == nil {
		s.tradingGate = NewTradingGate()
	}
	return s.tradingGate
}

type CreateOrderRequest struct {
	UserID      string `json:"user_id"`
	Symbol      string `json:"symbol"`
	Side        string `json:"side"`
	OrderType   string `json:"order_type"`
	TimeInForce string `json:"time_in_force"`
	ExpireAt    int64  `json:"expire_at"`
	Price       int64  `json:"price"`
	Amount      int64  `json:"amount"`
	// ClientOrderID 是客户端幂等键；为空时不参与唯一约束。
	ClientOrderID string `json:"client_order_id,omitempty"`
}

type CreateOrderResponse struct {
	OrderID     string          `json:"order_id"`
	OrderType   string          `json:"order_type"`
	TimeInForce string          `json:"time_in_force"`
	Status      string          `json:"status"`
	Message     string          `json:"message"`
	Trades      []TradeResponse `json:"trades,omitempty"`
}

// TradeResponse 是成交的对外表示：金额/数量均为十进制字符串，
// 绝不把内部 int64 定点单位当作人类可读金额返回。
type TradeResponse struct {
	Price    string `json:"price"`
	Quantity string `json:"quantity"`
}

// formatSymbolUnits 按交易对精度格式化定点单位。
// 未登记交易对（例如测试符号）退化为原始整数文本，仅供内部/测试使用。
func formatSymbolUnits(symbol string, units int64, price bool) string {
	info, err := money.SymbolScales(strings.TrimSpace(symbol))
	if err != nil {
		return strconv.FormatInt(units, 10)
	}
	scale := info.BaseScale
	if price {
		scale = info.PriceScale
	}
	out, err := money.FormatUnits(units, scale)
	if err != nil {
		return strconv.FormatInt(units, 10)
	}
	return out
}

func (s *OrderService) CreateOrder(req *CreateOrderRequest) (*CreateOrderResponse, error) {
	// 1. 基础校验
	if req.UserID == "" {
		return nil, fmt.Errorf("user_id 不能为空")
	}
	if req.Symbol == "" {
		req.Symbol = "BTC/USDT"
	}
	// 交易就绪门控：启动恢复未完成或该交易对被暂停时一律拒绝下单。
	if err := s.TradingGate().CheckSymbol(req.Symbol); err != nil {
		return nil, err
	}
	if req.Side != "BUY" && req.Side != "SELL" {
		return nil, fmt.Errorf("side 必须是 BUY 或 SELL")
	}
	if req.Amount <= 0 {
		return nil, fmt.Errorf("amount 必须大于 0")
	}

	// 2. 熔断检查
	breaker := s.eng.GetBreaker(req.Symbol)
	if breaker.IsOpen() {
		_, remainSec, lastPrice := breaker.Status()
		slog.Warn("circuit breaker open, reject order",
			"symbol", req.Symbol,
			"remain_sec", remainSec,
			"last_price", lastPrice,
		)
		return nil, fmt.Errorf("交易对 %s 因价格波动过大已熔断，剩余 %d 秒", req.Symbol, remainSec)
	}

	// 3. 订单类型校验 + 兼容映射
	if req.OrderType == "" {
		req.OrderType = "LIMIT"
	}
	if req.TimeInForce == "" {
		// 兼容旧请求：按 order_type 推断 TIF
		switch req.OrderType {
		case "MARKET":
			req.TimeInForce = "IOC"
		case "IOC":
			req.TimeInForce = "IOC"
		case "FOK":
			req.TimeInForce = "FOK"
		default:
			req.TimeInForce = "GTC"
		}
	}

	// 兼容旧 order_type=IOC/FOK
	switch req.OrderType {
	case "IOC", "FOK":
		req.OrderType = "LIMIT"
	}

	var orderType engine.OrderType
	switch req.OrderType {
	case "LIMIT":
		orderType = engine.TypeLimit
	case "MARKET":
		orderType = engine.TypeMarket
	default:
		return nil, fmt.Errorf("order_type 必须是 LIMIT / MARKET")
	}

	var tif engine.TimeInForce
	switch req.TimeInForce {
	case "GTC":
		tif = engine.TIFGTC
	case "IOC":
		tif = engine.TIFIOC
	case "FOK":
		tif = engine.TIFFOK
	case "GTD":
		tif = engine.TIFGTD
	default:
		return nil, fmt.Errorf("time_in_force 必须是 GTC / IOC / FOK / GTD")
	}

	if req.Amount <= 0 {
		return nil, fmt.Errorf("订单数量必须大于 0")
	}
	if orderType == engine.TypeLimit && req.Price <= 0 {
		return nil, fmt.Errorf("限价单价格必须大于 0")
	}
	if tif == engine.TIFGTD && req.ExpireAt <= 0 {
		return nil, fmt.Errorf("GTD 订单必须提供 expire_at")
	}
	if tif == engine.TIFGTD && req.ExpireAt <= time.Now().UnixMilli() {
		return nil, fmt.Errorf("GTD 订单 expire_at 必须晚于当前时间（Unix 毫秒）")
	}

	// 4. 价格校验
	if orderType == engine.TypeMarket {
		if req.Price != 0 {
			req.Price = 0
		}
	} else {
		if req.Price <= 0 {
			return nil, fmt.Errorf("限价/IOC/FOK 单 price 必须大于 0")
		}
	}

	side := engine.Buy
	if req.Side == "SELL" {
		side = engine.Sell
	}

	var price int64
	if orderType == engine.TypeMarket {
		price = 0
	} else {
		price = req.Price
	}

	// ✅ 5. 市价单保护（新增）
	if orderType == engine.TypeMarket {
		// 5.1 数量上限
		if err := breaker.CheckMarketAmount(req.Amount); err != nil {
			slog.Warn("market order rejected by amount check",
				"symbol", req.Symbol,
				"amount", req.Amount,
				"error", err,
			)
			return nil, err
		}

		// 5.2 滑点保护
		ob := s.eng.GetOrderBook(req.Symbol)
		var refPrice int64
		if side == engine.Buy {
			refPrice = ob.BestAsk()
		} else {
			refPrice = ob.BestBid()
		}

		if refPrice > 0 {
			tempOrder := &engine.Order{
				ID:        "estimate",
				UserID:    req.UserID,
				Side:      side,
				Type:      engine.TypeMarket,
				Price:     0,
				Amount:    req.Amount,
				Remaining: req.Amount,
			}
			estAvg, _, estErr := ob.EstimateMatchAvgPrice(tempOrder)
			if estErr != nil {
				return nil, fmt.Errorf("市价单滑点预估失败: %w", estErr)
			}
			if estAvg > 0 {
				if err := breaker.CheckSlippage(side, refPrice, estAvg); err != nil {
					slog.Warn("market order rejected by slippage check",
						"symbol", req.Symbol,
						"ref_price", refPrice,
						"est_avg", estAvg,
						"error", err,
					)
					return nil, err
				}
			}
		}
	}

	baseAsset := getBaseAsset(req.Symbol)
	quoteAsset := getQuoteAsset(req.Symbol)

	// 6. 创建订单对象（冻结与落库在同一事务中完成）
	order := &engine.Order{
		ID:        fmt.Sprintf("%s_%d", req.UserID, time.Now().UnixNano()),
		UserID:    req.UserID,
		Side:      side,
		Type:      orderType,
		TIF:       tif,
		ExpireAt:  req.ExpireAt,
		Price:     price,
		Amount:    req.Amount,
		Remaining: req.Amount,
		Timestamp: time.Now().UnixMilli(),
	}
	var clientOrderID *string
	if strings.TrimSpace(req.ClientOrderID) != "" {
		v := strings.TrimSpace(req.ClientOrderID)
		clientOrderID = &v
	}

	// 7. 获取 symbol 级交易锁，保证撮合顺序、DB 结算顺序与 WAL 序列号顺序一致。
	// 该锁只按 symbol 独立，不会串行化不同交易对。
	ob := s.eng.GetOrderBook(req.Symbol)
	snapshotter := s.eng.GetSnapshotter(req.Symbol)
	if snapshotter == nil {
		return nil, fmt.Errorf("交易对 %s 的 WAL 未初始化，拒绝下单", req.Symbol)
	}
	ob.LockTrading()
	defer ob.UnlockTrading()

	if err := snapshotter.TradingError(); err != nil {
		return nil, fmt.Errorf("交易对 %s 已暂停交易: %w", req.Symbol, err)
	}

	if clientOrderID != nil {
		existing, err := s.repo.GetOrderByClientOrderID(req.UserID, *clientOrderID)
		if err == nil {
			if existing.Symbol != req.Symbol || existing.Side != req.Side ||
				existing.OrderType != req.OrderType || existing.TimeInForce != req.TimeInForce ||
				existing.Price != req.Price || existing.Amount != req.Amount || existing.ExpireAt != req.ExpireAt {
				return nil, fmt.Errorf("客户端幂等键已被不同订单参数使用")
			}
			return &CreateOrderResponse{
				OrderID:     existing.OrderID,
				OrderType:   existing.OrderType,
				TimeInForce: existing.TimeInForce,
				Status:      existing.Status,
				Message:     "客户端幂等键已存在，返回已有订单",
			}, nil
		}
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, fmt.Errorf("检查客户端幂等键失败: %w", err)
		}
	}

	// 7. 冻结（全部使用 int64 定点单位：BUY 冻结 quote，SELL 冻结 base）
	var freezeAmount persistence.Units
	var freezeAsset string

	if side == engine.Buy {
		freezeAsset = quoteAsset
		if orderType == engine.TypeMarket {
			ob := s.eng.GetOrderBook(req.Symbol)
			tempOrder := &engine.Order{
				ID:        "estimate",
				UserID:    req.UserID,
				Side:      side,
				Type:      engine.TypeMarket,
				Price:     0,
				Amount:    req.Amount,
				Remaining: req.Amount,
			}
			// 直接使用预估成交总金额作为冻结金额，避免整数除法截断均价后再乘数量
			// 导致冻结金额小于实际成交总额。预估金额溢出时直接拒绝订单。
			totalValue, _, estErr := ob.EstimateMatchTotalValue(tempOrder)
			if estErr != nil {
				return nil, fmt.Errorf("市价单冻结金额预估失败: %w", estErr)
			}
			if totalValue <= 0 {
				bestPrice := ob.BestAsk()
				if bestPrice == 0 {
					bestPrice = ob.BestBid()
				}
				if bestPrice == 0 {
					return nil, fmt.Errorf("订单簿为空，无法估算市价单冻结金额")
				}
				frozen, err := persistence.MulUnits(persistence.Units(bestPrice), persistence.Units(req.Amount))
				if err != nil {
					return nil, fmt.Errorf("市价单冻结金额溢出: %w", err)
				}
				freezeAmount = frozen
			} else {
				freezeAmount = persistence.Units(totalValue)
			}
		} else {
			frozen, err := persistence.MulUnits(persistence.Units(price), persistence.Units(req.Amount))
			if err != nil {
				return nil, fmt.Errorf("限价单冻结金额溢出: %w", err)
			}
			freezeAmount = frozen
		}
	} else {
		freezeAsset = baseAsset
		freezeAmount = persistence.Units(req.Amount)
	}
	if freezeAmount <= 0 {
		return nil, fmt.Errorf("订单冻结金额必须大于 0")
	}

	if err := s.freezeAndSaveOrderWithOutbox(order, req, orderType, tif, freezeAsset, freezeAmount, clientOrderID); err != nil {
		if errors.Is(err, ErrOrderCreateCommitUnknown) {
			snapshotter.MarkSymbolFailure(err)
			return nil, fmt.Errorf("订单创建结果未知，交易对 %s 已暂停: %w", req.Symbol, err)
		}
		return nil, fmt.Errorf("订单创建失败: %w", err)
	}

	// 8. 撮合
	matchStart := time.Now()
	trades, changes, rollback := ob.Match(order)
	matchDuration := time.Since(matchStart)

	// 9. 记 metrics + 更新熔断器
	s.eng.GetMetrics().Record(matchDuration)
	for _, trade := range trades {
		breaker.UpdatePrice(trade.Price)
	}

	// 10. WAL 将在 DB 事务提交成功后追加（见下方结算事务之后）

	slog.Info("match completed",
		"order_id", order.ID,
		"user_id", order.UserID,
		"symbol", req.Symbol,
		"order_type", req.OrderType,
		"trades", len(trades),
		"remaining", order.Remaining,
		"match_us", matchDuration.Microseconds(),
	)

	// 11. 事务化结算（内存撮合已完成，此处持久化所有副作用）
	tradeResponses := make([]TradeResponse, 0, len(trades))
	for _, trade := range trades {
		tradeResponses = append(tradeResponses, TradeResponse{
			Price:    formatSymbolUnits(req.Symbol, trade.Price, true),
			Quantity: formatSymbolUnits(req.Symbol, trade.Quantity, false),
		})
	}

	status := persistence.OrderStatusNew
	if order.Remaining == 0 {
		status = persistence.OrderStatusFilled
	} else if order.TIF == engine.TIFIOC || order.TIF == engine.TIFFOK || orderType == engine.TypeMarket {
		status = persistence.OrderStatusCanceled
	} else if order.TIF == engine.TIFGTD && order.ExpireAt > 0 && time.Now().UnixMilli() >= order.ExpireAt {
		status = persistence.OrderStatusExpired
	} else if order.Remaining < order.Amount {
		status = persistence.OrderStatusPartiallyFilled
	}

	// 纯挂单、无成交、无终态变化时，初始冻结/订单事务已经足够。
	needsSettlement := len(trades) > 0 || order.Remaining != order.Amount || status != persistence.OrderStatusNew
	if needsSettlement {
		batch := &settlementBatch{
			SettlementID: newSettlementID(order.ID),
			OrderID:      order.ID,
			Symbol:       req.Symbol,
			Kind:         persistence.SettlementKindCreate,
			Trades:       trades,
			OrderIDs:     s.settlementOrderIDs(order, trades),
		}
		if err := s.createSettlementAttempt(batch); err != nil {
			ob.RollbackMatch(rollback)
			// attempt 可能已经提交但 INSERT 返回错误；存在时必须通过 attempt 行锁补偿，
			// 不能绕过 STARTED 直接修改订单。
			compensateErr := error(nil)
			attemptExists := false
			if attempt, getErr := s.settlementRepo.GetAttempt(batch.SettlementID); getErr == nil && attempt != nil {
				attemptExists = true
				compensateErr = s.abortSettlementAttempt(batch.SettlementID, order.ID, req.Symbol)
			} else {
				compensateErr = s.abortOrderWithoutSettlement(order.ID, persistence.FundsReasonSettlementFailed, "")
			}
			if compensateErr != nil && !attemptExists {
				compensateErr = s.compensateProvenUncommittedInitialFreeze(
					order.ID, order.UserID, freezeAsset, freezeAmount, "")
			}
			if compensateErr != nil {
				snapshotter.MarkSymbolFailure(fmt.Errorf("创建结算 attempt 失败且无法受控补偿: %w", compensateErr))
				return nil, fmt.Errorf("订单结算失败，交易对 %s 进入故障保护: %w", req.Symbol, compensateErr)
			}
			return nil, fmt.Errorf("创建结算 attempt 失败: %w", err)
		}

		settleErr := s.executeCreateOrderSettlement(batch, order, status, trades, orderType, side, tif, quoteAsset, baseAsset, req.Symbol)
		if settleErr != nil {
			if isSettlementCommitUnknown(settleErr) {
				// COMMIT 未知：不得回滚内存、不得取消订单、不得解冻。
				s.markSettlementUnknown(req.Symbol, settleErr)
				slog.Error("order settlement COMMIT unknown; symbol paused",
					"settlement_id", batch.SettlementID,
					"order_id", order.ID,
					"error", settleErr,
				)
				return nil, fmt.Errorf("订单结算结果未知，交易对 %s 已暂停: %w", req.Symbol, settleErr)
			}

			// COMMIT 前明确失败：回滚内存，并在 attempt 行锁下做受控补偿。
			ob.RollbackMatch(rollback)
			if compensateErr := s.abortSettlementAttempt(batch.SettlementID, order.ID, req.Symbol); compensateErr != nil {
				// 部分故障注入会让订单查询失败。此时 attempt 仍为 STARTED，
				// 且失败事务已经回滚，可以用创建时持久化的冻结事实做受控补偿。
				if fallbackErr := s.compensateProvenUncommittedInitialFreeze(
					order.ID, order.UserID, freezeAsset, freezeAmount, batch.SettlementID,
				); fallbackErr != nil {
					snapshotter.MarkSymbolFailure(fmt.Errorf("结算失败后补偿失败: %w", fallbackErr))
					return nil, fmt.Errorf("订单结算失败且补偿失败，交易对 %s 已暂停: %w", req.Symbol, fallbackErr)
				}
			}
			slog.Error("order settlement failed, rolled back",
				"settlement_id", batch.SettlementID,
				"order_id", order.ID,
				"error", settleErr,
			)
			return nil, fmt.Errorf("订单结算失败: %w", settleErr)
		}
	}

	// Taker GTD 可能在 Match 捕获时间点之后才刚好到期并已挂入内存订单簿。
	// DB 已按 EXPIRED 提交后必须移除内存挂单，并写 WAL REMOVE。
	if status == persistence.OrderStatusExpired && order.Remaining > 0 && ob.OrderExists(order.ID) {
		if _, err := ob.CancelOrder(order.ID); err != nil {
			failure := fmt.Errorf("GTD 到期已提交但内存订单删除失败: %w", err)
			snapshotter.MarkSymbolFailure(failure)
			return nil, fmt.Errorf("交易对 %s 进入故障保护: %w", req.Symbol, failure)
		}
		changes = append(changes, engine.OrderChange{
			Op:        engine.WALOpRemove,
			OrderID:   order.ID,
			UserID:    order.UserID,
			Side:      string(order.Side),
			Price:     order.Price,
			Remaining: 0,
			Timestamp: time.Now().UnixMilli(),
		})
	}

	// 12. DB 提交成功后追加 WAL。WAL 失败时订单簿和 DB 已经发生状态变化，
	// 不能假装成功；标记该 symbol 的 WAL 失败并拒绝后续交易。
	walEntries := engine.WALEntriesFromChanges(req.Symbol, changes)
	if err := snapshotter.AppendWALBatch(walEntries); err != nil {
		return nil, fmt.Errorf("WAL 持久化失败，交易对 %s 已暂停: %w", req.Symbol, err)
	}

	if len(tradeResponses) > 0 {
		s.hub.BroadcastTrade(tradeResponses)
	}

	return &CreateOrderResponse{
		OrderID:     order.ID,
		OrderType:   string(orderType),
		TimeInForce: string(tif),
		Status:      status,
		Message:     fmt.Sprintf("订单已处理，成交 %d 笔", len(trades)),
		Trades:      tradeResponses,
	}, nil
}

func (s *OrderService) freezeAndSaveOrderWithOutbox(order *engine.Order, req *CreateOrderRequest, orderType engine.OrderType, tif engine.TimeInForce, freezeAsset string, freezeAmount persistence.Units, clientOrderID *string) error {
	tx := s.db.Begin()
	if tx.Error != nil {
		return tx.Error
	}
	committed := false
	defer func() {
		if !committed {
			_ = tx.Rollback().Error
		}
		if r := recover(); r != nil {
			panic(r)
		}
	}()

	if err := s.balanceRepo.FreezeBalanceTx(tx, order.UserID, freezeAsset, freezeAmount); err != nil {
		return fmt.Errorf("冻结余额失败: %w", err)
	}

	// 冻结是 Available→Frozen 的内部划转，不改变 Total，因此 Amount 记为 0；
	// 只保留冻结完成后的 Available/Frozen 快照。流水与冻结在同一事务内，
	// 写入失败则整个冻结/订单事务回滚。
	frozenBal, err := s.balanceRepo.GetBalanceTx(tx, order.UserID, freezeAsset)
	if err != nil {
		return fmt.Errorf("读取冻结后余额失败: %w", err)
	}
	if err := s.ledger.RecordTx(
		tx, order.UserID, freezeAsset, 0, frozenBal.Available, frozenBal.Frozen,
		"FREEZE", order.ID, "", "freeze:"+order.ID, "订单资金冻结",
	); err != nil {
		return fmt.Errorf("写入冻结 Ledger 失败: %w", err)
	}

	if err := s.repo.SaveOrderWithFundingTx(
		tx, order.ID, order.UserID, req.Symbol, req.Side, string(orderType), string(tif),
		order.Price, order.Amount, order.Remaining, order.ExpireAt,
		persistence.OrderStatusNew, freezeAsset, freezeAmount, clientOrderID,
	); err != nil {
		return err
	}

	event := mq.OrderEvent{
		EventID:     fmt.Sprintf("evt_%d", time.Now().UnixNano()),
		EventType:   mq.EventOrderCreated,
		OrderID:     order.ID,
		UserID:      order.UserID,
		Symbol:      req.Symbol,
		Side:        string(order.Side),
		OrderType:   string(orderType),
		TimeInForce: string(tif),
		ExpireAt:    order.ExpireAt,
		Price:       order.Price,
		Amount:      order.Amount,
		Status:      persistence.OrderStatusNew,
		Timestamp:   order.Timestamp,
	}
	payload, err := json.Marshal(event)
	if err != nil {
		return err
	}

	outboxMsg := &persistence.OutboxModel{
		AggregateID: order.ID,
		KafkaKey:    req.Symbol,
		Topic:       s.kafkaTopic,
		Payload:     string(payload),
		Status:      "PENDING",
	}
	if err := s.outboxRepo.Create(tx, outboxMsg); err != nil {
		return err
	}

	if err := tx.Commit().Error; err != nil {
		// COMMIT 返回错误时不推测回滚。订单 ID 在冻结事务内唯一写入：
		// 能按主键查到订单，说明冻结和订单已经提交；查不到才返回原始错误。
		var persisted persistence.OrderModel
		if queryErr := s.repo.GetOrderByID(order.ID, &persisted); queryErr == nil {
			slog.Warn("order create COMMIT returned error but order is committed",
				"order_id", order.ID, "commit_error", err)
			committed = true
			return nil
		} else if errors.Is(queryErr, gorm.ErrRecordNotFound) {
			return fmt.Errorf("创建订单事务提交失败: %w", err)
		} else {
			return fmt.Errorf("%w: commit=%v verify=%v", ErrOrderCreateCommitUnknown, err, queryErr)
		}
	}
	committed = true
	return nil
}

func (s *OrderService) GetOrder(orderID string) (*persistence.OrderModel, error) {
	var order persistence.OrderModel
	err := s.repo.GetOrderByID(orderID, &order)
	if err != nil {
		return nil, err
	}
	return &order, nil
}

func (s *OrderService) GetOrdersByUser(userID string) ([]persistence.OrderModel, error) {
	return s.repo.GetOrdersByUser(userID)
}

func (s *OrderService) GetOrdersByUserAndStatuses(userID string, statuses []string, limit int) ([]persistence.OrderModel, error) {
	return s.repo.GetOrdersByUserAndStatuses(userID, statuses, limit)
}

func (s *OrderService) GetTradesByUser(userID string, limit int) ([]persistence.TradeHistory, error) {
	return s.repo.GetTradesByUser(userID, limit)
}

func (s *OrderService) CancelOrder(orderID, userID string) error {
	// 锁外只做定位，后续所有状态和资金计算必须使用 tradeMu + 行锁内重新读取的订单。
	var located persistence.OrderModel
	if err := s.repo.GetOrderByID(orderID, &located); err != nil {
		return fmt.Errorf("订单不存在")
	}
	if located.UserID != userID {
		return fmt.Errorf("无权撤销此订单")
	}

	symbol := located.Symbol
	if symbol == "" {
		symbol = "BTC/USDT"
	}

	// 交易就绪门控：启动恢复未完成或该交易对被暂停时一律拒绝撤单。
	if err := s.TradingGate().CheckSymbol(symbol); err != nil {
		return err
	}

	ob := s.eng.GetOrderBook(symbol)
	snapshotter := s.eng.GetSnapshotter(symbol)
	if snapshotter == nil {
		return fmt.Errorf("交易对 %s 的 WAL 未初始化，拒绝撤单", symbol)
	}

	ob.LockTrading()
	defer ob.UnlockTrading()

	if err := snapshotter.TradingError(); err != nil {
		return fmt.Errorf("交易对 %s 已暂停交易: %w", symbol, err)
	}

	// 市场单不挂入订单簿，也不在本次 MARKET 改造范围内。
	if located.OrderType == "MARKET" {
		return fmt.Errorf("市场单不在订单簿中，拒绝撤单")
	}

	attempt := &settlementBatch{
		SettlementID: newSettlementID(orderID),
		OrderID:      orderID,
		Symbol:       symbol,
		Kind:         persistence.SettlementKindCancel,
		OrderIDs:     []string{orderID},
	}
	if err := s.createSettlementAttempt(attempt); err != nil {
		return fmt.Errorf("撤单 attempt 创建失败: %w", err)
	}

	tx := s.db.Begin()
	if tx.Error != nil {
		_ = s.markSettlementAbortedNoCompensation(attempt.SettlementID)
		return fmt.Errorf("撤单事务启动失败: %w", tx.Error)
	}
	committed := false
	attemptCommitted := false
	commitIssued := false
	defer func() {
		if r := recover(); r != nil {
			_ = tx.Rollback().Error
			if !attemptCommitted && !commitIssued {
				_ = s.markSettlementAbortedNoCompensation(attempt.SettlementID)
			}
			panic(r)
		}
		if !committed {
			_ = tx.Rollback().Error
			if !attemptCommitted && !commitIssued {
				_ = s.markSettlementAbortedNoCompensation(attempt.SettlementID)
			}
		}
	}()

	var lockedAttempt persistence.OrderSettlementAttemptModel
	if err := s.settlementRepo.LockAttemptTx(tx, attempt.SettlementID, false, &lockedAttempt); err != nil {
		return fmt.Errorf("锁定撤单 attempt 失败: %w", err)
	}
	if lockedAttempt.Status != persistence.SettlementStatusStarted {
		return fmt.Errorf("撤单 attempt 状态异常: %s", lockedAttempt.Status)
	}

	var order persistence.OrderModel
	if err := s.repo.GetOrderByIDForUpdateTx(tx, orderID, &order); err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return fmt.Errorf("订单不存在")
		}
		return fmt.Errorf("读取待撤销订单失败: %w", err)
	}
	if order.UserID != userID {
		return fmt.Errorf("无权撤销此订单")
	}
	if order.Symbol != symbol {
		return fmt.Errorf("订单 symbol 不一致: DB=%s, 锁=%s", order.Symbol, symbol)
	}

	switch order.Status {
	case persistence.OrderStatusCanceled:
		if ob.OrderExists(orderID) {
			failure := fmt.Errorf("订单 %s 在 MySQL 已撤销但内存订单簿仍存在", orderID)
			snapshotter.MarkSymbolFailure(failure)
			return fmt.Errorf("交易对 %s 进入故障保护: %w", symbol, failure)
		}
		return fmt.Errorf("订单已撤销")
	case persistence.OrderStatusFilled:
		if ob.OrderExists(orderID) {
			failure := fmt.Errorf("订单 %s 在 MySQL 已成交但内存订单簿仍存在", orderID)
			snapshotter.MarkSymbolFailure(failure)
			return fmt.Errorf("交易对 %s 进入故障保护: %w", symbol, failure)
		}
		return fmt.Errorf("订单已成交，无法撤销")
	case persistence.OrderStatusExpired:
		return fmt.Errorf("订单已过期")
	case persistence.OrderStatusNew, persistence.OrderStatusPartiallyFilled:
	default:
		return fmt.Errorf("订单状态 %s 不支持撤单", order.Status)
	}

	if order.Remaining <= 0 {
		failure := fmt.Errorf("订单 %s 状态为 %s 但剩余数量为 %d", orderID, order.Status, order.Remaining)
		snapshotter.MarkSymbolFailure(failure)
		return fmt.Errorf("交易对 %s 进入故障保护: %w", symbol, failure)
	}

	if !ob.OrderExists(orderID) {
		failure := fmt.Errorf("订单 %s 在 MySQL 状态为 %s 但内存订单簿不存在", orderID, order.Status)
		snapshotter.MarkSymbolFailure(failure)
		return fmt.Errorf("交易对 %s 进入故障保护: %w", symbol, failure)
	}

	if err := s.recordSettlementOrder(tx, attempt.SettlementID, orderID, "TAKER", order.Status, order.Remaining); err != nil {
		return fmt.Errorf("记录撤单结算订单失败: %w", err)
	}
	if _, err := s.TerminateOrderTx(tx, orderID, persistence.OrderStatusCanceled, persistence.FundsReasonCancel, attempt.SettlementID); err != nil {
		return fmt.Errorf("撤销订单失败: %w", err)
	}
	if err := s.settlementRepo.UpdateSettlementOrderAfterTx(tx, attempt.SettlementID, orderID, persistence.OrderStatusCanceled, order.Remaining); err != nil {
		return fmt.Errorf("更新撤单结算订单失败: %w", err)
	}

	rows, err := s.settlementRepo.UpdateAttemptStatusTx(tx, attempt.SettlementID, persistence.SettlementStatusStarted, persistence.SettlementStatusCommitted)
	if err != nil {
		return fmt.Errorf("更新撤单 attempt 失败: %w", err)
	}
	if rows != 1 {
		return fmt.Errorf("更新撤单 attempt 失败: rows=%d", rows)
	}

	commitIssued = true
	if err := tx.Commit().Error; err != nil {
		failure := fmt.Errorf("%w: 撤单事务提交结果未知: %v", ErrSettlementCommitUnknown, err)
		snapshotter.MarkSymbolFailure(failure)
		return fmt.Errorf("交易对 %s 进入故障保护: %w", symbol, failure)
	}
	committed = true
	attemptCommitted = true

	// 事务已经提交后才删除内存订单。事务失败时内存完全不变，不需要回滚订单簿。
	if _, err := ob.CancelOrder(orderID); err != nil {
		failure := fmt.Errorf("撤单事务已提交但内存订单删除失败: %w", err)
		snapshotter.MarkSymbolFailure(failure)
		return fmt.Errorf("交易对 %s 进入故障保护: %w", symbol, failure)
	}

	walErr := snapshotter.AppendWAL(engine.WALEntry{
		Op:           engine.WALOpRemove,
		Symbol:       symbol,
		OrderID:      orderID,
		UserID:       order.UserID,
		Side:         order.Side,
		Price:        order.Price,
		Remaining:    0,
		Timestamp:    time.Now().UnixMilli(),
		UnitsVersion: engine.UnitsVersionV2,
	})
	if walErr != nil {
		return fmt.Errorf("撤单已生效，但 WAL 持久化失败，交易对 %s 已暂停: %w", symbol, walErr)
	}

	// 撤单是用户私有事件：只定向推送给订单归属用户，不进入全局广播通道。
	s.hub.BroadcastToUser(order.UserID, map[string]interface{}{
		"order_id": orderID,
		"status":   persistence.OrderStatusCanceled,
	})
	return nil
}

// releaseBuyPriceImprovementTx 是 3B 测试兼容入口；生产结算现在统一调用
// ReleaseOrderFundsTx。保留该入口是为了继续覆盖历史故障注入测试。
func (s *OrderService) releaseBuyPriceImprovementTx(tx *gorm.DB, orderID, quoteAsset string) error {
	var current persistence.OrderModel
	if err := tx.Where("order_id = ?", orderID).First(&current).Error; err != nil {
		return fmt.Errorf("读取价差释放订单失败: %w", err)
	}
	if current.PriceImprovementReleased {
		return nil
	}
	if _, err := s.settlementRepo.GetFundReleaseTx(tx, orderID, persistence.FundsReasonPriceImprovement); err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			_, releaseErr := s.ReleaseOrderFundsTx(tx, orderID, persistence.FundsReasonPriceImprovement, "")
			return releaseErr
		}
		return fmt.Errorf("查询价差释放记录失败: %w", err)
	}

	// 仅用于 3B 兼容测试：数据库中已经存在统一核心 release 记录但旧标记
	// 被人工重置的场景，继续按原有错误语义验证，不会由生产结算路径调用。
	claimed, err := s.repo.ClaimPriceImprovementReleaseTx(tx, orderID)
	if err != nil {
		return fmt.Errorf("claim 价差释放标记失败: %w", err)
	}
	if !claimed {
		return nil
	}

	var order persistence.OrderModel
	if err := tx.Where("order_id = ?", orderID).First(&order).Error; err != nil {
		return fmt.Errorf("读取价差释放订单失败: %w", err)
	}

	trades, err := s.repo.GetTradesByOrderTx(tx, orderID)
	if err != nil {
		return fmt.Errorf("查询价差释放成交失败: %w", err)
	}
	totalSpent := persistence.Units(0)
	seenTrades := make(map[string]struct{}, len(trades))
	for _, trade := range trades {
		if trade.BuyOrderID != orderID {
			continue
		}
		if trade.TradeID == "" {
			return fmt.Errorf("成交缺少 TradeID: order_id=%s", orderID)
		}
		if _, seen := seenTrades[trade.TradeID]; seen {
			return fmt.Errorf("重复 TradeID: %s order_id=%s", trade.TradeID, orderID)
		}
		seenTrades[trade.TradeID] = struct{}{}
		tradeAmount, mulErr := persistence.MulUnits(persistence.Units(trade.Price), persistence.Units(trade.Quantity))
		if mulErr != nil {
			return fmt.Errorf("价差计算成交金额失败: trade=%s: %w", trade.TradeID, mulErr)
		}
		spent, addErr := persistence.AddUnits(totalSpent, tradeAmount)
		if addErr != nil {
			return fmt.Errorf("价差累计成交金额溢出: order_id=%s: %w", orderID, addErr)
		}
		totalSpent = spent
	}

	originalFrozen, mulErr := persistence.MulUnits(persistence.Units(order.Price), persistence.Units(order.Amount))
	if mulErr != nil {
		return fmt.Errorf("价差计算初始冻结失败: order_id=%s: %w", orderID, mulErr)
	}
	if originalFrozen < totalSpent {
		return fmt.Errorf("订单 %s 价差为负: frozen=%d spent=%d", orderID, originalFrozen, totalSpent)
	}
	// 价差释放 = 初始冻结 - 已成交累计，全部在定点整数单位上计算。
	improvement := persistence.Units(originalFrozen - totalSpent)
	if improvement == 0 {
		return nil
	}

	if err := s.balanceRepo.UnfreezeBalanceTx(tx, order.UserID, quoteAsset, improvement); err != nil {
		return fmt.Errorf("价差解冻失败: %w", err)
	}
	bal, err := s.balanceRepo.GetBalanceTx(tx, order.UserID, quoteAsset)
	if err != nil {
		return fmt.Errorf("读取价差释放后余额失败: %w", err)
	}
	if err := s.ledger.RecordTx(
		tx, order.UserID, quoteAsset, 0, bal.Available, bal.Frozen,
		"PRICE_IMPROVEMENT", orderID, "", "pi:"+orderID, "BUY LIMIT GTC 完全成交价差释放",
	); err != nil {
		return fmt.Errorf("写入价差释放 Ledger 失败: %w", err)
	}
	return nil
}
