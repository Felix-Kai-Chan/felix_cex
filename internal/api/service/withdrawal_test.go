package service_test

import (
	"context"
	"errors"
	"math/big"
	"strings"
	"sync"
	"testing"
	"time"

	"cex-backend/internal/api/service"
	"cex-backend/internal/evmsign"
	"cex-backend/internal/money"
	"cex-backend/internal/persistence"
)

// 固定测试私钥（仅用于单元测试的公开样例，不对应任何有资产的地址）。
const (
	testPrivHex = "45e915b64cc4718f5e0b1167af52946d3c02d797ee61044c07f6eccfe2c0f46c"
	testFrom    = "0xc930042Ff84A939E19a0562bcA6A0023B4BA067C"
	testTarget  = "0xdEaD00000000000000000000000000000000Beef"
)

type wdFakeStore struct {
	mu    sync.Mutex
	rows  map[string]*persistence.WithdrawalModel
	spent map[string]map[string]bool // userID -> withdrawalID（模拟已占用余额）
}

func newFakeStore() *wdFakeStore {
	return &wdFakeStore{rows: map[string]*persistence.WithdrawalModel{}, spent: map[string]map[string]bool{}}
}

func (f *wdFakeStore) insufficient(userID string) bool {
	return len(f.spent[userID]) > 0
}

func (f *wdFakeStore) CreateAndFreeze(userID, requestID, withdrawalID, asset, target, from string, chainID uint64, amount persistence.Units, now time.Time) (*persistence.WithdrawalModel, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, row := range f.rows {
		if row.UserID == userID && row.ClientRequestID == requestID {
			cp := *row
			return &cp, nil
		}
	}
	if f.insufficient(userID) {
		return nil, errors.New("余额不足或并发冻结冲突")
	}
	row := &persistence.WithdrawalModel{
		WithdrawalID: withdrawalID, UserID: userID, ClientRequestID: requestID,
		Asset: asset, Amount: amount, TargetAddress: target, FromAddress: from,
		ChainID: chainID, Status: persistence.WithdrawalPending, CreatedAt: now, UpdatedAt: now,
	}
	f.rows[withdrawalID] = row
	cp := *row
	return &cp, nil
}

func (f *wdFakeStore) ByIDForUser(userID, id string) (*persistence.WithdrawalModel, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	row, ok := f.rows[id]
	if !ok || row.UserID != userID {
		return nil, persistence.ErrWithdrawalNotFound
	}
	cp := *row
	return &cp, nil
}

func (f *wdFakeStore) ListByUser(string, int, int) ([]persistence.WithdrawalModel, error) {
	return nil, nil
}

func (f *wdFakeStore) Pending(limit int) ([]persistence.WithdrawalModel, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]persistence.WithdrawalModel, 0, len(f.rows))
	for _, row := range f.rows {
		switch row.Status {
		case persistence.WithdrawalPending, persistence.WithdrawalBroadcastUnknown,
			persistence.WithdrawalBroadcast, persistence.WithdrawalConfirming:
			out = append(out, *row)
		}
	}
	return out, nil
}

func (f *wdFakeStore) SetPrepared(id string, nonce uint64, hash, raw string, now time.Time) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	row, ok := f.rows[id]
	if !ok {
		return persistence.ErrWithdrawalNotFound
	}
	if row.Status != persistence.WithdrawalPending || row.Nonce != nil {
		return persistence.ErrWithdrawalState
	}
	h := hash
	row.Nonce = &nonce
	row.TxHash = &h
	row.SignedRawTx = raw
	row.UpdatedAt = now
	return nil
}

func (f *wdFakeStore) MarkBroadcast(id, status string, now time.Time) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	row := f.rows[id]
	if row.Status == persistence.WithdrawalPending || row.Status == persistence.WithdrawalBroadcastUnknown {
		row.Status = status
		row.UpdatedAt = now
	}
	return nil
}

