package service

import (
	"context"
	"errors"
	"testing"
	"time"

	"cex-backend/internal/persistence"

	"gorm.io/gorm"
)

func (e *cancelTestEnv) release(orderID, reason string) persistence.OrderFundReleaseModel {
	e.t.Helper()
	var release persistence.OrderFundReleaseModel
	if err := e.db.Where("order_id = ? AND reason = ?", orderID, reason).First(&release).Error; err != nil {
		e.t.Fatalf("query fund release %s/%s: %v", orderID, reason, err)
	}
	return release
}

func (e *cancelTestEnv) attemptsFor(orderID string) []persistence.OrderSettlementAttemptModel {
	e.t.Helper()
	var attempts []persistence.OrderSettlementAttemptModel
	if err := e.db.Where("order_id = ?", orderID).Order("id ASC").Find(&attempts).Error; err != nil {
		e.t.Fatalf("query attempts: %v", err)
	}
	return attempts
}

func (e *cancelTestEnv) createGTD(user, side string, price, amount, expireAt int64) *CreateOrderResponse {
	e.t.Helper()
	resp, err := e.svc.CreateOrder(&CreateOrderRequest{
		UserID: user, Symbol: e.symbol, Side: side,
		OrderType: "LIMIT", TimeInForce: "GTD", Price: price, Amount: amount, ExpireAt: expireAt,
	})
	if err != nil {
		e.t.Fatalf("CreateOrder GTD %s: %v", side, err)
	}
	return resp
}

func TestFundsModelBuyPartialCancelReleasesQuoteAndRecordsOnce(t *testing.T) {
	const symbol = "3C1-BUY/USDT"
	buyer := "3c1_buyer_" + time.Now().Format("150405.000000000")
	seller := "3c1_seller_" + time.Now().Format("150405.000000000")
	env := newCancelTestEnv(t, symbol, buyer, seller)
	env.addBalance(buyer, "USDT", 10000)
	env.addBalance(seller, "3C1-BUY", 10)

	env.createOrder(seller, "SELL", "LIMIT", "GTC", 100, 4)
	buyerOrder := env.createOrder(buyer, "BUY", "LIMIT", "GTC", 100, 10)
	row := env.order(buyerOrder.OrderID)
	if row.InitialFrozenAmount != 1000 || row.FrozenAsset != "USDT" || row.FundsSettlementState != persistence.FundsStateOpen || row.ReleasedAmount != 0 {
		t.Fatalf("initial funds fields = %+v", row)
	}

	if err := env.svc.CancelOrder(buyerOrder.OrderID, buyer); err != nil {
		t.Fatalf("cancel: %v", err)
	}
	row = env.order(buyerOrder.OrderID)
	if row.Status != persistence.OrderStatusCanceled || row.FundsSettlementState != persistence.FundsStateSettled || row.ReleasedAmount != 600 {
		t.Fatalf("canceled funds fields = %+v, want released 600", row)
	}
	release := env.release(buyerOrder.OrderID, persistence.FundsReasonCancel)
	if release.ReleasedAmount != 600 || release.Asset != "USDT" {
		t.Fatalf("release = %+v, want 600 USDT", release)
	}
	balance := env.balance(buyer, "USDT")
	if balance.Frozen != 0 || balance.Available != 9600 {
		t.Fatalf("buyer balance = %+v, want available 9600 frozen 0", balance)
	}

	// 重复调用统一核心必须幂等。
	err := env.db.Transaction(func(tx *gorm.DB) error {
		_, err := env.svc.ReleaseOrderFundsTx(tx, buyerOrder.OrderID, persistence.FundsReasonCancel, release.SettlementID)
		return err
	})
	if err != nil {
		t.Fatalf("idempotent release: %v", err)
	}
	var count int64
	if err := env.db.Model(&persistence.OrderFundReleaseModel{}).
		Where("order_id = ? AND reason = ?", buyerOrder.OrderID, persistence.FundsReasonCancel).
		Count(&count).Error; err != nil {
		t.Fatalf("count releases: %v", err)
	}
	if count != 1 {
		t.Fatalf("release count = %d, want 1", count)
	}
	if got := env.balance(buyer, "USDT"); got.Frozen != 0 || got.Available != 9600 {
		t.Fatalf("duplicate release changed balance: %+v", got)
	}
}

