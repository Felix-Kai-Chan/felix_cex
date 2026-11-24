package handler_test

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"cex-backend/internal/api/handler"
	"cex-backend/internal/api/middleware"
	"cex-backend/internal/bot"
	"cex-backend/internal/persistence"

	"github.com/gin-gonic/gin"
	gomysql "github.com/go-sql-driver/mysql"
)

const botFundTestSecret = "bot-fund-test-secret"

type fundCall struct {
	userID    string
	asset     string
	amount    persistence.Units
	requestID string
	desc      string
}

type fakeBotFunder struct {
	calls      []fundCall
	err        error
	balance    *persistence.BalanceModel
	balanceErr error
}

func (f *fakeBotFunder) AddBalanceWithRequestIDAndDesc(userID, asset string, amount persistence.Units, requestID, desc string) error {
	f.calls = append(f.calls, fundCall{userID: userID, asset: asset, amount: amount, requestID: requestID, desc: desc})
	return f.err
}

func (f *fakeBotFunder) GetBalance(userID, asset string) (*persistence.BalanceModel, error) {
	if f.balanceErr != nil {
		return nil, f.balanceErr
	}
	if f.balance != nil {
		return f.balance, nil
	}
	return &persistence.BalanceModel{UserID: userID, Asset: asset}, nil
}

func newBotFundRouter(t *testing.T, funder handler.BotFunder, adminIDs string) *gin.Engine {
	t.Helper()
	gin.SetMode(gin.TestMode)
	router := gin.New()
	h := handler.NewBotFundHandler(funder, handler.DefaultBotFundTargets())
	router.POST("/api/v1/admin/bots/:bot_id/fund",
		middleware.RequireAuth([]byte(botFundTestSecret)),
		middleware.RequireAdmin(middleware.ParseUserIDSet(adminIDs)),
		h.Fund,
	)
	return router
}

func botFundToken(t *testing.T, userID string) string {
	t.Helper()
	token, _, err := middleware.SignToken([]byte(botFundTestSecret), userID, time.Hour, time.Now())
	if err != nil {
		t.Fatalf("签发测试令牌失败: %v", err)
	}
	return token
}

func postBotFund(t *testing.T, router *gin.Engine, botID, token, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/admin/bots/"+botID+"/fund", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	return rec
}

func decodeBody(t *testing.T, rec *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var out map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("响应不是合法 JSON: %v body=%s", err, rec.Body.String())
	}
	return out
}

// 1 & 6：管理员给三个允许的 Bot 账户充值成功（同时覆盖 bot_id 与账户名两种写法）。
func TestBotFundAdminSuccessForThreeBots(t *testing.T) {
	cases := []struct {
		botID      string
		wantUserID string
	}{
		{botID: "maker", wantUserID: "bot_maker"},
		{botID: "taker-a", wantUserID: "bot_taker_a"},
		{botID: "taker-b", wantUserID: "bot_taker_b"},
		{botID: "bot_maker", wantUserID: "bot_maker"},
		{botID: "bot_taker_a", wantUserID: "bot_taker_a"},
		{botID: "bot_taker_b", wantUserID: "bot_taker_b"},
	}
	for _, tc := range cases {
		t.Run(tc.botID, func(t *testing.T) {
			funder := &fakeBotFunder{}
			router := newBotFundRouter(t, funder, "demo_admin")
			rec := postBotFund(t, router, tc.botID, botFundToken(t, "demo_admin"),
				`{"asset":"USDT","amount":"1000","request_id":"demo-001","description":"Demo funding"}`)

			if rec.Code != http.StatusOK {
				t.Fatalf("期望 200, 实际 %d body=%s", rec.Code, rec.Body.String())
			}
			if len(funder.calls) != 1 {
				t.Fatalf("期望 1 次入账调用, 实际 %d", len(funder.calls))
			}
			call := funder.calls[0]
			if call.userID != tc.wantUserID {
				t.Fatalf("目标账户 = %s, 期望 %s", call.userID, tc.wantUserID)
			}
			if call.asset != "USDT" {
				t.Fatalf("资产 = %s, 期望 USDT", call.asset)
			}
			// 1000 USDT = 1000 * 1e10 定点单位
			if call.amount != persistence.Units(10_000_000_000_000) {
				t.Fatalf("金额定点单位 = %d, 期望 %d", call.amount, int64(10_000_000_000_000))
			}
			if call.requestID != "botfund:"+tc.wantUserID+":demo-001" {
				t.Fatalf("EventID 请求标识 = %s", call.requestID)
			}
			if !strings.Contains(call.desc, "bot demo funding") || !strings.Contains(call.desc, "operator=demo_admin") {
				t.Fatalf("Ledger 描述缺少可审计信息: %s", call.desc)
			}
			if !strings.Contains(call.desc, "note=Demo funding") {
				t.Fatalf("Ledger 描述缺少备注: %s", call.desc)
			}

			body := decodeBody(t, rec)
			if body["status"] != "funded" {
				t.Fatalf("status = %v", body["status"])
			}
			if body["bot_id"] != tc.botID || body["user_id"] != tc.wantUserID {
				t.Fatalf("响应 bot_id/user_id 不符: %v", body)
			}
			if body["asset"] != "USDT" || body["amount"] != "1000" {
				t.Fatalf("响应 asset/amount 不符: %v", body)
			}
			if body["request_id"] != "demo-001" {
				t.Fatalf("响应 request_id 不符: %v", body["request_id"])
			}
			if body["event_id"] != "deposit:botfund:"+tc.wantUserID+":demo-001" {
				t.Fatalf("响应 event_id 不符: %v", body["event_id"])
			}
			if _, ok := body["balance"]; !ok {
				t.Fatalf("响应缺少 balance 字段: %v", body)
			}
		})
	}
}

