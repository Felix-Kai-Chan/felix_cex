package handler

import (
	"errors"
	"net/http"

	"cex-backend/internal/api/middleware"
	"cex-backend/internal/api/service"
	"github.com/gin-gonic/gin"
)

// WalletHandler 提供当前用户的钱包绑定接口。
type WalletHandler struct{ service *service.WalletService }

func NewWalletHandler(walletService *service.WalletService) *WalletHandler {
	return &WalletHandler{service: walletService}
}

func (h *WalletHandler) Challenge(c *gin.Context) {
	if !h.service.Configured() {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": service.ErrWalletUnavailable.Error()})
		return
	}
	if !h.service.ValidateOrigin(c.GetHeader("Origin")) {
		c.JSON(http.StatusForbidden, gin.H{"error": "请求 Origin 与钱包绑定域名不匹配"})
		return
	}
	userID, ok := middleware.UserIDFromContext(c)
	if !ok {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "未认证"})
		return
	}
	var req struct {
		Address string `json:"address" binding:"required"`
		ChainID uint64 `json:"chain_id" binding:"required"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请求格式错误"})
		return
	}
	challenge, err := h.service.CreateChallenge(userID, req.Address, req.ChainID)
	if err != nil {
		status := http.StatusBadRequest
		switch {
		case errors.Is(err, service.ErrAddressBound), errors.Is(err, service.ErrPlatformSenderAddress):
			status = http.StatusConflict
		}
		c.JSON(status, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, challenge)
}

func (h *WalletHandler) Bind(c *gin.Context) {
	if !h.service.Configured() {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": service.ErrWalletUnavailable.Error()})
		return
	}
	if !h.service.ValidateOrigin(c.GetHeader("Origin")) {
		c.JSON(http.StatusForbidden, gin.H{"error": "请求 Origin 与钱包绑定域名不匹配"})
		return
	}
	userID, ok := middleware.UserIDFromContext(c)
	if !ok {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "未认证"})
		return
	}
	var req struct {
		ChallengeID string `json:"challenge_id" binding:"required"`
		Address     string `json:"address" binding:"required"`
		Signature   string `json:"signature" binding:"required"`
		ChainID     uint64 `json:"chain_id" binding:"required"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请求格式错误"})
		return
	}
	wallet, err := h.service.Bind(userID, req.ChallengeID, req.Address, req.Signature, req.ChainID)
	if err != nil {
		status := http.StatusBadRequest
		switch {
		case errors.Is(err, service.ErrAddressBound), errors.Is(err, service.ErrPlatformSenderAddress):
			status = http.StatusConflict
		}
		c.JSON(status, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, wallet)
}

func (h *WalletHandler) List(c *gin.Context) {
	userID, ok := middleware.UserIDFromContext(c)
	if !ok {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "未认证"})
		return
	}
	wallets, err := h.service.ListWallets(userID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "查询钱包失败"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"wallets": wallets})
}

func (h *WalletHandler) Unbind(c *gin.Context) {
	userID, ok := middleware.UserIDFromContext(c)
	if !ok {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "未认证"})
		return
	}
	id := c.Param("id")
	if id == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "钱包 ID 不能为空"})
		return
	}
	if err := h.service.Unbind(userID, id); err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "钱包绑定不存在"})
		return
	}
	c.Status(http.StatusNoContent)
}
