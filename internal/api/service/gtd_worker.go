package service

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"cex-backend/internal/engine"
	"cex-backend/internal/persistence"
)

// gtdScanPageSize 是单次 GTD 扫描页大小。
const gtdScanPageSize = 200

// gtdStartupMaxPages 是启动期 GTD 排空扫描的硬上限，用于防御死循环。
const gtdStartupMaxPages = 10000

// ExpireDueGTDOrders 运行期语义：处理 MySQL 中仍然开放且确实到期的 GTD LIMIT 订单。
// 每次终止都有独立 SettlementID，并通过 symbol tradeMu 与 API 撮合/撤单串行。
// 只有正常 Worker 会调用它，因此必须操作内存订单簿和 WAL。
func (s *OrderService) ExpireDueGTDOrders(ctx context.Context, nowMillis int64) (int, error) {
	return s.expireDueGTDOrders(ctx, nowMillis, false)
}

// ExpireDueGTDOrdersAtStartup 启动期语义（DB-only）：
// 只完成 MySQL 事务、订单终态、资金释放、Ledger、Outbox 与 attempt 状态提交；
// 不操作内存订单簿、不追加 WAL。内存订单簿由随后的 Load/Reconcile 统一重建。
//
// 启动期会把所有到期订单排空，而运行期每次只处理一页（由 1s ticker 自然排空）。
// 任何错误都会返回，调用方必须阻止交易开放。
func (s *OrderService) ExpireDueGTDOrdersAtStartup(ctx context.Context, nowMillis int64) (int, error) {
	dbOnly := true

	total := 0
	for page := 0; page < gtdStartupMaxPages; page++ {
		expired, err := s.expireDueGTDOrders(ctx, nowMillis, dbOnly)
		total += expired
		if err != nil {
			return total, err
		}
		// 一页没有排空说明后续分页仍有数据；没有进展则必须停止，避免死循环。
		if expired < gtdScanPageSize {
			return total, nil
		}
	}
	return total, fmt.Errorf("启动期 GTD 排空超过上限 %d 页，可能存在无法终止的订单", gtdStartupMaxPages)
}

func (s *OrderService) expireDueGTDOrders(ctx context.Context, nowMillis int64, dbOnly bool) (int, error) {
	orders, err := s.settlementRepo.ListExpiredGTDOrders(nowMillis, gtdScanPageSize)
	if err != nil {
		return 0, fmt.Errorf("查询到期 GTD 订单失败: %w", err)
	}
	if len(orders) == 0 {
		return 0, nil
	}

	bySymbol := make(map[string][]persistence.OrderModel)
	for _, order := range orders {
		bySymbol[order.Symbol] = append(bySymbol[order.Symbol], order)
	}

	expired := 0
	var errs []error
	for symbol, symbolOrders := range bySymbol {
		if ctx != nil {
			select {
			case <-ctx.Done():
				return expired, ctx.Err()
			default:
			}
		}

		snapshotter := s.eng.GetSnapshotter(symbol)
		if snapshotter == nil && !dbOnly {
			errs = append(errs, fmt.Errorf("交易对 %s 的 WAL 未初始化，无法处理 GTD 到期", symbol))
			continue
		}
		if snapshotter != nil {
			if err := snapshotter.TradingError(); err != nil {
				// 该交易对存在未确认的资金状态，强行终止会破坏一致性。
				errs = append(errs, fmt.Errorf("交易对 %s 已暂停，跳过 GTD 到期: %w", symbol, err))
				continue
			}
		}

		var ob *engine.OrderBook
		if !dbOnly {
			ob = s.eng.GetOrderBook(symbol)
			ob.LockTrading()
		}

		for _, candidate := range symbolOrders {
			ok, err := s.expireOneGTDOrder(symbol, candidate.OrderID, nowMillis, snapshotter, dbOnly)
			if err != nil {
				errs = append(errs, fmt.Errorf("过期 GTD 订单 %s 失败: %w", candidate.OrderID, err))
				continue
			}
			if ok {
				expired++
			}
		}

		if !dbOnly {
			ob.UnlockTrading()
		}
	}
	return expired, errors.Join(errs...)
}