// 2：普通演示用户不能给 Bot 账户充值。
func TestBotFundRejectsOrdinaryUser(t *testing.T) {
	funder := &fakeBotFunder{}
	router := newBotFundRouter(t, funder, "demo_admin")
	rec := postBotFund(t, router, "maker", botFundToken(t, "test_stress"),
		`{"asset":"USDT","amount":"1000","request_id":"demo-002"}`)

	if rec.Code != http.StatusForbidden {
		t.Fatalf("期望 403, 实际 %d body=%s", rec.Code, rec.Body.String())
	}
	if len(funder.calls) != 0 {
		t.Fatalf("普通用户不得触发入账，实际调用 %d 次", len(funder.calls))
	}
}

// 3：未配置管理员时充值默认关闭。
func TestBotFundDisabledWhenAdminNotConfigured(t *testing.T) {
	funder := &fakeBotFunder{}
	router := newBotFundRouter(t, funder, "")
	rec := postBotFund(t, router, "maker", botFundToken(t, "test_stress"),
		`{"asset":"USDT","amount":"1000","request_id":"demo-003"}`)

	if rec.Code != http.StatusForbidden {
		t.Fatalf("期望 403（默认关闭）, 实际 %d body=%s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "未启用") {
		t.Fatalf("错误信息应说明管理接口未启用: %s", rec.Body.String())
	}
	if len(funder.calls) != 0 {
		t.Fatalf("未配置管理员时不得入账，实际调用 %d 次", len(funder.calls))
	}
}

// 4：无 Token 请求被拒绝。
func TestBotFundRejectsMissingToken(t *testing.T) {
	funder := &fakeBotFunder{}
	router := newBotFundRouter(t, funder, "demo_admin")
	rec := postBotFund(t, router, "maker", "",
		`{"asset":"USDT","amount":"1000","request_id":"demo-004"}`)

	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("期望 401, 实际 %d body=%s", rec.Code, rec.Body.String())
	}
	if len(funder.calls) != 0 {
		t.Fatalf("无令牌不得入账")
	}
}

