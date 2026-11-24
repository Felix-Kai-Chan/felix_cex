package service

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"cex-backend/internal/persistence"

	"gorm.io/gorm"
)

type RecoveryAction string

const (
	RecoveryConfirmedCommitted RecoveryAction = "COMMITTED"
	RecoveryAborted            RecoveryAction = "ABORTED"
	RecoverySkipped            RecoveryAction = "SKIPPED"
	RecoveryUnknown            RecoveryAction = "UNKNOWN"
)

// recoveryScanPageSize 是扫描 attempt 的游标分页大小。
const recoveryScanPageSize = 500

// recoveryScanMaxPages 是单次扫描的硬上限，用于防御游标实现错误导致死循环。
const recoveryScanMaxPages = 200000

// recoveryTerminalStatuses 是无需再裁定的终态。
// COMMITTED 的证据完整性已在提交事务内校验，ABORTED 表示补偿已经完成。
var recoveryTerminalStatuses = []string{
	persistence.SettlementStatusCommitted,
	persistence.SettlementStatusAborted,
}

// recoveryMode 决定恢复流程是否允许操作内存订单簿。
type recoveryMode int

const (
	// recoveryModeRuntime 运行期语义：允许在故障生效后重建内存订单簿。
	recoveryModeRuntime recoveryMode = iota
	// recoveryModeStartup 启动期语义：订单簿尚未 Load，只做数据库裁定与暂停标记。
	// 内存订单簿由随后的 Snapshot/WAL/MySQL Reconcile 统一重建。
	recoveryModeStartup
)

// RecoverSettlementAttempts 扫描并裁定所有未完成 attempt（运行期语义）。
//
// 返回值语义是 fail-closed：
//   - 任何一条 attempt 的执行错误都会聚合返回；
//   - UNKNOWN / ABORTING 等未解决状态会聚合返回；
//   - 无法取得恢复锁（RecoverySkipped）不会被当作恢复成功。
func (s *OrderService) RecoverSettlementAttempts() error {
	return s.recoverSettlementAttempts(recoveryModeRuntime)
}

// RecoverSettlementAttemptsAtStartup 用于启动阶段：订单簿尚未 Load。
// 只完成数据库层面的裁定与故障标记，不做内存订单簿重建，避免破坏尚未恢复的内存状态。
func (s *OrderService) RecoverSettlementAttemptsAtStartup() error {
	return s.recoverSettlementAttempts(recoveryModeStartup)
}

func (s *OrderService) recoverSettlementAttempts(mode recoveryMode) error {
	var (
		afterID  uint
		scanned  int
		resolved int
		errs     []error
	)

	for page := 0; page < recoveryScanMaxPages; page++ {
		attempts, err := s.settlementRepo.ListAttemptsPage(recoveryTerminalStatuses, afterID, recoveryScanPageSize)
		if err != nil {
			errs = append(errs, fmt.Errorf("查询待恢复结算失败 after_id=%d: %w", afterID, err))
			return errors.Join(errs...)
		}
		if len(attempts) == 0 {
			break
		}

		for _, attempt := range attempts {
			afterID = attempt.ID
			scanned++

			action, recErr := s.recoverSettlement(attempt.SettlementID, mode)
			if recErr != nil {
				errs = append(errs, fmt.Errorf(
					"settlement=%s symbol=%s action=%s: %w",
					attempt.SettlementID, attempt.Symbol, action, recErr,
				))
				continue
			}

			switch action {
			case RecoveryConfirmedCommitted, RecoveryAborted:
				resolved++
			case RecoveryUnknown:
				// UNKNOWN / ABORTING 必须让调用方感知，不能自动改成 ABORTED。
				errs = append(errs, fmt.Errorf(
					"settlement=%s symbol=%s 结算结果未确定(%s)，该交易对必须保持关闭",
					attempt.SettlementID, attempt.Symbol, action,
				))
			case RecoverySkipped:
				// 取不到行锁或状态无法识别，都不能视为恢复成功。
				errs = append(errs, fmt.Errorf(
					"settlement=%s symbol=%s 无法确认结算结果(%s)",
					attempt.SettlementID, attempt.Symbol, action,
				))
			default:
				errs = append(errs, fmt.Errorf(
					"settlement=%s symbol=%s 未知恢复动作: %s",
					attempt.SettlementID, attempt.Symbol, action,
				))
			}
		}

		if len(attempts) < recoveryScanPageSize {
			break
		}
	}

	if len(errs) > 0 {
		slog.Error("结算恢复存在未解决项",
			"scanned", scanned,
			"resolved", resolved,
			"errors", len(errs),
		)
		return errors.Join(errs...)
	}

	if scanned > 0 {
		slog.Info("结算恢复完成", "scanned", scanned, "resolved", resolved)
	}
	return nil
}

