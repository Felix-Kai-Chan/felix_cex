package service

import (
	"encoding/json"
	"errors"
	"strconv"
	"testing"
	"time"

	"cex-backend/internal/persistence"
	"gorm.io/gorm"
)

func newReconciler(env *cancelTestEnv) *Reconciler {
	return NewReconciler(env.db, 200)
}

func findResult(t *testing.T, rep *ReconcileReport, user, asset string) AccountReconcileResult {
	t.Helper()
	for _, r := range rep.Results {
		if r.UserID == user && r.Asset == asset {
			return r
		}
	}
	t.Fatalf("未找到对账行 user=%s asset=%s，结果=%+v", user, asset, rep.Results)
	return AccountReconcileResult{}
}

// TestReconcileOpenOrderPass 验证 OPEN 订单冻结金额与账户冻结一致时 PASS。
func TestReconcileOpenOrderPass(t *testing.T) {
	const symbol = "R4C-OP/USDT"
	user := "r4c_op_" + strconv.FormatInt(time.Now().UnixNano(), 10)
	env := newCancelTestEnv(t, symbol, user)

	env.addBalance(user, "USDT", 1000)
	env.createOrder(user, "BUY", "LIMIT", "GTC", 100, 5) // 冻结 500

	rep, err := newReconciler(env).ReconcileAccount(user)
	if err != nil {
		t.Fatalf("reconcile: %v", err)
	}
	res := findResult(t, rep, user, "USDT")
	if res.Status != ReconcileStatusPass {
		t.Fatalf("status=%s reason=%s, want PASS", res.Status, res.Reason)
	}
	if res.Frozen != 500 || res.ExpectedFrozen != 500 || res.FrozenDifference != 0 {
		t.Fatalf("frozen=%v expected=%v diff=%v, want 500/500/0", res.Frozen, res.ExpectedFrozen, res.FrozenDifference)
	}
	if res.Total != 1000 || res.Available != 500 {
		t.Fatalf("total=%v available=%v, want 1000/500", res.Total, res.Available)
	}
}

// TestReconcileTotalInvariantMismatch 验证 Total != Available + Frozen 被判为 MISMATCH。
func TestReconcileTotalInvariantMismatch(t *testing.T) {
	const symbol = "R4C-TI/USDT"
	user := "r4c_ti_" + strconv.FormatInt(time.Now().UnixNano(), 10)
	env := newCancelTestEnv(t, symbol, user)

	env.addBalance(user, "USDT", 1000)
	if err := env.db.Model(&persistence.BalanceModel{}).
		Where("user_id = ? AND asset = ?", user, "USDT").
		Update("total", 1200).Error; err != nil {
		t.Fatalf("corrupt total: %v", err)
	}

	rep, err := newReconciler(env).ReconcileAccount(user)
	if err != nil {
		t.Fatalf("reconcile: %v", err)
	}
	res := findResult(t, rep, user, "USDT")
	if res.Status != ReconcileStatusMismatch {
		t.Fatalf("status=%s, want MISMATCH", res.Status)
	}
}

// TestReconcilePartialFillFrozen 验证部分成交订单的应冻结金额计算。
func TestReconcilePartialFillFrozen(t *testing.T) {
	const symbol = "R4C-PF/USDT"
	sfx := strconv.FormatInt(time.Now().UnixNano(), 10)
	buyer := "r4c_pf_buyer_" + sfx
	seller := "r4c_pf_seller_" + sfx
	env := newCancelTestEnv(t, symbol, buyer, seller)

	env.addBalance(buyer, "USDT", 10000)
	env.addBalance(seller, "R4C-PF", 4)
	env.createOrder(seller, "SELL", "LIMIT", "GTC", 90, 4)
	env.createOrder(buyer, "BUY", "LIMIT", "GTC", 100, 10) // 成交 4，冻结 1000-360=640

	rep, err := newReconciler(env).ReconcileAccount(buyer)
	if err != nil {
		t.Fatalf("reconcile buyer: %v", err)
	}
	res := findResult(t, rep, buyer, "USDT")
	if res.Status != ReconcileStatusPass {
		t.Fatalf("buyer status=%s reason=%s, want PASS", res.Status, res.Reason)
	}
	if res.ExpectedFrozen != 640 || res.Frozen != 640 {
		t.Fatalf("buyer expected=%v frozen=%v, want 640/640", res.ExpectedFrozen, res.Frozen)
	}

	// 卖方完全成交，冻结应归零且订单已结算。
	repSeller, err := newReconciler(env).ReconcileAccount(seller)
	if err != nil {
		t.Fatalf("reconcile seller: %v", err)
	}
	sellerRes := findResult(t, repSeller, seller, "R4C-PF")
	if sellerRes.Status != ReconcileStatusPass {
		t.Fatalf("seller status=%s reason=%s, want PASS", sellerRes.Status, sellerRes.Reason)
	}
	if sellerRes.Frozen != 0 || sellerRes.ExpectedFrozen != 0 {
		t.Fatalf("seller frozen=%v expected=%v, want 0/0", sellerRes.Frozen, sellerRes.ExpectedFrozen)
	}
}

