package middleware_test

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"cex-backend/internal/api/middleware"

	"github.com/gin-gonic/gin"
)

func init() {
	gin.SetMode(gin.TestMode)
}

func TestParseUserIDSet(t *testing.T) {
	cases := []struct {
		name string
		raw  string
		want []string
	}{
		{name: "空字符串", raw: "", want: nil},
		{name: "只有分隔符", raw: " , ; \t\n", want: nil},
		{name: "逗号分隔", raw: "admin_a,admin_b", want: []string{"admin_a", "admin_b"}},
		{name: "混合分隔与空白", raw: " admin_a ;\tadmin_b \n admin_c ", want: []string{"admin_a", "admin_b", "admin_c"}},
		{name: "重复项去重", raw: "admin_a,admin_a", want: []string{"admin_a"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := middleware.ParseUserIDSet(tc.raw)
			if len(got) != len(tc.want) {
				t.Fatalf("集合大小 = %d, 期望 %d（%v）", len(got), len(tc.want), got)
			}
			for _, id := range tc.want {
				if _, ok := got[id]; !ok {
					t.Fatalf("集合缺少 %q：%v", id, got)
				}
			}
		})
	}
}

// newAdminRouter 构造「RequireAuth → RequireAdmin」链路，模拟真实路由挂载顺序。
func newAdminRouter(secret []byte, adminIDs map[string]struct{}) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.GET("/admin", middleware.RequireAuth(secret), middleware.RequireAdmin(adminIDs), func(c *gin.Context) {
		userID, _ := middleware.UserIDFromContext(c)
		c.JSON(http.StatusOK, gin.H{"user_id": userID})
	})
	return r
}

func mintToken(t *testing.T, secret []byte, userID string) string {
	t.Helper()
	token, _, err := middleware.SignToken(secret, userID, time.Hour, time.Now())
	if err != nil {
		t.Fatalf("签发测试令牌失败: %v", err)
	}
	return token
}

func TestRequireAdminAllowsConfiguredAdmin(t *testing.T) {
	secret := []byte("admin-test-secret")
	adminIDs := middleware.ParseUserIDSet("demo_admin")
	r := newAdminRouter(secret, adminIDs)

	req := httptest.NewRequest(http.MethodGet, "/admin", nil)
	req.Header.Set("Authorization", "Bearer "+mintToken(t, secret, "demo_admin"))
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("期望 200, 实际 %d body=%s", rec.Code, rec.Body.String())
	}
}

func TestRequireAdminRejectsOrdinaryUser(t *testing.T) {
	secret := []byte("admin-test-secret")
	r := newAdminRouter(secret, middleware.ParseUserIDSet("demo_admin"))

	req := httptest.NewRequest(http.MethodGet, "/admin", nil)
	req.Header.Set("Authorization", "Bearer "+mintToken(t, secret, "test_stress"))
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)

	if rec.Code != http.StatusForbidden {
		t.Fatalf("期望 403, 实际 %d body=%s", rec.Code, rec.Body.String())
	}
}

func TestRequireAdminDisabledWhenNotConfigured(t *testing.T) {
	secret := []byte("admin-test-secret")
	r := newAdminRouter(secret, middleware.ParseUserIDSet(""))

	req := httptest.NewRequest(http.MethodGet, "/admin", nil)
	req.Header.Set("Authorization", "Bearer "+mintToken(t, secret, "test_stress"))
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)

	if rec.Code != http.StatusForbidden {
		t.Fatalf("未配置管理员时期望 403（fail closed）, 实际 %d body=%s", rec.Code, rec.Body.String())
	}
}

func TestRequireAdminRejectsMissingToken(t *testing.T) {
	secret := []byte("admin-test-secret")
	r := newAdminRouter(secret, middleware.ParseUserIDSet("demo_admin"))

	req := httptest.NewRequest(http.MethodGet, "/admin", nil)
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)

	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("无令牌期望 401, 实际 %d body=%s", rec.Code, rec.Body.String())
	}
}

func TestRequireAdminRejectsForgedToken(t *testing.T) {
	secret := []byte("admin-test-secret")
	r := newAdminRouter(secret, middleware.ParseUserIDSet("demo_admin"))

	// 用另一把密钥签发的令牌不能冒充管理员。
	forged := mintToken(t, []byte("other-secret"), "demo_admin")
	req := httptest.NewRequest(http.MethodGet, "/admin", nil)
	req.Header.Set("Authorization", "Bearer "+forged)
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)

	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("伪造令牌期望 401, 实际 %d body=%s", rec.Code, rec.Body.String())
	}
}

func TestRequireAdminWithoutAuthMiddlewareReturns401(t *testing.T) {
	// 单独挂 RequireAdmin（无 RequireAuth）时，缺少可信身份必须是 401，不能放行。
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.GET("/admin", middleware.RequireAdmin(middleware.ParseUserIDSet("demo_admin")), func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"ok": true})
	})

	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/admin", nil))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("期望 401, 实际 %d body=%s", rec.Code, rec.Body.String())
	}
}
