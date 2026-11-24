package service

import (
	"errors"
	"fmt"
	"math"
	"strings"
	"time"

	"cex-backend/internal/persistence"

	"gorm.io/gorm"
)

var (
	ErrInitialFrozenUnknown        = errors.New("订单初始冻结金额无法证明")
	ErrInsufficientInitialFrozen   = errors.New("订单初始冻结金额小于累计成交金额")
	ErrOrderAccountingInconsistent = errors.New("订单资金核算不一致")
	ErrFundsAlreadySettled         = errors.New("订单资金已结算")
)

type FundReleaseResult struct {
	ReleaseID    string
	SettlementID string
	OrderID      string
	Asset        string
	Reason       string
	// ReleasedAmount 是与 Asset 同一资产的 int64 定点单位。
	ReleasedAmount persistence.Units
	AlreadySettled bool
}

func normalizeFundsState(state string) string {
	if strings.TrimSpace(state) == "" {
		return persistence.FundsStateOpen
	}
	return state
}

func expectedAssetForOrder(order *persistence.OrderModel, symbol string) string {
	if order.Side == "BUY" {
		return getQuoteAsset(symbol)
	}
	return getBaseAsset(symbol)
}

func safeMulInt64(a, b int64) (int64, error) {
	if a < 0 || b < 0 {
		return 0, fmt.Errorf("负数资金计算: %d * %d", a, b)
	}
	if a == 0 || b == 0 {
		return 0, nil
	}
	if a > math.MaxInt64/b {
		return 0, fmt.Errorf("金额乘法溢出: %d * %d", a, b)
	}
	return a * b, nil
}

func safeAddInt64(a, b int64) (int64, error) {
	if b > 0 && a > math.MaxInt64-b {
		return 0, fmt.Errorf("金额累加溢出: %d + %d", a, b)
	}
	if b < 0 && a < math.MinInt64-b {
		return 0, fmt.Errorf("金额累加溢出: %d + %d", a, b)
	}
	return a + b, nil
}

