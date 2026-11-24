package service

import (
	"errors"
	"strconv"
	"testing"
	"time"

	"cex-backend/internal/persistence"
	"gorm.io/gorm"
)

// registerLedgerCreateFailure 在 ledgers 表创建前注入错误，用于验证“余额已改但流水未写入”的回滚。
func registerLedgerCreateFailure(env *cancelTestEnv) func() {
	name := "test_ledger_create_fail_" + strconv.FormatInt(time.Now().UnixNano(), 10)
	if err := env.db.Callback().Create().Before("gorm:create").Register(name, func(tx *gorm.DB) {
		if tx.Statement.Table == "ledgers" {
			tx.AddError(errors.New("injected ledger failure"))
		}
	}); err != nil {
		panic(err)
	}
	return func() { _ = env.db.Callback().Create().Remove(name) }
}

// TestLedgerFreezeSnapshotOnOrderCreate 验证普通订单冻结时生成 FREEZE 流水，
// Amount=0，快照取冻结后余额，Total=Available+Frozen 不变。
func TestLedgerFreezeSnapshotOnOrderCreate(t *testing.T) {
	const symbol = "R4A-FRZ/USDT"
	suffix := strconv.FormatInt(time.Now().UnixNano(), 10)
	user := "r4a_frz_" + suffix
	env := newCancelTestEnv(t, symbol, user)

	env.addBalance(user, "USDT", 1000)
	resp := env.createOrder(user, "BUY", "LIMIT", "GTC", 100, 5) // 冻结 500
	orderID := resp.OrderID

	bal := env.balance(user, "USDT")
	if bal.Available != 500 || bal.Frozen != 500 || bal.Total != 1000 {
		t.Fatalf("balance = %+v, want available=500 frozen=500 total=1000", bal)
	}

	var entries []persistence.LedgerModel
	if err := env.db.Where("user_id = ? AND asset = ? AND type = ? AND order_id = ?", user, "USDT", "FREEZE", orderID).Find(&entries).Error; err != nil {
		t.Fatalf("query freeze ledgers: %v", err)
	}
	if len(entries) != 1 {
		t.Fatalf("freeze ledger count = %d, want 1", len(entries))
	}
	e := entries[0]
	if e.Amount != 0 {
		t.Fatalf("FREEZE Amount = %v, want 0", e.Amount)
	}
	if e.Balance != 500 || e.Frozen != 500 {
		t.Fatalf("ledger snapshot = %v/%v, want 500/500", e.Balance, e.Frozen)
	}
	if e.UserID != user || e.Asset != "USDT" || e.Desc != "订单资金冻结" {
		t.Fatalf("ledger meta = %s/%s/%s", e.UserID, e.Asset, e.Desc)
	}
}

// TestLedgerFreezeRollbackOnLedgerFailure 验证 FREEZE Ledger 写入失败时，余额与订单整体回滚。
func TestLedgerFreezeRollbackOnLedgerFailure(t *testing.T) {
	const symbol = "R4A-ROLL/USDT"
	suffix := strconv.FormatInt(time.Now().UnixNano(), 10)
	user := "r4a_roll_" + suffix
	env := newCancelTestEnv(t, symbol, user)

	env.addBalance(user, "USDT", 1000)
	cleanup := registerLedgerCreateFailure(env)
	defer cleanup()

	_, err := env.svc.CreateOrder(&CreateOrderRequest{
		UserID: user, Symbol: symbol, Side: "BUY",
		OrderType: "LIMIT", TimeInForce: "GTC", Price: 100, Amount: 5,
	})
	if err == nil {
		t.Fatal("expected error on ledger failure, got nil")
	}

	bal := env.balance(user, "USDT")
	if bal.Available != 1000 || bal.Frozen != 0 || bal.Total != 1000 {
		t.Fatalf("balance after rollback = %+v, want 1000/0/1000", bal)
	}
	var count int64
	if err := env.db.Model(&persistence.OrderModel{}).Where("user_id = ?", user).Count(&count).Error; err != nil {
		t.Fatalf("count orders: %v", err)
	}
	if count != 0 {
		t.Fatalf("orders after rollback = %d, want 0", count)
	}
}