func TestFundsModelSellPartialCancelReleasesBase(t *testing.T) {
	const symbol = "3C1-SELL/USDT"
	buyer := "3c1_s_buyer_" + time.Now().Format("150405.000000000")
	seller := "3c1_s_seller_" + time.Now().Format("150405.000000000")
	env := newCancelTestEnv(t, symbol, buyer, seller)
	env.addBalance(buyer, "USDT", 10000)
	env.addBalance(seller, "3C1-SELL", 10)

	maker := env.createOrder(seller, "SELL", "LIMIT", "GTC", 100, 10)
	env.createOrder(buyer, "BUY", "LIMIT", "GTC", 100, 4)
	row := env.order(maker.OrderID)
	if row.InitialFrozenAmount != 10 || row.FrozenAsset != "3C1-SELL" {
		t.Fatalf("sell initial funds = %+v", row)
	}
	if err := env.svc.CancelOrder(maker.OrderID, seller); err != nil {
		t.Fatalf("cancel: %v", err)
	}
	row = env.order(maker.OrderID)
	if row.ReleasedAmount != 6 || row.FundsSettlementState != persistence.FundsStateSettled {
		t.Fatalf("sell after cancel = %+v", row)
	}
	release := env.release(maker.OrderID, persistence.FundsReasonCancel)
	if release.ReleasedAmount != 6 || release.Asset != "3C1-SELL" {
		t.Fatalf("sell release = %+v", release)
	}
	balance := env.balance(seller, "3C1-SELL")
	if balance.Frozen != 0 || balance.Available != 6 {
		t.Fatalf("seller balance = %+v, want available 6 frozen 0", balance)
	}
}

func TestFundsZeroReleaseStillRecords(t *testing.T) {
	const symbol = "3C1-ZERO/USDT"
	buyer := "3c1_z_buyer_" + time.Now().Format("150405.000000000")
	seller := "3c1_z_seller_" + time.Now().Format("150405.000000000")
	env := newCancelTestEnv(t, symbol, buyer, seller)
	env.addBalance(buyer, "USDT", 10000)
	env.addBalance(seller, "3C1-ZERO", 10)

	env.createOrder(seller, "SELL", "LIMIT", "GTC", 100, 10)
	resp := env.createOrder(buyer, "BUY", "LIMIT", "GTC", 100, 10)
	release := env.release(resp.OrderID, persistence.FundsReasonPriceImprovement)
	if release.ReleasedAmount != 0 {
		t.Fatalf("zero release amount = %v", release.ReleasedAmount)
	}
	row := env.order(resp.OrderID)
	if !row.PriceImprovementReleased || row.FundsSettlementState != persistence.FundsStateSettled {
		t.Fatalf("zero release order = %+v", row)
	}
	if got := env.balance(buyer, "USDT"); got.Available != 9000 || got.Frozen != 0 {
		t.Fatalf("zero release balance = %+v", got)
	}
}