// 5：不能给任意账户充值（非法 bot_id / 请求体 user_id 越权都无效）。
func TestBotFundCannotTargetArbitraryAccount(t *testing.T) {
	arbitrary := []string{"test_stress", "demo_user", "attacker", "BOT_MAKER", "maker/../bot_maker"}
	for _, botID := range arbitrary {
		t.Run(botID, func(t *testing.T) {
			funder := &fakeBotFunder{}
			router := newBotFundRouter(t, funder, "demo_admin")
			rec := postBotFund(t, router, botID, botFundToken(t, "demo_admin"),
				`{"asset":"USDT","amount":"1000","request_id":"demo-005"}`)
			if rec.Code != http.StatusNotFound {
				t.Fatalf("期望 404, 实际 %d body=%s", rec.Code, rec.Body.String())
			}
			if len(funder.calls) != 0 {
				t.Fatalf("非法目标不得入账")
			}
		})
	}

	// 请求体里塞 user_id 必须被彻底忽略，目标账户仍由白名单决定。
	funder := &fakeBotFunder{}
	router := newBotFundRouter(t, funder, "demo_admin")
	rec := postBotFund(t, router, "maker", botFundToken(t, "demo_admin"),
		`{"user_id":"attacker","asset":"USDT","amount":"1000","request_id":"demo-006"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("期望 200（忽略多余字段）, 实际 %d body=%s", rec.Code, rec.Body.String())
	}
	if funder.calls[0].userID != "bot_maker" {
		t.Fatalf("请求体 user_id 不得影响目标账户，实际 %s", funder.calls[0].userID)
	}
}

// 7：Bot 白名单只包含三个固定账户；被改名的 Bot 不会进入白名单。
func TestBotFundTargetsWhitelist(t *testing.T) {
	defaults := handler.DefaultBotFundTargets()
	want := map[string]string{
		"maker":       "bot_maker",
		"taker-a":     "bot_taker_a",
		"taker-b":     "bot_taker_b",
		"bot_maker":   "bot_maker",
		"bot_taker_a": "bot_taker_a",
		"bot_taker_b": "bot_taker_b",
	}
	if len(defaults) != len(want) {
		t.Fatalf("白名单条目数 = %d, 期望 %d（%v）", len(defaults), len(want), defaults)
	}
	for k, v := range want {
		if defaults[k] != v {
			t.Fatalf("白名单 %q = %q, 期望 %q", k, defaults[k], v)
		}
	}

	// Bot 身份被环境变量改成白名单外的账户时，该 Bot 的充值入口必须消失（fail closed）。
	overridden := handler.BotFundTargets([]bot.Config{
		{ID: "maker", UserID: "test_stress"},
		{ID: "taker-a", UserID: "bot_taker_a"},
	})
	if _, ok := overridden["maker"]; ok {
		t.Fatalf("改名后的 Bot 不得保留充值入口: %v", overridden)
	}
	if _, ok := overridden["test_stress"]; ok {
		t.Fatalf("白名单外的账户不得成为充值目标: %v", overridden)
	}
	if overridden["taker-a"] != "bot_taker_a" {
		t.Fatalf("未改名的 Bot 应保留充值入口: %v", overridden)
	}
}

// 8 & 9：BTC / USDT 精度按 money 包的定点单位处理。
func TestBotFundAmountPrecision(t *testing.T) {
	cases := []struct {
		name       string
		asset      string
		amount     string
		wantUnits  int64
		wantFormat string
	}{
		{name: "BTC 1", asset: "BTC", amount: "1", wantUnits: 100_000_000, wantFormat: "1"},
		{name: "BTC 最小单位", asset: "BTC", amount: "0.00000001", wantUnits: 1, wantFormat: "0.00000001"},
		{name: "USDT 1", asset: "USDT", amount: "1", wantUnits: 10_000_000_000, wantFormat: "1"},
		{name: "USDT 最小单位", asset: "USDT", amount: "0.0000000001", wantUnits: 1, wantFormat: "0.0000000001"},
		{name: "小写资产代号", asset: "btc", amount: "2", wantUnits: 200_000_000, wantFormat: "2"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			funder := &fakeBotFunder{}
			router := newBotFundRouter(t, funder, "demo_admin")
			body := `{"asset":"` + tc.asset + `","amount":"` + tc.amount + `","request_id":"precision-001"}`
			rec := postBotFund(t, router, "maker", botFundToken(t, "demo_admin"), body)
			if rec.Code != http.StatusOK {
				t.Fatalf("期望 200, 实际 %d body=%s", rec.Code, rec.Body.String())
			}
			if funder.calls[0].amount != persistence.Units(tc.wantUnits) {
				t.Fatalf("定点单位 = %d, 期望 %d", funder.calls[0].amount, tc.wantUnits)
			}
			if funder.calls[0].asset != strings.ToUpper(tc.asset) {
				t.Fatalf("资产应统一为大写, 实际 %s", funder.calls[0].asset)
			}
			resp := decodeBody(t, rec)
			if resp["amount"] != tc.wantFormat {
				t.Fatalf("响应 amount = %v, 期望 %s", resp["amount"], tc.wantFormat)
			}
		})
	}
}

// 10：零值、负数、超精度、溢出、JSON Number 与非法资产都必须拒绝。
func TestBotFundRejectsInvalidAmountAndAsset(t *testing.T) {
	cases := []struct {
		name string
		body string
	}{
		{name: "零值", body: `{"asset":"USDT","amount":"0","request_id":"bad-001"}`},
		{name: "负值", body: `{"asset":"USDT","amount":"-1","request_id":"bad-002"}`},
		{name: "BTC 超精度", body: `{"asset":"BTC","amount":"0.000000001","request_id":"bad-003"}`},
		{name: "USDT 超精度", body: `{"asset":"USDT","amount":"0.00000000001","request_id":"bad-004"}`},
		{name: "USDT 溢出", body: `{"asset":"USDT","amount":"9223372036854775808","request_id":"bad-005"}`},
		{name: "BTC 溢出", body: `{"asset":"BTC","amount":"92233720368.54775808","request_id":"bad-006"}`},
		{name: "JSON Number", body: `{"asset":"USDT","amount":1000,"request_id":"bad-007"}`},
		{name: "科学计数法", body: `{"asset":"USDT","amount":"1e3","request_id":"bad-008"}`},
		{name: "缺少金额", body: `{"asset":"USDT","request_id":"bad-009"}`},
		{name: "非法资产", body: `{"asset":"DOGE","amount":"1","request_id":"bad-010"}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			funder := &fakeBotFunder{}
			router := newBotFundRouter(t, funder, "demo_admin")
			rec := postBotFund(t, router, "maker", botFundToken(t, "demo_admin"), tc.body)
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("期望 400, 实际 %d body=%s", rec.Code, rec.Body.String())
			}
			if len(funder.calls) != 0 {
				t.Fatalf("非法请求不得触发入账")
			}
		})
	}
}