// expireOneGTDOrder 终止单条到期 GTD 订单。
//
// dbOnly=true 时（启动期）：不删除内存订单、不追加 WAL。
// dbOnly=false 时（运行期）：DB 提交后删除内存订单并追加 WAL REMOVE。
func (s *OrderService) expireOneGTDOrder(symbol, orderID string, nowMillis int64, snapshotter *engine.Snapshotter, dbOnly bool) (bool, error) {
	batch := &settlementBatch{
		SettlementID: newSettlementID(orderID),
		OrderID:      orderID,
		Symbol:       symbol,
		Kind:         persistence.SettlementKindGTDExpire,
		OrderIDs:     []string{orderID},
	}
	if err := s.createSettlementAttempt(batch); err != nil {
		s.pauseSymbol(symbol, fmt.Errorf("GTD 到期无法建立结算 attempt: %w", err))
		return false, fmt.Errorf("GTD attempt 创建失败: %w", err)
	}

	tx := s.db.Begin()
	if tx.Error != nil {
		_ = s.markSettlementAbortedNoCompensation(batch.SettlementID)
		return false, tx.Error
	}
	committed := false
	attemptCommitted := false
	commitIssued := false
	defer func() {
		if r := recover(); r != nil {
			_ = tx.Rollback().Error
			if !attemptCommitted && !commitIssued {
				_ = s.markSettlementAbortedNoCompensation(batch.SettlementID)
			}
			panic(r)
		}
		if !committed {
			_ = tx.Rollback().Error
			if !attemptCommitted && !commitIssued {
				_ = s.markSettlementAbortedNoCompensation(batch.SettlementID)
			}
		}
	}()

	var attempt persistence.OrderSettlementAttemptModel
	if err := s.settlementRepo.LockAttemptTx(tx, batch.SettlementID, false, &attempt); err != nil {
		return false, err
	}
	if attempt.Status != persistence.SettlementStatusStarted {
		return false, fmt.Errorf("GTD attempt 状态异常: %s", attempt.Status)
	}

	var order persistence.OrderModel
	if err := s.repo.GetOrderByIDForUpdateTx(tx, orderID, &order); err != nil {
		return false, err
	}
	if order.Status != persistence.OrderStatusNew && order.Status != persistence.OrderStatusPartiallyFilled {
		return false, nil
	}
	if order.TimeInForce != "GTD" || order.OrderType != "LIMIT" || order.ExpireAt <= 0 || order.ExpireAt > nowMillis {
		return false, nil
	}
	if err := s.recordSettlementOrder(tx, batch.SettlementID, orderID, "TAKER", order.Status, order.Remaining); err != nil {
		return false, err
	}

	if _, err := s.ExpireGTDOrderTx(tx, orderID, batch.SettlementID, nowMillis); err != nil {
		return false, err
	}
	if err := s.settlementRepo.UpdateSettlementOrderAfterTx(tx, batch.SettlementID, orderID, persistence.OrderStatusExpired, order.Remaining); err != nil {
		return false, err
	}

	rows, err := s.settlementRepo.UpdateAttemptStatusTx(tx, batch.SettlementID, persistence.SettlementStatusStarted, persistence.SettlementStatusCommitted)
	if err != nil {
		return false, err
	}
	if rows != 1 {
		return false, fmt.Errorf("更新 GTD attempt 失败: rows=%d", rows)
	}

	commitIssued = true
	if err := tx.Commit().Error; err != nil {
		// 与 CreateOrder 相同：COMMIT 未知不回滚内存、不解冻。
		s.pauseSymbol(symbol, fmt.Errorf("%w: GTD expiry commit: %v", ErrSettlementCommitUnknown, err))
		return false, fmt.Errorf("%w: %v", ErrSettlementCommitUnknown, err)
	}
	committed = true
	attemptCommitted = true

	if dbOnly {
		// 启动期：内存订单簿尚未 Load，随后的 MySQL Reconcile 会建立正确订单簿。
		slog.Info("startup GTD expiry committed (db-only)",
			"symbol", symbol, "order_id", orderID, "settlement_id", batch.SettlementID)
		return true, nil
	}

	if snapshotter == nil {
		s.pauseSymbol(symbol, fmt.Errorf("GTD 到期已提交但缺少 Snapshotter，无法维护内存与 WAL"))
		return false, fmt.Errorf("交易对 %s 缺少 Snapshotter", symbol)
	}

	// DB 已提交，删除内存订单。删除失败必须暂停 symbol，等待重启恢复。
	if s.eng.GetOrderBook(symbol).OrderExists(orderID) {
		if _, err := s.eng.GetOrderBook(symbol).CancelOrder(orderID); err != nil {
			s.pauseSymbol(symbol, fmt.Errorf("GTD 到期已提交但内存删除失败: %w", err))
			return false, err
		}
		if err := snapshotter.AppendWAL(engine.WALEntry{
			Op:           engine.WALOpRemove,
			Symbol:       symbol,
			OrderID:      orderID,
			UserID:       order.UserID,
			Side:         order.Side,
			Price:        order.Price,
			Remaining:    0,
			Timestamp:    time.Now().UnixMilli(),
			UnitsVersion: engine.UnitsVersionV2,
		}); err != nil {
			s.pauseSymbol(symbol, fmt.Errorf("GTD 到期已提交但 WAL 失败: %w", err))
			return false, err
		}
	}

	// GTD 到期是用户私有事件：只定向推送给订单归属用户，不进入全局广播通道。
	s.hub.BroadcastToUser(order.UserID, map[string]interface{}{
		"order_id": orderID,
		"status":   persistence.OrderStatusExpired,
	})
	return true, nil
}

// RunGTDExpirationWorker 运行期 GTD 扫描。只能在启动期 GTD 处理完成后启动，
// 避免与启动期扫描并发处理同一批到期订单。
func (s *OrderService) RunGTDExpirationWorker(ctx context.Context, interval time.Duration) {
	if interval <= 0 {
		interval = time.Second
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			start := time.Now()
			n, err := s.ExpireDueGTDOrders(ctx, start.UnixMilli())
			if err != nil {
				slog.Warn("GTD expiration scan completed with errors", "expired", n, "error", err)
			}
		}
	}
}