func TestSettlementAttemptAssociatesMultipleMakers(t *testing.T) {
	const symbol = "3C2-ATT/USDT"
	buyer := "3c2_att_buyer_" + time.Now().Format("150405.000000000")
	s1 := "3c2_att_s1_" + time.Now().Format("150405.000000000")
	s2 := "3c2_att_s2_" + time.Now().Format("150405.000000000")
	env := newCancelTestEnv(t, symbol, buyer, s1, s2)
	env.addBalance(buyer, "USDT", 10000)
	env.addBalance(s1, "3C2-ATT", 4)
	env.addBalance(s2, "3C2-ATT", 6)

	env.createOrder(s1, "SELL", "LIMIT", "GTC", 90, 4)
	env.createOrder(s2, "SELL", "LIMIT", "GTC", 95, 6)
	resp := env.createOrder(buyer, "BUY", "LIMIT", "GTC", 100, 10)

	attempts := env.attemptsFor(resp.OrderID)
	if len(attempts) != 1 {
		t.Fatalf("attempt count = %d, want 1", len(attempts))
	}
	attempt := attempts[0]
	if attempt.Status != persistence.SettlementStatusCommitted || attempt.ExpectedTradeCount != 2 || attempt.ExpectedOrderCount != 3 {
		t.Fatalf("attempt = %+v", attempt)
	}
	var settlementOrders int64
	if err := env.db.Model(&persistence.OrderSettlementOrderModel{}).
		Where("settlement_id = ?", attempt.SettlementID).Count(&settlementOrders).Error; err != nil {
		t.Fatalf("count settlement orders: %v", err)
	}
	if settlementOrders != 3 {
		t.Fatalf("settlement order records = %d, want 3", settlementOrders)
	}
	var trades []persistence.TradeModel
	if err := env.db.Where("settlement_id = ?", attempt.SettlementID).Find(&trades).Error; err != nil {
		t.Fatalf("query settlement trades: %v", err)
	}
	if len(trades) != 2 {
		t.Fatalf("settlement trades = %d, want 2", len(trades))
	}
	var outboxCount int64
	if err := env.db.Model(&persistence.OutboxModel{}).
		Where("settlement_id = ?", attempt.SettlementID).Count(&outboxCount).Error; err != nil {
		t.Fatalf("count settlement outbox: %v", err)
	}
	if outboxCount != 2 {
		t.Fatalf("settlement outbox = %d, want 2", outboxCount)
	}
}

func TestClientOrderIDPreventsDuplicateOrderAndFreeze(t *testing.T) {
	const symbol = "3C2-IDEMPOTENT/USDT"
	user := "3c2_idem_" + time.Now().Format("150405.000000000")
	env := newCancelTestEnv(t, symbol, user)
	env.addBalance(user, "USDT", 1000)

	req := &CreateOrderRequest{
		UserID: user, Symbol: symbol, Side: "BUY",
		OrderType: "LIMIT", TimeInForce: "GTC", Price: 100, Amount: 1,
		ClientOrderID: "client-1",
	}
	first, err := env.svc.CreateOrder(req)
	if err != nil {
		t.Fatalf("first create: %v", err)
	}
	second, err := env.svc.CreateOrder(req)
	if err != nil {
		t.Fatalf("second create: %v", err)
	}
	if first.OrderID != second.OrderID {
		t.Fatalf("idempotent order IDs differ: %s vs %s", first.OrderID, second.OrderID)
	}
	var count int64
	if err := env.db.Model(&persistence.OrderModel{}).Where("user_id = ?", user).Count(&count).Error; err != nil {
		t.Fatalf("count orders: %v", err)
	}
	if count != 1 {
		t.Fatalf("order count = %d, want 1", count)
	}
	if got := env.balance(user, "USDT"); got.Frozen != 100 || got.Available != 900 {
		t.Fatalf("balance = %+v, want frozen 100 available 900", got)
	}
}

func TestGTDExpiryReleasesFrozenFundsAndRemovesMemory(t *testing.T) {
	const symbol = "3C3-GTD/USDT"
	seller := "3c3_gtd_seller_" + time.Now().Format("150405.000000000")
	env := newCancelTestEnv(t, symbol, seller)
	env.addBalance(seller, "3C3-GTD", 10)

	expireAt := time.Now().Add(150 * time.Millisecond).UnixMilli()
	order := env.createGTD(seller, "SELL", 100, 10, expireAt)
	time.Sleep(300 * time.Millisecond)

	n, err := env.svc.ExpireDueGTDOrders(context.Background(), time.Now().UnixMilli())
	if err != nil {
		t.Fatalf("ExpireDueGTDOrders: %v", err)
	}
	if n != 1 {
		t.Fatalf("expired count = %d, want 1", n)
	}
	row := env.order(order.OrderID)
	if row.Status != persistence.OrderStatusExpired || row.FundsSettlementState != persistence.FundsStateSettled {
		t.Fatalf("expired order = %+v", row)
	}
	release := env.release(order.OrderID, persistence.FundsReasonGTDExpired)
	if release.ReleasedAmount != 10 || release.Asset != "3C3-GTD" {
		t.Fatalf("GTD release = %+v", release)
	}
	if env.ob.OrderExists(order.OrderID) {
		t.Fatal("expired GTD still exists in memory")
	}
	if got := env.walRemoveCount(order.OrderID); got != 1 {
		t.Fatalf("WAL remove count = %d, want 1", got)
	}
	if got := env.balance(seller, "3C3-GTD"); got.Frozen != 0 || got.Available != 10 {
		t.Fatalf("seller balance = %+v", got)
	}
	attempts := env.attemptsFor(order.OrderID)
	if len(attempts) != 1 || attempts[0].Status != persistence.SettlementStatusCommitted {
		t.Fatalf("GTD attempts = %+v", attempts)
	}

	// 重复扫描不能再次释放。
	n, err = env.svc.ExpireDueGTDOrders(context.Background(), time.Now().UnixMilli())
	if err != nil || n != 0 {
		t.Fatalf("second scan n=%d err=%v, want 0/nil", n, err)
	}
}

