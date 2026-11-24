package handler

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sort"
	"strings"
	"testing"

	"cex-backend/internal/api/service"

	"github.com/gin-gonic/gin"
)

const testPublicReceiveAddress = "0x52908400098527886E0F7030069857D2E4169EE7"

// publicConfigTestRouter 只注册公共配置路由，刻意不带任何认证中间件，
// 用于验证「不携带 Authorization 也能访问该接口」。
func publicConfigTestRouter(cfg PublicChainConfig) *gin.Engine {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	handler := NewPublicConfigHandler(cfg)
	router.GET("/api/v1/public/chain-config", handler.Get)
	return router
}

func fetchPublicConfig(t *testing.T, router *gin.Engine) (int, map[string]any) {
	t.Helper()
	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodGet, "/api/v1/public/chain-config", nil)
	router.ServeHTTP(recorder, request)
	var body map[string]any
	if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
		t.Fatalf("响应不是合法 JSON: %v, body=%s", err, recorder.Body.String())
	}
	return recorder.Code, body
}

func TestPublicChainConfigFullyConfigured(t *testing.T) {
	// 全小写地址应被规范化为 EIP-55 校验和形式。
	router := publicConfigTestRouter(PublicChainConfig{
		ChainID:        "11155111",
		ReceiveAddress: strings.ToLower(testPublicReceiveAddress),
		Confirmations:  "12",
	})
	code, body := fetchPublicConfig(t, router)
	if code != http.StatusOK {
		t.Fatalf("期望 200，实际 %d", code)
	}
	if body["configured"] != true {
		t.Fatalf("完整配置时 configured 必须为 true: %v", body)
	}
	if body["receive_address"] != testPublicReceiveAddress {
		t.Fatalf("收款地址未经 EIP-55 规范化: %v", body["receive_address"])
	}
	if body["chain_id"] != float64(service.SepoliaChainID) {
		t.Fatalf("chain_id 错误: %v", body["chain_id"])
	}
	if body["confirmations"] != float64(12) {
		t.Fatalf("confirmations 错误: %v", body["confirmations"])
	}
	if body["network_name"] != "Sepolia Testnet" || body["native_asset"] != "ETH" {
		t.Fatalf("网络名/原生资产错误: %v / %v", body["network_name"], body["native_asset"])
	}
}

func TestPublicChainConfigDefaultsWhenOptionalFieldsEmpty(t *testing.T) {
	// Chain ID 与确认数留空时使用默认值：11155111 / 12。
	router := publicConfigTestRouter(PublicChainConfig{ReceiveAddress: testPublicReceiveAddress})
	code, body := fetchPublicConfig(t, router)
	if code != http.StatusOK {
		t.Fatalf("期望 200，实际 %d", code)
	}
	if body["configured"] != true {
		t.Fatalf("仅缺省可选字段时应为已配置: %v", body)
	}
	if body["chain_id"] != float64(service.SepoliaChainID) || body["confirmations"] != float64(12) {
		t.Fatalf("默认值错误: chain_id=%v confirmations=%v", body["chain_id"], body["confirmations"])
	}
}

func TestPublicChainConfigEmptyAddressIsNotConfigured(t *testing.T) {
	router := publicConfigTestRouter(PublicChainConfig{ChainID: "11155111", ReceiveAddress: "   ", Confirmations: "12"})
	code, body := fetchPublicConfig(t, router)
	if code != http.StatusOK {
		t.Fatalf("配置缺失也必须返回 200，实际 %d", code)
	}
	if body["configured"] != false {
		t.Fatalf("收款地址为空时 configured 必须为 false: %v", body)
	}
	if body["receive_address"] != "" {
		t.Fatalf("收款地址为空时必须返回空字符串，实际 %v", body["receive_address"])
	}
}

func TestPublicChainConfigInvalidAddressIsNotConfigured(t *testing.T) {
	for _, address := range []string{
		"0x123",
		"not-an-address",
		"52908400098527886E0F7030069857D2E4169EE7",
		"0x52908400098527886E0F7030069857D2E4169EEZZ",
	} {
		router := publicConfigTestRouter(PublicChainConfig{ChainID: "11155111", ReceiveAddress: address, Confirmations: "12"})
		code, body := fetchPublicConfig(t, router)
		if code != http.StatusOK {
			t.Fatalf("非法地址 %q 也必须返回 200，实际 %d", address, code)
		}
		if body["configured"] != false {
			t.Fatalf("非法地址 %q 时 configured 必须为 false: %v", address, body)
		}
		if body["receive_address"] != "" {
			t.Fatalf("非法地址 %q 时必须返回空字符串，实际 %v", address, body["receive_address"])
		}
	}
}