// ReleaseOrderFundsTx 是唯一的订单冻结资金释放核心。
//
// 约定：
//   - 调用方必须在事务内调用；
//   - 订单行必须由本函数 FOR UPDATE 锁定；
//   - 订单状态必须已经是 FILLED/CANCELED/EXPIRED（调用方负责状态迁移）；
//   - 资金核算来自 orders + trades，不使用 orders.remaining 作为冻结金额；
//   - 同一 order_id + reason 只能产生一次经济副作用。
func (s *OrderService) ReleaseOrderFundsTx(tx *gorm.DB, orderID, reason, settlementID string) (*FundReleaseResult, error) {
	if tx == nil {
		return nil, fmt.Errorf("ReleaseOrderFundsTx 必须在事务内调用")
	}
	if orderID == "" || reason == "" {
		return nil, fmt.Errorf("ReleaseOrderFundsTx 参数不完整")
	}

	var order persistence.OrderModel
	if err := s.repo.GetOrderByIDForUpdateTx(tx, orderID, &order); err != nil {
		return nil, fmt.Errorf("锁定资金释放订单失败: %w", err)
	}

	state := normalizeFundsState(order.FundsSettlementState)
	if state == persistence.FundsStateReconciliationNeeded {
		return nil, fmt.Errorf("%w: order=%s", ErrOrderAccountingInconsistent, orderID)
	}
	if state == persistence.FundsStateSettled {
		if existing, err := s.settlementRepo.GetFundReleaseTx(tx, orderID, reason); err == nil {
			return &FundReleaseResult{
				ReleaseID:      existing.ReleaseID,
				SettlementID:   existing.SettlementID,
				OrderID:        orderID,
				Asset:          existing.Asset,
				Reason:         existing.Reason,
				ReleasedAmount: existing.ReleasedAmount,
				AlreadySettled: true,
			}, nil
		}
		// 3B 的历史标记已经证明对应释放完成。
		if reason == persistence.FundsReasonPriceImprovement && order.PriceImprovementReleased {
			return &FundReleaseResult{OrderID: orderID, Reason: reason, AlreadySettled: true}, nil
		}
		return &FundReleaseResult{OrderID: orderID, Reason: reason, AlreadySettled: true}, nil
	}
	if reason == persistence.FundsReasonPriceImprovement && order.PriceImprovementReleased {
		// 3B 标记为 true 的历史订单不得重复释放。
		return &FundReleaseResult{OrderID: orderID, Reason: reason, AlreadySettled: true}, nil
	}

	if order.Status != persistence.OrderStatusFilled &&
		order.Status != persistence.OrderStatusCanceled &&
		order.Status != persistence.OrderStatusExpired {
		return nil, fmt.Errorf("%w: order=%s status=%s 不是资金终态", ErrOrderAccountingInconsistent, orderID, order.Status)
	}

	asset := expectedAssetForOrder(&order, order.Symbol)
	if order.FrozenAsset != "" && order.FrozenAsset != asset {
		return nil, fmt.Errorf("%w: order=%s frozen_asset=%s expected=%s", ErrOrderAccountingInconsistent, orderID, order.FrozenAsset, asset)
	}

	initial := order.InitialFrozenAmount
	if initial <= 0 {
		// 历史订单没有初始冻结证据时，不自动退款。唯一例外是 3B 已明确标记完成。
		if order.PriceImprovementReleased && reason == persistence.FundsReasonPriceImprovement {
			return &FundReleaseResult{OrderID: orderID, Reason: reason, AlreadySettled: true}, nil
		}
		return nil, fmt.Errorf("%w: order=%s initial_frozen=0", ErrInitialFrozenUnknown, orderID)
	}
	if order.OrderType == "LIMIT" && order.Price > 0 {
		expectedInitial := persistence.Units(order.Amount)
		if order.Side == "BUY" {
			v, err := persistence.MulUnits(persistence.Units(order.Price), persistence.Units(order.Amount))
			if err != nil {
				return nil, err
			}
			expectedInitial = v
		}
		// 逐单位严格相等：初始冻结必须是精确的定点金额，不存在任何容差。
		if initial != expectedInitial {
			return nil, fmt.Errorf("%w: order=%s initial_frozen=%d expected=%d",
				ErrOrderAccountingInconsistent, orderID, initial, expectedInitial)
		}
	}

	trades, err := s.repo.GetTradesByOrderForUpdateTx(tx, orderID)
	if err != nil {
		return nil, fmt.Errorf("查询资金释放成交记录失败: %w", err)
	}

	seen := make(map[string]struct{}, len(trades))
	var filledQty int64
	var spentQuote int64
	for _, trade := range trades {
		if trade.TradeID == "" {
			return nil, fmt.Errorf("%w: 成交缺少 TradeID order=%s", ErrOrderAccountingInconsistent, orderID)
		}
		if _, ok := seen[trade.TradeID]; ok {
			return nil, fmt.Errorf("%w: 重复 TradeID=%s order=%s", ErrOrderAccountingInconsistent, trade.TradeID, orderID)
		}
		seen[trade.TradeID] = struct{}{}
		if trade.Price <= 0 || trade.Quantity <= 0 {
			return nil, fmt.Errorf("%w: 非法成交 price=%d qty=%d trade=%s", ErrOrderAccountingInconsistent, trade.Price, trade.Quantity, trade.TradeID)
		}

		if order.Side == "BUY" {
			if trade.BuyOrderID != orderID {
				return nil, fmt.Errorf("%w: 买方订单 %s 关联了非本订单买方成交 %s", ErrOrderAccountingInconsistent, orderID, trade.TradeID)
			}
			amount, err := safeMulInt64(trade.Price, trade.Quantity)
			if err != nil {
				return nil, err
			}
			if spentQuote, err = safeAddInt64(spentQuote, amount); err != nil {
				return nil, err
			}
			if filledQty, err = safeAddInt64(filledQty, trade.Quantity); err != nil {
				return nil, err
			}
		} else if order.Side == "SELL" {
			if trade.SellOrderID != orderID {
				return nil, fmt.Errorf("%w: 卖方订单 %s 关联了非本订单卖方成交 %s", ErrOrderAccountingInconsistent, orderID, trade.TradeID)
			}
			if filledQty, err = safeAddInt64(filledQty, trade.Quantity); err != nil {
				return nil, err
			}
		} else {
			return nil, fmt.Errorf("%w: 未知订单方向 %s", ErrOrderAccountingInconsistent, order.Side)
		}
	}

	if filledQty > order.Amount {
		return nil, fmt.Errorf("%w: order=%s filled=%d amount=%d", ErrOrderAccountingInconsistent, orderID, filledQty, order.Amount)
	}
	expectedRemainingQty := order.Amount - filledQty
	if order.Remaining != expectedRemainingQty {
		return nil, fmt.Errorf("%w: order=%s remaining=%d expected=%d filled=%d",
			ErrOrderAccountingInconsistent, orderID, order.Remaining, expectedRemainingQty, filledQty)
	}
	if order.Status == persistence.OrderStatusFilled && order.Remaining != 0 {
		return nil, fmt.Errorf("%w: FILLED order=%s remaining=%d", ErrOrderAccountingInconsistent, orderID, order.Remaining)
	}

	var cumulative int64
	if order.Side == "BUY" {
		cumulative = spentQuote
	} else {
		cumulative = filledQty
	}
	cumulativeUnits := persistence.Units(cumulative)
	if initial < cumulativeUnits {
		msg := fmt.Sprintf("初始冻结金额 %d < 累计成交 %d: order=%s", initial, cumulativeUnits, orderID)
		if reason == persistence.FundsReasonPriceImprovement {
			msg = fmt.Sprintf("价差为负: frozen=%d spent=%d order=%s", initial, cumulativeUnits, orderID)
		}
		return nil, fmt.Errorf("%w: %s", ErrInsufficientInitialFrozen, msg)
	}

	// 价差释放严格在定点整数上计算：初始冻结 - 已成交累计，不存在浮点误差。
	releaseAmount := initial - cumulativeUnits
	if releaseAmount < 0 {
		return nil, fmt.Errorf("%w: order=%s release=%d", ErrInsufficientInitialFrozen, orderID, releaseAmount)
	}

	if existing, err := s.settlementRepo.GetFundReleaseTx(tx, orderID, reason); err == nil {
		// 已存在同一经济释放。只允许完全相同金额的幂等重放（整数严格相等）。
		if existing.ReleasedAmount != releaseAmount {
			return nil, fmt.Errorf("%w: order=%s reason=%s existing_release=%v new_release=%v",
				ErrOrderAccountingInconsistent, orderID, reason, existing.ReleasedAmount, releaseAmount)
		}
		if err := s.markOrderFundsSettledTx(tx, &order, reason, 0); err != nil {
			return nil, err
		}
		return &FundReleaseResult{
			ReleaseID:      existing.ReleaseID,
			SettlementID:   existing.SettlementID,
			OrderID:        orderID,
			Asset:          existing.Asset,
			Reason:         reason,
			ReleasedAmount: existing.ReleasedAmount,
			AlreadySettled: true,
		}, nil
	}

	releaseID := buildReleaseID(settlementID, orderID, reason)
	release := &persistence.OrderFundReleaseModel{
		ReleaseID:      releaseID,
		SettlementID:   settlementID,
		OrderID:        orderID,
		UserID:         order.UserID,
		Asset:          asset,
		Reason:         reason,
		ReleasedAmount: releaseAmount,
		CreatedAt:      time.Now(),
	}
	if err := s.settlementRepo.CreateFundReleaseTx(tx, release); err != nil {
		return nil, fmt.Errorf("写入资金释放记录失败: %w", err)
	}

	if releaseAmount > 0 {
		if err := s.balanceRepo.UnfreezeBalanceTx(tx, order.UserID, asset, releaseAmount); err != nil {
			if reason == persistence.FundsReasonPriceImprovement {
				return nil, fmt.Errorf("价差解冻失败: %w", err)
			}
			return nil, fmt.Errorf("释放冻结资金失败: %w", err)
		}
	}

	// 即使金额为 0，也保留释放记录；Ledger 只在有实际余额变化时写入，
	// 避免历史 3B 零价差测试和账务噪音。
	if releaseAmount > 0 {
		bal, err := s.balanceRepo.GetBalanceTx(tx, order.UserID, asset)
		if err != nil {
			if reason == persistence.FundsReasonPriceImprovement {
				return nil, fmt.Errorf("读取价差释放后余额失败: %w", err)
			}
			return nil, fmt.Errorf("读取资金释放后余额失败: %w", err)
		}
		ledgerType := "UNFREEZE"
		desc := "订单终止释放冻结资金"
		if reason == persistence.FundsReasonPriceImprovement {
			ledgerType = "PRICE_IMPROVEMENT"
			desc = "BUY LIMIT GTC 完全成交价差释放"
		}
		if err := s.ledger.RecordSettlementTx(
			tx, order.UserID, asset, 0, bal.Available, bal.Frozen,
			ledgerType, orderID, "", settlementID, releaseID, "release:"+releaseID, desc,
		); err != nil {
			if reason == persistence.FundsReasonPriceImprovement {
				return nil, fmt.Errorf("写入价差释放 Ledger 失败: %w", err)
			}
			return nil, fmt.Errorf("写入资金释放 Ledger 失败: %w", err)
		}
	}

	if err := s.markOrderFundsSettledTx(tx, &order, reason, releaseAmount); err != nil {
		return nil, err
	}

	if settlementID != "" && releaseAmount > 0 {
		if err := s.recordBalanceMove(tx, settlementID, orderID, order.UserID, asset, releaseAmount, -releaseAmount, reason, ""); err != nil {
			return nil, fmt.Errorf("记录资金释放余额变动失败: %w", err)
		}
	}

	return &FundReleaseResult{
		ReleaseID:      releaseID,
		SettlementID:   settlementID,
		OrderID:        orderID,
		Asset:          asset,
		Reason:         reason,
		ReleasedAmount: releaseAmount,
	}, nil
}