// TestReconcileMultipleOrdersAggregate 验证多笔订单冻结汇总。
func TestReconcileMultipleOrdersAggregate(t *testing.T) {
	const symbol = "R4C-AG/USDT"
	user := "r4c_ag_" + strconv.FormatInt(time.Now().UnixNano(), 10)
	env := newCancelTestEnv(t, symbol, user)

	env.addBalance(user, "USDT", 5000)
	env.createOrder(user, "BUY", "LIMIT", "GTC", 100, 5) // 500
	env.createOrder(user, "BUY", "LIMIT", "GTC", 50, 10) // 500

	rep, err := newReconciler(env).ReconcileAccount(user)
	if err != nil {
		t.Fatalf("reconcile: %v", err)
	}
	res := findResult(t, rep, user, "USDT")
	if res.Status != ReconcileStatusPass {
		t.Fatalf("status=%s reason=%s", res.Status, res.Reason)
	}
	if res.ExpectedFrozen != 1000 || res.Frozen != 1000 {
		t.Fatalf("expected=%v frozen=%v, want 1000/1000", res.ExpectedFrozen, res.Frozen)
	}
	if len(res.ContributingOrderIDs) != 2 {
		t.Fatalf("contributing orders=%v, want 2", res.ContributingOrderIDs)
	}
}

// TestReconcileMultiAssetSeparated 验证不同资产分别核对，不混算。
func TestReconcileMultiAssetSeparated(t *testing.T) {
	const symbol = "R4C-MA/USDT"
	user := "r4c_ma_" + strconv.FormatInt(time.Now().UnixNano(), 10)
	env := newCancelTestEnv(t, symbol, user)

	env.addBalance(user, "USDT", 5000)
	env.addBalance(user, "R4C-MA", 100)
	env.createOrder(user, "BUY", "LIMIT", "GTC", 100, 5)   // 冻结 500 USDT
	env.createOrder(user, "SELL", "LIMIT", "GTC", 200, 10) // 冻结 10 R4C-MA

	rep, err := newReconciler(env).ReconcileAccount(user)
	if err != nil {
		t.Fatalf("reconcile: %v", err)
	}
	usdt := findResult(t, rep, user, "USDT")
	base := findResult(t, rep, user, "R4C-MA")
	if usdt.Status != ReconcileStatusPass || usdt.ExpectedFrozen != 500 {
		t.Fatalf("usdt=%+v", usdt)
	}
	if base.Status != ReconcileStatusPass || base.ExpectedFrozen != 10 {
		t.Fatalf("base=%+v", base)
	}
}