// TestLedgerDepositAndWithdrawOnTestBalanceAPI 验证测试余额 API 的充值/扣款
// 产生 DEPOSIT（正）/ WITHDRAW（负）流水，快照正确。
func TestLedgerDepositAndWithdrawOnTestBalanceAPI(t *testing.T) {
	const symbol = "R4A-DEP/USDT"
	suffix := strconv.FormatInt(time.Now().UnixNano(), 10)
	user := "r4a_dep_" + suffix
	env := newCancelTestEnv(t, symbol, user)

	if err := env.balanceRepo.AddBalance(user, "USDT", 250); err != nil {
		t.Fatalf("AddBalance: %v", err)
	}
	bal := env.balance(user, "USDT")
	if bal.Available != 250 || bal.Frozen != 0 || bal.Total != 250 {
		t.Fatalf("balance after deposit = %+v", bal)
	}

	var deposits []persistence.LedgerModel
	if err := env.db.Where("user_id = ? AND asset = ? AND type = ?", user, "USDT", "DEPOSIT").Find(&deposits).Error; err != nil {
		t.Fatalf("query deposit ledgers: %v", err)
	}
	if len(deposits) != 1 || deposits[0].Amount != 250 {
		t.Fatalf("deposit ledger = %+v, want one with Amount=250", deposits)
	}
	if deposits[0].Balance != 250 || deposits[0].Frozen != 0 {
		t.Fatalf("deposit snapshot = %v/%v, want 250/0", deposits[0].Balance, deposits[0].Frozen)
	}

	if err := env.balanceRepo.DeductBalance(user, "USDT", 100); err != nil {
		t.Fatalf("DeductBalance: %v", err)
	}
	bal = env.balance(user, "USDT")
	if bal.Available != 150 || bal.Frozen != 0 || bal.Total != 150 {
		t.Fatalf("balance after withdraw = %+v", bal)
	}

	var withdraws []persistence.LedgerModel
	if err := env.db.Where("user_id = ? AND asset = ? AND type = ?", user, "USDT", "WITHDRAW").Find(&withdraws).Error; err != nil {
		t.Fatalf("query withdraw ledgers: %v", err)
	}
	if len(withdraws) != 1 || withdraws[0].Amount != -100 {
		t.Fatalf("withdraw ledger = %+v, want one with Amount=-100", withdraws)
	}
	if withdraws[0].Balance != 150 || withdraws[0].Frozen != 0 {
		t.Fatalf("withdraw snapshot = %v/%v, want 150/0", withdraws[0].Balance, withdraws[0].Frozen)
	}
}

// TestLedgerDepositRollbackOnLedgerFailure 验证充值 Ledger 写入失败时余额回滚。
func TestLedgerDepositRollbackOnLedgerFailure(t *testing.T) {
	const symbol = "R4A-DROLL/USDT"
	suffix := strconv.FormatInt(time.Now().UnixNano(), 10)
	user := "r4a_droll_" + suffix
	env := newCancelTestEnv(t, symbol, user)
	cleanup := registerLedgerCreateFailure(env)
	defer cleanup()

	if err := env.balanceRepo.AddBalance(user, "USDT", 500); err == nil {
		t.Fatal("expected error on ledger failure, got nil")
	}
	// 首次充值回滚后不应留下余额行。
	var count int64
	if err := env.db.Model(&persistence.BalanceModel{}).Where("user_id = ? AND asset = ?", user, "USDT").Count(&count).Error; err != nil {
		t.Fatalf("count balance rows: %v", err)
	}
	if count != 0 {
		t.Fatalf("balance rows after deposit rollback = %d, want 0", count)
	}
}

// TestLedgerWithdrawRollbackOnLedgerFailure 验证扣款 Ledger 写入失败时余额回滚。
func TestLedgerWithdrawRollbackOnLedgerFailure(t *testing.T) {
	const symbol = "R4A-WROLL/USDT"
	suffix := strconv.FormatInt(time.Now().UnixNano(), 10)
	user := "r4a_wroll_" + suffix
	env := newCancelTestEnv(t, symbol, user)

	env.addBalance(user, "USDT", 1000)
	cleanup := registerLedgerCreateFailure(env)
	defer cleanup()

	if err := env.balanceRepo.DeductBalance(user, "USDT", 300); err == nil {
		t.Fatal("expected error on ledger failure, got nil")
	}
	bal := env.balance(user, "USDT")
	if bal.Available != 1000 || bal.Frozen != 0 || bal.Total != 1000 {
		t.Fatalf("balance after withdraw rollback = %+v, want 1000/0/1000", bal)
	}
}