// RecoverSettlement 使用运行期语义裁定单条 attempt。
func (s *OrderService) RecoverSettlement(settlementID string) (RecoveryAction, error) {
	return s.recoverSettlement(settlementID, recoveryModeRuntime)
}

// recoverSettlement 使用主库 SELECT ... FOR UPDATE NOWAIT 取得 attempt 行锁。
// 取不到锁说明原结算事务仍可能运行，禁止补偿。
func (s *OrderService) recoverSettlement(settlementID string, mode recoveryMode) (RecoveryAction, error) {
	tx := s.db.Begin()
	if tx.Error != nil {
		return RecoverySkipped, tx.Error
	}
	defer func() { _ = tx.Rollback().Error }()

	var attempt persistence.OrderSettlementAttemptModel
	if err := s.settlementRepo.LockAttemptTx(tx, settlementID, true, &attempt); err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return RecoverySkipped, err
		}
		// NOWAIT 失败（锁仍被原事务持有）不能视为失败，但也不能视为恢复成功：
		// 调用方会把 RecoverySkipped 当作"无法确认"处理。
		return RecoverySkipped, nil
	}

	switch attempt.Status {
	case persistence.SettlementStatusCommitted:
		trades, err := s.settlementRepo.CountSettlementTradesTx(tx, settlementID)
		if err != nil {
			return RecoveryUnknown, err
		}
		orders, err := s.settlementRepo.CountSettlementOrdersTx(tx, settlementID)
		if err != nil {
			return RecoveryUnknown, err
		}
		moves, err := s.settlementRepo.CountSettlementBalanceMovesTx(tx, settlementID)
		if err != nil {
			return RecoveryUnknown, err
		}
		if int(trades) != attempt.ExpectedTradeCount ||
			int(orders) != attempt.ExpectedOrderCount ||
			(moves < int64(attempt.ExpectedBalanceMoveCount)) {
			if _, err := s.settlementRepo.UpdateAttemptStatusTx(tx, settlementID, persistence.SettlementStatusCommitted, persistence.SettlementStatusUnknown); err != nil {
				return RecoveryUnknown, err
			}
			if err := tx.Commit().Error; err != nil {
				return RecoveryUnknown, err
			}
			s.pauseSymbol(attempt.Symbol, fmt.Errorf("COMMITTED attempt 证据不完整: settlement=%s", settlementID))
			return RecoveryUnknown, nil
		}
		if err := tx.Commit().Error; err != nil {
			return RecoveryUnknown, err
		}
		s.reconcileCommittedSymbol(attempt.Symbol, mode)
		return RecoveryConfirmedCommitted, nil

	case persistence.SettlementStatusStarted:
		hasEffects, err := s.attemptHasEffectsTx(tx, settlementID)
		if err != nil {
			return RecoveryUnknown, err
		}
		if hasEffects {
			if _, err := s.settlementRepo.UpdateAttemptStatusTx(tx, settlementID, persistence.SettlementStatusStarted, persistence.SettlementStatusUnknown); err != nil {
				return RecoveryUnknown, err
			}
			if err := tx.Commit().Error; err != nil {
				return RecoveryUnknown, err
			}
			s.pauseSymbol(attempt.Symbol, fmt.Errorf("STARTED attempt 存在部分副作用: settlement=%s", settlementID))
			return RecoveryUnknown, nil
		}
		// 无任何副作用且能取得行锁，说明原事务已经结束。先释放锁，
		// 再由受控补偿事务重新取得锁并复核状态。
		_ = tx.Rollback().Error
		if attempt.Kind == persistence.SettlementKindCreate {
			if err := s.abortSettlementAttempt(settlementID, attempt.OrderID, attempt.Symbol); err != nil {
				return RecoveryUnknown, err
			}
			s.rebuildSymbolAfterAbort(attempt.Symbol, mode)
			return RecoveryAborted, nil
		}
		// 撤单/GTD 的 attempt 没有副作用时只需要标记 ABORTED，不能反向终止订单。
		if err := s.markSettlementAbortedNoCompensation(settlementID); err != nil {
			return RecoveryUnknown, err
		}
		s.rebuildSymbolAfterAbort(attempt.Symbol, mode)
		return RecoveryAborted, nil

	case persistence.SettlementStatusAborting:
		// ABORTING 表示补偿已经开始但未完成。此时存在“已部分补偿”的可能，
		// 在完成更细粒度恢复设计前不自动重复解冻。
		s.pauseSymbol(attempt.Symbol, fmt.Errorf("attempt 处于 ABORTING: settlement=%s", settlementID))
		return RecoveryUnknown, nil

	case persistence.SettlementStatusUnknown:
		s.pauseSymbol(attempt.Symbol, fmt.Errorf("attempt 处于 UNKNOWN: settlement=%s", settlementID))
		return RecoveryUnknown, nil

	case persistence.SettlementStatusAborted:
		// 已补偿完成，无需再次裁定。
		return RecoveryAborted, nil

	default:
		// 无法识别的状态不能被静默跳过：它意味着实现与数据不一致。
		err := fmt.Errorf("无法识别的 attempt 状态 %q: settlement=%s", attempt.Status, settlementID)
		s.pauseSymbol(attempt.Symbol, err)
		return RecoverySkipped, err
	}
}

