package handler

import (
	"net/http"
	"strconv"
	"strings"
	"time"

	"cex-backend/internal/api/middleware"
	"cex-backend/internal/persistence"

	"github.com/gin-gonic/gin"
)

const (
	depositDefaultPageSize = 20
	depositMaxPageSize     = 100
)

// DepositLister 是充值查询依赖的最小仓储能力。
// *persistence.ChainDepositRepo 满足该接口；测试可注入 Fake，无需数据库。
type DepositLister interface {
	ListByUserPage(userID string, limit, offset int) ([]persistence.ChainDepositModel, error)
	CountByUser(userID string) (int64, error)
}

// DepositHandler 提供当前登录用户自己的 Sepolia ETH 充值记录查询。
//
// 只读：本 handler 不提供任何修改状态、触发入账或人工补偿的入口。
type DepositHandler struct {
	deposits DepositLister
}

func NewDepositHandler(deposits DepositLister) *DepositHandler {
	return &DepositHandler{deposits: deposits}
}

// depositItem 是充值记录的 HTTP 契约，绝不直接暴露数据库 Model。
// amount 为按 1e8 精度格式化的 ETH 十进制字符串；raw_amount_wei 仅作调试参考。
type depositItem struct {
	ID            string    `json:"id"`
	TxHash        string    `json:"tx_hash"`
	Asset         string    `json:"asset"`
	Amount        string    `json:"amount"`
	Status        string    `json:"status"`
	Confirmations uint64    `json:"confirmations"`
	BlockNumber   uint64    `json:"block_number"`
	BlockHash     string    `json:"block_hash,omitempty"`
	FromAddress   string    `json:"from_address,omitempty"`
	ToAddress     string    `json:"to_address,omitempty"`
	CreatedAt     time.Time `json:"created_at"`
	UpdatedAt     time.Time `json:"updated_at"`
	// RawAmountWei 是链上原始 wei 字符串，仅用于排障；前端必须使用 amount 字段。
	RawAmountWei string `json:"raw_amount_wei,omitempty"`
}

type depositListResponse struct {
	Items []depositItem `json:"items"`
	Page  int           `json:"page"`
	Limit int           `json:"limit"`
	Total int64         `json:"total"`
}

// newDepositItem 把持久化模型转换为对外 DTO。
func newDepositItem(deposit *persistence.ChainDepositModel) (depositItem, error) {
	amount, err := formatAssetAmount(deposit.Asset, deposit.InternalAmount.Int64())
	if err != nil {
		return depositItem{}, err
	}
	return depositItem{
		ID:            deposit.ID,
		TxHash:        deposit.TxHash,
		Asset:         deposit.Asset,
		Amount:        amount,
		Status:        deposit.Status,
		Confirmations: deposit.Confirmations,
		BlockNumber:   deposit.BlockNumber,
		BlockHash:     deposit.BlockHash,
		FromAddress:   deposit.FromAddress,
		ToAddress:     deposit.ToAddress,
		CreatedAt:     deposit.CreatedAt,
		UpdatedAt:     deposit.UpdatedAt,
		RawAmountWei:  deposit.RawAmountWei,
	}, nil
}

// parseDepositPagination 解析并校验 page / limit。
// 非法输入（非数字、0、负数、超过上限）一律返回错误，由调用方映射为 400。
func parseDepositPagination(pageRaw, limitRaw string) (page, limit, offset int, err error) {
	page = 1
	if raw := strings.TrimSpace(pageRaw); raw != "" {
		parsed, parseErr := strconv.Atoi(raw)
		if parseErr != nil || parsed < 1 {
			return 0, 0, 0, errInvalidPagination("page 必须是大于 0 的整数")
		}
		page = parsed
	}
	limit = depositDefaultPageSize
	if raw := strings.TrimSpace(limitRaw); raw != "" {
		parsed, parseErr := strconv.Atoi(raw)
		if parseErr != nil || parsed < 1 {
			return 0, 0, 0, errInvalidPagination("limit 必须是大于 0 的整数")
		}
		if parsed > depositMaxPageSize {
			return 0, 0, 0, errInvalidPagination("limit 不能超过 100")
		}
		limit = parsed
	}
	offset = (page - 1) * limit
	return page, limit, offset, nil
}

type paginationError string

func (e paginationError) Error() string { return string(e) }

func errInvalidPagination(message string) error { return paginationError(message) }

// List 返回当前登录用户自己的充值记录（GET /api/v1/me/deposits）。
//
// 用户身份只来自令牌上下文；接口不接受任何 user_id 参数，
// 因此不存在越权查询他人充值的入口。
func (h *DepositHandler) List(c *gin.Context) {
	userID, ok := middleware.UserIDFromContext(c)
	if !ok {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "未认证"})
		return
	}
	page, limit, offset, err := parseDepositPagination(c.Query("page"), c.Query("limit"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if h.deposits == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "充值查询未启用"})
		return
	}

	rows, err := h.deposits.ListByUserPage(userID, limit, offset)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "查询充值记录失败"})
		return
	}
	total, err := h.deposits.CountByUser(userID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "统计充值记录失败"})
		return
	}

	items := make([]depositItem, 0, len(rows))
	for i := range rows {
		item, err := newDepositItem(&rows[i])
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "充值金额格式化失败"})
			return
		}
		items = append(items, item)
	}

	c.JSON(http.StatusOK, depositListResponse{
		Items: items,
		Page:  page,
		Limit: limit,
		Total: total,
	})
}
