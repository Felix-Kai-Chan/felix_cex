package middleware

import (
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
)

// ParseUserIDSet 把逗号/分号/空白分隔的用户标识解析为集合。
//
// 只用于解析服务端可信配置（例如 ADMIN_USER_IDS），绝不用于解析任何请求字段：
// 管理员身份必须由服务端配置决定，不能由客户端传入。
func ParseUserIDSet(raw string) map[string]struct{} {
	set := make(map[string]struct{})
	fields := strings.FieldsFunc(raw, func(r rune) bool {
		switch r {
		case ',', ';', ' ', '\t', '\n', '\r':
			return true
		default:
			return false
		}
	})
	for _, field := range fields {
		id := strings.TrimSpace(field)
		if id == "" {
			continue
		}
		set[id] = struct{}{}
	}
	return set
}

// RequireAdmin 只允许服务端显式配置的管理员 user_id 访问。
//
// 约定：
//   - 必须挂在 RequireAuth 之后：身份只来自已验签令牌的 Claims，不看路径/查询/请求体；
//   - 未配置任何管理员时一律 403（fail closed），持有普通令牌不会自动获得管理员权限；
//   - 缺少可信身份时返回 401，与普通受保护接口语义一致。
func RequireAdmin(adminIDs map[string]struct{}) gin.HandlerFunc {
	return func(c *gin.Context) {
		userID, ok := UserIDFromContext(c)
		if !ok {
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": "未认证"})
			return
		}
		if len(adminIDs) == 0 {
			c.AbortWithStatusJSON(http.StatusForbidden, gin.H{"error": "管理接口未启用：服务端未配置管理员身份"})
			return
		}
		if _, allowed := adminIDs[userID]; !allowed {
			c.AbortWithStatusJSON(http.StatusForbidden, gin.H{"error": "需要管理员权限"})
			return
		}
		c.Next()
	}
}
