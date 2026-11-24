package service

import (
	"errors"
	"fmt"
	"log/slog"
	"os"
	"sync/atomic"
	"time"

	"cex-backend/internal/engine"
	"cex-backend/internal/persistence"

	"gorm.io/gorm"
)

var (
	ErrSettlementCommitUnknown = errors.New("结算事务 COMMIT 结果未知")
	settlementSequence         atomic.Uint64
)

type settlementBatch struct {
	SettlementID string
	OrderID      string
	Symbol       string
	Kind         string
	Trades       []engine.Trade
	OrderIDs     []string
}

func newSettlementID(orderID string) string {
	// 保持 <=64 字符，避免依赖订单 ID 的长度；原子序号防止同纳秒碰撞。
	return fmt.Sprintf("stl_%d_%d", time.Now().UnixNano(), settlementSequence.Add(1))
}

func (s *OrderService) createSettlementAttempt(batch *settlementBatch) error {
	owner, _ := os.Hostname()
	lease := time.Now().Add(30 * time.Second)
	attempt := &persistence.OrderSettlementAttemptModel{
		SettlementID:             batch.SettlementID,
		OrderID:                  batch.OrderID,
		Symbol:                   batch.Symbol,
		Kind:                     batch.Kind,
		Status:                   persistence.SettlementStatusStarted,
		Owner:                    owner,
		LeaseUntil:               &lease,
		ExpectedTradeCount:       len(batch.Trades),
		ExpectedOrderCount:       len(batch.OrderIDs),
		ExpectedBalanceMoveCount: len(batch.Trades) * 4,
	}
	return s.settlementRepo.CreateAttempt(attempt)
}

func (s *OrderService) executeCreateOrderSettlement(batch *settlementBatch, order *engine.Order, status string, trades []engine.Trade, orderType engine.OrderType, side engine.Side, tif engine.TimeInForce, quoteAsset, baseAsset, symbol string) error {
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

	var attempt persistence.OrderSettlementAttemptModel
	if err := s.settlementRepo.LockAttemptTx(tx, batch.SettlementID, false, &attempt); err != nil {
		return fmt.Errorf("锁定结算 attempt 失败: %w", err)
	}
	if attempt.Status != persistence.SettlementStatusStarted {
		return fmt.Errorf("结算 attempt %s 状态为 %s，禁止继续", batch.SettlementID, attempt.Status)
	}

	if err := s.settleCreateOrderTx(tx, batch.SettlementID, order, status, trades, orderType, side, tif, quoteAsset, baseAsset, symbol); err != nil {
		return err
	}
	if err := s.verifySettlementBatchTx(tx, batch); err != nil {
		return err
	}

	rows, err := s.settlementRepo.UpdateAttemptStatusTx(tx, batch.SettlementID, persistence.SettlementStatusStarted, persistence.SettlementStatusCommitted)
	if err != nil {
		return fmt.Errorf("更新结算 attempt 失败: %w", err)
	}
	if rows != 1 {
		return fmt.Errorf("更新结算 attempt 失败: settlement=%s rows=%d", batch.SettlementID, rows)
	}

	if err := s.commitTx(tx); err != nil {
		return fmt.Errorf("%w: %v", ErrSettlementCommitUnknown, err)
	}
	committed = true
	return nil
}

func (s *OrderService) commitTx(tx *gorm.DB) error {
	if s.commitTxHook != nil {
		return s.commitTxHook(tx)
	}
	return tx.Commit().Error
}

func (s *OrderService) verifySettlementBatchTx(tx *gorm.DB, batch *settlementBatch) error {
	trades, err := s.settlementRepo.CountSettlementTradesTx(tx, batch.SettlementID)
	if err != nil {
		return fmt.Errorf("校验结算成交证据失败: %w", err)
	}
	if int(trades) != len(batch.Trades) {
		return fmt.Errorf("%w: settlement=%s trades=%d expected=%d",
			ErrOrderAccountingInconsistent, batch.SettlementID, trades, len(batch.Trades))
	}
	orders, err := s.settlementRepo.CountSettlementOrdersTx(tx, batch.SettlementID)
	if err != nil {
		return fmt.Errorf("校验结算订单证据失败: %w", err)
	}
	if int(orders) != len(batch.OrderIDs) {
		return fmt.Errorf("%w: settlement=%s orders=%d expected=%d",
			ErrOrderAccountingInconsistent, batch.SettlementID, orders, len(batch.OrderIDs))
	}
	moves, err := s.settlementRepo.CountSettlementBalanceMovesTx(tx, batch.SettlementID)
	if err != nil {
		return fmt.Errorf("校验结算余额证据失败: %w", err)
	}
	if moves < int64(len(batch.Trades)*4) {
		return fmt.Errorf("%w: settlement=%s moves=%d expected_at_least=%d",
			ErrOrderAccountingInconsistent, batch.SettlementID, moves, len(batch.Trades)*4)
	}
	return nil
}

