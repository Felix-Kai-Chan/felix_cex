package service

import (
	"strconv"
	"testing"
	"time"

	"cex-backend/internal/persistence"
)

// TestLedgerUnfreezeAmountZeroOnCancel 验证冻结后撤单：UNFREEZE 流水 Amount=0，
// 余额恢复，Total=Available+Frozen 不变式成立。
func TestLedgerUnfreezeAmountZeroOnCancel(t *testing.T) {
	const symbol = "R3M1-CANCEL/USDT"
	suffix := strconv.FormatInt(time.Now().UnixNano(), 10)
	user := "r3m1_cancel_" + suffix
	env := newCancelTestEnv(t, symbol, user)

	env.addBalance(user, "USDT", 1000)
	env.createOrder(user, "BUY", "LIMIT", "GTC", 100, 5) // freeze 500, 无成交

	// 取刚创建的订单 ID
	var orders []persistence.OrderModel
	if err := env.db.Where("user_id = ?", user).Find(&orders).Error; err != nil || len(orders) == 0 {
		t.Fatalf("query orders: %v", err)
	}
	oid := orders[0].OrderID

	before := env.balance(user, "USDT")
	if err := env.svc.CancelOrder(oid, user); err != nil {
		t.Fatalf("CancelOrder: %v", err)
	}
	after := env.balance(user, "USDT")
	if after.Available != before.Available+500 {
		t.Fatalf("available = %v, want %v", after.Available, before.Available+500)
	}
	if after.Frozen != before.Frozen-500 {
		t.Fatalf("frozen = %v, want %v", after.Frozen, before.Frozen-500)
	}
	if after.Total != after.Available+after.Frozen {
		t.Fatalf("invariant broken: total=%v avail=%v frozen=%v", after.Total, after.Available, after.Frozen)
	}

	var entries []persistence.LedgerModel
	if err := env.db.Where("order_id = ? AND type = ?", oid, "UNFREEZE").Find(&entries).Error; err != nil {
		t.Fatalf("query ledgers: %v", err)
	}
	if len(entries) == 0 {
		t.Fatal("expected UNFREEZE ledger")
	}
	for _, e := range entries {
		if e.Amount != 0 {
			t.Fatalf("UNFREEZE Amount = %v, want 0", e.Amount)
		}
		if e.Balance != after.Available || e.Frozen != after.Frozen {
			t.Fatalf("ledger snapshot = %v/%v, want %v/%v", e.Balance, e.Frozen, after.Available, after.Frozen)
		}
	}
}