func TestReleaseCoreRejectsF0LessThanCumulative(t *testing.T) {
	const symbol = "3C1-NEG/USDT"
	buyer := "3c1_neg_buyer_" + time.Now().Format("150405.000000000")
	env := newCancelTestEnv(t, symbol, buyer)
	env.addBalance(buyer, "USDT", 1000)

	resp, err := env.svc.CreateOrder(&CreateOrderRequest{
		UserID: buyer, Symbol: symbol, Side: "BUY",
		OrderType: "LIMIT", TimeInForce: "GTC", Price: 100, Amount: 1,
	})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if err := env.db.Create(&persistence.TradeModel{
		TradeID:    "3c1-neg-" + time.Now().Format("150405.000000000"),
		BuyOrderID: resp.OrderID, SellOrderID: "fake-sell",
		Price: 200, Quantity: 1, Timestamp: time.Now().UnixMilli(),
	}).Error; err != nil {
		t.Fatalf("insert fake trade: %v", err)
	}
	if err := env.db.Model(&persistence.OrderModel{}).Where("order_id = ?", resp.OrderID).
		Updates(map[string]interface{}{
			"status": persistence.OrderStatusFilled, "remaining": 0,
		}).Error; err != nil {
		t.Fatalf("set filled: %v", err)
	}
	before := env.balance(buyer, "USDT")
	err = env.db.Transaction(func(tx *gorm.DB) error {
		_, err := env.svc.ReleaseOrderFundsTx(tx, resp.OrderID, persistence.FundsReasonFullFill, "stl-neg")
		return err
	})
	if err == nil {
		t.Fatal("release accepted F0 < cumulative")
	}
	after := env.balance(buyer, "USDT")
	if after.Frozen != before.Frozen || after.Available != before.Available {
		t.Fatalf("failed release changed balance: before=%+v after=%+v", before, after)
	}
	if env.order(resp.OrderID).FundsSettlementState != persistence.FundsStateOpen {
		t.Fatal("failed release changed settlement state")
	}
}

func TestGTDBuyExpiryReleasesQuote(t *testing.T) {
	const symbol = "3C3-GTD-BUY/USDT"
	buyer := "3c3_gb_buyer_" + time.Now().Format("150405.000000000")
	env := newCancelTestEnv(t, symbol, buyer)
	env.addBalance(buyer, "USDT", 10000)

	expireAt := time.Now().Add(120 * time.Millisecond).UnixMilli()
	order := env.createGTD(buyer, "BUY", 100, 7, expireAt)
	time.Sleep(250 * time.Millisecond)

	if _, err := env.svc.ExpireDueGTDOrders(context.Background(), time.Now().UnixMilli()); err != nil {
		t.Fatalf("expire: %v", err)
	}
	row := env.order(order.OrderID)
	if row.Status != persistence.OrderStatusExpired {
		t.Fatalf("status = %s, want EXPIRED", row.Status)
	}
	release := env.release(order.OrderID, persistence.FundsReasonGTDExpired)
	if release.ReleasedAmount != 700 || release.Asset != "USDT" {
		t.Fatalf("GTD buy release = %+v, want 700 USDT", release)
	}
	if got := env.balance(buyer, "USDT"); got.Frozen != 0 || got.Available != 10000 {
		t.Fatalf("buyer balance = %+v", got)
	}
}