func (f *wdFakeStore) MarkUnknown(id, reason string, now time.Time) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	row := f.rows[id]
	if row.Status == persistence.WithdrawalPending || row.Status == persistence.WithdrawalBroadcastUnknown {
		row.Status = persistence.WithdrawalBroadcastUnknown
		row.FailureReason = reason
		row.UpdatedAt = now
	}
	return nil
}

func (f *wdFakeStore) UpdateConfirming(id string, now time.Time) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	row := f.rows[id]
	if row.Status == persistence.WithdrawalBroadcast || row.Status == persistence.WithdrawalConfirming {
		row.Status = persistence.WithdrawalConfirming
		row.UpdatedAt = now
	}
	return nil
}

func (f *wdFakeStore) Complete(id string, now time.Time) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	row := f.rows[id]
	if row.Status == persistence.WithdrawalCompleted {
		return nil
	}
	if row.Status != persistence.WithdrawalConfirming && row.Status != persistence.WithdrawalBroadcast {
		return persistence.ErrWithdrawalState
	}
	row.Status = persistence.WithdrawalCompleted
	row.ConfirmedAt = &now
	row.UpdatedAt = now
	return nil
}

func (f *wdFakeStore) FailAndUnfreeze(id, reason string, now time.Time) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	row := f.rows[id]
	if row.Status == persistence.WithdrawalFailed {
		return nil
	}
	row.Status = persistence.WithdrawalFailed
	row.FailureReason = reason
	row.UpdatedAt = now
	return nil
}

type fakeRPC struct {
	mu       sync.Mutex
	receipts map[string]*evmsign.Receipt
	nonce    uint64
	gasPrice *big.Int
	sendErr  error
	sent     []string
}

func newFakeRPC() *fakeRPC {
	return &fakeRPC{receipts: map[string]*evmsign.Receipt{}, gasPrice: big.NewInt(1_000_000_000)}
}

func (r *fakeRPC) ChainID(_ context.Context) (uint64, error) { return 11155111, nil }

func (r *fakeRPC) TransactionCount(_ context.Context, _ string) (uint64, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.nonce, nil
}

func (r *fakeRPC) GasPrice(_ context.Context) (*big.Int, error) { return r.gasPrice, nil }

func (r *fakeRPC) SendRawTransaction(_ context.Context, raw string) (string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.sendErr != nil {
		return "", r.sendErr
	}
	r.sent = append(r.sent, raw)
	sum := evmsign.Keccak256([]byte(raw))
	return "0x" + hexString(sum), nil
}

func (r *fakeRPC) TransactionReceipt(_ context.Context, hash string) (*evmsign.Receipt, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.receipts[hash], nil
}

func (r *fakeRPC) BlockNumber(_ context.Context) (uint64, error) { return 5000, nil }

func hexString(b []byte) string {
	const digits = "0123456789abcdef"
	out := make([]byte, 0, len(b)*2)
	for _, c := range b {
		out = append(out, digits[c>>4], digits[c&0x0f])
	}
	return string(out)
}

type fakeWallet struct{ list []persistence.WalletModel }

func (f fakeWallet) ListByUser(string) ([]persistence.WalletModel, error) { return f.list, nil }

func ethUnits(t *testing.T, text string) persistence.Units {
	t.Helper()
	u, err := money.ParseETHDecimal(text)
	if err != nil {
		t.Fatalf("解析金额 %s 失败: %v", text, err)
	}
	return persistence.Units(u)
}

func newSvc(store service.WithdrawalStore, wallets service.WalletLister, rpc service.WithdrawalRPC, confirmations uint64) *service.WithdrawalService {
	return service.NewWithdrawalService(store, wallets, rpc, service.WithdrawalConfig{
		PrivateKey: testPrivHex, FromAddress: testFrom, ChainID: 11155111, Confirmations: confirmations,
	}, nil)
}

