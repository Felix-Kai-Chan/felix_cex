package handler

import (
	"net/http"
	"strconv"
	"strings"

	"cex-backend/internal/api/service"

	"github.com/gin-gonic/gin"
)

// 公共链配置的默认值与网络名。
//
// 这里刻意不导入 internal/chain：API 进程只需要链 ID、收款地址与确认数，
// 不应被 Indexer 的 RPC / 扫描 / 锁等必填配置牵连。链 ID 复用 service 中的常量，
// 确认数默认值与 internal/chain.DefaultConfirmations 保持一致（12）。
const (
	publicConfigDefaultConfirmations uint64 = 12
	publicConfigNetworkName                 = "Sepolia Testnet"
	publicConfigNativeAsset                 = "ETH"
)

// PublicChainConfig 是公共链配置的原始输入（通常来自环境变量）。
// 字段保持字符串形式，解析与校验都在构造时完成。
//
// WithdrawalEnabled / WithdrawalDisabledReason 由 API 进程在构造提款服务后注入：
// 收款地址存在但提款私钥缺失或不匹配时，两者必须区分开，前端才能给出准确提示。
type PublicChainConfig struct {
	ChainID                  string
	ReceiveAddress           string
	Confirmations            string
	WithdrawalEnabled        bool
	WithdrawalDisabledReason string
}

// PublicChainConfigFromEnv 用调用方注入的读取器收集配置，便于测试完全脱离真实环境变量。
func PublicChainConfigFromEnv(getenv func(string) string) PublicChainConfig {
	if getenv == nil {
		return PublicChainConfig{}
	}
	read := func(key string) string { return strings.TrimSpace(getenv(key)) }
	return PublicChainConfig{
		ChainID:        read("SEPOLIA_CHAIN_ID"),
		ReceiveAddress: read("SEPOLIA_RECEIVE_ADDRESS"),
		Confirmations:  read("SEPOLIA_CONFIRMATIONS"),
	}
}

// publicChainConfigResponse 是公共接口的唯一响应结构。
//
// 字段白名单：链 ID、网络名、收款地址、原生资产、确认数、是否已正确配置。
// 绝不包含 RPC URL、API Key、DSN、令牌密钥、管理员名单或任何其他内部配置，
// 也不直接序列化配置结构体本身。
type publicChainConfigResponse struct {
	ChainID        uint64 `json:"chain_id"`
	NetworkName    string `json:"network_name"`
	ReceiveAddress string `json:"receive_address"`
	NativeAsset    string `json:"native_asset"`
	Confirmations  uint64 `json:"confirmations"`
	Configured     bool   `json:"configured"`
	// WithdrawalEnabled 反映后端提款服务是否真正可用（私钥可用且与收款地址一致）。
	// 收款地址已配置但提款关闭时，前端据此给出「私钥/配置」类原因，而不是误报收款地址缺失。
	WithdrawalEnabled        bool   `json:"withdrawal_enabled"`
	WithdrawalDisabledReason string `json:"withdrawal_disabled_reason,omitempty"`
}

// PublicConfigHandler 提供无需登录的 Sepolia 充值配置查询。
//
// 构造时一次性读取、校验并缓存配置；请求处理只读缓存，不重复访问环境变量。
// 任何配置缺陷（地址为空/非法、链 ID 不支持、确认数非法）都只会让 configured=false，
// 不会被当成启动错误，也绝不回退到占位地址或猜测地址。
type PublicConfigHandler struct {
	response publicChainConfigResponse
}

func NewPublicConfigHandler(cfg PublicChainConfig) *PublicConfigHandler {
	handler := &PublicConfigHandler{
		response: publicChainConfigResponse{
			ChainID:       service.SepoliaChainID,
			NetworkName:   publicConfigNetworkName,
			NativeAsset:   publicConfigNativeAsset,
			Confirmations: publicConfigDefaultConfirmations,
		},
	}

	chainID, chainOK := parsePublicChainID(cfg.ChainID)
	if chainID != 0 {
		// 配置了可解析的链 ID 就如实返回，配置是否可用由 configured 表达。
		handler.response.ChainID = chainID
	}

	confirmations, confirmationsOK := parsePublicConfirmations(cfg.Confirmations)
	handler.response.Confirmations = confirmations

	address := ""
	addressOK := false
	if raw := strings.TrimSpace(cfg.ReceiveAddress); raw != "" {
		if normalized, err := service.NormalizeEVMAddress(raw); err == nil {
			address = normalized
			addressOK = true
		}
	}

	handler.response.Configured = chainOK && confirmationsOK && addressOK
	if handler.response.Configured {
		handler.response.ReceiveAddress = address
	}

	// 提款可用性独立于「收款地址是否配置」：即使地址正确，私钥缺失或不匹配时
	// 提款仍然关闭，必须把真实原因如实告诉前端（原因文本不含任何私钥内容）。
	handler.response.WithdrawalEnabled = cfg.WithdrawalEnabled
	if !cfg.WithdrawalEnabled {
		handler.response.WithdrawalDisabledReason = sanitizePublicReason(cfg.WithdrawalDisabledReason)
	}
	return handler
}

// publicReasonMaxLen 限制公开原因文本长度，避免把异常内容原样透传给前端。
const publicReasonMaxLen = 200

// sanitizePublicReason 只保留单行、截断到固定长度的说明文本。
func sanitizePublicReason(raw string) string {
	text := strings.Join(strings.Fields(strings.TrimSpace(raw)), " ")
	if len(text) > publicReasonMaxLen {
		text = text[:publicReasonMaxLen]
	}
	return text
}

// parsePublicChainID 解析链 ID：留空使用默认 Sepolia；非法或不支持返回 ok=false。
func parsePublicChainID(raw string) (uint64, bool) {
	text := strings.TrimSpace(raw)
	if text == "" {
		return service.SepoliaChainID, true
	}
	parsed, err := strconv.ParseUint(text, 10, 64)
	if err != nil {
		return 0, false
	}
	if parsed != service.SepoliaChainID {
		// 本期只支持 Sepolia；其他链 ID 如实返回但不标记为可用。
		return parsed, false
	}
	return parsed, true
}

// parsePublicConfirmations 解析确认数：留空使用默认值；非数字或 0 视为非法。
func parsePublicConfirmations(raw string) (uint64, bool) {
	text := strings.TrimSpace(raw)
	if text == "" {
		return publicConfigDefaultConfirmations, true
	}
	parsed, err := strconv.ParseUint(text, 10, 64)
	if err != nil || parsed == 0 {
		return publicConfigDefaultConfirmations, false
	}
	return parsed, true
}

// Get 返回公共链配置。无需认证，且不会因为配置缺失而返回 5xx。
func (h *PublicConfigHandler) Get(c *gin.Context) {
	c.JSON(http.StatusOK, h.response)
}
