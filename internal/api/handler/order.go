package handler

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"cex-backend/internal/api/service"
	"cex-backend/internal/persistence"

	"github.com/gin-gonic/gin"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
)

var orderCreatedTotal = promauto.NewCounterVec(
	prometheus.CounterOpts{
		Name: "cex_orders_created_total",
		Help: "Total number of order creation attempts by result.",
	},
	[]string{"status"},
)

type OrderHandler struct {
	orderService *service.OrderService
}

func NewOrderHandler(orderService *service.OrderService) *OrderHandler {
	return &OrderHandler{
		orderService: orderService,
	}
}

// createOrderPayload 是下单 HTTP 契约。
// price / amount 必须是十进制字符串，JSON Number 一律拒绝：
// 绝不把旧接口的整数静默解释成新的 int64 定点单位。
type createOrderPayload struct {
	UserID        string          `json:"user_id"`
	Symbol        string          `json:"symbol"`
	Side          string          `json:"side"`
	OrderType     string          `json:"order_type"`
	TimeInForce   string          `json:"time_in_force"`
	ExpireAt      int64           `json:"expire_at"`
	Price         json.RawMessage `json:"price"`
	Amount        json.RawMessage `json:"amount"`
	ClientOrderID string          `json:"client_order_id,omitempty"`
}

// CreateOrder 下单。user_id 必须来自令牌身份，body 中的 user_id 仅作一致性校验。
func (h *OrderHandler) CreateOrder(c *gin.Context) {
	var payload createOrderPayload
	if err := c.ShouldBindJSON(&payload); err != nil {
		orderCreatedTotal.WithLabelValues("failure").Inc()
		c.JSON(http.StatusBadRequest, gin.H{"error": "请求格式错误"})
		return
	}

	// 先做身份校验，越权请求不会因金额格式问题被降级为 400。
	userID, ok := requireSelfUser(c, payload.UserID)
	if !ok {
		orderCreatedTotal.WithLabelValues("failure").Inc()
		return
	}

	scales, err := symbolScales(payload.Symbol)
	if err != nil {
		orderCreatedTotal.WithLabelValues("failure").Inc()
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	amountUnits, err := parseDecimalField(payload.Amount, "amount", scales.BaseScale)
	if err != nil {
		orderCreatedTotal.WithLabelValues("failure").Inc()
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if amountUnits <= 0 {
		orderCreatedTotal.WithLabelValues("failure").Inc()
		c.JSON(http.StatusBadRequest, gin.H{"error": "amount 必须大于 0"})
		return
	}

	// 市价单不携带价格；限价类订单必须提供合法的十进制价格。
	var priceUnits int64
	priceRaw := strings.TrimSpace(string(payload.Price))
	if priceRaw != "" && priceRaw != "null" {
		priceUnits, err = parseDecimalField(payload.Price, "price", scales.PriceScale)
		if err != nil {
			orderCreatedTotal.WithLabelValues("failure").Inc()
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
			return
		}
	}
	if strings.EqualFold(strings.TrimSpace(payload.OrderType), "MARKET") {
		priceUnits = 0
	} else if priceUnits <= 0 {
		orderCreatedTotal.WithLabelValues("failure").Inc()
		c.JSON(http.StatusBadRequest, gin.H{"error": "price 必须大于 0，并使用十进制字符串"})
		return
	}

	req := service.CreateOrderRequest{
		UserID:        userID,
		Symbol:        scales.Symbol,
		Side:          payload.Side,
		OrderType:     payload.OrderType,
		TimeInForce:   payload.TimeInForce,
		ExpireAt:      payload.ExpireAt,
		Price:         priceUnits,
		Amount:        amountUnits,
		ClientOrderID: payload.ClientOrderID,
	}

	resp, err := h.orderService.CreateOrder(&req)
	if err != nil {
		orderCreatedTotal.WithLabelValues("failure").Inc()
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	orderCreatedTotal.WithLabelValues("success").Inc()
	c.JSON(http.StatusOK, resp)
}

// GetOrder 查询订单。必须是当前登录用户自己的订单。
func (h *OrderHandler) GetOrder(c *gin.Context) {
	userID, ok := requireSelfUser(c, "")
	if !ok {
		return
	}
	orderID := c.Param("id")

	order, err := h.orderService.GetOrder(orderID)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "订单不存在"})
		return
	}
	// 非本人订单一律按不存在处理，避免通过订单 ID 枚举越权数据。
	if order.UserID != userID {
		c.JSON(http.StatusNotFound, gin.H{"error": "订单不存在"})
		return
	}

	c.JSON(http.StatusOK, newOrderItem(order))
}

// GetOrdersByUser 查询当前登录用户订单列表。路径 user_id 必须与令牌身份一致。
func (h *OrderHandler) GetOrdersByUser(c *gin.Context) {
	userID, ok := requireSelfUser(c, c.Param("user_id"))
	if !ok {
		return
	}

	orders, err := h.orderService.GetOrdersByUser(userID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"user_id": userID,
		"orders":  newOrderItems(orders),
	})
}