// abortSettlementAttemptTx 在 attempt 行锁下执行受控补偿。
// 仅用于确定失败；COMMIT 未知绝不能调用。
func (s *OrderService) abortSettlementAttempt(settlementID, orderID, symbol string) error {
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

	var attempt persistence.OrderSettlementAttemptModel
	if err := s.settlementRepo.LockAttemptTx(tx, settlementID, false, &attempt); err != nil {
		return fmt.Errorf("锁定待补偿 attempt 失败: %w", err)
	}
	switch attempt.Status {
	case persistence.SettlementStatusCommitted:
		return fmt.Errorf("结算 %s 已提交，禁止补偿", settlementID)
	case persistence.SettlementStatusAborted, persistence.SettlementStatusAborting:
		// 已由 Recovery 接管或完成。
		return nil
	case persistence.SettlementStatusStarted:
		rows, err := s.settlementRepo.UpdateAttemptStatusTx(tx, settlementID, persistence.SettlementStatusStarted, persistence.SettlementStatusAborting)
		if err != nil {
			return err
		}
		if rows != 1 {
			return fmt.Errorf("标记 attempt ABORTING 失败: rows=%d", rows)
		}
	default:
		return fmt.Errorf("attempt %s 状态 %s 不允许自动补偿", settlementID, attempt.Status)
	}

	if _, err := s.TerminateOrderTx(tx, orderID, persistence.OrderStatusCanceled, persistence.FundsReasonSettlementFailed, settlementID); err != nil {
		// 订单可能已经在失败前变成终态；只有确实已结算才忽略。
		var check persistence.OrderModel
		if getErr := s.repo.GetOrderByID(orderID, &check); getErr == nil {
			state := normalizeFundsState(check.FundsSettlementState)
			if state == persistence.FundsStateSettled &&
				(check.Status == persistence.OrderStatusFilled || check.Status == persistence.OrderStatusCanceled || check.Status == persistence.OrderStatusExpired) {
				slog.Warn("settlement compensation found already-settled terminal order",
					"settlement_id", settlementID, "order_id", orderID, "status", check.Status)
			} else {
				return fmt.Errorf("结算失败补偿订单失败: %w", err)
			}
		} else {
			return fmt.Errorf("结算失败补偿订单查询失败: %w", err)
		}
	}

	if _, err := s.settlementRepo.UpdateAttemptStatusTx(tx, settlementID, persistence.SettlementStatusAborting, persistence.SettlementStatusAborted); err != nil {
		return err
	}
	if err := tx.Commit().Error; err != nil {
		return fmt.Errorf("补偿事务提交失败: %w", err)
	}
	committed = true
	return nil
}

func (s *OrderService) markSettlementUnknown(symbol string, err error) {
	snapshotter := s.eng.GetSnapshotter(symbol)
	if snapshotter != nil {
		snapshotter.MarkSymbolFailure(fmt.Errorf("%w: %v", ErrSettlementCommitUnknown, err))
	}
}

func (s *OrderService) markSettlementAbortedNoCompensation(settlementID string) error {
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

	var attempt persistence.OrderSettlementAttemptModel
	if err := s.settlementRepo.LockAttemptTx(tx, settlementID, false, &attempt); err != nil {
		return err
	}
	if attempt.Status == persistence.SettlementStatusStarted {
		if _, err := s.settlementRepo.UpdateAttemptStatusTx(tx, settlementID, persistence.SettlementStatusStarted, persistence.SettlementStatusAborted); err != nil {
			return err
		}
	}
	if err := tx.Commit().Error; err != nil {
		return err
	}
	committed = true
	return nil
}

