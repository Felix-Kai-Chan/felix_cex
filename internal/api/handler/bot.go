package handler

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"cex-backend/internal/bot"

	"github.com/gin-gonic/gin"
)

// BotHandler 暴露三个交易 Bot 的真实运行状态与控制入口。
// 所有操作都作用在后端真实的 Bot 实例上，前端刷新后可通过 GET /api/v1/bots 恢复状态。
type BotHandler struct {
	manager *bot.Manager
}

// NewBotHandler 构造 Bot 控制台 Handler。manager 为 nil 时接口返回 503。
func NewBotHandler(manager *bot.Manager) *BotHandler {
	return &BotHandler{manager: manager}
}

// List 返回全部 Bot 快照与全局紧急停止状态。
func (h *BotHandler) List(c *gin.Context) {
	if h.manager == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "Bot 运行时未启用"})
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"halted": h.manager.Halted(),
		"bots":   h.manager.List(),
	})
}

// Get 返回单个 Bot 快照。
func (h *BotHandler) Get(c *gin.Context) {
	if h.manager == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "Bot 运行时未启用"})
		return
	}
	snap, ok := h.manager.Snapshot(c.Param("id"))
	if !ok {
		c.JSON(http.StatusNotFound, gin.H{"error": "Bot 不存在"})
		return
	}
	c.JSON(http.StatusOK, snap)
}

func (h *BotHandler) Start(c *gin.Context) {
	h.control(c, "start")
}

func (h *BotHandler) Pause(c *gin.Context) {
	h.control(c, "pause")
}

func (h *BotHandler) Resume(c *gin.Context) {
	h.control(c, "resume")
}

func (h *BotHandler) Stop(c *gin.Context) {
	h.control(c, "stop")
}

func (h *BotHandler) control(c *gin.Context, action string) {
	if h.manager == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "Bot 运行时未启用"})
		return
	}
	id := c.Param("id")
	ctx, cancel := context.WithTimeout(c.Request.Context(), 15*time.Second)
	defer cancel()

	var err error
	switch action {
	case "start":
		err = h.manager.Start(ctx, id)
	case "pause":
		err = h.manager.Pause(id)
	case "resume":
		err = h.manager.Resume(id)
	case "stop":
		err = h.manager.Stop(ctx, id)
	default:
		c.JSON(http.StatusBadRequest, gin.H{"error": "未知操作"})
		return
	}
	if err != nil {
		status := http.StatusBadRequest
		switch {
		case errors.Is(err, bot.ErrAlreadyRunning):
			status = http.StatusConflict
		case strings.Contains(err.Error(), "不存在"):
			status = http.StatusNotFound
		}
		c.JSON(status, gin.H{"error": err.Error()})
		return
	}

	snap, ok := h.manager.Snapshot(id)
	if !ok {
		c.JSON(http.StatusOK, gin.H{"message": "ok"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"message": "ok", "bot": snap})
}

// StopAll 触发全局紧急停止：停止全部 Bot 并进入 halted 状态。
func (h *BotHandler) StopAll(c *gin.Context) {
	if h.manager == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "Bot 运行时未启用"})
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 20*time.Second)
	defer cancel()
	h.manager.StopAll(ctx)
	c.JSON(http.StatusOK, gin.H{
		"message": "已全局停止全部 Bot",
		"halted":  h.manager.Halted(),
		"bots":    h.manager.List(),
	})
}

// ClearHalt 解除全局紧急停止（不会自动启动任何 Bot）。
func (h *BotHandler) ClearHalt(c *gin.Context) {
	if h.manager == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "Bot 运行时未启用"})
		return
	}
	h.manager.ClearHalt()
	c.JSON(http.StatusOK, gin.H{"message": "已解除全局紧急停止", "halted": h.manager.Halted()})
}
