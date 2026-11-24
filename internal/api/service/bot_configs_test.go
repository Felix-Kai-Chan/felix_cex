package service_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"cex-backend/internal/api/service"
	"cex-backend/internal/bot"
)

// stubGateway 是最小可用的 Gateway 实现：参数管理测试不需要任何真实撮合。
type stubGateway struct{}

func (stubGateway) PlaceOrder(context.Context, bot.PlaceOrderRequest) (*bot.PlaceOrderResult, error) {
	return nil, errors.New("测试环境不应下单")
}
func (stubGateway) CancelOrder(context.Context, string) error { return nil }
func (stubGateway) ListOpenOrders(context.Context, string) ([]bot.OrderView, error) {
	return nil, nil
}
func (stubGateway) ListTrades(context.Context, int) ([]bot.TradeView, error) { return nil, nil }
func (stubGateway) GetBalance(_ context.Context, asset string) (*bot.BalanceView, error) {
	return &bot.BalanceView{Asset: asset, Available: "0", Frozen: "0", Total: "0"}, nil
}
func (stubGateway) GetDepth(context.Context, string, int) (*bot.DepthView, error) {
	return &bot.DepthView{Symbol: "BTC/USDT"}, nil
}

type savedConfig struct {
	botID     string
	payload   []byte
	updatedBy string
}

type fakeStore struct {
	loaded  map[string][]byte
	saves   []savedConfig
	loadErr error
	saveErr error
}

func (f *fakeStore) LoadBotConfigs() (map[string][]byte, error) {
	if f.loadErr != nil {
		return nil, f.loadErr
	}
	return f.loaded, nil
}

func (f *fakeStore) SaveBotConfig(botID string, limits []byte, updatedBy string) error {
	if f.saveErr != nil {
		return f.saveErr
	}
	f.saves = append(f.saves, savedConfig{botID: botID, payload: limits, updatedBy: updatedBy})
	return nil
}

func newTestManager(t *testing.T) *bot.Manager {
	t.Helper()
	manager := bot.NewManager()
	for _, cfg := range []bot.Config{
		{ID: "maker", Name: "Maker Bot", Role: bot.RoleMaker, UserID: "bot_maker", Symbol: "BTC/USDT", Limits: bot.DefaultLimits(bot.RoleMaker)},
		{ID: "taker-a", Name: "Taker Bot A", Role: bot.RoleTakerBuy, UserID: "bot_taker_a", Symbol: "BTC/USDT", Limits: bot.DefaultLimits(bot.RoleTakerBuy)},
		{ID: "taker-b", Name: "Taker Bot B", Role: bot.RoleTakerSell, UserID: "bot_taker_b", Symbol: "BTC/USDT", Limits: bot.DefaultLimits(bot.RoleTakerSell)},
	} {
		b, err := bot.New(cfg, stubGateway{}, nil)
		if err != nil {
			t.Fatalf("New(%s): %v", cfg.ID, err)
		}
		if err := manager.Add(b); err != nil {
			t.Fatalf("Add(%s): %v", cfg.ID, err)
		}
	}
	return manager
}

func TestBotConfigServiceGetReturnsCurrentAndDefaults(t *testing.T) {
	manager := newTestManager(t)
	svc := service.NewBotConfigService(manager, &fakeStore{})

	view, err := svc.Get("taker-a")
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if view.Role != bot.RoleTakerBuy {
		t.Fatalf("role = %s, want taker_buy", view.Role)
	}
	if view.Limits.MaxPositionBase != "1.00" {
		t.Fatalf("limits.MaxPositionBase = %s, want 1.00", view.Limits.MaxPositionBase)
	}
	if view.Defaults.MaxPositionBase != "1.00" {
		t.Fatalf("defaults.MaxPositionBase = %s, want 1.00", view.Defaults.MaxPositionBase)
	}
}

