package service

import (
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"cex-backend/internal/engine"
	"cex-backend/internal/money"
	"cex-backend/internal/persistence"
)

// 方案 B 定点单位常量：BTC 数量 1e8、USDT 金额 1e10、价格 1e2。
const (
	// price6841050 表示 68410.50 USDT（价格单位 1e2）。
	price6841050 int64 = 6841050
	// price6840000 表示 68400.00 USDT（Maker 价，低于 Taker 限价）。
	price6840000 int64 = 6840000
	// qty025 表示 0.25 BTC。
	qty025 int64 = 25000000
	// qty01 表示 0.1 BTC。
	qty01 int64 = 10000000
	// notional025At6841050 表示 0.25 BTC × 68410.50 USDT = 17102.625 USDT = 171026250000000 units。
	notional025At6841050 int64 = 171026250000000
	// filled01At6840000 表示 0.1 BTC × 68400.00 USDT = 6840 USDT = 68400000000000 units。
	filled01At6840000 int64 = 68400000000000
)

// unitsTestUser 生成测试专用且唯一的用户标识。
var unitsUserSeq atomic.Int64

func unitsTestUser(t *testing.T, label string) string {
	t.Helper()
	return fmt.Sprintf("p3a_%s_%d_%d", label, time.Now().UnixNano(), unitsUserSeq.Add(1))
}

func requireUnits(t *testing.T, got, want persistence.Units, msg string) {
	t.Helper()
	if got != want {
		t.Fatalf("%s: got=%d want=%d (差额 %d)", msg, got, want, int64(got)-int64(want))
	}
}

