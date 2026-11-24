package service

import (
	"strconv"
	"strings"
	"testing"
	"time"

	"cex-backend/internal/persistence"
)

// TestMarketBuyFreezeMultiLevelUsesTotalValue 验证多价格档位、均价非整数时，
// 市价买单冻结金额等于预估成交总金额（603），结算成功且订单为 FILLED。
func TestMarketBuyFreezeMultiLevelUsesTotalValue(t *testing.T) {
	const symbol = "R2-MKT/USDT"
	suffix := strconv.FormatInt(time.Now().UnixNano(), 10)
	maker := "r2_maker_" + suffix
	buyer := "r2_buyer_" + suffix
	env := newCancelTestEnv(t, symbol, maker, buyer)

	env.addBalance(maker, "R2-MKT", 6)
	env.addBalance(buyer, "USDT", 100000)
	env.createOrder(maker, "SELL", "LIMIT", "GTC", 100, 3)
	env.createOrder(maker, "SELL", "LIMIT", "GTC", 101, 3)

	before := env.balance(buyer, "USDT")
	resp := env.createOrder(buyer, "BUY", "MARKET", "IOC", 0, 6)

	if resp.Status != persistence.OrderStatusFilled {
		t.Fatalf("status = %s, want FILLED", resp.Status)
	}

	// 实际成交总额必须是 3*100 + 3*101 = 603。
	var trades []persistence.TradeModel
	if err := env.db.Where("buy_order_id = ?", resp.OrderID).Find(&trades).Error; err != nil {
		t.Fatalf("query trades: %v", err)
	}
	var spent int64
	for _, tr := range trades {
		spent += tr.Price * tr.Quantity
	}
	if spent != 603 {
		t.Fatalf("trade total = %d, want 603", spent)
	}

	// 冻结按 603 执行，结算后全部消耗，不残留冻结。
	after := env.balance(buyer, "USDT")
	if after.Available != before.Available-603 {
		t.Fatalf("available = %v, want %v", after.Available, before.Available-603)
	}
	if after.Frozen != before.Frozen {
		t.Fatalf("frozen = %v, want %v", after.Frozen, before.Frozen)
	}
	if got := env.balance(buyer, "R2-MKT").Available; got != 6 {
		t.Fatalf("base available = %v, want 6", got)
	}
	if got := env.order(resp.OrderID).Status; got != persistence.OrderStatusFilled {
		t.Fatalf("db status = %s, want FILLED", got)
	}
}

// TestMarketBuyFreezeSingleLevelUnchanged 验证单价格档位原有行为不变。
func TestMarketBuyFreezeSingleLevelUnchanged(t *testing.T) {
	const symbol = "R2-ONE/USDT"
	suffix := strconv.FormatInt(time.Now().UnixNano(), 10)
	maker := "r2_one_maker_" + suffix
	buyer := "r2_one_buyer_" + suffix
	env := newCancelTestEnv(t, symbol, maker, buyer)

	env.addBalance(maker, "R2-ONE", 5)
	env.addBalance(buyer, "USDT", 100000)
	env.createOrder(maker, "SELL", "LIMIT", "GTC", 100, 5)

	before := env.balance(buyer, "USDT")
	resp := env.createOrder(buyer, "BUY", "MARKET", "IOC", 0, 5)
	if resp.Status != persistence.OrderStatusFilled {
		t.Fatalf("status = %s, want FILLED", resp.Status)
	}
	after := env.balance(buyer, "USDT")
	if after.Available != before.Available-500 {
		t.Fatalf("available = %v, want %v", after.Available, before.Available-500)
	}
	if after.Frozen != before.Frozen {
		t.Fatalf("frozen = %v, want %v", after.Frozen, before.Frozen)
	}
}

// TestMarketBuyFreezePartialUsesAvailableCost 验证卖盘不足时只按实际可成交数量冻结，
// 剩余部分走既有市价单终态与资金释放规则，不产生资金错误。
func TestMarketBuyFreezePartialUsesAvailableCost(t *testing.T) {
	const symbol = "R2-PART/USDT"
	suffix := strconv.FormatInt(time.Now().UnixNano(), 10)
	maker := "r2_part_maker_" + suffix
	buyer := "r2_part_buyer_" + suffix
	env := newCancelTestEnv(t, symbol, maker, buyer)

	env.addBalance(maker, "R2-PART", 3)
	env.addBalance(buyer, "USDT", 100000)
	env.createOrder(maker, "SELL", "LIMIT", "GTC", 100, 3)

	before := env.balance(buyer, "USDT")
	resp := env.createOrder(buyer, "BUY", "MARKET", "IOC", 0, 6)

	if resp.Status != persistence.OrderStatusCanceled {
		t.Fatalf("status = %s, want CANCELED", resp.Status)
	}
	after := env.balance(buyer, "USDT")
	if after.Available != before.Available-300 {
		t.Fatalf("available = %v, want %v", after.Available, before.Available-300)
	}
	if after.Frozen != before.Frozen {
		t.Fatalf("frozen = %v, want %v", after.Frozen, before.Frozen)
	}
	if got := env.balance(buyer, "R2-PART").Available; got != 3 {
		t.Fatalf("base available = %v, want 3", got)
	}
}

// TestMarketBuyEmptyBookRejectedWithoutFreeze 验证空订单簿拒单行为不变，不产生冻结资金。
func TestMarketBuyEmptyBookRejectedWithoutFreeze(t *testing.T) {
	const symbol = "R2-EMPTY/USDT"
	suffix := strconv.FormatInt(time.Now().UnixNano(), 10)
	buyer := "r2_empty_buyer_" + suffix
	env := newCancelTestEnv(t, symbol, buyer)

	env.addBalance(buyer, "USDT", 1000)
	before := env.balance(buyer, "USDT")

	_, err := env.svc.CreateOrder(&CreateOrderRequest{
		UserID: buyer, Symbol: symbol, Side: "BUY",
		OrderType: "MARKET", TimeInForce: "IOC", Price: 0, Amount: 5,
	})
	if err == nil || !strings.Contains(err.Error(), "订单簿为空") {
		t.Fatalf("err = %v, want empty book rejection", err)
	}

	after := env.balance(buyer, "USDT")
	if after.Available != before.Available || after.Frozen != before.Frozen {
		t.Fatalf("balance changed: before=%+v after=%+v", before, after)
	}
	var count int64
	if err := env.db.Model(&persistence.OrderModel{}).Where("user_id = ?", buyer).Count(&count).Error; err != nil {
		t.Fatalf("count orders: %v", err)
	}
	if count != 0 {
		t.Fatalf("orders = %d, want 0", count)
	}
}
