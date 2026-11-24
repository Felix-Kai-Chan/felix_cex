package handler

import (
	"net/http"
	"strings"
	"time"

	"cex-backend/internal/api/middleware"
	"cex-backend/internal/websocket"

	"github.com/gin-gonic/gin"
	gorillaWS "github.com/gorilla/websocket"
)

// wsSendBuffer 是单个连接的下行缓冲长度。
const wsSendBuffer = 256

// TradeWSHandler 处理交易用户 WebSocket（GET /ws?token=<hmac_token>）。
//
// 浏览器原生 WebSocket 无法设置 Authorization 头，因此令牌通过查询参数传入。
// 安全约束：
//   - 必须在 Upgrade 之前完成令牌校验；
//   - 复用 middleware.VerifyToken，不复制第二套验证算法；
//   - Client.UserID 只来自令牌中的 uid，完全忽略客户端传入的 user_id；
//   - 缺少令牌 / 令牌错误 / 令牌过期 / 密钥未配置，一律在升级前拒绝（fail closed）。
type TradeWSHandler struct {
	hub      *websocket.Hub
	secret   []byte
	upgrader gorillaWS.Upgrader
}

func NewTradeWSHandler(hub *websocket.Hub, secret []byte, upgrader gorillaWS.Upgrader) *TradeWSHandler {
	return &TradeWSHandler{hub: hub, secret: secret, upgrader: upgrader}
}

// Handle 是 GET /ws 的 Gin 处理器。
func (h *TradeWSHandler) Handle(c *gin.Context) {
	userID, ok := h.authenticate(c)
	if !ok {
		return
	}

	conn, err := h.upgrader.Upgrade(c.Writer, c.Request, nil)
	if err != nil {
		// Upgrade 内部已经写过 HTTP 响应；这里只记录不含令牌的错误信息。
		return
	}

	client := &websocket.Client{
		Hub:    h.hub,
		Conn:   conn,
		Send:   make(chan []byte, wsSendBuffer),
		UserID: userID,
	}

	h.hub.Register <- client
	go client.WritePump()
	go client.ReadPump()
}

// authenticate 解析 ?token= 并返回可信用户标识；失败时已写入响应。
func (h *TradeWSHandler) authenticate(c *gin.Context) (string, bool) {
	if len(h.secret) == 0 {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "认证未配置"})
		return "", false
	}

	token := strings.TrimSpace(c.Query("token"))
	if token == "" {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "缺少访问令牌"})
		return "", false
	}

	claims, err := middleware.VerifyToken(h.secret, token, time.Now())
	if err != nil {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "访问令牌无效或已过期"})
		return "", false
	}

	userID := strings.TrimSpace(claims.UserID)
	if userID == "" {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "访问令牌无效或已过期"})
		return "", false
	}
	return userID, true
}
