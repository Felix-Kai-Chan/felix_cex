package handler

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"unicode/utf8"

	"cex-backend/internal/api/middleware"
	"cex-backend/internal/bot"
	"cex-backend/internal/persistence"

	"github.com/gin-gonic/gin"
)

const (
	// botFundMaxRequestIDLen 限制客户端 request_id 长度：它会被拼进 Ledger EventID
	// （event_id 列宽 300），需要为主要前缀与账户名预留空间。
	botFundMaxRequestIDLen = 128
	// botFundMaxDescriptionLen 限制客户端备注长度，保证最终 Ledger 描述不超过列宽。
	botFundMaxDescriptionLen = 64
	// ledgerDescMaxLen 与 Ledger.Desc 列宽一致（varchar(128)）。
	ledgerDescMaxLen = 128
	// botFundEventPrefix 让 Bot 演示充值的 EventID 与用户自助测试充值区分开。
	botFundEventPrefix = "botfund"
)

// canonicalBotUserIDs 是允许被 Bot 管理充值接口写入资金的账户白名单。
// 该集合是硬编码的固定值：任何其他 user_id 都不能成为充值目标，
// 也不允许通过环境变量扩大到任意账户。
var canonicalBotUserIDs = []string{"bot_maker", "bot_taker_a", "bot_taker_b"}

// BotFunder 是 Bot 充值所需的资金能力。
//
// 生产实现是 *persistence.BalanceRepo（复用其原子事务与 Ledger DEPOSIT 写入），
// 这里用接口隔离，便于在不改资金实现的前提下做 Handler 层测试。
type BotFunder interface {
	AddBalanceWithRequestIDAndDesc(userID, asset string, amount persistence.Units, requestID, desc string) error
	GetBalance(userID, asset string) (*persistence.BalanceModel, error)
}

// BotFundTargets 由 Bot 运行时配置构造「bot_id → 目标账户」白名单。
//
// 规则：
//   - 只有 canonicalBotUserIDs 中的账户才可能成为充值目标（fail closed）；
//   - 每个允许的账户同时接受两种 bot_id 写法：
//     运行时 Bot ID（maker / taker-a / taker-b）与账户名（bot_maker / bot_taker_a / bot_taker_b）；
//   - 若某个 Bot 的 user_id 被环境变量改成了白名单之外的账户，该 Bot 的充值入口直接不存在。
func BotFundTargets(configs []bot.Config) map[string]string {
	allowed := make(map[string]struct{}, len(canonicalBotUserIDs))
	for _, id := range canonicalBotUserIDs {
		allowed[id] = struct{}{}
	}

	targets := make(map[string]string, len(configs)*2)
	for _, cfg := range configs {
		userID := strings.TrimSpace(cfg.UserID)
		if _, ok := allowed[userID]; !ok {
			continue
		}
		if id := strings.TrimSpace(cfg.ID); id != "" {
			targets[id] = userID
		}
		targets[userID] = userID
	}
	return targets
}

// DefaultBotFundTargets 返回内置三个 Bot 的白名单（不依赖运行时 Manager 是否启用）。
func DefaultBotFundTargets() map[string]string {
	return BotFundTargets(bot.DefaultConfigs())
}

// BotFundHandler 提供管理端的 Bot 演示资金充值入口。
// 管理员身份由 middleware.RequireAdmin 依据服务端配置判定，本 Handler 只读取已验签身份。
type BotFundHandler struct {
	funder  BotFunder
	targets map[string]string
}

// NewBotFundHandler 构造 Bot 充值 Handler。funder 为 nil 时接口返回 503。
func NewBotFundHandler(funder BotFunder, targets map[string]string) *BotFundHandler {
	return &BotFundHandler{funder: funder, targets: targets}
}

// botFundRequest 是充值请求体。
// amount 必须是十进制字符串；user_id 不在此结构中：目标账户只能由 bot_id 白名单决定。
type botFundRequest struct {
	Asset       string          `json:"asset"`
	Amount      json.RawMessage `json:"amount"`
	RequestID   string          `json:"request_id"`
	Description string          `json:"description"`
}

