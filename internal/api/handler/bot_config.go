package handler

import (
	"errors"
	"io"
	"net/http"
	"strings"

	"cex-backend/internal/api/middleware"
	"cex-backend/internal/api/service"

	"github.com/gin-gonic/gin"
)

// botConfigBodyLimit 是参数请求体上限。参数是小 JSON，超过即视为异常请求。
const botConfigBodyLimit = 32 << 10

// BotConfigManager 是 Handler 依赖的参数管理能力（便于测试替换）。
type BotConfigManager interface {
	Get(botID string) (service.BotConfigView, error)
	Update(botID, operator string, raw []byte) (service.BotConfigView, error)
	Reset(botID, operator string) (service.BotConfigView, error)
}

// BotConfigHandler 提供管理端的 Bot 交易参数读取、更新与恢复默认。
//
// 权限模型：由 middleware.RequireAuth + middleware.RequireAdmin 共同保护，
// 只有服务端配置的管理员可以访问；Bot 身份只能来自 URL 中的 bot_id，且必须
// 命中运行时允许列表，因此无法通过参数越权修改其他账户。
type BotConfigHandler struct {
	service BotConfigManager
}

// NewBotConfigHandler 构造参数管理 Handler。service 为 nil 时接口返回 503。
func NewBotConfigHandler(svc BotConfigManager) *BotConfigHandler {
	return &BotConfigHandler{service: svc}
}

// Get 处理 GET /api/v1/admin/bots/:bot_id/limits。
func (h *BotConfigHandler) Get(c *gin.Context) {
	if h.service == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "Bot 参数管理未启用"})
		return
	}
	botID, ok := botIDParam(c)
	if !ok {
		return
	}
	view, err := h.service.Get(botID)
	if err != nil {
		writeBotConfigError(c, err)
		return
	}
	c.JSON(http.StatusOK, view)
}

// Update 处理 PUT /api/v1/admin/bots/:bot_id/limits。
//
// 请求体是参数补丁（只写需要修改的字段）。校验失败返回 400 且不落库、
// 不热更新；持久化失败返回 500 且运行时不生效。
func (h *BotConfigHandler) Update(c *gin.Context) {
	if h.service == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "Bot 参数管理未启用"})
		return
	}
	botID, ok := botIDParam(c)
	if !ok {
		return
	}
	operator, ok := middleware.UserIDFromContext(c)
	if !ok {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "未认证"})
		return
	}
	raw, err := io.ReadAll(io.LimitReader(c.Request.Body, botConfigBodyLimit))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "读取请求体失败"})
		return
	}
	if len(strings.TrimSpace(string(raw))) == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请求体不能为空"})
		return
	}
	view, err := h.service.Update(botID, operator, raw)
	if err != nil {
		writeBotConfigError(c, err)
		return
	}
	c.JSON(http.StatusOK, view)
}

// Reset 处理 POST /api/v1/admin/bots/:bot_id/limits/reset。
func (h *BotConfigHandler) Reset(c *gin.Context) {
	if h.service == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "Bot 参数管理未启用"})
		return
	}
	botID, ok := botIDParam(c)
	if !ok {
		return
	}
	operator, ok := middleware.UserIDFromContext(c)
	if !ok {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "未认证"})
		return
	}
	view, err := h.service.Reset(botID, operator)
	if err != nil {
		writeBotConfigError(c, err)
		return
	}
	c.JSON(http.StatusOK, view)
}

func botIDParam(c *gin.Context) (string, bool) {
	botID := strings.TrimSpace(c.Param("bot_id"))
	if botID == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "bot_id 不能为空"})
		return "", false
	}
	return botID, true
}

// writeBotConfigError 把服务层错误映射为 HTTP 状态码。
// 业务语义（Bot 不存在 / 运行时未启用）与参数校验失败严格区分，便于前端提示。
func writeBotConfigError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, service.ErrBotNotFound):
		c.JSON(http.StatusNotFound, gin.H{"error": err.Error()})
	case errors.Is(err, service.ErrBotRuntimeDisabled):
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": err.Error()})
	default:
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
	}
}
