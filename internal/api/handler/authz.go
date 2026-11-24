package handler

import (
	"net/http"
	"strings"

	"cex-backend/internal/api/middleware"

	"github.com/gin-gonic/gin"
)

// requireSelfUser 以令牌中的 user_id 为唯一可信身份。
// provided 是历史路由中可能出现的 user_id（path/query/body）：
//   - 为空时直接使用令牌身份；
//   - 与令牌身份不一致时返回 403，禁止越权访问其他用户数据。
//
// 返回 ok=false 表示已写入错误响应，调用方应立即 return。
func requireSelfUser(c *gin.Context, provided string) (string, bool) {
	userID, ok := middleware.UserIDFromContext(c)
	if !ok {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "未认证"})
		return "", false
	}
	if p := strings.TrimSpace(provided); p != "" && p != userID {
		c.JSON(http.StatusForbidden, gin.H{"error": "无权访问其他用户数据"})
		return "", false
	}
	return userID, true
}
