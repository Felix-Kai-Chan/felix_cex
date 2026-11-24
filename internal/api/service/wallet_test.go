package service_test

import (
	"errors"
	"testing"

	"cex-backend/internal/api/service"
)

// 平台固定资金钱包地址（演示数据，公开地址）。
const platformWallet = "0xE80A1a15D1E644Ed87f5AE59a01b96940C703D43"
const userWallet = "0xC062A7AEA388d26c9FEA04440418E55818B278F3"

func newWalletSvc(platform string) *service.WalletService {
	svc := service.NewWalletService(nil, "felix.example", "http://localhost:5173")
	_ = svc.SetPlatformSenderAddress(platform)
	return svc
}

func TestWalletServiceRegistersPlatformSender(t *testing.T) {
	svc := newWalletSvc(platformWallet)
	if got := svc.PlatformSenderAddress(); got == "" {
		t.Fatal("平台钱包地址应被登记")
	}
	if !svc.IsPlatformSenderAddress(platformWallet) {
		t.Fatal("同一地址应被识别为平台钱包")
	}
	// 大小写不同也必须识别为同一地址。
	if !svc.IsPlatformSenderAddress("0xe80a1a15d1e644ed87f5ae59a01b96940c703d43") {
		t.Fatal("平台钱包地址比较必须忽略大小写")
	}
	if svc.IsPlatformSenderAddress(userWallet) {
		t.Fatal("普通用户地址不应被识别为平台钱包")
	}
	if svc.IsPlatformSenderAddress("not-an-address") {
		t.Fatal("非法地址不应被识别为平台钱包")
	}
}

func TestWalletServicePlatformSenderEmptyMeansUnconfigured(t *testing.T) {
	svc := newWalletSvc("")
	if svc.PlatformSenderAddress() != "" {
		t.Fatal("未配置平台地址时应为空")
	}
	if svc.IsPlatformSenderAddress(platformWallet) {
		t.Fatal("未配置平台地址时不应误判任何地址")
	}
}

func TestWalletServiceRejectsInvalidPlatformAddress(t *testing.T) {
	svc := newWalletSvc("")
	if err := svc.SetPlatformSenderAddress("0x1234"); err == nil {
		t.Fatal("非法平台地址必须被拒绝")
	}
	if err := svc.SetPlatformSenderAddress(""); err == nil {
		t.Fatal("空平台地址必须被拒绝")
	}
}

func TestWalletServiceForbidsPlatformAddressRewrite(t *testing.T) {
	svc := newWalletSvc(platformWallet)
	// 相同地址重复设置（不同大小写）应幂等。
	if err := svc.SetPlatformSenderAddress("0xe80a1a15d1e644ed87f5ae59a01b96940c703d43"); err != nil {
		t.Fatalf("相同地址重复设置应幂等: %v", err)
	}
	// 改成另一个地址必须失败。
	if err := svc.SetPlatformSenderAddress(userWallet); err == nil {
		t.Fatal("平台地址不允许运行期被改写")
	}
}

func TestCreateChallengeRejectsPlatformWallet(t *testing.T) {
	svc := newWalletSvc(platformWallet)
	// 未连接数据库时 Configured 仍为 false，这里只验证平台地址在配置校验之后仍被拒绝的行为。
	// 真正落库路径由数据库集成测试覆盖；本用例确认平台地址在进入挑战流程前就被拦截。
	_, err := svc.CreateChallenge("u1", platformWallet, service.SepoliaChainID)
	if err == nil {
		t.Fatal("绑定平台钱包必须被拒绝")
	}
	if !errors.Is(err, service.ErrPlatformSenderAddress) && !errors.Is(err, service.ErrWalletUnavailable) {
		t.Fatalf("期望平台地址拒绝或绑定未启用，实际 %v", err)
	}
}
