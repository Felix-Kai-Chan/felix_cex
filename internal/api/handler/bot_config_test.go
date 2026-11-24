package handler_test

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"cex-backend/internal/api/handler"
	"cex-backend/internal/api/middleware"
	"cex-backend/internal/api/service"
	"cex-backend/internal/bot"

	"github.com/gin-gonic/gin"
)

const botConfigTestSecret = "bot-config-test-secret"

type fakeBotConfigService struct {
	view        service.BotConfigView
	err         error
	lastBotID   string
	lastRaw     []byte
	lastOperate string
	resetCalled bool
}

func (f *fakeBotConfigService) Get(botID string) (service.BotConfigView, error) {
	f.lastBotID = botID
	if f.err != nil {
		return service.BotConfigView{}, f.err
	}
	return f.view, nil
}

func (f *fakeBotConfigService) Update(botID, operator string, raw []byte) (service.BotConfigView, error) {
	f.lastBotID = botID
	f.lastOperate = operator
	f.lastRaw = raw
	if f.err != nil {
		return service.BotConfigView{}, f.err
	}
	return f.view, nil
}

func (f *fakeBotConfigService) Reset(botID, operator string) (service.BotConfigView, error) {
	f.lastBotID = botID
	f.lastOperate = operator
	f.resetCalled = true
	if f.err != nil {
		return service.BotConfigView{}, f.err
	}
	return f.view, nil
}

func newBotConfigRouter(t *testing.T, svc handler.BotConfigManager, adminIDs string) *gin.Engine {
	t.Helper()
	gin.SetMode(gin.TestMode)
	router := gin.New()
	h := handler.NewBotConfigHandler(svc)
	admin := middleware.RequireAdmin(middleware.ParseUserIDSet(adminIDs))
	group := router.Group("/api/v1")
	group.Use(middleware.RequireAuth([]byte(botConfigTestSecret)))
	group.GET("/admin/bots/:bot_id/limits", admin, h.Get)
	group.PUT("/admin/bots/:bot_id/limits", admin, h.Update)
	group.POST("/admin/bots/:bot_id/limits/reset", admin, h.Reset)
	return router
}

func botConfigToken(t *testing.T, userID string) string {
	t.Helper()
	token, _, err := middleware.SignToken([]byte(botConfigTestSecret), userID, time.Hour, time.Now())
	if err != nil {
		t.Fatalf("签发测试令牌失败: %v", err)
	}
	return token
}

func doBotConfigRequest(t *testing.T, router *gin.Engine, method, path, token, body string) *httptest.ResponseRecorder {
	t.Helper()
	var reader *strings.Reader
	if body == "" {
		reader = strings.NewReader("")
	} else {
		reader = strings.NewReader(body)
	}
	req := httptest.NewRequest(method, path, reader)
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	return rec
}

func sampleBotConfigView() service.BotConfigView {
	return service.BotConfigView{
		BotID:     "maker",
		Role:      bot.RoleMaker,
		Limits:    bot.DefaultLimits(bot.RoleMaker),
		Defaults:  bot.DefaultLimits(bot.RoleMaker),
		UpdatedAt: time.Now(),
	}
}

func TestBotConfigHandlerRequiresAuth(t *testing.T) {
	router := newBotConfigRouter(t, &fakeBotConfigService{view: sampleBotConfigView()}, "demo_admin")
	if rec := doBotConfigRequest(t, router, http.MethodGet, "/api/v1/admin/bots/maker/limits", "", ""); rec.Code != http.StatusUnauthorized {
		t.Fatalf("未认证期望 401，实际 %d", rec.Code)
	}
}

func TestBotConfigHandlerRejectsNonAdmin(t *testing.T) {
	router := newBotConfigRouter(t, &fakeBotConfigService{view: sampleBotConfigView()}, "demo_admin")
	token := botConfigToken(t, "test_stress")

	if rec := doBotConfigRequest(t, router, http.MethodGet, "/api/v1/admin/bots/maker/limits", token, ""); rec.Code != http.StatusForbidden {
		t.Fatalf("普通用户 GET 期望 403，实际 %d", rec.Code)
	}
	if rec := doBotConfigRequest(t, router, http.MethodPut, "/api/v1/admin/bots/maker/limits", token, `{"max_active_orders":2}`); rec.Code != http.StatusForbidden {
		t.Fatalf("普通用户 PUT 期望 403，实际 %d", rec.Code)
	}
	if rec := doBotConfigRequest(t, router, http.MethodPost, "/api/v1/admin/bots/maker/limits/reset", token, ""); rec.Code != http.StatusForbidden {
		t.Fatalf("普通用户 reset 期望 403，实际 %d", rec.Code)
	}
}