func TestBotConfigServiceUpdatePersistsThenApplies(t *testing.T) {
	manager := newTestManager(t)
	store := &fakeStore{}
	svc := service.NewBotConfigService(manager, store)

	view, err := svc.Update("taker-b", "admin1", []byte(`{"min_reserve_base":"0.10","max_order_notional":"4000"}`))
	if err != nil {
		t.Fatalf("Update: %v", err)
	}
	if len(store.saves) != 1 {
		t.Fatalf("期望持久化 1 次，实际 %d", len(store.saves))
	}
	if store.saves[0].botID != "taker-b" || store.saves[0].updatedBy != "admin1" {
		t.Fatalf("持久化记录异常: %+v", store.saves[0])
	}
	if !strings.Contains(string(store.saves[0].payload), `"min_reserve_base":"0.10"`) {
		t.Fatalf("持久化内容缺少新参数: %s", store.saves[0].payload)
	}
	if view.Limits.MinReserveBase != "0.10" || view.Limits.MaxOrderNotional != "4000" {
		t.Fatalf("返回的生效参数不正确: %+v", view.Limits)
	}
	// 运行时确实生效。
	got, _ := manager.Limits("taker-b")
	if got.MinReserveBase != "0.10" {
		t.Fatalf("运行时未生效: %s", got.MinReserveBase)
	}
	// 其他 Bot 不受影响。
	other, _ := manager.Limits("maker")
	if other.MinReserveBase != "0" {
		t.Fatalf("其他 Bot 被连带修改: %s", other.MinReserveBase)
	}
}

func TestBotConfigServicePersistFailureDoesNotApply(t *testing.T) {
	manager := newTestManager(t)
	store := &fakeStore{saveErr: errors.New("db down")}
	svc := service.NewBotConfigService(manager, store)

	if _, err := svc.Update("maker", "admin1", []byte(`{"max_position_base":"9"}`)); err == nil {
		t.Fatalf("期望保存失败返回错误")
	}
	got, _ := manager.Limits("maker")
	if got.MaxPositionBase != "2.50" {
		t.Fatalf("保存失败却应用了未持久化配置: %s", got.MaxPositionBase)
	}
}

func TestBotConfigServiceRejectsInvalidPatchWithoutSaving(t *testing.T) {
	manager := newTestManager(t)
	store := &fakeStore{}
	svc := service.NewBotConfigService(manager, store)

	if _, err := svc.Update("maker", "admin1", []byte(`{"min_buy_qty":"0.09","max_buy_qty":"0.01"}`)); err == nil {
		t.Fatalf("期望最小数量大于最大数量被拒绝")
	}
	if len(store.saves) != 0 {
		t.Fatalf("校验失败不应写库，实际 %d 次", len(store.saves))
	}
	if _, err := svc.Update("maker", "admin1", []byte(`{"unknown_field":"1"}`)); err == nil {
		t.Fatalf("期望未知字段被拒绝")
	}
}

func TestBotConfigServiceUnknownBot(t *testing.T) {
	manager := newTestManager(t)
	svc := service.NewBotConfigService(manager, &fakeStore{})
	if _, err := svc.Update("bot_maker", "admin1", []byte(`{"max_active_orders":2}`)); !errors.Is(err, service.ErrBotNotFound) {
		t.Fatalf("期望 ErrBotNotFound（账户名不能作为 Bot ID），实际 %v", err)
	}
	if _, err := svc.Get("nope"); !errors.Is(err, service.ErrBotNotFound) {
		t.Fatalf("期望 ErrBotNotFound，实际 %v", err)
	}
}

func TestBotConfigServiceRuntimeDisabled(t *testing.T) {
	svc := service.NewBotConfigService(nil, &fakeStore{})
	if _, err := svc.Get("maker"); !errors.Is(err, service.ErrBotRuntimeDisabled) {
		t.Fatalf("期望 ErrBotRuntimeDisabled，实际 %v", err)
	}
}

func TestBotConfigServiceResetRestoresDefaults(t *testing.T) {
	manager := newTestManager(t)
	store := &fakeStore{}
	svc := service.NewBotConfigService(manager, store)

	if _, err := svc.Update("maker", "admin1", []byte(`{"max_position_base":"7"}`)); err != nil {
		t.Fatalf("Update: %v", err)
	}
	view, err := svc.Reset("maker", "admin1")
	if err != nil {
		t.Fatalf("Reset: %v", err)
	}
	if view.Limits.MaxPositionBase != bot.DefaultLimits(bot.RoleMaker).MaxPositionBase {
		t.Fatalf("Reset 未恢复默认值: %s", view.Limits.MaxPositionBase)
	}
	if len(store.saves) != 2 {
		t.Fatalf("Reset 也应持久化，实际 %d 次", len(store.saves))
	}
	got, _ := manager.Limits("maker")
	if got.MaxPositionBase != "2.50" {
		t.Fatalf("Reset 未在运行时生效: %s", got.MaxPositionBase)
	}
}