func (s *OrderService) markOrderFundsSettledTx(tx *gorm.DB, order *persistence.OrderModel, reason string, releasedDelta persistence.Units) error {
	updates := map[string]interface{}{
		"funds_settlement_state": persistence.FundsStateSettled,
		"funds_release_reason":   reason,
		"released_amount":        gorm.Expr("released_amount + ?", releasedDelta),
		"updated_at":             time.Now(),
	}
	if reason == persistence.FundsReasonPriceImprovement {
		updates["price_improvement_released"] = true
	}
	result := tx.Model(&persistence.OrderModel{}).
		Where("order_id = ? AND released_amount <= ?", order.OrderID, persistence.MaxUnits-releasedDelta).
		Updates(updates)
	if result.Error != nil {
		return fmt.Errorf("更新订单资金结算状态失败: %w", result.Error)
	}
	if result.RowsAffected != 1 {
		return fmt.Errorf("更新订单资金结算状态失败: order=%s rows=%d（可能已释放金额接近 int64 上界）", order.OrderID, result.RowsAffected)
	}
	return nil
}

func buildReleaseID(settlementID, orderID, reason string) string {
	if settlementID != "" {
		return fmt.Sprintf("%s:%s:%s", settlementID, orderID, reason)
	}
	return fmt.Sprintf("release:%s:%s:%d", orderID, reason, time.Now().UnixNano())
}