// TestUnitsBuyLimitFullFillExact 覆盖：0.25 BTC 解析、68410.50 价格解析、冻结、
// 成交结算、available/frozen/total 整数不变量、Ledger 与订单资金字段。
func TestUnitsBuyLimitFullFillExact(t *testing.T) {
	symbol := "P3A-BTC/USDT"
	buyer := unitsTestUser(t, "full_buyer")
	seller := unitsTestUser(t, "full_seller")
	env := newCancelTestEnv(t, symbol, buyer, seller)

	price, err := money.ParseDecimal("68410.50", money.PriceScale)
	if err != nil {
		t.Fatalf("parse price: %v", err)
	}
	if price != price6841050 {
		t.Fatalf("68410.50 USDT 解析为 %d，期望 %d", price, price6841050)
	}
	qty, err := money.ParseDecimal("0.25000000", money.BTCScale)
	if err != nil {
		t.Fatalf("parse amount: %v", err)
	}
	if qty != qty025 {
		t.Fatalf("0.25 BTC 解析为 %d，期望 %d", qty, qty025)
	}

	const buyerInitialUSDT persistence.Units = 1_000_000_000_000_000 // 100000 USDT
	env.addBalance(buyer, "USDT", buyerInitialUSDT)
	env.addBalance(seller, "P3A-BTC", persistence.Units(qty))

	sellResp := env.createOrder(seller, "SELL", "LIMIT", "GTC", price, qty)
	requireUnits(t, env.order(sellResp.OrderID).InitialFrozenAmount, persistence.Units(qty), "SELL 初始冻结应为 base 数量")

	buyResp := env.createOrder(buyer, "BUY", "LIMIT", "GTC", price, qty)
	if len(buyResp.Trades) != 1 {
		t.Fatalf("期望 1 笔成交，实际 %d", len(buyResp.Trades))
	}
	// 成交对外必须是十进制字符串。P3A-BTC/USDT 未在 money 中登记标度（仅测试符号，
	// API 边界会直接拒绝），因此退化为原始定点单位文本；BTC/USDT 的格式化在下方单独断言。
	if buyResp.Trades[0].Price != "6841050" || buyResp.Trades[0].Quantity != "25000000" {
		t.Fatalf("成交字符串 = %q/%q，期望原始定点单位文本", buyResp.Trades[0].Price, buyResp.Trades[0].Quantity)
	}

	buyOrder := env.order(buyResp.OrderID)
	if buyOrder.Status != persistence.OrderStatusFilled {
		t.Fatalf("买单状态 = %s，期望 FILLED", buyOrder.Status)
	}
	requireUnits(t, buyOrder.InitialFrozenAmount, persistence.Units(notional025At6841050), "BUY 初始冻结应为 price×qty")
	requireUnits(t, buyOrder.ReleasedAmount, 0, "完全成交且无价差时 released_amount 应为 0")
	if buyOrder.Remaining != 0 {
		t.Fatalf("买单 remaining = %d，期望 0", buyOrder.Remaining)
	}

	buyerUSDT := env.balance(buyer, "USDT")
	requireUnits(t, buyerUSDT.Available, buyerInitialUSDT-persistence.Units(notional025At6841050), "买方 USDT available")
	requireUnits(t, buyerUSDT.Frozen, 0, "买方 USDT frozen")
	requireUnits(t, buyerUSDT.Total, buyerInitialUSDT-persistence.Units(notional025At6841050), "买方 USDT total")

	buyerBase := env.balance(buyer, "P3A-BTC")
	requireUnits(t, buyerBase.Available, persistence.Units(qty), "买方 base available")
	requireUnits(t, buyerBase.Total, persistence.Units(qty), "买方 base total")

	sellerUSDT := env.balance(seller, "USDT")
	requireUnits(t, sellerUSDT.Available, persistence.Units(notional025At6841050), "卖方 USDT available")
	requireUnits(t, sellerUSDT.Total, persistence.Units(notional025At6841050), "卖方 USDT total")

	sellerBase := env.balance(seller, "P3A-BTC")
	requireUnits(t, sellerBase.Available, 0, "卖方 base available")
	requireUnits(t, sellerBase.Frozen, 0, "卖方 base frozen")
	requireUnits(t, sellerBase.Total, 0, "卖方 base total")

	// Ledger 必须与余额同单位写入。
	var ledgers []persistence.LedgerModel
	if err := env.db.Where("order_id = ?", buyResp.OrderID).Find(&ledgers).Error; err != nil {
		t.Fatalf("查询 Ledger: %v", err)
	}
	if len(ledgers) == 0 {
		t.Fatal("买方订单应产生 Ledger 流水")
	}
	var quoteDelta persistence.Units
	for _, entry := range ledgers {
		if entry.Asset != "USDT" {
			continue
		}
		quoteDelta, err = persistence.AddUnits(quoteDelta, entry.Amount)
		if err != nil {
			t.Fatalf("Ledger 金额累加溢出: %v", err)
		}
	}
	requireUnits(t, quoteDelta, -persistence.Units(notional025At6841050), "买方 USDT Ledger 金额合计")
}

// TestUnitsMinimumQtyAndAmount 覆盖最小数量 0.00000001 BTC 与最小金额 0.0000000001 USDT。
func TestUnitsMinimumQtyAndAmount(t *testing.T) {
	minQty, err := money.ParseDecimal("0.00000001", money.BTCScale)
	if err != nil {
		t.Fatalf("parse min qty: %v", err)
	}
	if minQty != 1 {
		t.Fatalf("0.00000001 BTC = %d，期望 1", minQty)
	}
	formatted, err := money.FormatUnits(1, money.USDTScale)
	if err != nil {
		t.Fatalf("format min amount: %v", err)
	}
	if formatted != "0.0000000001" {
		t.Fatalf("1 USDT unit 格式化 = %q，期望 \"0.0000000001\"", formatted)
	}

	symbol := "P3A-MIN/USDT"
	buyer := unitsTestUser(t, "min_buyer")
	seller := unitsTestUser(t, "min_seller")
	env := newCancelTestEnv(t, symbol, buyer, seller)

	// 价格 1.00 USDT（100 价格单位），数量 1 unit → 成交金额 100 units = 0.00000001 USDT。
	env.addBalance(buyer, "USDT", 1_000_000)
	env.addBalance(seller, "P3A-MIN", 1)

	env.createOrder(seller, "SELL", "LIMIT", "GTC", 100, 1)
	resp := env.createOrder(buyer, "BUY", "LIMIT", "GTC", 100, 1)

	order := env.order(resp.OrderID)
	requireUnits(t, order.InitialFrozenAmount, 100, "最小数量订单冻结金额")
	if order.Status != persistence.OrderStatusFilled {
		t.Fatalf("状态 = %s，期望 FILLED", order.Status)
	}
	requireUnits(t, env.balance(buyer, "USDT").Available, 1_000_000-100, "买方 USDT available")
	requireUnits(t, env.balance(buyer, "P3A-MIN").Available, 1, "买方 base available")
	requireUnits(t, env.balance(seller, "USDT").Available, 100, "卖方 USDT available")
}

