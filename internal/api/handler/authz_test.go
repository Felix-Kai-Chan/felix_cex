package handler_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"cex-backend/internal/api/handler"
	"cex-backend/internal/api/middleware"

	"github.com/gin-gonic/gin"
)

// newTestContext 构造带可选登录身份的 Gin 上下文。
func newTestContext(method, target, body, loginUser string) (*gin.Context, *httptest.ResponseRecorder) {
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	var reader *strings.Reader
	if body == "" {
		reader = strings.NewReader("")
	} else {
		reader = strings.NewReader(body)
	}
	c.Request = httptest.NewRequest(method, target, reader)
	c.Request.Header.Set("Content-Type", "application/json")
	if loginUser != "" {
		c.Set(middleware.ContextUserIDKey, loginUser)
	}
	return c, rec
}

// 这些用例在用户身份校验阶段就应拒绝，因此使用 nil 依赖即可，
// 不需要数据库，也能证明越权请求不会触达业务层。

func TestBalanceHandlerRejectsOtherUserPath(t *testing.T) {
	h := handler.NewBalanceHandler(nil)
	c, rec := newTestContext(http.MethodGet, "/api/v1/balance/bob/USDT", "", "alice")
	c.Params = gin.Params{{Key: "user_id", Value: "bob"}, {Key: "asset", Value: "USDT"}}

	h.GetBalance(c)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("越权读取余额期望 403, 实际 %d", rec.Code)
	}
}

func TestBalanceHandlerRequiresAuth(t *testing.T) {
	h := handler.NewBalanceHandler(nil)
	c, rec := newTestContext(http.MethodGet, "/api/v1/balance/alice/USDT", "", "")
	c.Params = gin.Params{{Key: "user_id", Value: "alice"}, {Key: "asset", Value: "USDT"}}

	h.GetBalance(c)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("未认证期望 401, 实际 %d", rec.Code)
	}
}

func TestLedgerHandlerRejectsOtherUserPath(t *testing.T) {
	h := handler.NewLedgerHandler(nil)
	c, rec := newTestContext(http.MethodGet, "/api/v1/ledger/bob", "", "alice")
	c.Params = gin.Params{{Key: "user_id", Value: "bob"}}

	h.GetLedgerByUser(c)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("越权读取流水期望 403, 实际 %d", rec.Code)
	}
}

func TestOrderHandlerRejectsOtherUserQuery(t *testing.T) {
	h := handler.NewOrderHandler(nil)
	c, rec := newTestContext(http.MethodGet, "/api/v1/orders?user_id=bob", "", "alice")

	h.GetOrders(c)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("越权读取订单期望 403, 实际 %d", rec.Code)
	}
}

func TestOrderHandlerByUserRejectsOtherUserPath(t *testing.T) {
	h := handler.NewOrderHandler(nil)
	c, rec := newTestContext(http.MethodGet, "/api/v1/orders/user/bob", "", "alice")
	c.Params = gin.Params{{Key: "user_id", Value: "bob"}}

	h.GetOrdersByUser(c)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("越权读取用户订单期望 403, 实际 %d", rec.Code)
	}
}

func TestOrderHandlerRejectsOtherUserTrades(t *testing.T) {
	h := handler.NewOrderHandler(nil)
	c, rec := newTestContext(http.MethodGet, "/api/v1/trades?user_id=bob", "", "alice")

	h.GetTrades(c)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("越权读取成交期望 403, 实际 %d", rec.Code)
	}
}

func TestOrderHandlerRejectsOtherUserCancel(t *testing.T) {
	h := handler.NewOrderHandler(nil)
	c, rec := newTestContext(http.MethodDelete, "/api/v1/orders/o1?user_id=bob", "", "alice")
	c.Params = gin.Params{{Key: "id", Value: "o1"}}

	h.CancelOrder(c)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("越权撤单期望 403, 实际 %d", rec.Code)
	}
}

func TestCreateOrderRejectsOtherUserBody(t *testing.T) {
	h := handler.NewOrderHandler(nil)
	body := `{"user_id":"bob","symbol":"BTC/USDT","side":"BUY","order_type":"LIMIT","time_in_force":"GTC","price":100,"amount":1}`
	c, rec := newTestContext(http.MethodPost, "/api/v1/orders", body, "alice")

	h.CreateOrder(c)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("body 越权下单期望 403, 实际 %d", rec.Code)
	}
}

func TestGetOrderRequiresAuth(t *testing.T) {
	h := handler.NewOrderHandler(nil)
	c, rec := newTestContext(http.MethodGet, "/api/v1/orders/o1", "", "")
	c.Params = gin.Params{{Key: "id", Value: "o1"}}

	h.GetOrder(c)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("未认证期望 401, 实际 %d", rec.Code)
	}
}