func TestGTDPartialFillExpiryReleasesOnlyRemainingBase(t *testing.T) {
	const symbol = "3C3-GTD-PART/USDT"
	seller := "3c3_gp_seller_" + time.Now().Format("150405.000000000")
	buyer := "3c3_gp_buyer_" + time.Now().Format("150405.000000000")
	env := newCancelTestEnv(t, symbol, seller, buyer)
	env.addBalance(seller, "3C3-GTD-PART", 10)
	env.addBalance(buyer, "USDT", 10000)

	expireAt := time.Now().Add(150 * time.Millisecond).UnixMilli()
	order := env.createGTD(seller, "SELL", 100, 10, expireAt)
	env.createOrder(buyer, "BUY", "LIMIT", "GTC", 100, 4)
	time.Sleep(300 * time.Millisecond)

	if _, err := env.svc.ExpireDueGTDOrders(context.Background(), time.Now().UnixMilli()); err != nil {
		t.Fatalf("expire: %v", err)
	}
	row := env.order(order.OrderID)
	if row.Status != persistence.OrderStatusExpired || row.Remaining != 6 {
		t.Fatalf("expired partial row = %+v", row)
	}
	release := env.release(order.OrderID, persistence.FundsReasonGTDExpired)
	if release.ReleasedAmount != 6 || release.Asset != "3C3-GTD-PART" {
		t.Fatalf("partial GTD release = %+v", release)
	}
	if got := env.balance(seller, "3C3-GTD-PART"); got.Frozen != 0 || got.Available != 6 {
		t.Fatalf("seller base balance = %+v", got)
	}
}

func TestExpiredMakerIsSkippedAndDoesNotBlockValidMaker(t *testing.T) {
	const symbol = "3C3-SKIP/USDT"
	sellerExpired := "3c3_skip_exp_" + time.Now().Format("150405.000000000")
	sellerValid := "3c3_skip_valid_" + time.Now().Format("150405.000000000")
	buyer := "3c3_skip_buyer_" + time.Now().Format("150405.000000000")
	env := newCancelTestEnv(t, symbol, sellerExpired, sellerValid, buyer)
	env.addBalance(sellerExpired, "3C3-SKIP", 10)
	env.addBalance(sellerValid, "3C3-SKIP", 10)
	env.addBalance(buyer, "USDT", 10000)

	expired := env.createGTD(sellerExpired, "SELL", 100, 10, time.Now().Add(120*time.Millisecond).UnixMilli())
	valid := env.createOrder(sellerValid, "SELL", "LIMIT", "GTC", 100, 10)
	time.Sleep(250 * time.Millisecond)

	resp := env.createOrder(buyer, "BUY", "LIMIT", "GTC", 100, 10)
	if len(resp.Trades) != 1 {
		t.Fatalf("buyer trades = %d, want 1 from valid maker", len(resp.Trades))
	}
	if env.order(expired.OrderID).Status != persistence.OrderStatusNew {
		t.Fatal("expired maker was modified by Match")
	}
	if !env.ob.OrderExists(expired.OrderID) {
		t.Fatal("expired maker was removed by Match")
	}
	if env.order(valid.OrderID).Status != persistence.OrderStatusFilled {
		t.Fatal("valid maker was not filled behind expired maker")
	}
}

func TestPreExpiredGTDOrderIsRejectedWithoutFreeze(t *testing.T) {
	const symbol = "3C3-PRE/USDT"
	user := "3c3_pre_" + time.Now().Format("150405.000000000")
	env := newCancelTestEnv(t, symbol, user)
	env.addBalance(user, "3C3-PRE", 10)

	before := env.balance(user, "3C3-PRE")
	_, err := env.svc.CreateOrder(&CreateOrderRequest{
		UserID: user, Symbol: symbol, Side: "SELL",
		OrderType: "LIMIT", TimeInForce: "GTD", Price: 100, Amount: 10,
		ExpireAt: time.Now().Add(-time.Second).UnixMilli(),
	})
	if err == nil {
		t.Fatal("pre-expired GTD was accepted")
	}
	after := env.balance(user, "3C3-PRE")
	if after.Frozen != before.Frozen || after.Available != before.Available {
		t.Fatalf("pre-expired GTD changed balance: before=%+v after=%+v", before, after)
	}
}