// TestUnitsBuyPartialFillThenCancelRelease 覆盖部分成交后 remaining/冻结/撤单释放。
func TestUnitsBuyPartialFillThenCancelRelease(t *testing.T) {
	symbol := "P3A-PART/USDT"
	buyer := unitsTestUser(t, "part_buyer")
	seller := unitsTestUser(t, "part_seller")
	env := newCancelTestEnv(t, symbol, buyer, seller)

	const buyerInitialUSDT persistence.Units = 1_000_000_000_000_000
	env.addBalance(buyer, "USDT", buyerInitialUSDT)
	env.addBalance(seller, "P3A-PART", persistence.Units(qty01))

	// Maker 以 68400.00 卖出 0.1 BTC，Taker 买单 0.25 BTC @ 68410.50。
	env.createOrder(seller, "SELL", "LIMIT", "GTC", price6840000, qty01)
	buyResp := env.createOrder(buyer, "BUY", "LIMIT", "GTC", price6841050, qty025)

	order := env.order(buyResp.OrderID)
	if order.Status != persistence.OrderStatusPartiallyFilled {
		t.Fatalf("状态 = %s，期望 PARTIALLY_FILLED", order.Status)
	}
	if order.Remaining != qty025-qty01 {
		t.Fatalf("remaining = %d，期望 %d", order.Remaining, qty025-qty01)
	}
	// 成交按 Maker 价 68400.00 结算：0.1 BTC = 68400000000000 units。
	requireUnits(t, env.balance(buyer, "USDT").Frozen,
		persistence.Units(notional025At6841050-filled01At6840000), "部分成交后买方冻结")

	// 撤单释放剩余冻结，available 回到「初始 - 实际成交」。
	if err := env.svc.CancelOrder(buyResp.OrderID, buyer); err != nil {
		t.Fatalf("CancelOrder: %v", err)
	}
	buyerUSDT := env.balance(buyer, "USDT")
	requireUnits(t, buyerUSDT.Frozen, 0, "撤单后冻结必须为 0")
	requireUnits(t, buyerUSDT.Available, buyerInitialUSDT-persistence.Units(filled01At6840000), "撤单后 available")

	canceled := env.order(buyResp.OrderID)
	requireUnits(t, canceled.ReleasedAmount,
		persistence.Units(notional025At6841050-filled01At6840000), "撤单 released_amount")
	if canceled.FundsSettlementState != persistence.FundsStateSettled {
		t.Fatalf("资金状态 = %s，期望 SETTLED", canceled.FundsSettlementState)
	}
}