// TestReconcileCanceledAndFilledExcluded 验证撤单、完全成交订单不重复计入冻结。
func TestReconcileCanceledAndFilledExcluded(t *testing.T) {
	const symbol = "R4C-CF/USDT"
	sfx := strconv.FormatInt(time.Now().UnixNano(), 10)
	buyer := "r4c_cf_buyer_" + sfx
	seller := "r4c_cf_seller_" + sfx
	env := newCancelTestEnv(t, symbol, buyer, seller)

	env.addBalance(buyer, "USDT", 10000)
	env.addBalance(seller, "R4C-CF", 10)

	// 完全成交：冻结应归零，不再计入。
	env.createOrder(seller, "SELL", "LIMIT", "GTC", 90, 10)
	env.createOrder(buyer, "BUY", "LIMIT", "GTC", 100, 10)

	// 撤单：冻结释放，不再计入。
	cancelResp := env.createOrder(buyer, "BUY", "LIMIT", "GTC", 100, 3)
	if err := env.svc.CancelOrder(cancelResp.OrderID, buyer); err != nil {
		t.Fatalf("cancel: %v", err)
	}

	rep, err := newReconciler(env).ReconcileAccount(buyer)
	if err != nil {
		t.Fatalf("reconcile: %v", err)
	}
	res := findResult(t, rep, buyer, "USDT")
	if res.Status != ReconcileStatusPass {
		t.Fatalf("status=%s reason=%s", res.Status, res.Reason)
	}
	if res.ExpectedFrozen != 0 || res.Frozen != 0 {
		t.Fatalf("expected=%v frozen=%v, want 0/0", res.ExpectedFrozen, res.Frozen)
	}
}

// TestReconcileReconciliationRequired 验证 RECONCILIATION_REQUIRED 订单被识别为 UNVERIFIABLE。
func TestReconcileReconciliationRequired(t *testing.T) {
	const symbol = "R4C-RR/USDT"
	user := "r4c_rr_" + strconv.FormatInt(time.Now().UnixNano(), 10)
	env := newCancelTestEnv(t, symbol, user)

	env.addBalance(user, "USDT", 1000)
	resp := env.createOrder(user, "BUY", "LIMIT", "GTC", 100, 5)
	if err := env.db.Model(&persistence.OrderModel{}).
		Where("order_id = ?", resp.OrderID).
		Update("funds_settlement_state", persistence.FundsStateReconciliationNeeded).Error; err != nil {
		t.Fatalf("mark recon required: %v", err)
	}

	rep, err := newReconciler(env).ReconcileAccount(user)
	if err != nil {
		t.Fatalf("reconcile: %v", err)
	}
	res := findResult(t, rep, user, "USDT")
	if res.Status != ReconcileStatusUnverifiable {
		t.Fatalf("status=%s reason=%s, want UNVERIFIABLE", res.Status, res.Reason)
	}
	if len(res.UnverifiableOrderIDs) != 1 || res.UnverifiableOrderIDs[0] != resp.OrderID {
		t.Fatalf("unverifiable orders=%v", res.UnverifiableOrderIDs)
	}
}

// TestReconcileMissingInitialFrozen 验证历史 InitialFrozenAmount 缺失时标记 UNVERIFIABLE。
func TestReconcileMissingInitialFrozen(t *testing.T) {
	const symbol = "R4C-MI/USDT"
	user := "r4c_mi_" + strconv.FormatInt(time.Now().UnixNano(), 10)
	env := newCancelTestEnv(t, symbol, user)

	env.addBalance(user, "USDT", 1000)
	resp := env.createOrder(user, "BUY", "LIMIT", "GTC", 100, 5)
	if err := env.db.Model(&persistence.OrderModel{}).
		Where("order_id = ?", resp.OrderID).
		Update("initial_frozen_amount", 0).Error; err != nil {
		t.Fatalf("clear initial frozen: %v", err)
	}

	rep, err := newReconciler(env).ReconcileAccount(user)
	if err != nil {
		t.Fatalf("reconcile: %v", err)
	}
	res := findResult(t, rep, user, "USDT")
	if res.Status != ReconcileStatusUnverifiable {
		t.Fatalf("status=%s reason=%s, want UNVERIFIABLE", res.Status, res.Reason)
	}
}