func TestWithdrawalDisabledWithoutKey(t *testing.T) {
	svc := service.NewWithdrawalService(newFakeStore(), fakeWallet{}, newFakeRPC(), service.WithdrawalConfig{FromAddress: testFrom, ChainID: 11155111}, nil)
	if svc.Enabled() {
		t.Fatal("缺少私钥时提款必须保持关闭")
	}
	if _, err := svc.Request("u1", "r1", "ETH", "1"); !errors.Is(err, service.ErrWithdrawalDisabled) {
		t.Fatalf("期望 ErrWithdrawalDisabled，实际 %v", err)
	}
}

func TestWithdrawalRejectsMismatchedKeyAndAddress(t *testing.T) {
	svc := service.NewWithdrawalService(newFakeStore(), fakeWallet{}, newFakeRPC(), service.WithdrawalConfig{
		PrivateKey: testPrivHex, FromAddress: "0x1111111111111111111111111111111111111111", ChainID: 11155111,
	}, nil)
	if svc.Enabled() {
		t.Fatal("私钥推导地址与配置地址不一致时必须拒绝启用")
	}
}

func TestWithdrawalRequestValidation(t *testing.T) {
	rpc := newFakeRPC()
	store := newFakeStore()
	wallets := fakeWallet{list: []persistence.WalletModel{{UserID: "u1", Address: testTarget, ChainID: 11155111, Status: "ACTIVE"}}}
	svc := newSvc(store, wallets, rpc, 1)
	if !svc.Enabled() {
		t.Fatal("service 应启用")
	}

	if _, err := svc.Request("u1", "r-btc", "BTC", "1"); !errors.Is(err, service.ErrWithdrawalAsset) {
		t.Fatalf("非 ETH 资产应拒绝: %v", err)
	}
	for _, bad := range []string{"", "abc", "0", "0.000000001", "-1", "1e-8"} {
		if _, err := svc.Request("u1", "r-bad", "ETH", bad); err == nil {
			t.Fatalf("非法金额 %q 应被拒绝", bad)
		}
	}
	// 未绑定钱包
	svcNoWallet := newSvc(newFakeStore(), fakeWallet{}, rpc, 1)
	if _, err := svcNoWallet.Request("u1", "r-nw", "ETH", "0.1"); !errors.Is(err, service.ErrWithdrawalNoWallet) {
		t.Fatalf("未绑定钱包应拒绝: %v", err)
	}

	row, err := svc.Request("u1", "r-ok", "ETH", "1.5")
	if err != nil {
		t.Fatalf("提款创建失败: %v", err)
	}
	if row.Status != persistence.WithdrawalPending || row.TargetAddress != testTarget || row.FromAddress != testFrom {
		t.Fatalf("提款记录字段不正确: %+v", row)
	}
	if row.Amount.Int64() != 150000000 {
		t.Fatalf("金额内部单位应为 150000000，实际 %d", row.Amount.Int64())
	}
	// 相同 request_id 幂等
	again, err := svc.Request("u1", "r-ok", "ETH", "1.5")
	if err != nil || again.WithdrawalID != row.WithdrawalID {
		t.Fatalf("相同请求应返回同一提款记录")
	}
}

func TestWithdrawalInsufficientBalance(t *testing.T) {
	store := newFakeStore()
	store.spent["u1"] = map[string]bool{"wd_existing": true}
	svc := newSvc(store, fakeWallet{list: []persistence.WalletModel{{UserID: "u1", Address: testTarget, ChainID: 11155111, Status: "ACTIVE"}}}, newFakeRPC(), 1)
	if _, err := svc.Request("u1", "r-ins", "ETH", "0.01"); !errors.Is(err, service.ErrWithdrawalInsufficient) {
		t.Fatalf("余额不足应被拒绝: %v", err)
	}
}