// TestUnitsBuyLimitPriceImprovementRelease 覆盖 BUY LIMIT 完全成交后的价差释放。
func TestUnitsBuyLimitPriceImprovementRelease(t *testing.T) {
	symbol := "P3A-IMP/USDT"
	buyer := unitsTestUser(t, "imp_buyer")
	seller := unitsTestUser(t, "imp_seller")
	env := newCancelTestEnv(t, symbol, buyer, seller)

	const buyerInitialUSDT persistence.Units = 1_000_000_000_000_000
	env.addBalance(buyer, "USDT", buyerInitialUSDT)
	env.addBalance(seller, "P3A-IMP", persistence.Units(qty025))

	env.createOrder(seller, "SELL", "LIMIT", "GTC", price6840000, qty025)
	buyResp := env.createOrder(buyer, "BUY", "LIMIT", "GTC", price6841050, qty025)

	order := env.order(buyResp.OrderID)
	if order.Status != persistence.OrderStatusFilled {
		t.Fatalf("状态 = %s，期望 FILLED", order.Status)
	}
	// 价差 = 171026250000000 - 6840000*25000000 = 26250000 units（0.002625 USDT）。
	// 价差 = 17102.625 - 17100.000 = 2.625 USDT = 26250000000 units（1e10）。
	improvement := persistence.Units(notional025At6841050) - persistence.Units(price6840000*qty025)
	if improvement != 26250000000 {
		t.Fatalf("价差 = %d，期望 26250000000", improvement)
	}
	requireUnits(t, order.ReleasedAmount, improvement, "价差释放必须写入 released_amount")
	if !order.PriceImprovementReleased {
		t.Fatal("价差释放完成后 price_improvement_released 必须为 true")
	}
	buyerUSDT := env.balance(buyer, "USDT")
	requireUnits(t, buyerUSDT.Frozen, 0, "价差释放后冻结必须为 0")
	requireUnits(t, buyerUSDT.Available,
		buyerInitialUSDT-persistence.Units(price6840000*qty025), "价差释放后 available")
}

// TestUnitsSellLimitCancelReleasesBase 覆盖 SELL LIMIT 解冻（base 单位）。
func TestUnitsSellLimitCancelReleasesBase(t *testing.T) {
	symbol := "P3A-SELL/USDT"
	seller := unitsTestUser(t, "sell_seller")
	env := newCancelTestEnv(t, symbol, seller)

	env.addBalance(seller, "P3A-SELL", persistence.Units(qty025))
	resp := env.createOrder(seller, "SELL", "LIMIT", "GTC", price6841050, qty025)

	base := env.balance(seller, "P3A-SELL")
	requireUnits(t, base.Available, 0, "挂卖单后 base available")
	requireUnits(t, base.Frozen, persistence.Units(qty025), "挂卖单后 base frozen")

	if err := env.svc.CancelOrder(resp.OrderID, seller); err != nil {
		t.Fatalf("CancelOrder: %v", err)
	}
	base = env.balance(seller, "P3A-SELL")
	requireUnits(t, base.Available, persistence.Units(qty025), "撤单后 base available")
	requireUnits(t, base.Frozen, 0, "撤单后 base frozen")
	requireUnits(t, base.Total, persistence.Units(qty025), "撤单后 base total")
}

// TestUnitsMarketFreezeAndRelease 覆盖市价单冻结、部分成交与剩余释放、IOC 行为。
func TestUnitsMarketFreezeAndRelease(t *testing.T) {
	symbol := "P3A-MKT/USDT"
	buyer := unitsTestUser(t, "mkt_buyer")
	seller := unitsTestUser(t, "mkt_seller")
	env := newCancelTestEnv(t, symbol, buyer, seller)

	// 市价单数量上限按定点单位注入：100 BTC。
	env.eng.GetBreaker(symbol).SetMaxMarketAmount(100 * money.BTCScale)

	const buyerInitialUSDT persistence.Units = 1_000_000_000_000_000
	env.addBalance(buyer, "USDT", buyerInitialUSDT)
	env.addBalance(seller, "P3A-MKT", persistence.Units(qty01))

	env.createOrder(seller, "SELL", "LIMIT", "GTC", price6840000, qty01)
	resp := env.createOrder(buyer, "BUY", "MARKET", "IOC", 0, qty025)

	order := env.order(resp.OrderID)
	// 市价单冻结金额 = 预估成交总额（此处只有一档 0.1 BTC），成交后无剩余。
	requireUnits(t, order.InitialFrozenAmount, persistence.Units(filled01At6840000), "市价单初始冻结")
	buyerUSDT := env.balance(buyer, "USDT")
	requireUnits(t, buyerUSDT.Frozen, 0, "市价单成交后冻结必须为 0")
	requireUnits(t, buyerUSDT.Available, buyerInitialUSDT-persistence.Units(filled01At6840000), "市价单成交后 available")
	if order.Remaining != qty025-qty01 {
		t.Fatalf("市价单 remaining = %d，期望 %d", order.Remaining, qty025-qty01)
	}

	// 市价卖单冻结 base 数量，无对手盘时应全额释放。
	env.addBalance(seller, "P3A-MKT", persistence.Units(qty01))
	beforeBase := env.balance(seller, "P3A-MKT")
	sellResp := env.createOrder(seller, "SELL", "MARKET", "IOC", 0, qty01)
	sellOrder := env.order(sellResp.OrderID)
	requireUnits(t, sellOrder.InitialFrozenAmount, persistence.Units(qty01), "市价卖单初始冻结 base")
	afterBase := env.balance(seller, "P3A-MKT")
	requireUnits(t, afterBase.Frozen, beforeBase.Frozen, "市价卖单结算后 base frozen")
	if afterBase.Available < 0 {
		t.Fatalf("市价卖单后 base available 为负: %d", afterBase.Available)
	}
}