func (s *OrderService) compensateProvenUncommittedInitialFreeze(orderID, userID, asset string, amount persistence.Units, settlementID string) error {
	if settlementID != "" {
		attempt, err := s.settlementRepo.GetAttempt(settlementID)
		if err != nil {
			return err
		}
		if attempt.Status != persistence.SettlementStatusStarted {
			return fmt.Errorf("attempt %s 状态 %s，禁止无锁补偿", settlementID, attempt.Status)
		}
	}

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

	if settlementID != "" {
		var attempt persistence.OrderSettlementAttemptModel
		if err := s.settlementRepo.LockAttemptTx(tx, settlementID, false, &attempt); err != nil {
			return err
		}
		if attempt.Status != persistence.SettlementStatusStarted {
			return fmt.Errorf("attempt %s 状态 %s，禁止补偿", settlementID, attempt.Status)
		}
		if _, err := s.settlementRepo.UpdateAttemptStatusTx(tx, settlementID, persistence.SettlementStatusStarted, persistence.SettlementStatusAborting); err != nil {
			return err
		}
	}

	result := tx.Model(&persistence.OrderModel{}).
		Where("order_id = ? AND status IN ? AND released_amount <= ?", orderID,
			[]string{persistence.OrderStatusNew, persistence.OrderStatusPartiallyFilled},
			persistence.MaxUnits-amount).
		Updates(map[string]interface{}{
			"status":                 persistence.OrderStatusCanceled,
			"funds_settlement_state": persistence.FundsStateSettled,
			"funds_release_reason":   persistence.FundsReasonSettlementFailed,
			"released_amount":        gorm.Expr("released_amount + ?", amount),
			"updated_at":             time.Now(),
		})
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected != 1 {
		return fmt.Errorf("补偿订单状态更新失败: order=%s rows=%d", orderID, result.RowsAffected)
	}
	if err := s.balanceRepo.UnfreezeBalanceTx(tx, userID, asset, amount); err != nil {
		return err
	}
	releaseID := buildReleaseID(settlementID, orderID, persistence.FundsReasonSettlementFailed)
	if err := s.settlementRepo.CreateFundReleaseTx(tx, &persistence.OrderFundReleaseModel{
		ReleaseID:      releaseID,
		SettlementID:   settlementID,
		OrderID:        orderID,
		UserID:         userID,
		Asset:          asset,
		Reason:         persistence.FundsReasonSettlementFailed,
		ReleasedAmount: amount,
		CreatedAt:      time.Now(),
	}); err != nil {
		return err
	}
	if amount > 0 {
		bal, err := s.balanceRepo.GetBalanceTx(tx, userID, asset)
		if err != nil {
			return err
		}
		if err := s.ledger.RecordSettlementTx(tx, userID, asset, 0, bal.Available, bal.Frozen,
			"UNFREEZE", orderID, "", settlementID, releaseID, "release:"+releaseID,
			"确定未提交结算的初始冻结补偿"); err != nil {
			return err
		}
	}
	if settlementID != "" {
		if _, err := s.settlementRepo.UpdateAttemptStatusTx(tx, settlementID, persistence.SettlementStatusAborting, persistence.SettlementStatusAborted); err != nil {
			return err
		}
	}
	if err := tx.Commit().Error; err != nil {
		return err
	}
	committed = true
	return nil
}

func (s *OrderService) abortOrderWithoutSettlement(orderID, reason, settlementID string) error {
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

	var order persistence.OrderModel
	if err := s.repo.GetOrderByIDForUpdateTx(tx, orderID, &order); err != nil {
		return err
	}
	if order.Status == persistence.OrderStatusNew || order.Status == persistence.OrderStatusPartiallyFilled {
		if _, err := s.TerminateOrderTx(tx, orderID, persistence.OrderStatusCanceled, reason, settlementID); err != nil {
			return err
		}
	} else if normalizeFundsState(order.FundsSettlementState) != persistence.FundsStateSettled {
		return fmt.Errorf("订单 %s 状态 %s 但资金未结算，无法自动补偿", orderID, order.Status)
	}
	if err := tx.Commit().Error; err != nil {
		return fmt.Errorf("清除订单冻结事务提交失败: %w", err)
	}
	committed = true
	return nil
}

func isSettlementCommitUnknown(err error) bool {
	return errors.Is(err, ErrSettlementCommitUnknown)
}

func (s *OrderService) settlementOrderIDs(order *engine.Order, trades []engine.Trade) []string {
	seen := make(map[string]struct{}, len(trades)+1)
	add := func(id string) {
		if id != "" {
			seen[id] = struct{}{}
		}
	}
	add(order.ID)
	for _, trade := range trades {
		add(trade.BuyOrder)
		add(trade.SellOrder)
	}
	ids := make([]string, 0, len(seen))
	for id := range seen {
		ids = append(ids, id)
	}
	return ids
}