func (s *OrderService) attemptHasEffectsTx(tx *gorm.DB, settlementID string) (bool, error) {
	trades, err := s.settlementRepo.CountSettlementTradesTx(tx, settlementID)
	if err != nil {
		return false, err
	}
	orders, err := s.settlementRepo.CountSettlementOrdersTx(tx, settlementID)
	if err != nil {
		return false, err
	}
	moves, err := s.settlementRepo.CountSettlementBalanceMovesTx(tx, settlementID)
	if err != nil {
		return false, err
	}
	releases, err := s.settlementRepo.CountFundReleasesTx(tx, settlementID)
	if err != nil {
		return false, err
	}
	return trades > 0 || orders > 0 || moves > 0 || releases > 0, nil
}

// pauseSymbol 同时设置三级故障状态，缺一不可：
//   - TradingGate：全局交易门控必须立即关闭并记录该交易对，否则 /ready 与下单校验
//     仍会认为系统可交易；
//   - unresolvedFailure：粘性，内存重建不会清除，只有人工确认后才能解除；
//   - symbolFailure：可被 Recovery 重建流程清除的订单簿状态故障。
//
// Snapshotter 尚未注册时同样要写入 TradingGate，保证启动流程能感知故障。
func (s *OrderService) pauseSymbol(symbol string, err error) {
	if symbol != "" {
		s.TradingGate().HaltSymbol(symbol, err)
	}
	snapshotter := s.eng.GetSnapshotter(symbol)
	if snapshotter != nil {
		snapshotter.MarkUnresolvedFailure(err)
		snapshotter.MarkSymbolFailure(err)
	}
}

// reconcileCommittedSymbol 在 COMMITTED 恢复后修复内存订单簿。
// 启动期（订单簿尚未 Load）跳过：后续 Load/Reconcile 会统一重建。
func (s *OrderService) reconcileCommittedSymbol(symbol string, mode recoveryMode) {
	if mode == recoveryModeStartup {
		return
	}
	snapshotter := s.eng.GetSnapshotter(symbol)
	if snapshotter == nil {
		return
	}
	if snapshotter.SymbolFailureError() == nil {
		// 没有故障时不要无故重建活动内存订单簿。
		return
	}
	ob := s.eng.GetOrderBook(symbol)
	ob.LockTrading()
	defer ob.UnlockTrading()
	if err := snapshotter.Reconcile(); err != nil {
		snapshotter.MarkSymbolFailure(fmt.Errorf("COMMITTED recovery 重建订单簿失败: %w", err))
		return
	}
	snapshotter.ClearSymbolFailure()
}

// rebuildSymbolAfterAbort 在 ABORTED 恢复后修复内存订单簿。
// 启动期跳过：后续 Load/Reconcile 会统一重建。
func (s *OrderService) rebuildSymbolAfterAbort(symbol string, mode recoveryMode) {
	if mode == recoveryModeStartup {
		return
	}
	snapshotter := s.eng.GetSnapshotter(symbol)
	if snapshotter == nil {
		return
	}
	ob := s.eng.GetOrderBook(symbol)
	ob.LockTrading()
	defer ob.UnlockTrading()
	if err := snapshotter.Reconcile(); err != nil {
		snapshotter.MarkSymbolFailure(fmt.Errorf("ABORTED recovery 重建订单簿失败: %w", err))
		return
	}
	snapshotter.ClearSymbolFailure()
}

// RunSettlementRecoveryWorker 周期检查未完成 attempt；生产环境应由单实例
// 或主库行锁协调运行。该 Worker 只能在启动期恢复完成后启动。
func (s *OrderService) RunSettlementRecoveryWorker(ctx context.Context, interval time.Duration) {
	if interval <= 0 {
		interval = 5 * time.Second
	}
	if err := s.RecoverSettlementAttempts(); err != nil {
		slog.Error("initial settlement recovery scan failed", "error", err)
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if err := s.RecoverSettlementAttempts(); err != nil {
				slog.Error("settlement recovery scan failed", "error", err)
			}
		}
	}
}
