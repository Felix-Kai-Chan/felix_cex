package service

import (
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"cex-backend/internal/persistence"
	"gorm.io/gorm"
)

func uniqSuffix() string { return strconv.FormatInt(time.Now().UnixNano(), 10) }

// insertLedgerProbe 直接写入一条 Ledger，用于验证数据库层唯一约束是否生效。
func insertLedgerProbe(env *cancelTestEnv, eventID string) error {
	repo := persistence.NewLedgerRepo(env.db)
	return env.db.Transaction(func(tx *gorm.DB) error {
		return repo.RecordTx(tx, "r4b_probe", "USDT", 0, 0, 0, "PROBE", "", "", eventID, "probe")
	})
}

func isDuplicateErr(err error) bool {
	if err == nil {
		return false
	}
	return strings.Contains(err.Error(), "Duplicate entry") || strings.Contains(err.Error(), "1062")
}

// TestLedgerEventIDsAllNonEmpty 验证所有新写入流水都携带非空 EventID。
func TestLedgerEventIDsAllNonEmpty(t *testing.T) {
	const symbol = "R4B-NE/USDT"
	sfx := uniqSuffix()
	buyer := "r4b_ne_buyer_" + sfx
	seller := "r4b_ne_seller_" + sfx
	env := newCancelTestEnv(t, symbol, buyer, seller)

	env.addBalance(buyer, "USDT", 10000)
	env.addBalance(seller, "R4B-NE", 10)
	env.createOrder(seller, "SELL", "LIMIT", "GTC", 100, 4)
	buyResp := env.createOrder(buyer, "BUY", "LIMIT", "GTC", 100, 10) // 成交 4，剩余 6 挂单
	// 撤掉买方剩余订单，触发 UNFREEZE 流水
	if err := env.svc.CancelOrder(buyResp.OrderID, buyer); err != nil {
		t.Fatalf("CancelOrder: %v", err)
	}

	var empty int64
	if err := env.db.Model(&persistence.LedgerModel{}).
		Where("user_id IN ?", []string{buyer, seller}).
		Where("event_id IS NULL OR event_id = ''").
		Count(&empty).Error; err != nil {
		t.Fatalf("count empty event ids: %v", err)
	}
	if empty != 0 {
		t.Fatalf("empty event_id rows = %d, want 0", empty)
	}
}

// TestLedgerTradeRowsCoexistAndDuplicateRejected 验证同一成交的 4 条合法流水互不冲突，
// 且重复写入同一行会被唯一约束拒绝。
func TestLedgerTradeRowsCoexistAndDuplicateRejected(t *testing.T) {
	const symbol = "R4B-TR/USDT"
	sfx := uniqSuffix()
	buyer := "r4b_tr_buyer_" + sfx
	seller := "r4b_tr_seller_" + sfx
	env := newCancelTestEnv(t, symbol, buyer, seller)

	env.addBalance(buyer, "USDT", 10000)
	env.addBalance(seller, "R4B-TR", 5)
	env.createOrder(seller, "SELL", "LIMIT", "GTC", 100, 5)
	resp := env.createOrder(buyer, "BUY", "LIMIT", "GTC", 100, 5)
	buyerOrderID := resp.OrderID

	var trade persistence.TradeModel
	if err := env.db.Where("buy_order_id = ?", buyerOrderID).First(&trade).Error; err != nil {
		t.Fatalf("query trade: %v", err)
	}

	var rows []persistence.LedgerModel
	if err := env.db.Where("trade_id = ? AND type = ?", trade.TradeID, "TRADE").Find(&rows).Error; err != nil {
		t.Fatalf("query trade ledgers: %v", err)
	}
	if len(rows) != 4 {
		t.Fatalf("trade ledger rows = %d, want 4", len(rows))
	}
	seen := make(map[string]struct{}, len(rows))
	for _, r := range rows {
		if r.EventID == "" {
			t.Fatalf("trade ledger event_id empty: %+v", r)
		}
		if _, dup := seen[r.EventID]; dup {
			t.Fatalf("duplicate event_id within one trade: %s", r.EventID)
		}
		seen[r.EventID] = struct{}{}
	}

	// 重复写入同一业务流水 -> 被唯一约束拒绝
	if err := insertLedgerProbe(env, rows[0].EventID); err == nil {
		t.Fatal("duplicate trade ledger was accepted, want unique violation")
	} else if !isDuplicateErr(err) {
		t.Fatalf("duplicate trade ledger error = %v, want duplicate key", err)
	}

	// 不同业务流水（相同金额、不同事件）可以共存
	if err := insertLedgerProbe(env, "trade:other:"+sfx); err != nil {
		t.Fatalf("distinct event id rejected: %v", err)
	}
}

