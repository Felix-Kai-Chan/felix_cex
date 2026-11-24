package handler

import (
	"crypto/sha256"
	"crypto/subtle"
	"errors"
	"net/http"
	"strings"
	"time"

	"cex-backend/internal/api/middleware"
	"cex-backend/internal/api/service"
	"cex-backend/internal/persistence"

	"github.com/gin-gonic/gin"
)

// AuthConfig 是演示账户登录配置。所有字段都由环境变量注入，
// 不在源码中硬编码演示账户或密钥。
type AuthConfig struct {
	DemoUserID   string
	DemoPassword string
	TokenSecret  []byte
	TokenTTL     time.Duration
	Users        *service.UserService
}

func (c AuthConfig) configured() bool {
	return len(c.TokenSecret) > 0 && c.TokenTTL > 0 && (c.Users != nil || (strings.TrimSpace(c.DemoUserID) != "" && c.DemoPassword != ""))
}

type AuthHandler struct {
	cfg AuthConfig
}

func NewAuthHandler(cfg AuthConfig) *AuthHandler {
	return &AuthHandler{cfg: cfg}
}

type loginRequest struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

type registerRequest struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

// Register 创建普通用户。UserID 由服务端生成，接口不接受角色/余额字段。
func (h *AuthHandler) Register(c *gin.Context) {
	if h.cfg.Users == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "用户注册未启用"})
		return
	}
	var req registerRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请求格式错误"})
		return
	}
	user, err := h.cfg.Users.Register(req.Username, req.Password)
	if err != nil {
		status := http.StatusBadRequest
		if errors.Is(err, persistence.ErrUsernameTaken) {
			status = http.StatusConflict
		}
		c.JSON(status, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusCreated, gin.H{"user_id": user.UserID, "username": user.Username})
}

// Login 保持 Demo 登录兼容，并支持数据库普通用户认证；统一签发现有 HMAC Token。
func (h *AuthHandler) Login(c *gin.Context) {
	if !h.cfg.configured() {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "认证未配置，无法登录"})
		return
	}

	var req loginRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请求格式错误"})
		return
	}

	userID := ""
	if h.cfg.Users != nil {
		if user, err := h.cfg.Users.Authenticate(req.Username, req.Password); err == nil {
			userID = user.UserID
		}
	}
	if userID == "" && strings.TrimSpace(h.cfg.DemoUserID) != "" && h.cfg.DemoPassword != "" &&
		constantTimeEqual(req.Username, h.cfg.DemoUserID) && constantTimeEqual(req.Password, h.cfg.DemoPassword) {
		userID = h.cfg.DemoUserID
	}
	if userID == "" {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "用户名或密码错误"})
		return
	}

	token, expiresAt, err := middleware.SignToken(h.cfg.TokenSecret, userID, h.cfg.TokenTTL, time.Now())
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "令牌签发失败"})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"token":      token,
		"token_type": "Bearer",
		"expires_at": expiresAt.UTC().Format(time.RFC3339),
		"user_id":    userID,
	})
}

// constantTimeEqual 以固定长度摘要做恒定时间比较，避免长度与时序侧信道。
func constantTimeEqual(a, b string) bool {
	left := sha256.Sum256([]byte(a))
	right := sha256.Sum256([]byte(b))
	return subtle.ConstantTimeCompare(left[:], right[:]) == 1
}