// TestReconcileLegacyNullEventIDNotZero 验证历史 NULL EventID 流水不被当作资金为零，
// 也不影响按订单核算的对账结果。
func TestReconcileLegacyNullEventIDNotZero(t *testing.T) {
	const symbol = "R4C-LE/USDT"
	user := "r4c_le_" + strconv.FormatInt(time.Now().UnixNano(), 10)
	env := newCancelTestEnv(t, symbol, user)

	env.addBalance(user, "USDT", 1000)
	env.createOrder(user, "BUY", "LIMIT", "GTC", 100, 5)
	if err := env.db.Exec(`INSERT INTO ledgers (user_id, asset, amount, balance, frozen, type, event_id)
		VALUES (?, 'USDT', 0, 0, 0, 'LEGACY', NULL)`, user).Error; err != nil {
		t.Fatalf("insert legacy ledger: %v", err)
	}

	rep, err := newReconciler(env).ReconcileAccount(user)
	if err != nil {
		t.Fatalf("reconcile: %v", err)
	}
	res := findResult(t, rep, user, "USDT")
	if res.Status != ReconcileStatusPass {
		t.Fatalf("status=%s reason=%s, want PASS", res.Status, res.Reason)
	}
	if res.LegacyLedgerRows != 1 {
		t.Fatalf("legacy ledger rows=%d, want 1", res.LegacyLedgerRows)
	}
	if res.Frozen != 500 || res.ExpectedFrozen != 500 {
		t.Fatalf("frozen=%v expected=%v, want 500/500", res.Frozen, res.ExpectedFrozen)
	}
}

// TestReconcileFrozenMismatch 验证实际冻结与应冻结差额被判为 MISMATCH 并给出差额。
func TestReconcileFrozenMismatch(t *testing.T) {
	const symbol = "R4C-FM/USDT"
	user := "r4c_fm_" + strconv.FormatInt(time.Now().UnixNano(), 10)
	env := newCancelTestEnv(t, symbol, user)

	env.addBalance(user, "USDT", 1000)
	env.createOrder(user, "BUY", "LIMIT", "GTC", 100, 5)
	if err := env.db.Model(&persistence.BalanceModel{}).
		Where("user_id = ? AND asset = ?", user, "USDT").
		Updates(map[string]interface{}{"frozen": 640, "total": 1140}).Error; err != nil {
		t.Fatalf("corrupt frozen: %v", err)
	}

	rep, err := newReconciler(env).ReconcileAccount(user)
	if err != nil {
		t.Fatalf("reconcile: %v", err)
	}
	res := findResult(t, rep, user, "USDT")
	if res.Status != ReconcileStatusMismatch {
		t.Fatalf("status=%s, want MISMATCH", res.Status)
	}
	if res.FrozenDifference != 140 {
		t.Fatalf("frozen difference=%v, want 140", res.FrozenDifference)
	}
}

// TestReconcileQueryFailureReturnsError 验证查询失败返回错误而不是被当作空数据。
func TestReconcileQueryFailureReturnsError(t *testing.T) {
	const symbol = "R4C-QF/USDT"
	user := "r4c_qf_" + strconv.FormatInt(time.Now().UnixNano(), 10)
	env := newCancelTestEnv(t, symbol, user)
	env.addBalance(user, "USDT", 1000)

	name := "r4c_fail_balances_" + strconv.FormatInt(time.Now().UnixNano(), 10)
	if err := env.db.Callback().Query().Before("gorm:query").Register(name, func(tx *gorm.DB) {
		if tx.Statement.Table == "balances" {
			tx.AddError(errors.New("injected query failure"))
		}
	}); err != nil {
		t.Fatalf("register callback: %v", err)
	}
	t.Cleanup(func() { _ = env.db.Callback().Query().Remove(name) })

	if _, err := newReconciler(env).ReconcileAccount(user); err == nil {
		t.Fatal("expected error on query failure, got nil")
	}
}

// TestReconcileIsReadOnly 验证对账前后余额、订单、流水均未被修改。
func TestReconcileIsReadOnly(t *testing.T) {
	const symbol = "R4C-RO/USDT"
	user := "r4c_ro_" + strconv.FormatInt(time.Now().UnixNano(), 10)
	env := newCancelTestEnv(t, symbol, user)

	env.addBalance(user, "USDT", 1000)
	env.createOrder(user, "BUY", "LIMIT", "GTC", 100, 5)

	snapshot := func() string {
		var bal []persistence.BalanceModel
		var orders []persistence.OrderModel
		var ledgers []persistence.LedgerModel
		if err := env.db.Where("user_id = ?", user).Find(&bal).Error; err != nil {
			t.Fatalf("snapshot balances: %v", err)
		}
		if err := env.db.Where("user_id = ?", user).Find(&orders).Error; err != nil {
			t.Fatalf("snapshot orders: %v", err)
		}
		if err := env.db.Where("user_id = ?", user).Find(&ledgers).Error; err != nil {
			t.Fatalf("snapshot ledgers: %v", err)
		}
		raw, err := json.Marshal(struct {
			Balances []persistence.BalanceModel
			Orders   []persistence.OrderModel
			Ledgers  []persistence.LedgerModel
		}{bal, orders, ledgers})
		if err != nil {
			t.Fatalf("marshal snapshot: %v", err)
		}
		return string(raw)
	}

	before := snapshot()
	if _, err := newReconciler(env).ReconcileAccount(user); err != nil {
		t.Fatalf("reconcile: %v", err)
	}
	after := snapshot()
	if before != after {
		t.Fatal("对账修改了数据库状态")
	}
}

