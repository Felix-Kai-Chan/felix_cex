package service_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"cex-backend/internal/api/service"
	"cex-backend/internal/persistence"
)

// 平台固定资金钱包（与 testFrom 相同，确保「自我转账」判断有效）。
const withdrawalPlatformFrom = "0xc930042Ff84A939E19a0562bcA6A0023B4BA067C"

func walletRow(userID, address string, chainID uint64) persistence.WalletModel {
	return persistence.WalletModel{UserID: userID, Address: address, ChainID: chainID, Status: "ACTIVE"}
}

func newWithdrawalSvc(store *wdFakeStore, wallets fakeWallet) *service.WithdrawalService {
	return newSvc(store, wallets, newFakeRPC(), 1)
}

// 场景 1：用户只绑定了平台固定钱包 → 拒绝提款（不得把平台钱包当作目标）。
func TestWithdrawalRejectsWhenOnlyPlatformWalletBound(t *testing.T) {
	store := newFakeStore()
	wallets := fakeWallet{list: []persistence.WalletModel{
		walletRow("u1", withdrawalPlatformFrom, service.SepoliaChainID),
	}}
	svc := newWithdrawalSvc(store, wallets)

	_, err := svc.Request("u1", "r-platform-only", "ETH", "0.1")
	if !errors.Is(err, service.ErrWithdrawalNoWallet) {
		t.Fatalf("仅绑定平台钱包时必须拒绝，实际 %v", err)
	}
	if len(store.rows) != 0 {
		t.Fatal("被拒绝时不得创建提款记录或冻结余额")
	}
}

// 场景 2：第一条是平台钱包、第二条是用户钱包 → 必须选第二条（用户钱包）。
func TestWithdrawalSkipsPlatformWalletAndSelectsUserWallet(t *testing.T) {
	store := newFakeStore()
	wallets := fakeWallet{list: []persistence.WalletModel{
		walletRow("u1", withdrawalPlatformFrom, service.SepoliaChainID),  // id 升序第一条：平台钱包
		walletRow("u1", testTarget, service.SepoliaChainID),              // 第二条：用户钱包
	}}
	svc := newWithdrawalSvc(store, wallets)

	row, err := svc.Request("u1", "r-skip-platform", "ETH", "0.1")
	if err != nil {
		t.Fatalf("应选择用户钱包并成功创建提款: %v", err)
	}
	if row.TargetAddress != testTarget {
		t.Fatalf("提款目标必须是用户钱包 %s，实际 %s", testTarget, row.TargetAddress)
	}
	if row.FromAddress != testFrom {
		t.Fatalf("发送钱包必须是平台钱包 %s，实际 %s", testFrom, row.FromAddress)
	}
}

// 场景 3：平台地址写法大小写不同，仍必须被识别并排除。
func TestWithdrawalPlatformWalletMatchIsCaseInsensitive(t *testing.T) {
	store := newFakeStore()
	upperPlatform := "0XC930042FF84A939E19A0562BCA6A0023B4BA067C"
	wallets := fakeWallet{list: []persistence.WalletModel{
		walletRow("u1", upperPlatform, service.SepoliaChainID),
		walletRow("u1", testTarget, service.SepoliaChainID),
	}}
	svc := newWithdrawalSvc(store, wallets)

	row, err := svc.Request("u1", "r-case", "ETH", "0.1")
	if err != nil {
		t.Fatalf("大小写不同仍应排除平台钱包: %v", err)
	}
	if row.TargetAddress != testTarget {
		t.Fatalf("目标应为用户钱包，实际 %s", row.TargetAddress)
	}
}

// 场景 4：所有绑定都是平台钱包（不同大小写）→ 拒绝。
func TestWithdrawalRejectsWhenAllWalletsArePlatform(t *testing.T) {
	store := newFakeStore()
	wallets := fakeWallet{list: []persistence.WalletModel{
		walletRow("u1", withdrawalPlatformFrom, service.SepoliaChainID),
		walletRow("u1", "0xc930042ff84a939e19a0562bca6a0023b4ba067c", service.SepoliaChainID),
	}}
	svc := newWithdrawalSvc(store, wallets)

	_, err := svc.Request("u1", "r-all-platform", "ETH", "0.1")
	if !errors.Is(err, service.ErrWithdrawalNoWallet) {
		t.Fatalf("全部绑定都是平台钱包时必须拒绝，实际 %v", err)
	}
	if len(store.rows) != 0 {
		t.Fatal("拒绝时不得冻结资金")
	}
}

// 场景 5：非 ACTIVE / 非 Sepolia 的其他绑定不得被选中。
func TestWithdrawalIgnoresInactiveAndOtherChainWallets(t *testing.T) {
	store := newFakeStore()
	revoked := walletRow("u1", testTarget, service.SepoliaChainID)
	revoked.Status = "REVOKED"
	wallets := fakeWallet{list: []persistence.WalletModel{
		revoked,
		walletRow("u1", "0x1111111111111111111111111111111111111111", 1), // 非 Sepolia
	}}
	svc := newWithdrawalSvc(store, wallets)

	if _, err := svc.Request("u1", "r-inactive", "ETH", "0.1"); !errors.Is(err, service.ErrWithdrawalNoWallet) {
		t.Fatalf("无可用 Sepolia 绑定时必须拒绝，实际 %v", err)
	}
}

// 场景 6：历史遗留的「目标 == 发送钱包」记录绝不为自我转账签名，必须失败并解冻。
func TestWorkerRefusesSelfTransferRecord(t *testing.T) {
	store := newFakeStore()
	rpc := newFakeRPC()
	svc := newSvc(store, fakeWallet{}, rpc, 1)

	// 直接构造一条目标地址等于平台发送钱包的历史提款记录。
	if _, err := store.CreateAndFreeze("u1", "r-self", "wd_self", "ETH", withdrawalPlatformFrom, testFrom,
		service.SepoliaChainID, ethUnits(t, "0.01"), time.Now()); err != nil {
		t.Fatalf("构造历史记录失败: %v", err)
	}

	if err := svc.Tick(context.Background()); err != nil {
		t.Fatalf("tick 失败: %v", err)
	}
	row := store.rows["wd_self"]
	if row.Status != persistence.WithdrawalFailed {
		t.Fatalf("自我转账记录必须失败并解冻，实际状态 %s", row.Status)
	}
	if row.SignedRawTx != "" || row.TxHash != nil {
		t.Fatal("自我转账记录绝不能被签名")
	}
	if len(rpc.sent) != 0 {
		t.Fatal("自我转账记录绝不能被广播")
	}
}