func TestPublicChainConfigNonSepoliaChainIsNotConfigured(t *testing.T) {
	router := publicConfigTestRouter(PublicChainConfig{ChainID: "1", ReceiveAddress: testPublicReceiveAddress, Confirmations: "12"})
	code, body := fetchPublicConfig(t, router)
	if code != http.StatusOK {
		t.Fatalf("期望 200，实际 %d", code)
	}
	if body["configured"] != false {
		t.Fatalf("非 Sepolia 链 ID 时 configured 必须为 false: %v", body)
	}
	if body["receive_address"] != "" {
		t.Fatalf("未配置状态下不得下发收款地址: %v", body["receive_address"])
	}
}

func TestPublicChainConfigInvalidConfirmationsIsNotConfigured(t *testing.T) {
	for _, confirmations := range []string{"0", "abc", "-12", "12.5"} {
		router := publicConfigTestRouter(PublicChainConfig{
			ChainID:        "11155111",
			ReceiveAddress: testPublicReceiveAddress,
			Confirmations:  confirmations,
		})
		code, body := fetchPublicConfig(t, router)
		if code != http.StatusOK {
			t.Fatalf("确认数非法 %q 也必须返回 200，实际 %d", confirmations, code)
		}
		if body["configured"] != false {
			t.Fatalf("确认数非法 %q 时 configured 必须为 false: %v", confirmations, body)
		}
		if body["receive_address"] != "" {
			t.Fatalf("未配置状态下不得下发收款地址: %v", body["receive_address"])
		}
	}
}