// TestReconcileDeterministic 验证同一账户重复执行结果一致。
func TestReconcileDeterministic(t *testing.T) {
	const symbol = "R4C-DT/USDT"
	user := "r4c_dt_" + strconv.FormatInt(time.Now().UnixNano(), 10)
	env := newCancelTestEnv(t, symbol, user)

	env.addBalance(user, "USDT", 1000)
	env.createOrder(user, "BUY", "LIMIT", "GTC", 100, 5)

	r := newReconciler(env)
	first, err := r.ReconcileAccount(user)
	if err != nil {
		t.Fatalf("reconcile 1: %v", err)
	}
	second, err := r.ReconcileAccount(user)
	if err != nil {
		t.Fatalf("reconcile 2: %v", err)
	}
	a, _ := json.Marshal(first.Results)
	b, _ := json.Marshal(second.Results)
	if string(a) != string(b) {
		t.Fatalf("重复执行结果不一致:\n%s\n%s", a, b)
	}
}

// TestReconcileTerminalUnsettledIsMismatch 验证订单已终态但资金未结算被判为 MISMATCH。
func TestReconcileTerminalUnsettledIsMismatch(t *testing.T) {
	const symbol = "R4C-TU/USDT"
	user := "r4c_tu_" + strconv.FormatInt(time.Now().UnixNano(), 10)
	env := newCancelTestEnv(t, symbol, user)

	env.addBalance(user, "USDT", 1000)
	resp := env.createOrder(user, "BUY", "LIMIT", "GTC", 100, 5)
	// 人为制造“已终态但资金未结算”：把订单直接标为 CANCELED，保留 OPEN 资金状态。
	if err := env.db.Model(&persistence.OrderModel{}).
		Where("order_id = ?", resp.OrderID).
		Updates(map[string]interface{}{
			"status":                 persistence.OrderStatusCanceled,
			"funds_settlement_state": persistence.FundsStateOpen,
		}).Error; err != nil {
		t.Fatalf("corrupt order: %v", err)
	}

	rep, err := newReconciler(env).ReconcileAccount(user)
	if err != nil {
		t.Fatalf("reconcile: %v", err)
	}
	res := findResult(t, rep, user, "USDT")
	if res.Status != ReconcileStatusMismatch {
		t.Fatalf("status=%s reason=%s, want MISMATCH", res.Status, res.Reason)
	}
	if len(res.TerminalUnsettledIDs) != 1 || res.TerminalUnsettledIDs[0] != resp.OrderID {
		t.Fatalf("terminal unsettled=%v", res.TerminalUnsettledIDs)
	}
}

// TestReconcileAllIncludesAccount 验证全账户模式能定位到具体账户资产。
func TestReconcileAllIncludesAccount(t *testing.T) {
	const symbol = "R4C-AL/USDT"
	user := "r4c_al_" + strconv.FormatInt(time.Now().UnixNano(), 10)
	env := newCancelTestEnv(t, symbol, user)

	env.addBalance(user, "USDT", 1000)
	env.createOrder(user, "BUY", "LIMIT", "GTC", 100, 5)

	rep, err := newReconciler(env).ReconcileAll()
	if err != nil {
		t.Fatalf("reconcile all: %v", err)
	}
	if rep.TotalRows != len(rep.Results) {
		t.Fatalf("total rows=%d results=%d", rep.TotalRows, len(rep.Results))
	}
	res := findResult(t, rep, user, "USDT")
	if res.Status != ReconcileStatusPass {
		t.Fatalf("status=%s reason=%s", res.Status, res.Reason)
	}
}
