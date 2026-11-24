package service

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"math/big"
	"strings"
	"sync"
	"time"

	"cex-backend/internal/evmsign"
	"cex-backend/internal/money"
	"cex-backend/internal/persistence"
)

var (
	ErrWithdrawalDisabled     = errors.New("提款功能未启用：缺少有效的 SEPOLIA_PRIVATE_KEY")
	ErrWithdrawalNoWallet     = errors.New("当前账户尚未绑定 Sepolia 钱包，无法提款")
	ErrWithdrawalAsset        = errors.New("仅支持原生 ETH（Sepolia）提款")
	ErrWithdrawalAmount       = errors.New("提款金额非法：必须大于 0 且最多 8 位小数")
	ErrWithdrawalInsufficient = errors.New("可用余额不足")
	ErrSenderKeyMismatch      = errors.New("SEPOLIA_PRIVATE_KEY 推导地址与 SEPOLIA_RECEIVE_ADDRESS 不一致")
	ErrWithdrawalUnavailable  = errors.New("提款处理未就绪")
	// ErrWithdrawalTargetIsSender 表示目标地址等于平台发送钱包（自我转账），必须拒绝。
	ErrWithdrawalTargetIsSender = errors.New("提款目标地址与平台发送钱包相同，已拒绝提款")
)

const WithdrawalConfirmationPollInterval = 5 * time.Second

type WithdrawalRPC interface {
	evmsign.Sender
}

type WithdrawalStore interface {
	CreateAndFreeze(userID, requestID, withdrawalID, asset, target, from string, chainID uint64, amount persistence.Units, now time.Time) (*persistence.WithdrawalModel, error)
	ByIDForUser(userID, id string) (*persistence.WithdrawalModel, error)
	ListByUser(userID string, limit, offset int) ([]persistence.WithdrawalModel, error)
	Pending(limit int) ([]persistence.WithdrawalModel, error)
	SetPrepared(id string, nonce uint64, hash, raw string, now time.Time) error
	MarkBroadcast(id, status string, now time.Time) error
	MarkUnknown(id, reason string, now time.Time) error
	UpdateConfirming(id string, now time.Time) error
	Complete(id string, now time.Time) error
	FailAndUnfreeze(id, reason string, now time.Time) error
}

type WalletLister interface {
	ListByUser(userID string) ([]persistence.WalletModel, error)
}

type WithdrawalService struct {
	store     WithdrawalStore
	wallets   WalletLister
	rpc       WithdrawalRPC
	key       *evmsign.PrivateKey
	fromAddr  string
	chainID   uint64
	confirmed uint64
	logger    *slog.Logger
	now       func() time.Time
	// disabledReason 记录提款未启用时的安全原因（不含任何私钥内容），
	// 供公开配置接口向前端准确说明状态，避免把「私钥问题」误报成「收款地址未配置」。
	disabledReason string
	// mu 串行化签名与 nonce 分配：单发送钱包只有一个 nonce 序列，
	// 并发签名会产生 nonce 冲突，必须在此单点串行化。
	mu sync.Mutex
}

type WithdrawalConfig struct {
	PrivateKey    string
	FromAddress   string
	ChainID       uint64
	Confirmations uint64
}

