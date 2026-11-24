package handler_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"cex-backend/internal/api/handler"

	"github.com/gin-gonic/gin"
)

func init() {
	gin.SetMode(gin.TestMode)
}

func newConfiguredAuthHandler() *handler.AuthHandler {
	return handler.NewAuthHandler(handler.AuthConfig{
		DemoUserID:   "demo_alice",
		DemoPassword: "correct-horse",
		TokenSecret:  []byte("handler-test-secret"),
		TokenTTL:     time.Hour,
	})
}

func postLogin(t *testing.T, h *handler.AuthHandler, body string) *httptest.ResponseRecorder {
	t.Helper()
	router := gin.New()
	router.POST("/api/v1/auth/login", h.Login)

	req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	return rec
}

func TestLoginSuccessReturnsToken(t *testing.T) {
	rec := postLogin(t, newConfiguredAuthHandler(), `{"username":"demo_alice","password":"correct-horse"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("期望 200, 实际 %d body=%s", rec.Code, rec.Body.String())
	}

	var resp struct {
		Token     string `json:"token"`
		TokenType string `json:"token_type"`
		ExpiresAt string `json:"expires_at"`
		UserID    string `json:"user_id"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("解析响应失败: %v", err)
	}
	if resp.Token == "" {
		t.Fatal("token 不应为空")
	}
	if resp.TokenType != "Bearer" {
		t.Fatalf("token_type 期望 Bearer, 实际 %q", resp.TokenType)
	}
	if resp.UserID != "demo_alice" {
		t.Fatalf("user_id 期望 demo_alice, 实际 %q", resp.UserID)
	}
	if _, err := time.Parse(time.RFC3339, resp.ExpiresAt); err != nil {
		t.Fatalf("expires_at 不是 RFC3339: %q", resp.ExpiresAt)
	}
	if strings.Contains(rec.Body.String(), "correct-horse") {
		t.Fatal("响应不得回显密码")
	}
}

func TestLoginRejectsWrongPassword(t *testing.T) {
	rec := postLogin(t, newConfiguredAuthHandler(), `{"username":"demo_alice","password":"wrong"}`)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("错误密码期望 401, 实际 %d", rec.Code)
	}
}

func TestLoginRejectsWrongUsername(t *testing.T) {
	rec := postLogin(t, newConfiguredAuthHandler(), `{"username":"someone_else","password":"correct-horse"}`)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("错误用户名期望 401, 实际 %d", rec.Code)
	}
}

func TestLoginRejectsMalformedBody(t *testing.T) {
	rec := postLogin(t, newConfiguredAuthHandler(), `not-json`)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("非法格式期望 400, 实际 %d", rec.Code)
	}
}

func TestLoginFailsWhenConfigMissing(t *testing.T) {
	h := handler.NewAuthHandler(handler.AuthConfig{}) // 未配置 secret / 账户
	rec := postLogin(t, h, `{"username":"demo_alice","password":"correct-horse"}`)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("未配置认证期望 503, 实际 %d", rec.Code)
	}
}