func TestWorkerSignsPersistsThenBroadcasts(t *testing.T) {
	store := newFakeStore()
	rpc := newFakeRPC()
	rpc.nonce = 7
	svc := newSvc(store, fakeWallet{}, rpc, 2)
	if _, err := store.CreateAndFreeze("u1", "r-w", "wd_w", "ETH", testTarget, testFrom, 11155111, ethUnits(t, "0.01"), time.Now()); err != nil {
		t.Fatalf("冻结失败: %v", err)
	}

	if err := svc.Tick(context.Background()); err != nil {
		t.Fatalf("tick1 失败: %v", err)
	}
	row := store.rows["wd_w"]
	if row.TxHash == nil || row.Nonce == nil || row.SignedRawTx == "" {
		t.Fatal("签名后必须先持久化 hash/nonce/原始交易")
	}
	if *row.Nonce != 7 {
		t.Fatalf("nonce 应为 7，实际 %d", *row.Nonce)
	}
	if row.Status != persistence.WithdrawalBroadcast {
		t.Fatalf("广播成功后期望 BROADCAST，实际 %s", row.Status)
	}
	firstHash := *row.TxHash
	firstRaw := row.SignedRawTx

	// 无回执时重播同一笔原始交易
	if err := svc.Tick(context.Background()); err != nil {
		t.Fatalf("tick2 失败: %v", err)
	}
	row = store.rows["wd_w"]
	if *row.TxHash != firstHash || row.SignedRawTx != firstRaw {
		t.Fatal("重播不得更换交易或 nonce")
	}
	if len(rpc.sent) != 2 || rpc.sent[0] != rpc.sent[1] {
		t.Fatalf("两次广播必须是同一原始交易，实际 %d 次", len(rpc.sent))
	}

	// 达到确认数后完成
	rpc.receipts[firstHash] = &evmsign.Receipt{Status: "0x1", BlockNumber: "0x1387"} // 4999：2 个确认刚好达标
	if err := svc.Tick(context.Background()); err != nil {
		t.Fatalf("tick3 失败: %v", err)
	}
	// 回执照得且确认数达标后完成
	row = store.rows["wd_w"]
	if row.Status != persistence.WithdrawalCompleted {
		t.Fatalf("应完成，实际 %s", row.Status)
	}
	if row.ConfirmedAt == nil {
		t.Fatal("应记录 confirmed_at")
	}
}

func TestWorkerWaitsForConfirmations(t *testing.T) {
	store := newFakeStore()
	rpc := newFakeRPC()
	rpc.nonce = 1
	svc := newSvc(store, fakeWallet{}, rpc, 12)
	if _, err := store.CreateAndFreeze("u1", "r-c", "wd_c", "ETH", testTarget, testFrom, 11155111, ethUnits(t, "0.1"), time.Now()); err != nil {
		t.Fatalf("冻结失败: %v", err)
	}
	if err := svc.Tick(context.Background()); err != nil {
		t.Fatalf("tick1: %v", err)
	}
	row := store.rows["wd_c"]
	// 最新块 5000、回执块 4999 → 仅 2 个确认，远未达到 12
	rpc.receipts[*row.TxHash] = &evmsign.Receipt{Status: "0x1", BlockNumber: "0x1387"}
	if err := svc.Tick(context.Background()); err != nil {
		t.Fatalf("tick2: %v", err)
	}
	if store.rows["wd_c"].Status == persistence.WithdrawalCompleted {
		t.Fatal("未达到确认数不得完成")
	}
}

