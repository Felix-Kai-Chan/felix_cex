package handler

import (
	"net/http"
	"time"

	"cex-backend/internal/persistence"

	"github.com/gin-gonic/gin"
)

type LedgerHandler struct {
	ledgerRepo *persistence.LedgerRepo
}

func NewLedgerHandler(ledgerRepo *persistence.LedgerRepo) *LedgerHandler {
	return &LedgerHandler{ledgerRepo: ledgerRepo}
}

// ledgerItem 是资金流水的 HTTP 契约。
// amount / balance / frozen 都以资产精度格式化为十进制字符串；
// ETH 充值流水使用充值专有精度，不会因为 ETH 未登记在交易资产表而报错。
type ledgerItem struct {
	ID           uint      `json:"id"`
	UserID       string    `json:"user_id"`
	Asset        string    `json:"asset"`
	Amount       string    `json:"amount"`
	Balance      string    `json:"balance"`
	Frozen       string    `json:"frozen"`
	Type         string    `json:"type"`
	OrderID      string    `json:"order_id"`
	TradeID      string    `json:"trade_id"`
	SettlementID string    `json:"settlement_id"`
	ReleaseID    string    `json:"release_id"`
	EventID      string    `json:"event_id"`
	Desc         string    `json:"desc"`
	CreatedAt    time.Time `json:"created_at"`
}

func newLedgerItem(entry *persistence.LedgerModel) (ledgerItem, error) {
	amount, err := formatAssetAmount(entry.Asset, entry.Amount.Int64())
	if err != nil {
		return ledgerItem{}, err
	}
	balance, err := formatAssetAmount(entry.Asset, entry.Balance.Int64())
	if err != nil {
		return ledgerItem{}, err
	}
	frozen, err := formatAssetAmount(entry.Asset, entry.Frozen.Int64())
	if err != nil {
		return ledgerItem{}, err
	}
	return ledgerItem{
		ID:           entry.ID,
		UserID:       entry.UserID,
		Asset:        entry.Asset,
		Amount:       amount,
		Balance:      balance,
		Frozen:       frozen,
		Type:         entry.Type,
		OrderID:      entry.OrderID,
		TradeID:      entry.TradeID,
		SettlementID: entry.SettlementID,
		ReleaseID:    entry.ReleaseID,
		EventID:      entry.EventID,
		Desc:         entry.Desc,
		CreatedAt:    entry.CreatedAt,
	}, nil
}

// GetLedgerByUser 查询当前登录用户流水。
// 路径中的 user_id 仅为兼容旧路由保留，必须与令牌身份一致。
func (h *LedgerHandler) GetLedgerByUser(c *gin.Context) {
	userID, ok := requireSelfUser(c, c.Param("user_id"))
	if !ok {
		return
	}

	var entries []persistence.LedgerModel
	if err := h.ledgerRepo.GetLedgerByUser(userID, &entries); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	items := make([]ledgerItem, 0, len(entries))
	for i := range entries {
		item, err := newLedgerItem(&entries[i])
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		items = append(items, item)
	}

	c.JSON(http.StatusOK, gin.H{
		"user_id": userID,
		"ledgers": items,
	})
}