// request_id / description 的边界校验。
func TestBotFundRequestIDAndDescriptionValidation(t *testing.T) {
	longID := strings.Repeat("a", 129)
	longDesc := strings.Repeat("备", 65)
	cases := []struct {
		name string
		body string
	}{
		{name: "缺少 request_id", body: `{"asset":"USDT","amount":"1"}`},
		{name: "request_id 过长", body: `{"asset":"USDT","amount":"1","request_id":"` + longID + `"}`},
		{name: "request_id 非法字符", body: `{"asset":"USDT","amount":"1","request_id":"a b"}`},
		{name: "description 过长", body: `{"asset":"USDT","amount":"1","request_id":"ok-1","description":"` + longDesc + `"}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			funder := &fakeBotFunder{}
			router := newBotFundRouter(t, funder, "demo_admin")
			rec := postBotFund(t, router, "maker", botFundToken(t, "demo_admin"), tc.body)
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("期望 400, 实际 %d body=%s", rec.Code, rec.Body.String())
			}
			if len(funder.calls) != 0 {
				t.Fatalf("非法请求不得触发入账")
			}
		})
	}
}

// 11 & 并发重复：唯一索引冲突必须返回 409，而不是误报成功。
func TestBotFundDuplicateRequestReturnsConflict(t *testing.T) {
	funder := &fakeBotFunder{err: &gomysql.MySQLError{Number: 1062, Message: "Duplicate entry"}}
	router := newBotFundRouter(t, funder, "demo_admin")
	rec := postBotFund(t, router, "maker", botFundToken(t, "demo_admin"),
		`{"asset":"USDT","amount":"1000","request_id":"dup-001"}`)

	if rec.Code != http.StatusConflict {
		t.Fatalf("期望 409, 实际 %d body=%s", rec.Code, rec.Body.String())
	}
	body := decodeBody(t, rec)
	if body["status"] != "duplicate" {
		t.Fatalf("status = %v, 期望 duplicate", body["status"])
	}
	if body["request_id"] != "dup-001" || body["bot_id"] != "maker" {
		t.Fatalf("响应应回显 bot_id/request_id: %v", body)
	}
}

// 13：数据库错误返回 500，且不泄露内部错误细节。
func TestBotFundStorageFailureReturns500(t *testing.T) {
	funder := &fakeBotFunder{err: errors.New("Error 1146: table 'cex.balances' doesn't exist; dsn=root:secret@tcp")}
	router := newBotFundRouter(t, funder, "demo_admin")
	rec := postBotFund(t, router, "maker", botFundToken(t, "demo_admin"),
		`{"asset":"USDT","amount":"1000","request_id":"err-001"}`)

	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("期望 500, 实际 %d body=%s", rec.Code, rec.Body.String())
	}
	bodyText := rec.Body.String()
	for _, leaked := range []string{"1146", "dsn", "secret", "balances"} {
		if strings.Contains(bodyText, leaked) {
			t.Fatalf("响应泄露内部错误细节 %q: %s", leaked, bodyText)
		}
	}
	resp := decodeBody(t, rec)
	if resp["status"] != "failed" {
		t.Fatalf("status = %v, 期望 failed", resp["status"])
	}
}

// 充值已成功、余额回读失败时仍返回 200，只是省略 balance。
func TestBotFundBalanceReadFailureStillReportsSuccess(t *testing.T) {
	funder := &fakeBotFunder{balanceErr: errors.New("read failed")}
	router := newBotFundRouter(t, funder, "demo_admin")
	rec := postBotFund(t, router, "maker", botFundToken(t, "demo_admin"),
		`{"asset":"BTC","amount":"0.5","request_id":"ok-002"}`)

	if rec.Code != http.StatusOK {
		t.Fatalf("期望 200, 实际 %d body=%s", rec.Code, rec.Body.String())
	}
	body := decodeBody(t, rec)
	if _, ok := body["balance"]; ok {
		t.Fatalf("回读失败时不应返回 balance: %v", body)
	}
	if body["status"] != "funded" || body["amount"] != "0.5" {
		t.Fatalf("响应不完整: %v", body)
	}
}

// 已入账成功时，响应中的余额是充值后的真实值。
func TestBotFundReturnsPostFundingBalance(t *testing.T) {
	funder := &fakeBotFunder{balance: &persistence.BalanceModel{
		UserID:    "bot_maker",
		Asset:     "USDT",
		Available: persistence.Units(1_000_000_000_000),
		Frozen:    0,
		Total:     persistence.Units(1_000_000_000_000),
	}}
	router := newBotFundRouter(t, funder, "demo_admin")
	rec := postBotFund(t, router, "maker", botFundToken(t, "demo_admin"),
		`{"asset":"USDT","amount":"100","request_id":"ok-003"}`)

	if rec.Code != http.StatusOK {
		t.Fatalf("期望 200, 实际 %d body=%s", rec.Code, rec.Body.String())
	}
	body := decodeBody(t, rec)
	balance, ok := body["balance"].(map[string]any)
	if !ok {
		t.Fatalf("缺少 balance: %v", body)
	}
	if balance["available"] != "100" || balance["total"] != "100" || balance["frozen"] != "0" {
		t.Fatalf("余额格式化不符: %v", balance)
	}
}

// Handler 未注入资金能力时必须返回 503，不能静默成功。
func TestBotFundHandlerWithoutFunderReturns503(t *testing.T) {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	h := handler.NewBotFundHandler(nil, handler.DefaultBotFundTargets())
	router.POST("/api/v1/admin/bots/:bot_id/fund",
		middleware.RequireAuth([]byte(botFundTestSecret)),
		middleware.RequireAdmin(middleware.ParseUserIDSet("demo_admin")),
		h.Fund,
	)
	rec := postBotFund(t, router, "maker", botFundToken(t, "demo_admin"),
		`{"asset":"USDT","amount":"1","request_id":"ok-004"}`)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("期望 503, 实际 %d body=%s", rec.Code, rec.Body.String())
	}
}