func TestBroadcastUnknownKeepsFrozenAndRetries(t *testing.T) {
	store := newFakeStore()
	rpc := newFakeRPC()
	rpc.nonce = 3
	rpc.sendErr = errors.New("rpc timeout")
	svc := newSvc(store, fakeWallet{}, rpc, 1)
	if _, err := store.CreateAndFreeze("u1", "r-u", "wd_u", "ETH", testTarget, testFrom, 11155111, ethUnits(t, "0.02"), time.Now()); err != nil {
		t.Fatalf("冻结失败: %v", err)
	}
	if err := svc.Tick(context.Background()); err != nil {
		t.Fatalf("tick1: %v", err)
	}
	row := store.rows["wd_u"]
	if row.Status != persistence.WithdrawalBroadcastUnknown {
		t.Fatalf("广播结果未知应为 BROADCAST_UNKNOWN，实际 %s", row.Status)
	}
	if row.Status == persistence.WithdrawalFailed {
		t.Fatal("广播结果未知绝不能退款")
	}
	raw := row.SignedRawTx
	if raw == "" {
		t.Fatal("签名原始交易必须已持久化，便于原交易重试")
	}

	// RPC 恢复后按原交易重播成功
	rpc.sendErr = nil
	if err := svc.Tick(context.Background()); err != nil {
		t.Fatalf("tick2: %v", err)
	}
	row = store.rows["wd_u"]
	if row.Status != persistence.WithdrawalBroadcast {
		t.Fatalf("重试成功后应 BROADCAST，实际 %s", row.Status)
	}
	if row.SignedRawTx != raw {
		t.Fatal("重试必须复用同一已签名交易")
	}
}

func TestReceiptStatusZeroUnfreezes(t *testing.T) {
	store := newFakeStore()
	rpc := newFakeRPC()
	rpc.nonce = 2
	svc := newSvc(store, fakeWallet{}, rpc, 1)
	if _, err := store.CreateAndFreeze("u1", "r-f", "wd_f", "ETH", testTarget, testFrom, 11155111, ethUnits(t, "0.03"), time.Now()); err != nil {
		t.Fatalf("冻结失败: %v", err)
	}
	if err := svc.Tick(context.Background()); err != nil {
		t.Fatalf("tick1: %v", err)
	}
	row := store.rows["wd_f"]
	rpc.receipts[*row.TxHash] = &evmsign.Receipt{Status: "0x0", BlockNumber: "0x100"}
	if err := svc.Tick(context.Background()); err != nil {
		t.Fatalf("tick2: %v", err)
	}
	if store.rows["wd_f"].Status != persistence.WithdrawalFailed {
		t.Fatalf("receipt status=0 应解冻失败，实际 %s", store.rows["wd_f"].Status)
	}
}

func TestRestartResumesFromPersistedRawTx(t *testing.T) {
	store := newFakeStore()
	rpc := newFakeRPC()
	rpc.nonce = 9
	svc := newSvc(store, fakeWallet{}, rpc, 1)
	if _, err := store.CreateAndFreeze("u1", "r-x", "wd_x", "ETH", testTarget, testFrom, 11155111, ethUnits(t, "0.05"), time.Now()); err != nil {
		t.Fatalf("冻结失败: %v", err)
	}
	// 模拟「已签名入库但广播结果未知」后进程重启
	hash, raw, err := evmsign.SignNativeETH(mustKey(t), 11155111, 9, big.NewInt(1_000_000_000), big.NewInt(50_000_000_000_000_000), testTarget)
	if err != nil {
		t.Fatalf("签名失败: %v", err)
	}
	if err := store.SetPrepared("wd_x", 9, hash, raw, time.Now()); err != nil {
		t.Fatalf("持久化签名交易失败: %v", err)
	}
	// 重启后的第一次 tick 必须用原交易恢复，不得重新签名
	if err := svc.Tick(context.Background()); err != nil {
		t.Fatalf("恢复 tick 失败: %v", err)
	}
	if len(rpc.sent) != 1 || rpc.sent[0] != raw {
		t.Fatal("重启后必须广播已持久化的原始交易")
	}
	if *store.rows["wd_x"].TxHash != hash {
		t.Fatal("重启后不得更换交易 Hash")
	}
}

func mustKey(t *testing.T) *evmsign.PrivateKey {
	t.Helper()
	key, err := evmsign.ParsePrivateKey(testPrivHex)
	if err != nil {
		t.Fatalf("解析测试私钥失败: %v", err)
	}
	return key
}