// NewWithdrawalService 构造提款服务。私钥缺失或与公开收款地址不匹配时
// 返回的 service 仍然可用，但 Enabled()=false，接口与 worker 都会安全拒绝。
func NewWithdrawalService(store WithdrawalStore, wallets WalletLister, rpc WithdrawalRPC, cfg WithdrawalConfig, logger *slog.Logger) *WithdrawalService {
	if logger == nil {
		logger = slog.Default()
	}
	svc := &WithdrawalService{store: store, wallets: wallets, rpc: rpc, chainID: cfg.ChainID, confirmed: cfg.Confirmations, logger: logger, now: func() time.Time { return time.Now().UTC() }}
	if svc.confirmed == 0 {
		svc.confirmed = 1
	}
	raw := strings.TrimSpace(cfg.PrivateKey)
	if raw == "" {
		svc.disabledReason = "后端提款私钥未配置，提款功能已关闭"
		logger.Warn("SEPOLIA_PRIVATE_KEY 未配置：提款功能保持关闭")
		return svc
	}
	key, err := evmsign.ParsePrivateKey(raw)
	if err != nil {
		svc.disabledReason = "后端提款私钥无法解析，提款功能已关闭"
		logger.Error("SEPOLIA_PRIVATE_KEY 解析失败：提款功能保持关闭", "error", err)
		return svc
	}
	derived, err := evmsign.PrivateKeyAddress(key)
	if err != nil {
		svc.disabledReason = "无法从提款私钥推导地址，提款功能已关闭"
		logger.Error("无法从私钥推导地址：提款功能保持关闭", "error", err)
		return svc
	}
	want := strings.TrimSpace(cfg.FromAddress)
	if want == "" {
		svc.disabledReason = "后端收款地址未配置，提款功能已关闭"
		logger.Error("SEPOLIA_RECEIVE_ADDRESS 未配置：提款功能保持关闭")
		return svc
	}
	if !strings.EqualFold(derived, want) {
		svc.disabledReason = "提款私钥推导地址与配置的收款地址不一致，提款功能已关闭"
		logger.Error("提款发送钱包与配置的收款地址不一致：提款功能保持关闭", "derived", derived, "configured", want)
		return svc
	}
	svc.key = key
	svc.fromAddr = derived
	svc.disabledReason = ""
	return svc
}

func (s *WithdrawalService) Enabled() bool {
	return s != nil && s.key != nil && s.store != nil && s.rpc != nil
}

// DisabledReason 返回提款未启用的安全原因（不含私钥内容）。
// 已启用时返回空字符串。
func (s *WithdrawalService) DisabledReason() string {
	if s == nil || s.Enabled() {
		return ""
	}
	if s.disabledReason != "" {
		return s.disabledReason
	}
	return "提款服务未就绪"
}

func (s *WithdrawalService) FromAddress() string { return s.fromAddr }

func (s *WithdrawalService) Request(userID, requestID, assetText, amountText string) (*persistence.WithdrawalModel, error) {
	if !s.Enabled() {
		return nil, ErrWithdrawalDisabled
	}
	if !strings.EqualFold(strings.TrimSpace(assetText), money.AssetETH) {
		return nil, ErrWithdrawalAsset
	}
	units, err := money.ParseETHDecimal(strings.TrimSpace(amountText))
	if err != nil || units <= 0 {
		return nil, ErrWithdrawalAmount
	}
	wallets, err := s.wallets.ListByUser(userID)
	if err != nil {
		return nil, fmt.Errorf("读取钱包绑定失败: %w", err)
	}
	if s.fromAddr == "" {
		return nil, ErrWithdrawalUnavailable
	}

	// 查询当前认证用户自己的 ACTIVE 钱包，只考虑当前配置的 Sepolia Chain ID。
	// 排除与平台固定发送地址相同的钱包：平台资金钱包即使残留在 ACTIVE 列表，
	// 也绝不能作为提款目标。按 ID 升序选择第一条符合条件的用户钱包。
	target := ""
	for _, w := range wallets {
		if w.Status != "ACTIVE" {
			continue
		}
		if w.ChainID != s.chainID {
			continue
		}
		if sameEVMAddress(w.Address, s.fromAddr) {
			continue
		}
		target = w.Address
		break
	}
	if target == "" {
		return nil, ErrWithdrawalNoWallet
	}

	// 在创建提款记录、冻结余额之前，必须再次保证 target != fromAddr。
	if sameEVMAddress(target, s.fromAddr) {
		return nil, ErrWithdrawalTargetIsSender
	}
	id, err := newWithdrawalID()
	if err != nil {
		return nil, err
	}
	req := strings.TrimSpace(requestID)
	if req == "" {
		req, err = newWithdrawalID()
		if err != nil {
			return nil, err
		}
	}
	row, err := s.store.CreateAndFreeze(userID, req, "wd_"+id, money.AssetETH, target, s.fromAddr, s.chainID, persistence.Units(units), s.now())
	if err != nil {
		if errors.Is(err, persistence.ErrWithdrawalConflict) {
			return nil, err
		}
		if strings.Contains(err.Error(), "余额不足") {
			return nil, ErrWithdrawalInsufficient
		}
		return nil, err
	}
	return row, nil
}