// orderHistoryItem 是订单 HTTP 契约。金额/数量全部是十进制字符串，
// 绝不把内部 int64 定点单位直接当人类可读金额返回。
type orderHistoryItem struct {
	OrderID     string    `json:"order_id"`
	UserID      string    `json:"user_id"`
	Symbol      string    `json:"symbol"`
	Side        string    `json:"side"`
	OrderType   string    `json:"order_type"`
	TimeInForce string    `json:"time_in_force"`
	Price       string    `json:"price"`
	Amount      string    `json:"amount"`
	Remaining   string    `json:"remaining"`
	Status      string    `json:"status"`
	CreatedAt   time.Time `json:"created_at"`
}

// newOrderItem 按订单所属交易对的精度把定点单位格式化为十进制字符串。
func newOrderItem(o *persistence.OrderModel) orderHistoryItem {
	return orderHistoryItem{
		OrderID:     o.OrderID,
		UserID:      o.UserID,
		Symbol:      o.Symbol,
		Side:        o.Side,
		OrderType:   o.OrderType,
		TimeInForce: o.TimeInForce,
		Price:       formatSymbolUnits(o.Symbol, o.Price, true),
		Amount:      formatSymbolUnits(o.Symbol, o.Amount, false),
		Remaining:   formatSymbolUnits(o.Symbol, o.Remaining, false),
		Status:      o.Status,
		CreatedAt:   o.CreatedAt,
	}
}

func newOrderItems(orders []persistence.OrderModel) []orderHistoryItem {
	items := make([]orderHistoryItem, 0, len(orders))
	for i := range orders {
		items = append(items, newOrderItem(&orders[i]))
	}
	return items
}

// tradeItem 是成交 HTTP 契约，金额/数量同样使用十进制字符串。
type tradeItem struct {
	TradeID   string `json:"trade_id"`
	OrderID   string `json:"order_id"`
	Symbol    string `json:"symbol"`
	Side      string `json:"side"`
	Price     string `json:"price"`
	Quantity  string `json:"quantity"`
	Timestamp int64  `json:"timestamp"`
}

var validOrderStatuses = map[string]struct{}{
	persistence.OrderStatusNew:             {},
	persistence.OrderStatusPartiallyFilled: {},
	persistence.OrderStatusFilled:          {},
	persistence.OrderStatusCanceled:        {},
	persistence.OrderStatusExpired:         {},
}

// GetOrders 查询当前登录用户订单，支持 status 逗号分隔过滤
func (h *OrderHandler) GetOrders(c *gin.Context) {
	userID, ok := requireSelfUser(c, c.Query("user_id"))
	if !ok {
		return
	}

	statuses, err := parseStatuses(c.Query("status"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	limit := parseLimit(c.Query("limit"), 100)
	orders, err := h.orderService.GetOrdersByUserAndStatuses(userID, statuses, limit)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"user_id": userID,
		"orders":  newOrderItems(orders),
	})
}

// GetTrades 查询当前登录用户成交明细
func (h *OrderHandler) GetTrades(c *gin.Context) {
	userID, ok := requireSelfUser(c, c.Query("user_id"))
	if !ok {
		return
	}

	limit := parseLimit(c.Query("limit"), 100)
	trades, err := h.orderService.GetTradesByUser(userID, limit)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	items := make([]tradeItem, 0, len(trades))
	for _, t := range trades {
		items = append(items, tradeItem{
			TradeID:   t.TradeID,
			OrderID:   t.OrderID,
			Symbol:    t.Symbol,
			Side:      t.Side,
			Price:     formatSymbolUnits(t.Symbol, t.Price, true),
			Quantity:  formatSymbolUnits(t.Symbol, t.Quantity, false),
			Timestamp: t.Timestamp,
		})
	}

	c.JSON(http.StatusOK, gin.H{
		"user_id": userID,
		"trades":  items,
	})
}

func parseStatuses(raw string) ([]string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, nil
	}

	parts := strings.Split(raw, ",")
	statuses := make([]string, 0, len(parts))
	seen := make(map[string]struct{}, len(parts))
	for _, part := range parts {
		status := strings.ToUpper(strings.TrimSpace(part))
		if status == "" {
			continue
		}
		if _, ok := validOrderStatuses[status]; !ok {
			return nil, fmt.Errorf("无效的订单状态: %s", status)
		}
		if _, ok := seen[status]; ok {
			continue
		}
		seen[status] = struct{}{}
		statuses = append(statuses, status)
	}
	return statuses, nil
}

func parseLimit(raw string, def int) int {
	if raw == "" {
		return def
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n <= 0 {
		return def
	}
	if n > 500 {
		return 500
	}
	return n
}

// CancelOrder 撤销订单。订单归属由令牌身份决定，不能通过 user_id 越权。
func (h *OrderHandler) CancelOrder(c *gin.Context) {
	userID, ok := requireSelfUser(c, c.Query("user_id"))
	if !ok {
		return
	}
	orderID := c.Param("id")

	if err := h.orderService.CancelOrder(orderID, userID); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	c.JSON(http.StatusOK, gin.H{"message": "订单已撤销"})
}