func TestSigningUsesSepoliaChainID(t *testing.T) {
	key := mustKey(t)
	value := big.NewInt(1_000_000_000_000_000_000)
	hash, raw, err := evmsign.SignNativeETH(key, 11155111, 0, big.NewInt(1), value, testTarget)
	if err != nil {
		t.Fatalf("签名失败: %v", err)
	}
	if len(raw) <= 2 || len(hash) != 66 {
		t.Fatalf("交易 hex 长度异常: raw=%d hash=%d", len(raw), len(hash))
	}
	// 同参数重新签名必须得到相同交易（ECDSA 确定性 + EIP-155 编码）
	hash2, raw2, err := evmsign.SignNativeETH(key, 11155111, 0, big.NewInt(1), value, testTarget)
	if err != nil {
		t.Fatalf("重复签名失败: %v", err)
	}
	if hash2 != hash || raw2 != raw {
		t.Fatal("相同参数必须产生完全相同的签名交易（不得生成第二笔不同交易）")
	}
	// 不同 chainID 必须产出不同交易
	if _, rawOther, _ := evmsign.SignNativeETH(key, 1, 0, big.NewInt(1), value, testTarget); rawOther == raw {
		t.Fatal("不同 chain_id 必须产生不同交易")
	}
}

func TestPrivateKeyAddressDerivation(t *testing.T) {
	addr, err := evmsign.PrivateKeyAddress(mustKey(t))
	if err != nil {
		t.Fatalf("推导地址失败: %v", err)
	}
	if addr != testFrom {
		t.Fatalf("私钥推导地址与预期不一致: %s", addr)
	}
	if _, err := evmsign.ParsePrivateKey("nothex"); err == nil {
		t.Fatal("非法私钥必须被拒绝")
	}
}

// 提款未启用时必须给出准确且不含私钥的安全原因，供公开配置接口如实上报。
func TestWithdrawalDisabledReason(t *testing.T) {
	cases := []struct {
		name         string
		cfg          service.WithdrawalConfig
		wantContains string
	}{
		{
			name:         "缺少私钥",
			cfg:          service.WithdrawalConfig{FromAddress: testFrom, ChainID: 11155111},
			wantContains: "私钥未配置",
		},
		{
			name:         "缺少收款地址",
			cfg:          service.WithdrawalConfig{PrivateKey: testPrivHex, ChainID: 11155111},
			wantContains: "收款地址未配置",
		},
		{
			name:         "私钥与收款地址不一致",
			cfg:          service.WithdrawalConfig{PrivateKey: testPrivHex, FromAddress: "0x1111111111111111111111111111111111111111", ChainID: 11155111},
			wantContains: "不一致",
		},
		{
			name:         "私钥无法解析",
			cfg:          service.WithdrawalConfig{PrivateKey: "not-a-key", FromAddress: testFrom, ChainID: 11155111},
			wantContains: "无法解析",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			svc := service.NewWithdrawalService(newFakeStore(), fakeWallet{}, newFakeRPC(), tc.cfg, nil)
			if svc.Enabled() {
				t.Fatal("配置异常时提款服务必须保持关闭")
			}
			reason := svc.DisabledReason()
			if !strings.Contains(reason, tc.wantContains) {
				t.Fatalf("原因不准确: %q 不含 %q", reason, tc.wantContains)
			}
			if strings.Contains(reason, testPrivHex) {
				t.Fatal("禁用原因绝不能包含私钥内容")
			}
			if strings.Contains(reason, "not-a-key") {
				t.Fatal("禁用原因绝不能回显私钥原文")
			}
		})
	}

	enabled := newSvc(newFakeStore(), fakeWallet{}, newFakeRPC(), 12)
	if !enabled.Enabled() {
		t.Fatal("私钥与收款地址匹配时提款服务必须启用")
	}
	if reason := enabled.DisabledReason(); reason != "" {
		t.Fatalf("已启用时不应有禁用原因: %q", reason)
	}
}
