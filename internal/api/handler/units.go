package handler

import (
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"cex-backend/internal/money"
)

// errAmountMustBePositive 表示金额/数量必须为正数。
var errAmountMustBePositive = errors.New("amount 必须大于 0")

// symbolScales 返回交易对的价格/数量/金额精度。
// 真实交易 API 只接受已登记资产与精度的交易对；未登记的交易对在边界直接拒绝。
func symbolScales(symbol string) (money.SymbolScaleInfo, error) {
	normalized := strings.TrimSpace(symbol)
	if normalized == "" {
		normalized = "BTC/USDT"
	}
	info, err := money.SymbolScales(normalized)
	if err != nil {
		return money.SymbolScaleInfo{}, fmt.Errorf("不支持的交易对 %q: %w", symbol, err)
	}
	return info, nil
}

// parseDecimalField 只接受 JSON 字符串形式的十进制数值。
//
// JSON Number 一律拒绝：绝不允许把旧接口的整数静默解释成新的定点单位。
// 精度超限、非法格式、溢出都由 money.ParseDecimal 返回错误（调用方映射为 400）。
func parseDecimalField(raw json.RawMessage, field string, scale int64) (int64, error) {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" {
		return 0, fmt.Errorf("%s 不能为空，必须使用十进制字符串", field)
	}
	var text string
	if err := json.Unmarshal(raw, &text); err != nil {
		return 0, fmt.Errorf("%s 必须使用十进制字符串（例如 \"68410.50\"），不接受 JSON Number", field)
	}
	return money.ParseDecimal(text, scale)
}

// formatUnits 将内部定点单位格式化为十进制字符串。
func formatUnits(units int64, scale int64) string {
	out, err := money.FormatUnits(units, scale)
	if err != nil {
		return strconv.FormatInt(units, 10)
	}
	return out
}

// formatSymbolUnits 按交易对精度格式化；未登记交易对退化为原始整数文本（仅供内部/测试符号）。
func formatSymbolUnits(symbol string, units int64, price bool) string {
	info, err := money.SymbolScales(strings.TrimSpace(symbol))
	if err != nil {
		return strconv.FormatInt(units, 10)
	}
	if price {
		return formatUnits(units, info.PriceScale)
	}
	return formatUnits(units, info.BaseScale)
}

// formatAssetUnits 按资产精度格式化金额。未登记资产返回错误，调用方必须拒绝请求。
func formatAssetUnits(asset string, units int64) (string, error) {
	scale, err := money.AssetScale(asset)
	if err != nil {
		return "", fmt.Errorf("不支持的资产 %q: %w", asset, err)
	}
	return formatUnits(units, scale), nil
}

// formatAssetAmount 是资产金额展示的统一入口：
//   - ETH 是链上充值专有资产，精度由 money.ETHScale 决定，因此走 FormatETHUnits，
//     绝不能按 assetScales（只登记 BTC/USDT）处理，更不能把 ETH 加进 assetScales；
//   - 其他资产沿用通用资产精度表，未登记资产仍返回错误，由调用方映射为 4xx。
func formatAssetAmount(asset string, units int64) (string, error) {
	if strings.EqualFold(strings.TrimSpace(asset), money.AssetETH) {
		return money.FormatETHUnits(units)
	}
	return formatAssetUnits(asset, units)
}

// assetScale 返回资产精度标度。未登记资产返回错误。
func assetScale(asset string) (int64, error) {
	scale, err := money.AssetScale(asset)
	if err != nil {
		return 0, fmt.Errorf("不支持的资产 %q: %w", asset, err)
	}
	return scale, nil
}
