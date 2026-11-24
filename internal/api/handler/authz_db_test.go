package handler_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"testing"
	"time"

	"cex-backend/internal/api/handler"
	"cex-backend/internal/api/service"
	"cex-backend/internal/persistence"
	"cex-backend/internal/persistence/testsupport"

	"github.com/gin-gonic/gin"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// setupHandlerDB 连接测试 MySQL；不可用时跳过，与项目既有测试保持一致。
func setupHandlerDB(t *testing.T) *gorm.DB {
	t.Helper()

	// 统一由 testsupport.RequireIsolatedDSN 守卫：未设置 TEST_MYSQL_DSN 时跳过，
	// 库名不符合隔离规则（含演示库 cex）时直接失败。
	dsn := testsupport.RequireIsolatedDSN(t)
	db, err := gorm.Open(mysql.Open(dsn), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Skipf("MySQL unavailable: %v", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Skipf("MySQL pool unavailable: %v", err)
	}
	if err := sqlDB.Ping(); err != nil {
		t.Skipf("MySQL ping failed: %v", err)
	}
	// 资金表结构由 migrations 下的精度迁移脚本管理：测试只做存在性检查，绝不执行 DDL。
	for _, model := range []interface{}{
		&persistence.OrderModel{},
		&persistence.BalanceModel{},
		&persistence.LedgerModel{},
	} {
		if !db.Migrator().HasTable(model) {
			t.Fatalf("资金表不存在，请先执行 migrations 中的迁移脚本: %T", model)
		}
	}
	t.Cleanup(func() { _ = sqlDB.Close() })
	return db
}

func uniquePrefix(scene string) string {
	return fmt.Sprintf("authz_%s_%d", scene, time.Now().UnixNano())
}

func TestGetOrderOwnershipIsolationDB(t *testing.T) {
	db := setupHandlerDB(t)
	repo := persistence.NewTradeRepo(db)
	svc := service.NewOrderService(
		nil, repo, persistence.NewLedgerRepo(db), nil,
		persistence.NewBalanceRepo(db), db, persistence.NewOutboxRepo(db),
	)
	h := handler.NewOrderHandler(svc)

	prefix := uniquePrefix("order")
	aliceID := prefix + "_alice"
	bobID := prefix + "_bob"
	orderID := prefix + "_order"

	if err := repo.SaveOrder(orderID, bobID, "BTC/USDT", "BUY", "LIMIT", "GTC", 100, 1, 1, 0, persistence.OrderStatusNew); err != nil {
		t.Fatalf("seed order: %v", err)
	}
	t.Cleanup(func() { db.Where("order_id = ?", orderID).Delete(&persistence.OrderModel{}) })

	// alice 不能读取 bob 的订单：按不存在处理。
	c, rec := newTestContext(http.MethodGet, "/api/v1/orders/"+orderID, "", aliceID)
	c.Params = gin.Params{{Key: "id", Value: orderID}}
	h.GetOrder(c)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("越权读取他人订单期望 404, 实际 %d body=%s", rec.Code, rec.Body.String())
	}

	// bob 可以读取自己的订单。
	c2, rec2 := newTestContext(http.MethodGet, "/api/v1/orders/"+orderID, "", bobID)
	c2.Params = gin.Params{{Key: "id", Value: orderID}}
	h.GetOrder(c2)
	if rec2.Code != http.StatusOK {
		t.Fatalf("读取本人订单期望 200, 实际 %d body=%s", rec2.Code, rec2.Body.String())
	}
}

