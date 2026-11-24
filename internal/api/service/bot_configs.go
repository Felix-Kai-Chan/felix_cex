package service

import (
	"errors"
	"fmt"
	"time"

	"cex-backend/internal/bot"
)

// Bot 参数管理相关的错误。HTTP 层据此映射状态码。
var (
	// ErrBotNotFound 表示请求的 Bot 不在运行时允许列表中。
	ErrBotNotFound = errors.New("Bot 不存在")
	// ErrBotRuntimeDisabled 表示 Bot 运行时未启用，无法读取/更新参数。
	ErrBotRuntimeDisabled = errors.New("Bot 运行时未启用")
)

// BotConfigView 是参数接口的返回体：当前生效配置 + 默认配置 + 生效时间。
type BotConfigView struct {
	BotID     string     `json:"bot_id"`
	Role      bot.Role   `json:"role"`
	Limits    bot.Limits `json:"limits"`
	Defaults  bot.Limits `json:"defaults"`
	UpdatedAt time.Time  `json:"updated_at"`
	UpdatedBy string     `json:"updated_by,omitempty"`
}

// BotConfigService 负责 Bot 参数的读取、校验、持久化与热更新。
//
// 顺序固定为「校验 → 持久化 → 热更新」：
// 任何一步失败都不会让运行时持有未持久化的参数，也不会出现只保存一半的状态。
type BotConfigService struct {
	manager *bot.Manager
	store   bot.ConfigStore
}

// NewBotConfigService 构造参数管理服务。
func NewBotConfigService(manager *bot.Manager, store bot.ConfigStore) *BotConfigService {
	return &BotConfigService{manager: manager, store: store}
}

// Get 返回指定 Bot 当前生效的参数。
func (s *BotConfigService) Get(botID string) (BotConfigView, error) {
	role, limits, err := s.current(botID)
	if err != nil {
		return BotConfigView{}, err
	}
	snap, ok := s.manager.Snapshot(botID)
	updatedAt := time.Now()
	if ok && !snap.LimitsUpdatedAt.IsZero() {
		updatedAt = snap.LimitsUpdatedAt
	}
	return BotConfigView{
		BotID:     botID,
		Role:      role,
		Limits:    limits,
		Defaults:  bot.DefaultLimits(role),
		UpdatedAt: updatedAt,
	}, nil
}

// Update 应用管理端提交的参数补丁：校验 → 持久化 → 热更新。
func (s *BotConfigService) Update(botID, operator string, raw []byte) (BotConfigView, error) {
	role, current, err := s.current(botID)
	if err != nil {
		return BotConfigView{}, err
	}
	next, err := bot.ApplyLimitsPatch(role, current, raw)
	if err != nil {
		return BotConfigView{}, err
	}
	return s.persistAndApply(botID, role, next, operator)
}

// Reset 把指定 Bot 恢复为内置默认参数（同样先持久化再热更新）。
func (s *BotConfigService) Reset(botID, operator string) (BotConfigView, error) {
	role, _, err := s.current(botID)
	if err != nil {
		return BotConfigView{}, err
	}
	return s.persistAndApply(botID, role, bot.DefaultLimits(role), operator)
}

func (s *BotConfigService) persistAndApply(botID string, role bot.Role, limits bot.Limits, operator string) (BotConfigView, error) {
	payload, err := bot.MarshalLimits(limits)
	if err != nil {
		return BotConfigView{}, fmt.Errorf("编码 Bot 参数失败: %w", err)
	}
	if s.store == nil {
		return BotConfigView{}, errors.New("Bot 参数存储未启用")
	}
	// 先落库：持久化失败时绝不更新运行时参数。
	if err := s.store.SaveBotConfig(botID, payload, operator); err != nil {
		return BotConfigView{}, fmt.Errorf("保存 Bot 参数失败: %w", err)
	}
	applied, err := s.manager.UpdateLimits(botID, limits)
	if err != nil {
		// 已落库但运行时拒绝：明确报错，配置将在下次启动或下次保存时生效。
		return BotConfigView{}, fmt.Errorf("参数已保存但热更新失败: %w", err)
	}
	return BotConfigView{
		BotID:     botID,
		Role:      role,
		Limits:    applied,
		Defaults:  bot.DefaultLimits(role),
		UpdatedAt: time.Now(),
		UpdatedBy: operator,
	}, nil
}

func (s *BotConfigService) current(botID string) (bot.Role, bot.Limits, error) {
	if s.manager == nil {
		return "", bot.Limits{}, ErrBotRuntimeDisabled
	}
	role, ok := s.manager.Role(botID)
	if !ok {
		return "", bot.Limits{}, ErrBotNotFound
	}
	limits, ok := s.manager.Limits(botID)
	if !ok {
		return "", bot.Limits{}, ErrBotNotFound
	}
	return role, limits, nil
}