func (s *WithdrawalService) List(userID string, limit, offset int) ([]persistence.WithdrawalModel, error) {
	if s == nil || s.store == nil {
		return nil, ErrWithdrawalUnavailable
	}
	return s.store.ListByUser(userID, limit, offset)
}

func (s *WithdrawalService) Get(userID, id string) (*persistence.WithdrawalModel, error) {
	if s == nil || s.store == nil {
		return nil, ErrWithdrawalUnavailable
	}
	return s.store.ByIDForUser(userID, id)
}

// Run 阻塞运行提款后台处理循环。任何异常只记录日志，不改变资金状态。
func (s *WithdrawalService) Run(ctx context.Context, interval time.Duration) {
	if !s.Enabled() {
		s.logger.Warn("提款 worker 未启动：提款功能未启用")
		return
	}
	if interval <= 0 {
		interval = WithdrawalConfirmationPollInterval
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if err := s.Tick(ctx); err != nil {
				s.logger.Error("提款处理失败", "error", err)
			}
		}
	}
}

// Tick 处理一轮未完成提款。
//
// 顺序很重要：
//  1. PENDING 且已持久化签名交易 → 直接重播原交易（崩溃恢复路径，绝不重新签名）；
//  2. PENDING 未签名 → 签名 → 持久化 → 广播；
//  3. BROADCAST / BROADCAST_UNKNOWN → 先用原 Hash 查回执，无回执才重播原交易；
//  4. CONFIRMING → 统计确认数并结算。
func (s *WithdrawalService) Tick(ctx context.Context) error {
	if !s.Enabled() {
		return nil
	}
	rows, err := s.store.Pending(50)
	if err != nil {
		return err
	}
	for i := range rows {
		row := &rows[i]
		switch row.Status {
		case persistence.WithdrawalPending:
			if row.TxHash != nil && strings.TrimSpace(row.SignedRawTx) != "" {
				if err := s.broadcast(ctx, row.WithdrawalID, row.SignedRawTx); err != nil {
					s.logger.Error("提款恢复广播失败", "withdrawal_id", row.WithdrawalID, "error", err)
				}
				continue
			}
			if err := s.prepareAndBroadcast(ctx, row); err != nil {
				s.logger.Error("提款签名/广播失败", "withdrawal_id", row.WithdrawalID, "error", err)
			}
		case persistence.WithdrawalBroadcastUnknown, persistence.WithdrawalBroadcast:
			if err := s.resumeBroadcast(ctx, row); err != nil {
				s.logger.Error("提款重播失败", "withdrawal_id", row.WithdrawalID, "error", err)
			}
		case persistence.WithdrawalConfirming:
			if err := s.checkConfirmations(ctx, row); err != nil {
				s.logger.Error("提款确认检查失败", "withdrawal_id", row.WithdrawalID, "error", err)
			}
		}
	}
	return nil
}

// resumeBroadcast：已持久化过交易 Hash 的提款只查回执或重播同一笔交易，
// 绝不重新签名、绝不换 nonce、绝不退款。
func (s *WithdrawalService) resumeBroadcast(ctx context.Context, row *persistence.WithdrawalModel) error {
	if row.TxHash == nil || strings.TrimSpace(*row.TxHash) == "" || strings.TrimSpace(row.SignedRawTx) == "" {
		return s.store.MarkUnknown(row.WithdrawalID, "缺少已签名原始交易，需人工核查", s.now())
	}
	receipt, err := s.rpc.TransactionReceipt(ctx, *row.TxHash)
	if err != nil {
		return fmt.Errorf("查询交易回执失败: %w", err)
	}
	if receipt != nil {
		if err := s.store.UpdateConfirming(row.WithdrawalID, s.now()); err != nil {
			return err
		}
		return s.evaluateReceipt(ctx, row.WithdrawalID, receipt)
	}
	return s.broadcast(ctx, row.WithdrawalID, row.SignedRawTx)
}

