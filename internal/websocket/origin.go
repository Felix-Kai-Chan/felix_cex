package websocket

import (
	"net/http"
	"strings"
)

// EnvAllowedOrigins 是允许建立交易 WebSocket 的 Origin 白名单环境变量（逗号分隔）。
const EnvAllowedOrigins = "WS_ALLOWED_ORIGINS"

// DevDefaultOrigins 是未显式配置时默认允许的本地开发地址（Vite dev server）。
var DevDefaultOrigins = []string{
	"http://localhost:5173",
	"http://127.0.0.1:5173",
}

// ParseAllowedOrigins 解析逗号分隔的 Origin 白名单。
//
// 未配置（空字符串或全是空白）时返回本地开发默认值，绝不返回"允许任意来源"的语义；
// 已配置时只信任显式列出的来源。
func ParseAllowedOrigins(raw string) []string {
	parts := strings.Split(raw, ",")
	origins := make([]string, 0, len(parts))
	seen := make(map[string]struct{}, len(parts))
	for _, part := range parts {
		normalized := normalizeOrigin(part)
		if normalized == "" {
			continue
		}
		if _, ok := seen[normalized]; ok {
			continue
		}
		seen[normalized] = struct{}{}
		origins = append(origins, normalized)
	}
	if len(origins) == 0 {
		return append([]string(nil), DevDefaultOrigins...)
	}
	return origins
}

// NewOriginChecker 基于白名单返回 gorilla/websocket 的 CheckOrigin 实现。
//
// 规则：
//   - 无 Origin 头（非浏览器客户端，如 curl / 服务端 SDK）放行，身份仍由 Token 决定；
//   - 有 Origin 时必须在白名单内，否则拒绝；
//   - 白名单为空表示拒绝所有带 Origin 的跨站连接（fail closed）。
//
// 注意：Origin 校验不替代 Token 身份认证，两者必须同时成立。
func NewOriginChecker(allowed []string) func(*http.Request) bool {
	set := make(map[string]struct{}, len(allowed))
	for _, origin := range allowed {
		if normalized := normalizeOrigin(origin); normalized != "" {
			set[normalized] = struct{}{}
		}
	}

	return func(r *http.Request) bool {
		origin := ""
		if r != nil {
			origin = r.Header.Get("Origin")
		}
		normalized := normalizeOrigin(origin)
		if normalized == "" {
			// 无 Origin 头：非浏览器场景，交给 Token 认证负责。
			return true
		}
		_, ok := set[normalized]
		return ok
	}
}

// normalizeOrigin 归一化 Origin：去掉首尾空白与末尾斜杠并转小写。
func normalizeOrigin(origin string) string {
	normalized := strings.ToLower(strings.TrimSpace(origin))
	normalized = strings.TrimRight(normalized, "/")
	return normalized
}