// TestLedgerFreezeAndUnfreezeCoexist 验证同一订单的 FREEZE / UNFREEZE 流水共存，
// 且重复 FREEZE 被拒绝。
func TestLedgerFreezeAndUnfreezeCoexist(t *testing.T) {
	const symbol = "R4B-FZ/USDT"
	sfx := uniqSuffix()
	user := "r4b_fz_" + sfx
	env := newCancelTestEnv(t, symbol, user)

	env.addBalance(user, "USDT", 1000)
	resp := env.createOrder(user, "BUY", "LIMIT", "GTC", 100, 5)
	orderID := resp.OrderID
	if err := env.svc.CancelOrder(orderID, user); err != nil {
		t.Fatalf("CancelOrder: %v", err)
	}

	var rows []persistence.LedgerModel
	if err := env.db.Where("order_id = ? AND type IN ?", orderID, []string{"FREEZE", "UNFREEZE"}).
		Find(&rows).Error; err != nil {
		t.Fatalf("query ledgers: %v", err)
	}
	if len(rows) != 2 {
		t.Fatalf("freeze/unfreeze rows = %d, want 2", len(rows))
	}
	if rows[0].EventID == rows[1].EventID {
		t.Fatalf("freeze and unfreeze share event_id: %s", rows[0].EventID)
	}

	// 重复 FREEZE 被拒绝
	if err := insertLedgerProbe(env, "freeze:"+orderID); err == nil {
		t.Fatal("duplicate FREEZE accepted, want unique violation")
	} else if !isDuplicateErr(err) {
		t.Fatalf("duplicate FREEZE error = %v", err)
	}
}

// TestLedgerReleaseDuplicateRejected 验证同一 Release 重复流水被拒绝，不同 Release 不冲突。
func TestLedgerReleaseDuplicateRejected(t *testing.T) {
	const symbol = "R4B-RL/USDT"
	sfx := uniqSuffix()
	user := "r4b_rl_" + sfx
	env := newCancelTestEnv(t, symbol, user)

	env.addBalance(user, "USDT", 1000)
	resp := env.createOrder(user, "BUY", "LIMIT", "GTC", 100, 5)
	if err := env.svc.CancelOrder(resp.OrderID, user); err != nil {
		t.Fatalf("CancelOrder: %v", err)
	}

	var release persistence.OrderFundReleaseModel
	if err := env.db.Where("order_id = ?", resp.OrderID).First(&release).Error; err != nil {
		t.Fatalf("query release: %v", err)
	}
	if err := insertLedgerProbe(env, "release:"+release.ReleaseID); err == nil {
		t.Fatal("duplicate release ledger accepted, want unique violation")
	} else if !isDuplicateErr(err) {
		t.Fatalf("duplicate release error = %v", err)
	}

	if err := insertLedgerProbe(env, "release:other_"+sfx); err != nil {
		t.Fatalf("distinct release ledger rejected: %v", err)
	}
}

// TestLedgerDepositRequestIDIdempotent 验证同一 request_id 的充值重试不会重复入账。
func TestLedgerDepositRequestIDIdempotent(t *testing.T) {
	const symbol = "R4B-DP/USDT"
	sfx := uniqSuffix()
	user := "r4b_dp_" + sfx
	env := newCancelTestEnv(t, symbol, user)
	reqID := "dep_" + sfx

	if err := env.balanceRepo.AddBalanceWithRequestID(user, "USDT", 250, reqID); err != nil {
		t.Fatalf("first deposit: %v", err)
	}
	err := env.balanceRepo.AddBalanceWithRequestID(user, "USDT", 250, reqID)
	if err == nil {
		t.Fatal("duplicate deposit accepted, want unique violation")
	}
	if !isDuplicateErr(err) {
		t.Fatalf("duplicate deposit error = %v, want duplicate key", err)
	}

	bal := env.balance(user, "USDT")
	if bal.Available != 250 {
		t.Fatalf("available after duplicate deposit = %v, want 250", bal.Available)
	}
	var cnt int64
	if err := env.db.Model(&persistence.LedgerModel{}).
		Where("user_id = ? AND type = ?", user, "DEPOSIT").Count(&cnt).Error; err != nil {
		t.Fatalf("count deposit ledgers: %v", err)
	}
	if cnt != 1 {
		t.Fatalf("deposit ledger count = %d, want 1", cnt)
	}
}

// TestLedgerWithdrawRequestIDIdempotent 验证同一 request_id 的扣款重试不会重复扣款。
func TestLedgerWithdrawRequestIDIdempotent(t *testing.T) {
	const symbol = "R4B-WD/USDT"
	sfx := uniqSuffix()
	user := "r4b_wd_" + sfx
	env := newCancelTestEnv(t, symbol, user)
	env.addBalance(user, "USDT", 1000)
	reqID := "wd_" + sfx

	if err := env.balanceRepo.DeductBalanceWithRequestID(user, "USDT", 300, reqID); err != nil {
		t.Fatalf("first withdraw: %v", err)
	}
	err := env.balanceRepo.DeductBalanceWithRequestID(user, "USDT", 300, reqID)
	if err == nil {
		t.Fatal("duplicate withdraw accepted, want unique violation")
	}
	if !isDuplicateErr(err) {
		t.Fatalf("duplicate withdraw error = %v, want duplicate key", err)
	}

	bal := env.balance(user, "USDT")
	if bal.Available != 700 {
		t.Fatalf("available after duplicate withdraw = %v, want 700", bal.Available)
	}
	var cnt int64
	if err := env.db.Model(&persistence.LedgerModel{}).
		Where("user_id = ? AND type = ?", user, "WITHDRAW").Count(&cnt).Error; err != nil {
		t.Fatalf("count withdraw ledgers: %v", err)
	}
	if cnt != 1 {
		t.Fatalf("withdraw ledger count = %d, want 1", cnt)
	}
}