func TestBotConfigHandlerRejectsEmptyAdminList(t *testing.T) {
	// 未配置管理员时 fail closed：即使是签发了合法令牌的用户也不行。
	router := newBotConfigRouter(t, &fakeBotConfigService{view: sampleBotConfigView()}, "")
	token := botConfigToken(t, "demo_admin")
	if rec := doBotConfigRequest(t, router, http.MethodGet, "/api/v1/admin/bots/maker/limits", token, ""); rec.Code != http.StatusForbidden {
		t.Fatalf("未配置管理员期望 403，实际 %d", rec.Code)
	}
}

func TestBotConfigHandlerGetSuccess(t *testing.T) {
	router := newBotConfigRouter(t, &fakeBotConfigService{view: sampleBotConfigView()}, "demo_admin")
	token := botConfigToken(t, "demo_admin")
	rec := doBotConfigRequest(t, router, http.MethodGet, "/api/v1/admin/bots/maker/limits", token, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("期望 200，实际 %d body=%s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), `"max_position_base":"2.50"`) {
		t.Fatalf("响应缺少当前参数: %s", rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), `"defaults"`) {
		t.Fatalf("响应应包含默认参数: %s", rec.Body.String())
	}
}

func TestBotConfigHandlerMapsServiceErrors(t *testing.T) {
	cases := []struct {
		err  error
		code int
	}{
		{service.ErrBotNotFound, http.StatusNotFound},
		{service.ErrBotRuntimeDisabled, http.StatusServiceUnavailable},
		{errors.New("min_buy_qty 不能大于 max_buy_qty"), http.StatusBadRequest},
	}
	for _, tc := range cases {
		router := newBotConfigRouter(t, &fakeBotConfigService{err: tc.err}, "demo_admin")
		token := botConfigToken(t, "demo_admin")
		rec := doBotConfigRequest(t, router, http.MethodGet, "/api/v1/admin/bots/maker/limits", token, "")
		if rec.Code != tc.code {
			t.Fatalf("err=%v 期望 %d，实际 %d", tc.err, tc.code, rec.Code)
		}
	}
}

func TestBotConfigHandlerUpdatePassesBodyAndOperator(t *testing.T) {
	svc := &fakeBotConfigService{view: sampleBotConfigView()}
	router := newBotConfigRouter(t, svc, "demo_admin")
	token := botConfigToken(t, "demo_admin")

	body := `{"max_active_orders":3,"min_reserve_quote":"500"}`
	rec := doBotConfigRequest(t, router, http.MethodPut, "/api/v1/admin/bots/maker/limits", token, body)
	if rec.Code != http.StatusOK {
		t.Fatalf("期望 200，实际 %d body=%s", rec.Code, rec.Body.String())
	}
	if svc.lastOperate != "demo_admin" {
		t.Fatalf("operator = %q, want demo_admin", svc.lastOperate)
	}
	if string(svc.lastRaw) != body {
		t.Fatalf("handler 改写了请求体: %s", svc.lastRaw)
	}
	if svc.lastBotID != "maker" {
		t.Fatalf("botID = %s, want maker", svc.lastBotID)
	}
}

func TestBotConfigHandlerRejectsEmptyBody(t *testing.T) {
	router := newBotConfigRouter(t, &fakeBotConfigService{view: sampleBotConfigView()}, "demo_admin")
	token := botConfigToken(t, "demo_admin")
	rec := doBotConfigRequest(t, router, http.MethodPut, "/api/v1/admin/bots/maker/limits", token, "  ")
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("空请求体期望 400，实际 %d", rec.Code)
	}
}

func TestBotConfigHandlerReset(t *testing.T) {
	svc := &fakeBotConfigService{view: sampleBotConfigView()}
	router := newBotConfigRouter(t, svc, "demo_admin")
	token := botConfigToken(t, "demo_admin")
	rec := doBotConfigRequest(t, router, http.MethodPost, "/api/v1/admin/bots/maker/limits/reset", token, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("期望 200，实际 %d", rec.Code)
	}
	if !svc.resetCalled {
		t.Fatalf("未调用 Reset")
	}
}

func TestBotConfigHandlerRuntimeDisabled(t *testing.T) {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	h := handler.NewBotConfigHandler(nil)
	router.GET("/limits", h.Get)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/limits", nil))
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("未启用期望 503，实际 %d", rec.Code)
	}
}