// TestLedgerTradeAmountKeepsActualValueOnFullFill 验证完全成交时 TRADE 流水 Amount
// 保持实际成交金额，买卖双方流水正确。
func TestLedgerTradeAmountKeepsActualValueOnFullFill(t *testing.T) {
	const symbol = "R3M1-FULL/USDT"
	suffix := strconv.FormatInt(time.Now().UnixNano(), 10)
	maker := "r3m1_full_maker_" + suffix
	buyer := "r3m1_full_buyer_" + suffix
	env := newCancelTestEnv(t, symbol, maker, buyer)

	env.addBalance(maker, "R3M1-FULL", 5)
	env.addBalance(buyer, "USDT", 10000)
	makerResp := env.createOrder(maker, "SELL", "LIMIT", "GTC", 100, 5)
	makerOrderID := makerResp.OrderID
	resp := env.createOrder(buyer, "BUY", "LIMIT", "GTC", 100, 5)
	orderID := resp.OrderID

	// buyer quote TRADE: -500
	var buyerQuote []persistence.LedgerModel
	if err := env.db.Where("user_id = ? AND asset = ? AND type = ? AND order_id = ?", buyer, "USDT", "TRADE", orderID).Find(&buyerQuote).Error; err != nil {
		t.Fatalf("query buyer quote ledgers: %v", err)
	}
	if len(buyerQuote) != 1 {
		t.Fatalf("buyer quote ledger count = %d, want 1", len(buyerQuote))
	}
	if buyerQuote[0].Amount != -500 {
		t.Fatalf("buyer quote Amount = %v, want -500", buyerQuote[0].Amount)
	}
	// buyer base TRADE: +5
	var buyerBase []persistence.LedgerModel
	if err := env.db.Where("user_id = ? AND asset = ? AND type = ? AND order_id = ?", buyer, "R3M1-FULL", "TRADE", orderID).Find(&buyerBase).Error; err != nil {
		t.Fatalf("query buyer base ledgers: %v", err)
	}
	if len(buyerBase) != 1 || buyerBase[0].Amount != 5 {
		t.Fatalf("buyer base Amount = %v, want 5", buyerBase[0].Amount)
	}
	// seller base TRADE: -5
	var sellerBase []persistence.LedgerModel
	if err := env.db.Where("user_id = ? AND asset = ? AND type = ? AND order_id = ?", maker, "R3M1-FULL", "TRADE", makerOrderID).Find(&sellerBase).Error; err != nil {
		t.Fatalf("query seller base ledgers: %v", err)
	}
	if len(sellerBase) != 1 || sellerBase[0].Amount != -5 {
		t.Fatalf("seller base Amount = %v, want -5", sellerBase[0].Amount)
	}
	// seller quote TRADE: +500
	var sellerQuote []persistence.LedgerModel
	if err := env.db.Where("user_id = ? AND asset = ? AND type = ? AND order_id = ?", maker, "USDT", "TRADE", makerOrderID).Find(&sellerQuote).Error; err != nil {
		t.Fatalf("query seller quote ledgers: %v", err)
	}
	if len(sellerQuote) != 1 || sellerQuote[0].Amount != 500 {
		t.Fatalf("seller quote Amount = %v, want 500", sellerQuote[0].Amount)
	}
	// invariant
	buyerBal := env.balance(buyer, "USDT")
	if buyerBal.Total != buyerBal.Available+buyerBal.Frozen {
		t.Fatalf("buyer invariant broken")
	}
	sellerBal := env.balance(maker, "USDT")
	if sellerBal.Total != sellerBal.Available+sellerBal.Frozen {
		t.Fatalf("seller invariant broken")
	}
}

// TestLedgerUnfreezeAmountZeroOnPartialFill 验证部分成交剩余解冻流水 Amount=0。
func TestLedgerUnfreezeAmountZeroOnPartialFill(t *testing.T) {
	const symbol = "R3M1-PART/USDT"
	suffix := strconv.FormatInt(time.Now().UnixNano(), 10)
	maker := "r3m1_part_maker_" + suffix
	buyer := "r3m1_part_buyer_" + suffix
	env := newCancelTestEnv(t, symbol, maker, buyer)

	env.addBalance(maker, "R3M1-PART", 3)
	env.addBalance(buyer, "USDT", 100000)
	env.createOrder(maker, "SELL", "LIMIT", "GTC", 100, 3)
	resp := env.createOrder(buyer, "BUY", "MARKET", "IOC", 0, 6)
	if resp.Status != persistence.OrderStatusCanceled {
		t.Fatalf("status = %s, want CANCELED", resp.Status)
	}
	orderID := resp.OrderID

	// market 未成交剩余部分以 MARKET 原因释放，Amount 应为 0
	var entries []persistence.LedgerModel
	if err := env.db.Where("order_id = ? AND type = ?", orderID, "UNFREEZE").Find(&entries).Error; err != nil {
		t.Fatalf("query ledgers: %v", err)
	}
	for _, e := range entries {
		if e.Amount != 0 {
			t.Fatalf("UNFREEZE Amount = %v, want 0", e.Amount)
		}
	}
	// TRADE 流水仍保持实际金额 300
	var trades []persistence.LedgerModel
	if err := env.db.Where("user_id = ? AND asset = ? AND type = ? AND order_id = ?", buyer, "USDT", "TRADE", orderID).Find(&trades).Error; err != nil {
		t.Fatalf("query trade ledgers: %v", err)
	}
	if len(trades) > 0 && trades[0].Amount != -300 {
		t.Fatalf("TRADE Amount = %v, want -300", trades[0].Amount)
	}
	buyerBal := env.balance(buyer, "USDT")
	if buyerBal.Total != buyerBal.Available+buyerBal.Frozen {
		t.Fatalf("buyer invariant broken")
	}
}
