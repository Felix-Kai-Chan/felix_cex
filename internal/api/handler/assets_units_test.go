package handler

import (
	"errors"
	"testing"

	"cex-backend/internal/money"
	"cex-backend/internal/persistence"
)

// TestFormatAssetAmountETHUsesRechargePrecision 锁定 ETH 的展示精度：
// ETH 只用于链上充值记账，精度是 1e8（money.ETHScale），与交易资产表无关。
func TestFormatAssetAmountETHUsesRechargePrecision(t *testing.T) {
	cases := []struct {
		units int64
		want  string
	}{
		{0, "0"},
		{1, "0.00000001"},
		{100000000, "1"},
		{150000000, "1.5"},
		{123456789, "1.23456789"},
	}
	for _, tc := range cases {
		got, err := formatAssetAmount(money.AssetETH, tc.units)
		if err != nil {
			t.Fatalf("ETH units=%d 不应报错: %v", tc.units, err)
		}
		if got != tc.want {
			t.Fatalf("ETH units=%d 期望 %q，实际 %q", tc.units, tc.want, got)
		}
	}

	// 资产代号比较必须忽略首尾空白与大小写。
	got, err := formatAssetAmount("  eth ", 100000000)
	if err != nil || got != "1" {
		t.Fatalf("小写/带空白的 ETH 代号应正常格式化: %q, %v", got, err)
	}
}

// TestFormatAssetAmountKeepsTradingAssetOutput 证明 BTC/USDT 的输出与修复前逐字一致。
func TestFormatAssetAmountKeepsTradingAssetOutput(t *testing.T) {
	unitSamples := []int64{0, 1, 100000000, 123456789, 10000000000}
	for _, asset := range []string{money.AssetBTC, money.AssetUSDT} {
		for _, units := range unitSamples {
			before, errBefore := formatAssetUnits(asset, units)
			after, errAfter := formatAssetAmount(asset, units)
			if (errBefore == nil) != (errAfter == nil) {
				t.Fatalf("%s units=%d 错误行为改变: before=%v after=%v", asset, units, errBefore, errAfter)
			}
			if before != after {
				t.Fatalf("%s units=%d 输出改变: before=%q after=%q", asset, units, before, after)
			}
		}
	}
}

// TestFormatAssetAmountRejectsUnknownAsset 确保未知资产仍然报错，不会退化成任意精度。
func TestFormatAssetAmountRejectsUnknownAsset(t *testing.T) {
	for _, asset := range []string{"DOGE", "", "   "} {
		if _, err := formatAssetAmount(asset, 1); err == nil {
			t.Fatalf("未知资产 %q 应格式化失败", asset)
		} else if !errors.Is(err, money.ErrUnsupportedAsset) {
			t.Fatalf("未知资产 %q 应返回 ErrUnsupportedAsset，实际 %v", asset, err)
		}
	}
}

// TestETHStaysOutOfTradingAssetScales 是反向保护：
// ETH 不得进入 assetScales / SymbolScales，否则会污染撮合资产白名单。
func TestETHStaysOutOfTradingAssetScales(t *testing.T) {
	if _, err := money.AssetScale(money.AssetETH); !errors.Is(err, money.ErrUnsupportedAsset) {
		t.Fatalf("ETH 不得出现在 assetScales: %v", err)
	}
	if _, err := money.SymbolScales("ETH/USDT"); err == nil {
		t.Fatal("ETH/USDT 不得成为可交易交易对")
	}
	for _, symbol := range []string{"BTC/USDT", "btc/usdt"} {
		if _, err := money.SymbolScales(symbol); err != nil {
			t.Fatalf("既有交易对 %s 不应受影响: %v", symbol, err)
		}
	}
}

// TestNewLedgerItemFormatsETHDEPOSIT 覆盖 ETH DEPOSIT 流水：
// 修复前会因 ETH 未登记在交易资产表而整表 500，现在必须正常返回十进制字符串。
func TestNewLedgerItemFormatsETHDEPOSIT(t *testing.T) {
	entry := &persistence.LedgerModel{
		ID:      1,
		UserID:  "user-alice",
		Asset:   money.AssetETH,
		Amount:  persistence.Units(100000000),
		Balance: persistence.Units(250000000),
		Frozen:  persistence.Units(0),
		Type:    "DEPOSIT",
	}
	item, err := newLedgerItem(entry)
	if err != nil {
		t.Fatalf("ETH 流水不应报错: %v", err)
	}
	if item.Amount != "1" || item.Balance != "2.5" || item.Frozen != "0" {
		t.Fatalf("ETH 流水格式化错误: amount=%q balance=%q frozen=%q", item.Amount, item.Balance, item.Frozen)
	}
	if item.Asset != money.AssetETH || item.Type != "DEPOSIT" {
		t.Fatalf("ETH 流水字段被意外修改: asset=%q type=%q", item.Asset, item.Type)
	}
}

// TestNewLedgerItemKeepsTradingAssetFormat 锁定 BTC/USDT 流水的既有输出。
func TestNewLedgerItemKeepsTradingAssetFormat(t *testing.T) {
	cases := []struct {
		asset   string
		amount  int64
		balance int64
		wantAmt string
		wantBal string
	}{
		{money.AssetBTC, 100000000, 250000000, "1", "2.5"},
		{money.AssetUSDT, 10000000000, 25000000000, "1", "2.5"},
	}
	for _, tc := range cases {
		item, err := newLedgerItem(&persistence.LedgerModel{
			Asset:   tc.asset,
			Amount:  persistence.Units(tc.amount),
			Balance: persistence.Units(tc.balance),
		})
		if err != nil {
			t.Fatalf("%s 流水不应报错: %v", tc.asset, err)
		}
		if item.Amount != tc.wantAmt || item.Balance != tc.wantBal || item.Frozen != "0" {
			t.Fatalf("%s 流水格式化改变: amount=%q balance=%q frozen=%q", tc.asset, item.Amount, item.Balance, item.Frozen)
		}
	}
}

// TestNewLedgerItemRejectsUnknownAsset 确保未知资产流水仍返回错误，不会被静默吞掉。
func TestNewLedgerItemRejectsUnknownAsset(t *testing.T) {
	if _, err := newLedgerItem(&persistence.LedgerModel{Asset: "DOGE", Amount: persistence.Units(1)}); err == nil {
		t.Fatal("未知资产流水应返回错误")
	}
}