// Fund 处理 POST /api/v1/admin/bots/:bot_id/fund。
func (h *BotFundHandler) Fund(c *gin.Context) {
	if h.funder == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "Bot 充值未启用"})
		return
	}

	operator, ok := middleware.UserIDFromContext(c)
	if !ok {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "未认证"})
		return
	}

	botID := strings.TrimSpace(c.Param("bot_id"))
	userID, ok := h.targets[botID]
	if !ok {
		c.JSON(http.StatusNotFound, gin.H{"error": "bot 不存在或不在允许充值的账户列表"})
		return
	}

	var req botFundRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请求格式错误"})
		return
	}

	asset := strings.ToUpper(strings.TrimSpace(req.Asset))
	scale, err := assetScale(asset)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	units, err := parseDecimalField(req.Amount, "amount", scale)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if units <= 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": errAmountMustBePositive.Error()})
		return
	}

	requestID := strings.TrimSpace(req.RequestID)
	if requestID == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "request_id 不能为空：它用于保证重复请求不会重复入账"})
		return
	}
	if len(requestID) > botFundMaxRequestIDLen {
		c.JSON(http.StatusBadRequest, gin.H{"error": fmt.Sprintf("request_id 不能超过 %d 字节", botFundMaxRequestIDLen)})
		return
	}
	if !isSafeRequestID(requestID) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "request_id 只允许字母、数字与 _ - . : 字符"})
		return
	}

	note := strings.TrimSpace(req.Description)
	if utf8.RuneCountInString(note) > botFundMaxDescriptionLen {
		c.JSON(http.StatusBadRequest, gin.H{"error": fmt.Sprintf("description 不能超过 %d 个字符", botFundMaxDescriptionLen)})
		return
	}
	desc := buildBotFundDesc(botID, operator, note)
	if utf8.RuneCountInString(desc) > ledgerDescMaxLen {
		c.JSON(http.StatusBadRequest, gin.H{"error": "description 过长，请缩短备注"})
		return
	}

	// eventID = deposit:botfund:<user_id>:<request_id>
	// 同一 Bot 账户的同一 request_id 会得到同一个 EventID，由 Ledger 事件唯一索引兜底。
	eventRequestID := fmt.Sprintf("%s:%s:%s", botFundEventPrefix, userID, requestID)

	err = h.funder.AddBalanceWithRequestIDAndDesc(userID, asset, persistence.Units(units), eventRequestID, desc)
	if err != nil {
		if persistence.IsDuplicateKeyError(err) {
			c.JSON(http.StatusConflict, gin.H{
				"status":     "duplicate",
				"error":      "request_id 已用于该 Bot 的充值，本次未重复入账",
				"bot_id":     botID,
				"user_id":    userID,
				"asset":      asset,
				"amount":     formatUnits(units, scale),
				"request_id": requestID,
				"event_id":   "deposit:" + eventRequestID,
			})
			return
		}
		// 事务已回滚，余额与 Ledger 都没有变化；不把内部错误细节返回给客户端。
		c.JSON(http.StatusInternalServerError, gin.H{
			"status": "failed",
			"error":  "充值失败，未产生任何余额变更，请稍后重试",
			"bot_id": botID,
			"asset":  asset,
		})
		return
	}

	body := gin.H{
		"status":     "funded",
		"bot_id":     botID,
		"user_id":    userID,
		"asset":      asset,
		"amount":     formatUnits(units, scale),
		"request_id": requestID,
		"event_id":   "deposit:" + eventRequestID,
	}
	// 充值已提交成功，余额回读失败不能反过来报错，只是省略 balance 字段。
	if bal, err := h.funder.GetBalance(userID, asset); err == nil && bal != nil {
		available, errA := formatAssetUnits(bal.Asset, bal.Available.Int64())
		frozen, errF := formatAssetUnits(bal.Asset, bal.Frozen.Int64())
		total, errT := formatAssetUnits(bal.Asset, bal.Total.Int64())
		if errA == nil && errF == nil && errT == nil {
			body["balance"] = gin.H{
				"available": available,
				"frozen":    frozen,
				"total":     total,
			}
		}
	}
	c.JSON(http.StatusOK, body)
}

// buildBotFundDesc 生成可审计的 Ledger 描述：能识别这是 Bot 演示管理充值，并记录操作来源。
func buildBotFundDesc(botID, operator, note string) string {
	desc := fmt.Sprintf("bot demo funding bot=%s operator=%s", botID, operator)
	if note != "" {
		desc += " note=" + note
	}
	return desc
}

// isSafeRequestID 限制 request_id 字符集，避免把奇怪字符带进 Ledger EventID。
func isSafeRequestID(id string) bool {
	for _, r := range id {
		switch {
		case r >= 'a' && r <= 'z':
		case r >= 'A' && r <= 'Z':
		case r >= '0' && r <= '9':
		case r == '_' || r == '-' || r == '.' || r == ':':
		default:
			return false
		}
	}
	return true
}