// prepareAndBroadcast：签名 → 先持久化 Hash/nonce/原始交易 → 再广播。
// 这个顺序保证崩溃发生在广播之后时，重启后仍能用原签名交易恢复。
func (s *WithdrawalService) prepareAndBroadcast(ctx context.Context, row *persistence.WithdrawalModel) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	// 纵深防御：即使历史上存在把平台钱包写成目标的记录，也绝不为自我转账签名，
	// 直接失败并解冻，资金不会离开账户。
	if sameEVMAddress(row.TargetAddress, s.fromAddr) {
		return s.store.FailAndUnfreeze(row.WithdrawalID, "提款目标地址与平台发送钱包相同，已拒绝并解冻", s.now())
	}

	onchain, err := s.rpc.TransactionCount(ctx, s.fromAddr)
	if err != nil {
		return fmt.Errorf("读取链上 nonce 失败: %w", err)
	}
	gasPrice, err := s.rpc.GasPrice(ctx)
	if err != nil {
		return fmt.Errorf("读取 gas price 失败: %w", err)
	}
	weiText, err := money.ETHUnitsToWei(row.Amount.Int64())
	if err != nil {
		return err
	}
	value, ok := new(big.Int).SetString(weiText, 10)
	if !ok || value.Sign() <= 0 {
		return errors.New("提款金额转换 wei 失败")
	}

	hash, raw, err := evmsign.SignNativeETH(s.key, s.chainID, onchain, gasPrice, value, row.TargetAddress)
	if err != nil {
		return fmt.Errorf("签名提款交易失败: %w", err)
	}

	if err := s.store.SetPrepared(row.WithdrawalID, onchain, hash, raw, s.now()); err != nil {
		if errors.Is(err, persistence.ErrWithdrawalState) {
			return nil
		}
		return fmt.Errorf("持久化已签名提款交易失败: %w", err)
	}
	return s.broadcast(ctx, row.WithdrawalID, raw)
}

func (s *WithdrawalService) broadcast(ctx context.Context, id, raw string) error {
	hash, err := s.rpc.SendRawTransaction(ctx, raw)
	if err != nil {
		// 结果未知（超时/连接中断/RPC 拒绝都不足以证明未进入网络）：
		// 保留冻结，标记 BROADCAST_UNKNOWN，下一轮用同一原始交易重试，绝不重新签名或退款。
		if markErr := s.store.MarkUnknown(id, "广播结果未知，等待按原交易重试", s.now()); markErr != nil {
			return markErr
		}
		return fmt.Errorf("广播结果未知，已保留冻结: %w", err)
	}
	s.logger.Info("提款交易已广播", "withdrawal_id", id, "tx_hash", hash)
	return s.store.MarkBroadcast(id, persistence.WithdrawalBroadcast, s.now())
}

func (s *WithdrawalService) checkConfirmations(ctx context.Context, row *persistence.WithdrawalModel) error {
	if row.TxHash == nil {
		return s.store.MarkUnknown(row.WithdrawalID, "缺少交易 Hash，需人工核查", s.now())
	}
	receipt, err := s.rpc.TransactionReceipt(ctx, *row.TxHash)
	if err != nil {
		return fmt.Errorf("查询交易回执失败: %w", err)
	}
	if receipt == nil {
		// 尚无回执：继续等待，绝不提前完成或退款。
		return nil
	}
	return s.evaluateReceipt(ctx, row.WithdrawalID, receipt)
}

// evaluateReceipt 按回执状态与确认数结算：status=1 且达到确认数 → 扣账；
// status=0 且达到确认数 → 解冻。未达确认数一律继续等待。
func (s *WithdrawalService) evaluateReceipt(ctx context.Context, id string, receipt *evmsign.Receipt) error {
	status, err := evmsign.ParseHexUint64(receipt.Status)
	if err != nil {
		return fmt.Errorf("解析回执状态失败: %w", err)
	}
	block, err := evmsign.ParseHexUint64(receipt.BlockNumber)
	if err != nil {
		return fmt.Errorf("解析回执区块号失败: %w", err)
	}
	latest, err := s.rpc.BlockNumber(ctx)
	if err != nil {
		return fmt.Errorf("读取最新区块失败: %w", err)
	}
	if latest < block {
		return nil
	}
	if latest-block+1 < s.confirmed {
		return nil
	}
	if status == 0 {
		return s.store.FailAndUnfreeze(id, "链上交易执行失败（receipt status=0），已解冻", s.now())
	}
	return s.store.Complete(id, s.now())
}

func newWithdrawalID() (string, error) {
	var raw [16]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", fmt.Errorf("生成提款标识失败: %w", err)
	}
	return hex.EncodeToString(raw[:]), nil
}
