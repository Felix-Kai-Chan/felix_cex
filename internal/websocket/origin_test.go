package websocket

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func newRequestWithOrigin(origin string) *http.Request {
	req := httptest.NewRequest(http.MethodGet, "/ws", nil)
	if origin != "" {
		req.Header.Set("Origin", origin)
	}
	return req
}

func TestParseAllowedOriginsFallsBackToDevDefaults(t *testing.T) {
	origins := ParseAllowedOrigins("")
	if len(origins) == 0 {
		t.Fatal("未配置时应返回本地开发默认白名单，而不是空集合")
	}
	checker := NewOriginChecker(origins)
	if !checker(newRequestWithOrigin("http://localhost:5173")) {
		t.Fatal("应允许 Vite 开发地址")
	}
	if checker(newRequestWithOrigin("http://evil.example.com")) {
		t.Fatal("不得允许任意来源")
	}
}

func TestParseAllowedOriginsNormalizesAndDedupes(t *testing.T) {
	origins := ParseAllowedOrigins(" https://cex.example.com/ , HTTPS://CEX.example.com, https://admin.example.com ")
	if len(origins) != 2 {
		t.Fatalf("期望归一化去重为 2 项, 实际 %v", origins)
	}
	if origins[0] != "https://cex.example.com" {
		t.Fatalf("归一化结果不符: %v", origins[0])
	}
}

func TestOriginChecker(t *testing.T) {
	checker := NewOriginChecker([]string{"https://cex.example.com"})

	cases := []struct {
		name   string
		origin string
		want   bool
	}{
		{"allowlisted", "https://cex.example.com", true},
		{"allowlisted-with-slash", "https://cex.example.com/", true},
		{"allowlisted-uppercase", "HTTPS://CEX.EXAMPLE.COM", true},
		{"other-origin", "https://evil.example.com", false},
		{"scheme-mismatch", "http://cex.example.com", false},
		{"empty-origin-non-browser", "", true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := checker(newRequestWithOrigin(tc.origin)); got != tc.want {
				t.Fatalf("origin=%q 期望 %v 实际 %v", tc.origin, tc.want, got)
			}
		})
	}
}

func TestOriginCheckerWithoutAllowlistDeniesBrowserOrigins(t *testing.T) {
	checker := NewOriginChecker(nil)
	if checker(newRequestWithOrigin("http://localhost:5173")) {
		t.Fatal("空白名单必须 fail closed，不得放行带 Origin 的连接")
	}
	if !checker(newRequestWithOrigin("")) {
		t.Fatal("无 Origin 头的非浏览器客户端应放行（仍由 Token 认证把关）")
	}
}

func TestOriginCheckerHandlesNilRequest(t *testing.T) {
	checker := NewOriginChecker(nil)
	if !checker(nil) {
		t.Fatal("nil 请求不应 panic，且视为无 Origin")
	}
}
