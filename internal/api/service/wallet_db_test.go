package service_test

import (
	"encoding/hex"
	"errors"
	"fmt"
	"testing"
	"time"

	"cex-backend/internal/api/service"
	"cex-backend/internal/evmsign"
	"cex-backend/internal/persistence/testsupport"

	"github.com/decred/dcrd/dcrec/secp256k1/v4/ecdsa"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// 数据库集成测试：绑定链路必须由后端拒绝平台固定资金钱包。
// 统一由 testsupport.RequireIsolatedDSN 守卫：未设置 TEST_MYSQL_DSN 时跳过，
// 库名不符合隔离规则（含演示库）时直接失败。用例只使用带时间戳的唯一用户 ID，不清理他人数据。

// walletTestKeyHex 是单元测试专用的公开样例私钥，不对应任何有资产的地址。
const walletTestKeyHex = "45e915b64cc4718f5e0b1167af52946d3c02d797ee61044c07f6eccfe2c0f46c"

func openWalletTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := testsupport.RequireIsolatedDSN(t)
	db, err := gorm.Open(mysql.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Skipf("MySQL unavailable: %v", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Skipf("MySQL pool unavailable: %v", err)
	}
	if err := sqlDB.Ping(); err != nil {
		t.Skipf("MySQL ping failed: %v", err)
	}
	t.Cleanup(func() { _ = sqlDB.Close() })
	return db
}

func uniqueUserID(prefix string) string {
	return fmt.Sprintf("%s_%d", prefix, time.Now().UnixNano())
}

// signPersonalMessage 用测试私钥对服务端下发的原文签名，返回 0x 前缀的 r||s||recid 签名。
func signPersonalMessage(t *testing.T, key *evmsign.PrivateKey, message string) string {
	t.Helper()
	prefix := fmt.Sprintf("\x19Ethereum Signed Message:\n%d", len(message))
	hash := evmsign.Keccak256(append([]byte(prefix), []byte(message)...))
	compact := ecdsa.SignCompact(key, hash, false)
	if len(compact) != 65 {
		t.Fatalf("签名长度异常: %d", len(compact))
	}
	sig := make([]byte, 65)
	copy(sig[0:64], compact[1:65])
	sig[64] = compact[0] - 27
	return "0x" + hex.EncodeToString(sig)
}

func TestWalletBindRejectsPlatformSenderAddress(t *testing.T) {
	db := openWalletTestDB(t)
	svc := service.NewWalletService(db, "felix.example", "http://localhost:5173")
	if err := svc.SetPlatformSenderAddress(platformWallet); err != nil {
		t.Fatalf("登记平台钱包失败: %v", err)
	}
	userID := uniqueUserID("wallet_platform_reject")

	// 第一步：连 challenge 都不允许为平台钱包地址下发。
	if _, err := svc.CreateChallenge(userID, platformWallet, service.SepoliaChainID); !errors.Is(err, service.ErrPlatformSenderAddress) {
		t.Fatalf("为平台钱包申请 challenge 必须被拒绝，实际 %v", err)
	}

	// 第二步：即使直接调用 Bind，也必须被后端拒绝。
	if _, err := svc.Bind(userID, "whatever", platformWallet, "0x00", service.SepoliaChainID); !errors.Is(err, service.ErrPlatformSenderAddress) {
		t.Fatalf("绑定平台钱包必须被拒绝，实际 %v", err)
	}

	// 大小写不同的同一地址同样必须被拒绝。
	if _, err := svc.CreateChallenge(userID, "0xe80a1a15d1e644ed87f5ae59a01b96940c703d43", service.SepoliaChainID); !errors.Is(err, service.ErrPlatformSenderAddress) {
		t.Fatalf("大小写变化的平台钱包地址必须被拒绝，实际 %v", err)
	}
}

func TestWalletBindAllowsUserWallet(t *testing.T) {
	db := openWalletTestDB(t)
	svc := service.NewWalletService(db, "felix.example", "http://localhost:5173")
	if err := svc.SetPlatformSenderAddress(platformWallet); err != nil {
		t.Fatalf("登记平台钱包失败: %v", err)
	}

	key, err := evmsign.ParsePrivateKey(walletTestKeyHex)
	if err != nil {
		t.Fatalf("解析测试私钥失败: %v", err)
	}
	userAddress, err := evmsign.PrivateKeyAddress(key)
	if err != nil {
		t.Fatalf("推导测试地址失败: %v", err)
	}
	if userAddress == platformWallet {
		t.Fatal("测试私钥地址不能等于平台钱包地址")
	}

	userID := uniqueUserID("wallet_user_bind")
	challenge, err := svc.CreateChallenge(userID, userAddress, service.SepoliaChainID)
	if err != nil {
		t.Fatalf("正常用户钱包应可申请 challenge: %v", err)
	}
	normalized, err := service.NormalizeEVMAddress(userAddress)
	if err != nil {
		t.Fatalf("标准化测试地址失败: %v", err)
	}
	if challenge.Address != normalized {
		t.Fatalf("challenge 地址应为标准化后的用户地址，实际 %s", challenge.Address)
	}

	signature := signPersonalMessage(t, key, challenge.Message)
	view, err := svc.Bind(userID, challenge.ID, userAddress, signature, service.SepoliaChainID)
	if err != nil {
		t.Fatalf("正常用户钱包应绑定成功: %v", err)
	}
	if view == nil || view.Address != challenge.Address {
		t.Fatalf("绑定结果地址不正确: %+v", view)
	}

	// 绑定后应出现在该用户的钱包列表中。
	wallets, err := svc.ListWallets(userID)
	if err != nil {
		t.Fatalf("读取绑定列表失败: %v", err)
	}
	if len(wallets) != 1 || wallets[0].Address != challenge.Address {
		t.Fatalf("绑定列表应只包含该用户钱包: %+v", wallets)
	}
}
