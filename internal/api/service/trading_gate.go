package service

import (
	"errors"
	"fmt"
	"sort"
	"sync"
	"time"
)

var (
	// ErrTradingNotReady 表示全局交易门控尚未开放（启动恢复未完成或失败）。
	ErrTradingNotReady = errors.New("交易尚未就绪")
	// ErrSymbolHalted 表示该交易对因资金状态未确定被暂停。
	ErrSymbolHalted = errors.New("交易对已暂停交易")
)

// TradingStatus 是可观测的交易就绪快照。
type TradingStatus struct {
	// Ready 表示全局交易门控是否已开放。
	Ready bool `json:"ready"`
	// Reason 是未就绪或失败的原因。
	Reason string `json:"reason,omitempty"`
	// HaltedSymbols 记录被暂停的交易对及原因，调用方不得据此推断其他交易对可交易。
	HaltedSymbols map[string]string `json:"halted_symbols,omitempty"`
	// ReadyAt 是门控开放时间。
	ReadyAt *time.Time `json:"ready_at,omitempty"`
}

// TradingGate 是全局交易就绪门控。
//
// 语义：
//   - 新建后默认关闭，只有显式 MarkReady 才开放；
//   - 任一交易对被暂停（HaltSymbol）后，MarkReady 一律失败，避免把
//     "部分交易对不可交易"误报成"系统可交易"；
//   - 门控状态是粘性的：一旦 MarkFailed/HaltSymbol，本次进程生命周期内
//     不会自动恢复，必须修复后重启并重新通过启动检查。
type TradingGate struct {
	mu      sync.RWMutex
	ready   bool
	reason  string
	readyAt *time.Time
	halted  map[string]string
}

// NewTradingGate 创建默认关闭的交易门控。
func NewTradingGate() *TradingGate {
	return &TradingGate{
		ready:  false,
		reason: "启动恢复尚未完成",
		halted: make(map[string]string),
	}
}

// MarkReady 在全部启动恢复步骤通过后开放交易。
// 存在被暂停的交易对时返回错误并且保持关闭。
func (g *TradingGate) MarkReady() error {
	g.mu.Lock()
	defer g.mu.Unlock()

	if len(g.halted) > 0 {
		g.ready = false
		g.reason = fmt.Sprintf("存在 %d 个未解决的交易对故障，拒绝开放交易", len(g.halted))
		return fmt.Errorf("%w: %s", ErrTradingNotReady, g.haltedSymbolsLocked())
	}
	g.ready = true
	g.reason = ""
	now := time.Now()
	g.readyAt = &now
	return nil
}

// MarkFailed 记录启动失败原因并保持交易关闭。
func (g *TradingGate) MarkFailed(err error) {
	if err == nil {
		return
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	g.ready = false
	g.reason = err.Error()
}

// HaltSymbol 暂停单个交易对。该暂停是粘性的，不会被后续重建流程清除。
func (g *TradingGate) HaltSymbol(symbol string, err error) {
	if symbol == "" {
		return
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if err == nil {
		err = ErrSymbolHalted
	}
	if _, exists := g.halted[symbol]; !exists {
		g.halted[symbol] = err.Error()
	}
	// 只要存在未解决故障，全局门控立即关闭。
	g.ready = false
	if g.reason == "" {
		g.reason = fmt.Sprintf("交易对 %s 存在未解决故障", symbol)
	}
}

// ClearSymbol 只在人工确认修复后清除单交易对暂停。
func (g *TradingGate) ClearSymbol(symbol string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	delete(g.halted, symbol)
}

// IsReady 报告全局交易门控是否开放。
func (g *TradingGate) IsReady() bool {
	g.mu.RLock()
	defer g.mu.RUnlock()
	return g.ready
}

// CheckReady 只校验全局门控状态（不区分交易对）。
func (g *TradingGate) CheckReady() error {
	g.mu.RLock()
	defer g.mu.RUnlock()
	if g.ready {
		return nil
	}
	reason := g.reason
	if reason == "" {
		reason = "启动恢复尚未完成"
	}
	return fmt.Errorf("%w: %s", ErrTradingNotReady, reason)
}

// CheckSymbol 校验该交易对当前是否允许交易。
func (g *TradingGate) CheckSymbol(symbol string) error {
	g.mu.RLock()
	defer g.mu.RUnlock()

	if reason, halted := g.halted[symbol]; halted {
		return fmt.Errorf("%w: %s: %s", ErrSymbolHalted, symbol, reason)
	}
	if !g.ready {
		reason := g.reason
		if reason == "" {
			reason = "启动恢复尚未完成"
		}
		return fmt.Errorf("%w: %s", ErrTradingNotReady, reason)
	}
	return nil
}

// Status 返回当前门控快照，用于 /ready 与 /health。
func (g *TradingGate) Status() TradingStatus {
	g.mu.RLock()
	defer g.mu.RUnlock()

	status := TradingStatus{
		Ready:  g.ready,
		Reason: g.reason,
	}
	if g.readyAt != nil {
		readyAt := *g.readyAt
		status.ReadyAt = &readyAt
	}
	if len(g.halted) > 0 {
		status.HaltedSymbols = make(map[string]string, len(g.halted))
		for symbol, reason := range g.halted {
			status.HaltedSymbols[symbol] = reason
		}
	}
	return status
}

func (g *TradingGate) haltedSymbolsLocked() string {
	symbols := make([]string, 0, len(g.halted))
	for symbol := range g.halted {
		symbols = append(symbols, symbol)
	}
	sort.Strings(symbols)
	out := ""
	for i, symbol := range symbols {
		if i > 0 {
			out += ", "
		}
		out += symbol
	}
	return out
}