// TestUnitsMarketAmountLimit 覆盖 100 BTC 允许、100.00000001 BTC 拒绝。
func TestUnitsMarketAmountLimit(t *testing.T) {
	env := newCancelTestEnv(t, "P3A-LIMIT/USDT", unitsTestUser(t, "limit_user"))
	breaker := env.eng.GetBreaker("P3A-LIMIT/USDT")
	breaker.SetMaxMarketAmount(100 * money.BTCScale)

	if err := breaker.CheckMarketAmount(100 * money.BTCScale); err != nil {
		t.Fatalf("100 BTC 市价单应被允许: %v", err)
	}
	if err := breaker.CheckMarketAmount(100*money.BTCScale + 1); err == nil {
		t.Fatal("100.00000001 BTC 市价单必须被拒绝")
	}
}

// TestUnitsConcurrentSameClientOrderID 覆盖相同 client_order_id 的并发幂等行为。
func TestUnitsConcurrentSameClientOrderID(t *testing.T) {
	symbol := "P3A-IDEM/USDT"
	buyer := unitsTestUser(t, "idem_buyer")
	env := newCancelTestEnv(t, symbol, buyer)

	const initial persistence.Units = 1_000_000_000_000_000
	env.addBalance(buyer, "USDT", initial)

	req := func() *CreateOrderRequest {
		return &CreateOrderRequest{
			UserID:        buyer,
			Symbol:        symbol,
			Side:          "BUY",
			OrderType:     "LIMIT",
			TimeInForce:   "GTC",
			Price:         100,  // 1.00 USDT，远离成交区
			Amount:        1000, // 1000 units
			ClientOrderID: "p3a-idem-1",
		}
	}

	var wg sync.WaitGroup
	start := make(chan struct{})
	successes := 0
	var mu sync.Mutex
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			if _, err := env.svc.CreateOrder(req()); err == nil {
				mu.Lock()
				successes++
				mu.Unlock()
			}
		}()
	}
	close(start)
	wg.Wait()

	var count int64
	if err := env.db.Model(&persistence.OrderModel{}).
		Where("user_id = ? AND client_order_id = ?", buyer, "p3a-idem-1").
		Count(&count).Error; err != nil {
		t.Fatalf("统计订单: %v", err)
	}
	if count != 1 {
		t.Fatalf("相同 client_order_id 只能落 1 条订单，实际 %d（成功请求 %d 次）", count, successes)
	}
	// 冻结金额只能扣一次。
	requireUnits(t, env.balance(buyer, "USDT").Frozen, 100*1000, "幂等下单后冻结金额")
}