// TestLedgerSameAmountDistinctRequestsAllowed 验证不同 request_id、相同金额可分别入账/扣款，
// 且跨业务类型（同 request_id）不会互相冲突。
func TestLedgerSameAmountDistinctRequestsAllowed(t *testing.T) {
	const symbol = "R4B-SM/USDT"
	sfx := uniqSuffix()
	user := "r4b_sm_" + sfx
	env := newCancelTestEnv(t, symbol, user)

	if err := env.balanceRepo.AddBalanceWithRequestID(user, "USDT", 500, "a_"+sfx); err != nil {
		t.Fatalf("deposit a: %v", err)
	}
	if err := env.balanceRepo.AddBalanceWithRequestID(user, "USDT", 500, "b_"+sfx); err != nil {
		t.Fatalf("deposit b (same amount, diff request): %v", err)
	}
	bal := env.balance(user, "USDT")
	if bal.Available != 1000 {
		t.Fatalf("available = %v, want 1000", bal.Available)
	}
	var depCnt int64
	if err := env.db.Model(&persistence.LedgerModel{}).
		Where("user_id = ? AND type = ?", user, "DEPOSIT").Count(&depCnt).Error; err != nil {
		t.Fatalf("count deposits: %v", err)
	}
	if depCnt != 2 {
		t.Fatalf("deposit ledger count = %d, want 2", depCnt)
	}

	// 同一 request_id 字符串用于 DEPOSIT 与 WITHDRAW，前缀不同不应冲突。
	sameReq := "shared_" + sfx
	if err := env.balanceRepo.AddBalanceWithRequestID(user, "USDT", 100, sameReq); err != nil {
		t.Fatalf("cross-type deposit: %v", err)
	}
	if err := env.balanceRepo.DeductBalanceWithRequestID(user, "USDT", 100, sameReq); err != nil {
		t.Fatalf("cross-type withdraw: %v", err)
	}
}

// TestLedgerConcurrentDuplicateEventID 验证并发相同 EventID 只能成功一次，且余额不重复变化。
func TestLedgerConcurrentDuplicateEventID(t *testing.T) {
	const symbol = "R4B-CC/USDT"
	sfx := uniqSuffix()
	user := "r4b_cc_" + sfx
	env := newCancelTestEnv(t, symbol, user)
	env.addBalance(user, "USDT", 1000)
	reqID := "cc_" + sfx

	var wg sync.WaitGroup
	var mu sync.Mutex
	success := 0
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			err := env.balanceRepo.AddBalanceWithRequestID(user, "USDT", 250, reqID)
			if err == nil {
				mu.Lock()
				success++
				mu.Unlock()
			}
		}()
	}
	wg.Wait()

	if success != 1 {
		t.Fatalf("concurrent duplicate successes = %d, want 1", success)
	}
	bal := env.balance(user, "USDT")
	if bal.Available != 1250 {
		t.Fatalf("available after concurrent duplicate = %v, want 1250", bal.Available)
	}
	var cnt int64
	if err := env.db.Model(&persistence.LedgerModel{}).
		Where("user_id = ? AND type = ? AND event_id = ?", user, "DEPOSIT", "deposit:"+reqID).
		Count(&cnt).Error; err != nil {
		t.Fatalf("count deposits: %v", err)
	}
	if cnt != 1 {
		t.Fatalf("deposit ledger count for event id = %d, want 1", cnt)
	}
}

// TestLedgerEventIndexMigrationCompatibility 验证迁移幂等，历史 NULL 行保留且不阻塞唯一索引。
func TestLedgerEventIndexMigrationCompatibility(t *testing.T) {
	env := newCancelTestEnv(t, "R4B-MG/USDT", "r4b_mg_"+uniqSuffix())

	// 重复执行迁移应保持幂等
	if err := persistence.EnsureLedgerEventUniqueIndex(env.db); err != nil {
		t.Fatalf("re-run migration: %v", err)
	}

	sfx := uniqSuffix()
	if err := env.db.Exec(`INSERT INTO ledgers (user_id, asset, amount, balance, frozen, type, event_id)
		VALUES (?, 'USDT', 0, 0, 0, 'LEGACY', NULL), (?, 'USDT', 0, 0, 0, 'LEGACY', NULL)`,
		"r4b_legacy_"+sfx, "r4b_legacy_"+sfx).Error; err != nil {
		t.Fatalf("insert legacy null rows: %v", err)
	}
	t.Cleanup(func() {
		env.db.Exec(`DELETE FROM ledgers WHERE user_id = ?`, "r4b_legacy_"+sfx)
	})

	if _, err := persistence.AuditLedgerLegacyDuplicates(env.db); err != nil {
		t.Fatalf("audit legacy duplicates: %v", err)
	}
}
