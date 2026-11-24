package handler

import (
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"cex-backend/internal/api/middleware"
	"cex-backend/internal/api/service"
	"cex-backend/internal/money"
	"cex-backend/internal/persistence"

	"github.com/gin-gonic/gin"
)

type WithdrawalService interface {
	Enabled() bool
	Request(userID, requestID, assetText, amountText string) (*persistence.WithdrawalModel, error)
	List(userID string, limit, offset int) ([]persistence.WithdrawalModel, error)
	Get(userID, id string) (*persistence.WithdrawalModel, error)
}

type WithdrawalHandler struct{ svc WithdrawalService }

func NewWithdrawalHandler(svc WithdrawalService) *WithdrawalHandler {
	return &WithdrawalHandler{svc: svc}
}

type withdrawalRequest struct {
	Asset  string `json:"asset"`
	Amount string `json:"amount"`
}
type withdrawalItem struct {
	WithdrawalID  string     `json:"withdrawal_id"`
	Asset         string     `json:"asset"`
	Amount        string     `json:"amount"`
	TargetAddress string     `json:"target_address"`
	FromAddress   string     `json:"from_address"`
	ChainID       uint64     `json:"chain_id"`
	TxHash        string     `json:"tx_hash,omitempty"`
	Status        string     `json:"status"`
	FailureReason string     `json:"failure_reason,omitempty"`
	CreatedAt     time.Time  `json:"created_at"`
	UpdatedAt     time.Time  `json:"updated_at"`
	ConfirmedAt   *time.Time `json:"confirmed_at,omitempty"`
}

func toWithdrawalItem(row *persistence.WithdrawalModel) (withdrawalItem, error) {
	amount, err := money.FormatETHUnits(row.Amount.Int64())
	if err != nil {
		return withdrawalItem{}, err
	}
	item := withdrawalItem{WithdrawalID: row.WithdrawalID, Asset: row.Asset, Amount: amount, TargetAddress: row.TargetAddress, FromAddress: row.FromAddress, ChainID: row.ChainID, Status: row.Status, FailureReason: row.FailureReason, CreatedAt: row.CreatedAt, UpdatedAt: row.UpdatedAt, ConfirmedAt: row.ConfirmedAt}
	if row.TxHash != nil {
		item.TxHash = *row.TxHash
	}
	return item, nil
}

func (h *WithdrawalHandler) Create(c *gin.Context) {
	userID, ok := middleware.UserIDFromContext(c)
	if !ok {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "未认证"})
		return
	}
	var req withdrawalRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请求格式错误"})
		return
	}
	requestID := strings.TrimSpace(c.GetHeader("Idempotency-Key"))
	if requestID == "" {
		requestID = strings.TrimSpace(c.GetHeader("X-Request-ID"))
	}
	row, err := h.svc.Request(userID, requestID, req.Asset, req.Amount)
	if err != nil {
		status := http.StatusBadRequest
		switch {
		case errors.Is(err, service.ErrWithdrawalDisabled), errors.Is(err, service.ErrWithdrawalUnavailable):
			status = http.StatusServiceUnavailable
		case errors.Is(err, service.ErrWithdrawalInsufficient), errors.Is(err, service.ErrWithdrawalNoWallet), errors.Is(err, service.ErrWithdrawalTargetIsSender):
			status = http.StatusConflict
		case errors.Is(err, persistence.ErrWithdrawalConflict):
			status = http.StatusConflict
		}
		c.JSON(status, gin.H{"error": err.Error()})
		return
	}
	item, err := toWithdrawalItem(row)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "提款金额格式化失败"})
		return
	}
	c.JSON(http.StatusAccepted, item)
}

func (h *WithdrawalHandler) List(c *gin.Context) {
	userID, ok := middleware.UserIDFromContext(c)
	if !ok {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "未认证"})
		return
	}
	limit, _ := strconv.Atoi(c.DefaultQuery("limit", "20"))
	offset, _ := strconv.Atoi(c.DefaultQuery("offset", "0"))
	rows, err := h.svc.List(userID, limit, offset)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "查询提款记录失败"})
		return
	}
	items := make([]withdrawalItem, 0, len(rows))
	for i := range rows {
		item, e := toWithdrawalItem(&rows[i])
		if e != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "提款金额格式化失败"})
			return
		}
		items = append(items, item)
	}
	c.JSON(http.StatusOK, gin.H{"items": items, "limit": limit, "offset": offset})
}

func (h *WithdrawalHandler) Get(c *gin.Context) {
	userID, ok := middleware.UserIDFromContext(c)
	if !ok {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "未认证"})
		return
	}
	row, err := h.svc.Get(userID, c.Param("id"))
	if err != nil {
		if errors.Is(err, persistence.ErrWithdrawalNotFound) {
			c.JSON(http.StatusNotFound, gin.H{"error": "提款记录不存在"})
		} else {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "查询提款记录失败"})
		}
		return
	}
	item, err := toWithdrawalItem(row)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "提款金额格式化失败"})
		return
	}
	c.JSON(http.StatusOK, item)
}
