package middleware

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
)

var testSecret = []byte("unit-test-secret-not-for-production")

func init() {
	gin.SetMode(gin.TestMode)
}

func runRequireAuth(t *testing.T, secret []byte, authHeader string) (int, string) {
	t.Helper()

	var ctxUser string
	router := gin.New()
	router.GET("/protected", RequireAuth(secret), func(c *gin.Context) {
		if user, ok := UserIDFromContext(c); ok {
			ctxUser = user
		}
		c.Status(http.StatusOK)
	})

	req := httptest.NewRequest(http.MethodGet, "/protected", nil)
	if authHeader != "" {
		req.Header.Set("Authorization", authHeader)
	}
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	return rec.Code, ctxUser
}

func TestSignAndVerifyRoundTrip(t *testing.T) {
	now := time.Now()
	token, expiresAt, err := SignToken(testSecret, "alice", time.Hour, now)
	if err != nil {
		t.Fatalf("SignToken: %v", err)
	}
	if token == "" {
		t.Fatal("token 不应为空")
	}
	if !expiresAt.After(now) {
		t.Fatalf("expires_at 应晚于签发时间: %v", expiresAt)
	}

	claims, err := VerifyToken(testSecret, token, now)
	if err != nil {
		t.Fatalf("VerifyToken: %v", err)
	}
	if claims.UserID != "alice" {
		t.Fatalf("uid 期望 alice, 实际 %q", claims.UserID)
	}
}

func TestSignTokenRejectsEmptySecret(t *testing.T) {
	if _, _, err := SignToken(nil, "alice", time.Hour, time.Now()); err == nil {
		t.Fatal("空密钥应拒绝签发")
	}
}

func TestRequireAuthAllowsValidToken(t *testing.T) {
	token, _, err := SignToken(testSecret, "alice", time.Hour, time.Now())
	if err != nil {
		t.Fatalf("SignToken: %v", err)
	}

	code, user := runRequireAuth(t, testSecret, "Bearer "+token)
	if code != http.StatusOK {
		t.Fatalf("期望 200, 实际 %d", code)
	}
	if user != "alice" {
		t.Fatalf("上下文用户期望 alice, 实际 %q", user)
	}
}

func TestRequireAuthRejectsMissingToken(t *testing.T) {
	code, _ := runRequireAuth(t, testSecret, "")
	if code != http.StatusUnauthorized {
		t.Fatalf("缺少令牌期望 401, 实际 %d", code)
	}
}

func TestRequireAuthRejectsInvalidSignature(t *testing.T) {
	token, _, err := SignToken(testSecret, "alice", time.Hour, time.Now())
	if err != nil {
		t.Fatalf("SignToken: %v", err)
	}
	// 篡改签名（最后一个字符替换）。
	tampered := token[:len(token)-1] + "x"

	code, _ := runRequireAuth(t, testSecret, "Bearer "+tampered)
	if code != http.StatusUnauthorized {
		t.Fatalf("无效签名期望 401, 实际 %d", code)
	}
}

func TestRequireAuthRejectsTokenSignedWithDifferentSecret(t *testing.T) {
	token, _, err := SignToken([]byte("another-secret"), "alice", time.Hour, time.Now())
	if err != nil {
		t.Fatalf("SignToken: %v", err)
	}

	code, _ := runRequireAuth(t, testSecret, "Bearer "+token)
	if code != http.StatusUnauthorized {
		t.Fatalf("跨密钥令牌期望 401, 实际 %d", code)
	}
}

func TestRequireAuthRejectsExpiredToken(t *testing.T) {
	// 签发时间在 2 分钟前、有效期 1 分钟 → 已过期。
	past := time.Now().Add(-2 * time.Minute)
	token, _, err := SignToken(testSecret, "alice", time.Minute, past)
	if err != nil {
		t.Fatalf("SignToken: %v", err)
	}

	code, _ := runRequireAuth(t, testSecret, "Bearer "+token)
	if code != http.StatusUnauthorized {
		t.Fatalf("过期令牌期望 401, 实际 %d", code)
	}
}

func TestRequireAuthFailsClosedWhenSecretMissing(t *testing.T) {
	token, _, err := SignToken(testSecret, "alice", time.Hour, time.Now())
	if err != nil {
		t.Fatalf("SignToken: %v", err)
	}

	code, _ := runRequireAuth(t, nil, "Bearer "+token)
	if code != http.StatusUnauthorized {
		t.Fatalf("缺少密钥期望 401（fail closed）, 实际 %d", code)
	}
}

func TestBearerTokenParsing(t *testing.T) {
	cases := []struct {
		header string
		ok     bool
	}{
		{"Bearer abc", true},
		{"bearer abc", true},
		{"BEARER abc", true},
		{"Basic abc", false},
		{"Bearer ", false},
		{"", false},
	}
	for _, tc := range cases {
		_, ok := bearerToken(tc.header)
		if ok != tc.ok {
			t.Fatalf("header=%q 期望 ok=%v 实际 %v", tc.header, tc.ok, ok)
		}
	}
}
