package handler_test

import (
	"net/http"
	"strings"
	"testing"

	"cex-backend/internal/api/handler"
)

// orderPayloadBody 构造下单请求体，price/amount 原样嵌入（可以是字符串或 JSON Number）。
func orderPayloadBody(symbol, price, amount string) string {
	return `{"symbol":"` + symbol + `","side":"BUY","order_type":"LIMIT","time_in_force":"GTC","price":` +
		price + `,"amount":` + amount + `,"client_order_id":"web-8f2a001"}`
}

// TestCreateOrderRejectsJSONNumbers 验证旧接口的 JSON Number 不会被静默当成新的定点单位。
func TestCreateOrderRejectsJSONNumbers(t *testing.T) {
	h := handler.NewOrderHandler(nil)
	c, rec := newTestContext(http.MethodPost, "/api/v1/orders", orderPayloadBody("BTC/USDT", "68410.50", "1"), "alice")

	h.CreateOrder(c)

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("JSON Number 金额期望 400，实际 %d body=%s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "十进制字符串") {
		t.Fatalf("错误信息必须说明需要十进制字符串，实际: %s", rec.Body.String())
	}
}

// TestCreateOrderRejectsJSONNumberPrice 验证价格使用 JSON Number 同样被拒绝。
func TestCreateOrderRejectsJSONNumberPrice(t *testing.T) {
	h := handler.NewOrderHandler(nil)
	c, rec := newTestContext(http.MethodPost, "/api/v1/orders", orderPayloadBody("BTC/USDT", "68410", `"0.25"`), "alice")

	h.CreateOrder(c)

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("JSON Number 价格期望 400，实际 %d body=%s", rec.Code, rec.Body.String())
	}
}

// TestCreateOrderRejectsInvalidDecimals 覆盖精度超限、非法格式、非正数与溢出。
func TestCreateOrderRejectsInvalidDecimals(t *testing.T) {
	cases := []struct {
		name   string
		symbol string
		price  string
		amount string
	}{
		{"价格小数位超限", "BTC/USDT", `"68410.505"`, `"0.25"`},
		{"数量小数位超限", "BTC/USDT", `"68410.50"`, `"0.123456789"`},
		{"非法格式", "BTC/USDT", `"68,410.50"`, `"0.25"`},
		{"空数量", "BTC/USDT", `"68410.50"`, `""`},
		{"零数量", "BTC/USDT", `"68410.50"`, `"0"`},
		{"负数量", "BTC/USDT", `"68410.50"`, `"-0.25"`},
		{"零价格", "BTC/USDT", `"0"`, `"0.25"`},
		{"价格溢出", "BTC/USDT", `"92233720368547758.08"`, `"0.25"`},
		{"数量溢出", "BTC/USDT", `"68410.50"`, `"92233720368.54775808"`},
		{"未登记交易对", "ETH/USDT", `"100.00"`, `"1.00000000"`},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := handler.NewOrderHandler(nil)
			c, rec := newTestContext(http.MethodPost, "/api/v1/orders", orderPayloadBody(tc.symbol, tc.price, tc.amount), "alice")

			h.CreateOrder(c)

			if rec.Code != http.StatusBadRequest {
				t.Fatalf("%s 期望 400，实际 %d body=%s", tc.name, rec.Code, rec.Body.String())
			}
		})
	}
}

// TestAddBalanceRejectsJSONNumberAmount 验证余额测试接口同样只接受十进制字符串。
func TestAddBalanceRejectsJSONNumberAmount(t *testing.T) {
	h := handler.NewBalanceHandler(nil)
	body := `{"user_id":"alice","asset":"USDT","amount":1000}`
	c, rec := newTestContext(http.MethodPost, "/api/v1/balance/add", body, "alice")

	h.AddBalance(c)

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("JSON Number 充值金额期望 400，实际 %d body=%s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "十进制字符串") {
		t.Fatalf("错误信息必须说明需要十进制字符串，实际: %s", rec.Body.String())
	}
}

// TestAddBalanceRejectsInvalidDecimal 覆盖余额接口的精度/格式校验。
func TestAddBalanceRejectsInvalidDecimal(t *testing.T) {
	cases := []struct{ name, body string }{
		{"精度超限", `{"user_id":"alice","asset":"USDT","amount":"1.12345678901"}`},
		{"非法格式", `{"user_id":"alice","asset":"USDT","amount":"abc"}`},
		{"零金额", `{"user_id":"alice","asset":"USDT","amount":"0"}`},
		{"负金额", `{"user_id":"alice","asset":"USDT","amount":"-1"}`},
		{"未登记资产", `{"user_id":"alice","asset":"DOGE","amount":"1.0"}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := handler.NewBalanceHandler(nil)
			c, rec := newTestContext(http.MethodPost, "/api/v1/balance/add", tc.body, "alice")
			h.AddBalance(c)
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("%s 期望 400，实际 %d body=%s", tc.name, rec.Code, rec.Body.String())
			}
		})
	}
}
