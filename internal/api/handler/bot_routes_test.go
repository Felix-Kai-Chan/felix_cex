package handler_test

import (
	"testing"

	"github.com/gin-gonic/gin"
)

// TestBotRoutePatternsDoNotConflict 用与 cmd/api 完全一致的路由模式注册一遍，
// 确保 gin 的路由树不会因为新增 /limits 路由而 panic（静态子节点 + 不同方法）。
func TestBotRoutePatternsDoNotConflict(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	g := r.Group("/api/v1")
	noop := func(c *gin.Context) {}

	g.GET("/bots", noop)
	g.GET("/bots/:id", noop)
	g.POST("/bots/:id/start", noop)
	g.POST("/bots/:id/pause", noop)
	g.POST("/bots/:id/resume", noop)
	g.POST("/bots/:id/stop", noop)
	g.POST("/bot-control/stop-all", noop)
	g.POST("/bot-control/clear-halt", noop)

	g.POST("/admin/bots/:bot_id/fund", noop)
	g.GET("/admin/bots/:bot_id/limits", noop)
	g.PUT("/admin/bots/:bot_id/limits", noop)
	g.POST("/admin/bots/:bot_id/limits/reset", noop)

	if len(r.Routes()) == 0 {
		t.Fatalf("路由注册失败")
	}
}