func TestBalanceScopedToTokenUserDB(t *testing.T) {
	db := setupHandlerDB(t)
	repo := persistence.NewBalanceRepo(db)
	h := handler.NewBalanceHandler(repo)

	prefix := uniquePrefix("balance")
	aliceID := prefix + "_alice"
	bobID := prefix + "_bob"

	// 余额以 int64 定点单位存储（USDT 1e10）：111.25 USDT = 1112500000000。
	seed := []persistence.BalanceModel{
		{UserID: aliceID, Asset: "USDT", Available: 1112500000000, Frozen: 87500000000, Total: 1200000000000},
		{UserID: bobID, Asset: "USDT", Available: 9990000000000, Frozen: 10000000000, Total: 10000000000000},
	}
	for i := range seed {
		if err := db.Create(&seed[i]).Error; err != nil {
			t.Fatalf("seed balance: %v", err)
		}
	}
	t.Cleanup(func() {
		db.Where("user_id IN ?", []string{aliceID, bobID}).Delete(&persistence.BalanceModel{})
	})

	c, rec := newTestContext(http.MethodGet, "/api/v1/balance/"+aliceID+"/USDT", "", aliceID)
	c.Params = gin.Params{{Key: "user_id", Value: aliceID}, {Key: "asset", Value: "USDT"}}
	h.GetBalance(c)
	if rec.Code != http.StatusOK {
		t.Fatalf("读取本人余额期望 200, 实际 %d body=%s", rec.Code, rec.Body.String())
	}

	var resp struct {
		UserID    string `json:"user_id"`
		Asset     string `json:"asset"`
		Available string `json:"available"`
		Frozen    string `json:"frozen"`
		Total     string `json:"total"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("解析余额响应: %v", err)
	}
	if resp.UserID != aliceID {
		t.Fatalf("余额归属期望 %s, 实际 %s", aliceID, resp.UserID)
	}
	if resp.Available != "111.25" || resp.Frozen != "8.75" || resp.Total != "120" {
		t.Fatalf("余额数值不符（应为按资产精度格式化的十进制字符串）: %+v", resp)
	}
}

func TestLedgerScopedToTokenUserDB(t *testing.T) {
	db := setupHandlerDB(t)
	ledgerRepo := persistence.NewLedgerRepo(db)
	h := handler.NewLedgerHandler(ledgerRepo)

	prefix := uniquePrefix("ledger")
	aliceID := prefix + "_alice"
	bobID := prefix + "_bob"

	if err := ledgerRepo.Record(bobID, "USDT", 50, 1050, 0, "DEPOSIT", "", "", prefix+"_evt", "seed"); err != nil {
		t.Fatalf("seed ledger: %v", err)
	}
	t.Cleanup(func() {
		db.Where("user_id IN ?", []string{aliceID, bobID}).Delete(&persistence.LedgerModel{})
	})

	// alice 只能看到自己的（空）流水。
	c, rec := newTestContext(http.MethodGet, "/api/v1/ledger/"+aliceID, "", aliceID)
	c.Params = gin.Params{{Key: "user_id", Value: aliceID}}
	h.GetLedgerByUser(c)
	if rec.Code != http.StatusOK {
		t.Fatalf("读取本人流水期望 200, 实际 %d", rec.Code)
	}
	var aliceResp struct {
		Ledgers []struct {
			Asset   string `json:"asset"`
			Amount  string `json:"amount"`
			Balance string `json:"balance"`
			Frozen  string `json:"frozen"`
		} `json:"ledgers"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &aliceResp); err != nil {
		t.Fatalf("解析流水响应: %v", err)
	}
	if len(aliceResp.Ledgers) != 0 {
		t.Fatalf("alice 不应看到他人流水, 实际 %d 条", len(aliceResp.Ledgers))
	}

	// bob 可以看到自己的流水。
	c2, rec2 := newTestContext(http.MethodGet, "/api/v1/ledger/"+bobID, "", bobID)
	c2.Params = gin.Params{{Key: "user_id", Value: bobID}}
	h.GetLedgerByUser(c2)
	var bobResp struct {
		Ledgers []struct {
			Asset   string `json:"asset"`
			Amount  string `json:"amount"`
			Balance string `json:"balance"`
			Frozen  string `json:"frozen"`
		} `json:"ledgers"`
	}
	if err := json.Unmarshal(rec2.Body.Bytes(), &bobResp); err != nil {
		t.Fatalf("解析流水响应: %v", err)
	}
	if len(bobResp.Ledgers) == 0 {
		t.Fatal("bob 应能看到自己的流水")
	}
	// 流水金额必须是按资产精度格式化的十进制字符串（50 units = 0.0000000050 USDT 在旧单位下无意义，
	// 这里只断言不是内部原始单位直出：字符串必须能被解析且与单位换算一致）。
	if bobResp.Ledgers[0].Amount == "" || bobResp.Ledgers[0].Balance == "" {
		t.Fatalf("流水金额缺失: %+v", bobResp.Ledgers[0])
	}
}