func TestPublicChainConfigResponseFieldWhitelist(t *testing.T) {
	router := publicConfigTestRouter(PublicChainConfig{
		ChainID:        "11155111",
		ReceiveAddress: testPublicReceiveAddress,
		Confirmations:  "12",
	})
	code, body := fetchPublicConfig(t, router)
	if code != http.StatusOK {
		t.Fatalf("期望 200，实际 %d", code)
	}

	keys := make([]string, 0, len(body))
	for key := range body {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	want := []string{"chain_id", "configured", "confirmations", "native_asset", "network_name", "receive_address", "withdrawal_enabled"}
	if strings.Join(keys, ",") != strings.Join(want, ",") {
		t.Fatalf("响应字段不在白名单内: got=%v want=%v", keys, want)
	}

	forbidden := []string{"rpc", "dsn", "mysql", "secret", "private", "mnemonic", "admin", "token", "url", "password"}
	raw := strings.ToLower(JSONString(t, body))
	for _, word := range forbidden {
		if strings.Contains(raw, word) {
			t.Fatalf("响应疑似泄漏内部配置关键字 %q: %s", word, raw)
		}
	}
}

// 收款地址已配置时，提款可用性必须单独表达，不能被误报成「地址未配置」。
func TestPublicChainConfigReportsWithdrawalEnabled(t *testing.T) {
	router := publicConfigTestRouter(PublicChainConfig{
		ChainID:           "11155111",
		ReceiveAddress:    testPublicReceiveAddress,
		Confirmations:     "12",
		WithdrawalEnabled: true,
	})
	code, body := fetchPublicConfig(t, router)
	if code != http.StatusOK {
		t.Fatalf("期望 200，实际 %d", code)
	}
	if body["configured"] != true {
		t.Fatalf("地址配置完整时 configured 必须为 true: %v", body)
	}
	if body["withdrawal_enabled"] != true {
		t.Fatalf("提款服务已启用时 withdrawal_enabled 必须为 true: %v", body)
	}
	if _, exists := body["withdrawal_disabled_reason"]; exists {
		t.Fatalf("已启用时不应下发禁用原因: %v", body)
	}
}

// 地址存在但提款私钥不可用时：configured 仍为 true，原因必须准确且不含敏感信息。
func TestPublicChainConfigReportsWithdrawalDisabledReason(t *testing.T) {
	router := publicConfigTestRouter(PublicChainConfig{
		ChainID:                  "11155111",
		ReceiveAddress:           testPublicReceiveAddress,
		Confirmations:            "12",
		WithdrawalEnabled:        false,
		WithdrawalDisabledReason: "后端提款私钥未配置，提款功能已关闭",
	})
	code, body := fetchPublicConfig(t, router)
	if code != http.StatusOK {
		t.Fatalf("期望 200，实际 %d", code)
	}
	if body["configured"] != true {
		t.Fatalf("收款地址正确时 configured 必须为 true（不得因提款关闭而误报地址缺失）: %v", body)
	}
	if body["withdrawal_enabled"] != false {
		t.Fatalf("提款关闭时 withdrawal_enabled 必须为 false: %v", body)
	}
	if body["withdrawal_disabled_reason"] != "后端提款私钥未配置，提款功能已关闭" {
		t.Fatalf("禁用原因不正确: %v", body["withdrawal_disabled_reason"])
	}
	reason, _ := body["withdrawal_disabled_reason"].(string)
	lowerReason := strings.ToLower(reason)
	for _, word := range []string{"private", "0x", "secret", "rpc", "password", "token"} {
		if strings.Contains(lowerReason, word) {
			t.Fatalf("禁用原因疑似泄漏敏感内容 %q: %s", word, reason)
		}
	}
}

// 异常原因文本必须被压成单行并截断，避免把多行内容原样透传。
func TestPublicChainConfigSanitizesReason(t *testing.T) {
	router := publicConfigTestRouter(PublicChainConfig{
		ChainID:                  "11155111",
		ReceiveAddress:           testPublicReceiveAddress,
		Confirmations:            "12",
		WithdrawalEnabled:        false,
		WithdrawalDisabledReason: "第一行\n第二行\t含空白",
	})
	_, body := fetchPublicConfig(t, router)
	if body["withdrawal_disabled_reason"] != "第一行 第二行 含空白" {
		t.Fatalf("原因未被压成单行: %q", body["withdrawal_disabled_reason"])
	}
}

// JSONString 把已解析的响应重新序列化，便于做关键字泄漏检查。
func JSONString(t *testing.T, body map[string]any) string {
	t.Helper()
	raw, err := json.Marshal(body)
	if err != nil {
		t.Fatalf("序列化响应失败: %v", err)
	}
	return string(raw)
}

func TestPublicChainConfigAccessibleWithoutAuthorization(t *testing.T) {
	router := publicConfigTestRouter(PublicChainConfig{
		ChainID:        "11155111",
		ReceiveAddress: testPublicReceiveAddress,
		Confirmations:  "12",
	})
	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodGet, "/api/v1/public/chain-config", nil)
	if request.Header.Get("Authorization") != "" {
		t.Fatal("测试前提错误：请求不应携带 Authorization")
	}
	router.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusOK {
		t.Fatalf("无令牌访问公共配置必须 200，实际 %d", recorder.Code)
	}
}

func TestPublicChainConfigFromEnvReadsInjectedValuesOnly(t *testing.T) {
	values := map[string]string{
		"SEPOLIA_CHAIN_ID":        " 11155111 ",
		"SEPOLIA_RECEIVE_ADDRESS": " " + testPublicReceiveAddress + " ",
		"SEPOLIA_CONFIRMATIONS":   "12",
		"SEPOLIA_RPC_URL":         "https://rpc.invalid/secret-key",
		"MYSQL_DSN":               "root:root@tcp(127.0.0.1:3306)/cex",
		"AUTH_TOKEN_SECRET":       "should-not-leak",
	}
	cfg := PublicChainConfigFromEnv(func(key string) string { return values[key] })
	if cfg.ChainID != "11155111" || cfg.ReceiveAddress != testPublicReceiveAddress || cfg.Confirmations != "12" {
		t.Fatalf("环境变量读取/裁剪错误: %+v", cfg)
	}

	router := publicConfigTestRouter(cfg)
	_, body := fetchPublicConfig(t, router)
	if body["configured"] != true {
		t.Fatalf("注入配置应可用: %v", body)
	}
	raw := strings.ToLower(JSONString(t, body))
	if strings.Contains(raw, "secret-key") || strings.Contains(raw, "root:root") || strings.Contains(raw, "should-not-leak") {
		t.Fatalf("响应泄漏了其他环境变量: %s", raw)
	}
}