// TestUnitsTestSymbolNotBlockedByScaleWhitelist 覆盖 R4C 等测试符号不被标度白名单拦截。
func TestUnitsTestSymbolNotBlockedByScaleWhitelist(t *testing.T) {
	symbol := "R4C/USDT"
	user := unitsTestUser(t, "r4c")
	env := newCancelTestEnv(t, symbol, user)

	env.addBalance(user, "USDT", 1_000_000_000_000)
	resp := env.createOrder(user, "BUY", "LIMIT", "GTC", 100, 1000)
	order := env.order(resp.OrderID)
	if order.Status != persistence.OrderStatusNew {
		t.Fatalf("R4C 挂单状态 = %s，期望 NEW", order.Status)
	}
	requireUnits(t, order.InitialFrozenAmount, 100*1000, "R4C 冻结金额")
}

// TestUnitsWALReplayKeepsPartialFillRemaining 覆盖部分成交后 WAL Replay 的一致性。
func TestUnitsWALReplayKeepsPartialFillRemaining(t *testing.T) {
	symbol := "P3A-WAL/USDT"
	buyer := unitsTestUser(t, "wal_buyer")
	seller := unitsTestUser(t, "wal_seller")
	env := newCancelTestEnv(t, symbol, buyer, seller)

	env.addBalance(buyer, "USDT", 1_000_000_000_000_000)
	env.addBalance(seller, "P3A-WAL", persistence.Units(qty01))

	env.createOrder(seller, "SELL", "LIMIT", "GTC", price6840000, qty01)
	buyResp := env.createOrder(buyer, "BUY", "LIMIT", "GTC", price6841050, qty025)
	dbOrder := env.order(buyResp.OrderID)
	if dbOrder.Remaining != qty025-qty01 {
		t.Fatalf("DB remaining = %d，期望 %d", dbOrder.Remaining, qty025-qty01)
	}

	// 不保存 Snapshot，直接用同一 Redis WAL 重新恢复内存订单簿。
	replayedEng := engine.NewEngine()
	replayedOB := replayedEng.GetOrderBook(symbol)
	replayedSnapshotter := engine.NewSnapshotter(env.rdb, replayedOB, env.db, symbol)
	if err := replayedSnapshotter.Load(); err != nil {
		t.Fatalf("WAL Replay Load: %v", err)
	}
	memOrder, ok := replayedOB.GetOrderSnapshot(buyResp.OrderID)
	if !ok {
		t.Fatalf("WAL 回放后应恢复买方挂单: %s", buyResp.OrderID)
	}
	if memOrder.Remaining != dbOrder.Remaining {
		t.Fatalf("回放后 remaining = %d，DB remaining = %d", memOrder.Remaining, dbOrder.Remaining)
	}
	if memOrder.Amount != dbOrder.Amount {
		t.Fatalf("回放后 amount = %d，DB amount = %d", memOrder.Amount, dbOrder.Amount)
	}
}

// TestUnitsLedgerAmountsAreStringsInAPI 验证成交/订单对外字符串格式遵循统一标度。
func TestUnitsLedgerAmountsAreStringsInAPI(t *testing.T) {
	// money.FormatUnits 会去掉多余的尾随零，同时保证 ParseDecimal 可无损还原。
	price := formatSymbolUnits("BTC/USDT", 6841050, true)
	if price != "68410.5" {
		t.Fatalf("价格格式化 = %q，期望 \"68410.5\"", price)
	}
	qty := formatSymbolUnits("BTC/USDT", 25000000, false)
	if qty != "0.25" {
		t.Fatalf("数量格式化 = %q，期望 \"0.25\"", qty)
	}
	// 最小单位必须完整保留 8/10 位小数。
	if got := formatSymbolUnits("BTC/USDT", 1, false); got != "0.00000001" {
		t.Fatalf("最小数量格式化 = %q", got)
	}
	// 未登记交易对（测试符号）退化为原始整数文本，仅用于测试可读性。
	if got := formatSymbolUnits("R4C/USDT", 12345, true); got != fmt.Sprintf("%d", 12345) {
		t.Fatalf("未登记交易对格式化 = %q", got)
	}
}