func TestSettlementCommitErrorCommittedIsRecoveredWithoutCompensation(t *testing.T) {
	const symbol = "3C2-UNKNOWN-OK/USDT"
	buyer := "3c2_uok_buyer_" + time.Now().Format("150405.000000000")
	seller := "3c2_uok_seller_" + time.Now().Format("150405.000000000")
	env := newCancelTestEnv(t, symbol, buyer, seller)
	env.addBalance(buyer, "USDT", 10000)
	env.addBalance(seller, "3C2-UNKNOWN-OK", 10)
	env.createOrder(seller, "SELL", "LIMIT", "GTC", 100, 10)

	env.svc.commitTxHook = func(tx *gorm.DB) error {
		if err := tx.Commit().Error; err != nil {
			return err
		}
		return errors.New("injected commit response error")
	}
	_, err := env.svc.CreateOrder(&CreateOrderRequest{
		UserID: buyer, Symbol: symbol, Side: "BUY",
		OrderType: "LIMIT", TimeInForce: "GTC", Price: 100, Amount: 10,
	})
	env.svc.commitTxHook = nil
	if err == nil {
		t.Fatal("CreateOrder succeeded despite injected commit error")
	}
	if !env.snapshotter.WALFailed() && env.snapshotter.SymbolFailureError() == nil {
		t.Fatal("symbol was not paused after unknown COMMIT")
	}

	var attempts []persistence.OrderSettlementAttemptModel
	if err := env.db.Where("symbol = ?", symbol).Order("id DESC").Find(&attempts).Error; err != nil {
		t.Fatalf("query attempts: %v", err)
	}
	if len(attempts) == 0 {
		t.Fatal("no settlement attempt")
	}
	action, err := env.svc.RecoverSettlement(attempts[0].SettlementID)
	if err != nil || action != RecoveryConfirmedCommitted {
		t.Fatalf("recovery action=%s err=%v, want COMMITTED", action, err)
	}
	if env.snapshotter.SymbolFailureError() != nil {
		t.Fatalf("symbol still paused after committed recovery: %v", env.snapshotter.SymbolFailureError())
	}
}

func TestSettlementCommitErrorNotCommittedIsAbortedWithoutDoubleCompensation(t *testing.T) {
	const symbol = "3C2-URB/USDT"
	buyer := "3c2_urb_buyer_" + time.Now().Format("150405.000000000")
	seller := "3c2_urb_seller_" + time.Now().Format("150405.000000000")
	env := newCancelTestEnv(t, symbol, buyer, seller)
	env.addBalance(buyer, "USDT", 10000)
	env.addBalance(seller, "3C2-URB", 10)
	env.createOrder(seller, "SELL", "LIMIT", "GTC", 100, 10)

	env.svc.commitTxHook = func(tx *gorm.DB) error {
		_ = tx.Rollback().Error
		return errors.New("injected commit response error after rollback")
	}
	_, err := env.svc.CreateOrder(&CreateOrderRequest{
		UserID: buyer, Symbol: symbol, Side: "BUY",
		OrderType: "LIMIT", TimeInForce: "GTC", Price: 100, Amount: 10,
	})
	env.svc.commitTxHook = nil
	if err == nil {
		t.Fatal("CreateOrder succeeded despite injected commit error")
	}

	var attempt persistence.OrderSettlementAttemptModel
	if err := env.db.Where("symbol = ?", symbol).Order("id DESC").First(&attempt).Error; err != nil {
		t.Fatalf("query attempt: %v", err)
	}
	action, err := env.svc.RecoverSettlement(attempt.SettlementID)
	if err != nil || action != RecoveryAborted {
		t.Fatalf("recovery action=%s err=%v, want ABORTED", action, err)
	}
	// 恢复只释放一次；不会因 COMMIT 未知而额外解冻。
	if got := env.balance(buyer, "USDT"); got.Frozen != 0 || got.Available != 10000 {
		t.Fatalf("buyer balance after abort = %+v, want available 10000 frozen 0", got)
	}
	if got := env.balance(seller, "3C2-URB"); got.Frozen != 10 || got.Available != 0 {
		// seller maker 的挂单没有成交，仍应保持冻结。
		t.Fatalf("seller balance changed during abort: %+v", got)
	}
}
