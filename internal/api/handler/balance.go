package handler

import (
	"encoding/json"
	"net/http"

	"cex-backend/internal/persistence"

	"github.com/gin-gonic/gin"
)

// maxBalanceRequestIDLen 与持久层 EventID 列宽匹配，避免超长标识写入失败。
const maxBalanceRequestIDLen = 128

type BalanceHandler struct {
	repo *persistence.BalanceRepo
}

func NewBalanceHandler(repo *persistence.BalanceRepo) *BalanceHandler {
	return &BalanceHandler{repo: repo}
}

// GetBalance 查询当前登录用户余额。
// 路径中的 user_id 仅为兼容旧路由保留，必须与令牌身份一致。
// 三个金额字段都以十进制字符串返回：ETH 走充值专有精度（1e8），
// BTC/USDT 仍按交易资产精度格式化。
func (h *BalanceHandler) GetBalance(c *gin.Context) {
	userID, ok := requireSelfUser(c, c.Param("user_id"))
	if !ok {
		return
	}
	asset := c.Param("asset")

	bal, err := h.repo.GetBalance(userID, asset)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	available, err := formatAssetAmount(bal.Asset, bal.Available.Int64())
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	frozen, err := formatAssetAmount(bal.Asset, bal.Frozen.Int64())
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	total, err := formatAssetAmount(bal.Asset, bal.Total.Int64())
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"user_id":   bal.UserID,
		"asset":     bal.Asset,
		"available": available,
		"frozen":    frozen,
		"total":     total,
	})
}

// balanceAmountPayload 是余额测试接口的请求体。
// amount 必须是十进制字符串，JSON Number 一律拒绝。
type balanceAmountPayload struct {
	UserID    string          `json:"user_id"`
	Asset     string          `json:"asset"`
	Amount    json.RawMessage `json:"amount"`
	RequestID string          `json:"request_id"`
}

// parseBalanceAmount 按资产精度解析金额字符串。
func parseBalanceAmount(req *balanceAmountPayload) (persistence.Units, error) {
	scale, err := assetScale(req.Asset)
	if err != nil {
		return 0, err
	}
	units, err := parseDecimalField(req.Amount, "amount", scale)
	if err != nil {
		return 0, err
	}
	if units <= 0 {
		return 0, errAmountMustBePositive
	}
	return persistence.Units(units), nil
}

// AddBalance 给用户充值（测试用）
func (h *BalanceHandler) AddBalance(c *gin.Context) {
	var req balanceAmountPayload
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请求格式错误"})
		return
	}
	amount, err := parseBalanceAmount(&req)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	// 测试接口同样只能影响当前登录用户，禁止借 body 越权。
	userID, ok := requireSelfUser(c, req.UserID)
	if !ok {
		return
	}
	req.UserID = userID
	// request_id 用于请求级幂等：同一 request_id 的重试不会重复入账。
	if len(req.RequestID) > maxBalanceRequestIDLen {
		c.JSON(http.StatusBadRequest, gin.H{"error": "request_id 过长"})
		return
	}

	if err := h.repo.AddBalanceWithRequestID(req.UserID, req.Asset, amount, req.RequestID); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	c.JSON(http.StatusOK, gin.H{"message": "充值成功"})
}

// DeductBalance 扣减余额（测试用）
func (h *BalanceHandler) DeductBalance(c *gin.Context) {
	var req balanceAmountPayload
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(400, gin.H{"error": "请求格式错误"})
		return
	}
	amount, err := parseBalanceAmount(&req)
	if err != nil {
		c.JSON(400, gin.H{"error": err.Error()})
		return
	}
	// 测试接口同样只能影响当前登录用户，禁止借 body 越权。
	deductUserID, ok := requireSelfUser(c, req.UserID)
	if !ok {
		return
	}
	req.UserID = deductUserID
	// request_id 用于请求级幂等：同一 request_id 的重试不会重复扣款。
	if len(req.RequestID) > maxBalanceRequestIDLen {
		c.JSON(400, gin.H{"error": "request_id 过长"})
		return
	}

	if err := h.repo.DeductBalanceWithRequestID(req.UserID, req.Asset, amount, req.RequestID); err != nil {
		c.JSON(400, gin.H{"error": err.Error()})
		return
	}

	c.JSON(200, gin.H{"message": "扣减成功"})
}
