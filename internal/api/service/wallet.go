package service

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"

	"cex-backend/internal/persistence"

	"github.com/decred/dcrd/dcrec/secp256k1/v4/ecdsa"
	"gorm.io/gorm"
	"golang.org/x/crypto/sha3"
)

// SepoliaChainID 是本期唯一支持的链。
const SepoliaChainID uint64 = 11155111

var (
	// ErrWalletUnavailable 表示钱包绑定能力未启用（缺少域名/Origin 配置）。
	ErrWalletUnavailable = errors.New("钱包绑定未启用")
	// ErrChainUnsupported 表示 chain_id 不是 Sepolia。
	ErrChainUnsupported = errors.New("仅支持 Sepolia（chain_id=11155111）")
	// ErrAddressBound 表示地址已绑定其他 CEX 用户。
	ErrAddressBound = errors.New("该钱包地址已绑定其他账户")
	// ErrChallengeInvalid 表示 challenge 过期、已被使用或不属于当前用户。
	ErrChallengeInvalid = errors.New("钱包签名挑战无效或已过期")
	// ErrSignatureInvalid 表示签名无法恢复出待绑定地址。
	ErrSignatureInvalid = errors.New("钱包签名验证失败")
	// ErrPlatformSenderAddress 表示尝试将平台固定资金钱包地址绑定到普通用户账户。
	ErrPlatformSenderAddress = errors.New("平台资金钱包地址不得绑定到普通用户账户")
)

// WalletService 负责 MetaMask 地址绑定：一次性 challenge + personal_sign 验签。
type WalletService struct {
	db             *gorm.DB
	domain         string
	origin         string
	now            func() time.Time
	platformSender string // 标准化后的平台固定资金钱包地址；空表示未配置
}

func NewWalletService(db *gorm.DB, domain, origin string) *WalletService {
	return &WalletService{
		db:     db,
		domain: strings.ToLower(strings.TrimSpace(domain)),
		origin: strings.TrimRight(strings.TrimSpace(origin), "/"),
		now:    func() time.Time { return time.Now().UTC() },
	}
}

// Configured 表示域名与 Origin 均已配置，否则接口返回 503。
func (s *WalletService) Configured() bool {
	return s != nil && s.db != nil && s.domain != "" && s.origin != ""
}

// SetPlatformSenderAddress 登记平台固定资金钱包地址（SEPOLIA_RECEIVE_ADDRESS）。
// 该地址绝不能作为普通用户的绑定钱包，也绝不能成为提款目标。
// 只允许设置一次，避免运行期被改写。
func (s *WalletService) SetPlatformSenderAddress(raw string) error {
	if s == nil {
		return errors.New("钱包绑定服务未初始化")
	}
	text := strings.TrimSpace(raw)
	if text == "" {
		return errors.New("平台资金钱包地址不能为空")
	}
	normalized, err := NormalizeEVMAddress(text)
	if err != nil {
		return fmt.Errorf("平台资金钱包地址非法: %w", err)
	}
	if s.platformSender != "" && !strings.EqualFold(s.platformSender, normalized) {
		return errors.New("平台资金钱包地址已设置，不允许运行期修改")
	}
	s.platformSender = normalized
	return nil
}

// PlatformSenderAddress 返回标准化后的平台固定资金钱包地址（未配置时为空）。
func (s *WalletService) PlatformSenderAddress() string {
	if s == nil {
		return ""
	}
	return s.platformSender
}

// IsPlatformSenderAddress 判断给定地址是否就是平台固定资金钱包地址。
// 比较前双方都做 EVM 地址标准化，因此大小写不同也能识别为同一地址。
func (s *WalletService) IsPlatformSenderAddress(address string) bool {
	if s == nil || s.platformSender == "" {
		return false
	}
	normalized, err := NormalizeEVMAddress(address)
	if err != nil {
		return false
	}
	return strings.EqualFold(normalized, s.platformSender)
}

// sameEVMAddress 在标准化后比较两个地址是否相同（忽略大小写）。
// 任一方非法时返回 false，调用方因此不会把它当作「匹配」。
func sameEVMAddress(a, b string) bool {
	na, errA := NormalizeEVMAddress(a)
	nb, errB := NormalizeEVMAddress(b)
	if errA != nil || errB != nil {
		return false
	}
	return strings.EqualFold(na, nb)
}

// WalletChallenge 是下发给前端的待签名消息。
type WalletChallenge struct {
	ID        string    `json:"challenge_id"`
	Address   string    `json:"address"`
	ChainID   uint64    `json:"chain_id"`
	Domain    string    `json:"domain"`
	Message   string    `json:"message"`
	ExpiresAt time.Time `json:"expires_at"`
}

// WalletView 是已绑定钱包的对外视图。
type WalletView struct {
	ID         uint      `json:"id"`
	Address    string    `json:"address"`
	ChainID    uint64    `json:"chain_id"`
	VerifiedAt time.Time `json:"verified_at"`
}

// NormalizeEVMAddress 校验 0x + 40 位十六进制并返回 EIP-55 checksum 地址。
func NormalizeEVMAddress(raw string) (string, error) {
	text := strings.TrimSpace(raw)
	if len(text) != 42 || !strings.EqualFold(text[:2], "0x") {
		return "", errors.New("EVM 地址格式非法")
	}
	decoded, err := hex.DecodeString(text[2:])
	if err != nil || len(decoded) != 20 {
		return "", errors.New("EVM 地址格式非法")
	}
	lower := strings.ToLower(text[2:])
	sum := keccak256([]byte(lower))
	var out strings.Builder
	out.WriteString("0x")
	for i := 0; i < len(lower); i++ {
		c := lower[i]
		if c >= 'a' && c <= 'f' {
			nibble := sum[i/2]
			if i%2 == 0 {
				nibble >>= 4
			} else {
				nibble &= 0x0f
			}
			if nibble >= 8 {
				c = c - 'a' + 'A'
			}
		}
		out.WriteByte(c)
	}
	return out.String(), nil
}

// CreateChallenge 生成一次性 SIWE 风格消息。Nonce 由服务端随机生成并入库。
func (s *WalletService) CreateChallenge(userID, address string, chainID uint64) (*WalletChallenge, error) {
	if !s.Configured() {
		return nil, ErrWalletUnavailable
	}
	if chainID != SepoliaChainID {
		return nil, ErrChainUnsupported
	}
	normalized, err := NormalizeEVMAddress(address)
	if err != nil {
		return nil, err
	}
	if s.IsPlatformSenderAddress(normalized) {
		return nil, ErrPlatformSenderAddress
	}
	repo := persistence.NewWalletRepo(s.db)
	bound, err := repo.ActiveByAddress(chainID, normalized)
	if err != nil {
		return nil, fmt.Errorf("查询钱包绑定失败: %w", err)
	}
	if bound != nil && !strings.EqualFold(bound.UserID, userID) {
		return nil, ErrAddressBound
	}

	nonceBytes := make([]byte, 24)
	if _, err := rand.Read(nonceBytes); err != nil {
		return nil, fmt.Errorf("生成 nonce 失败: %w", err)
	}
	idBytes := make([]byte, 16)
	if _, err := rand.Read(idBytes); err != nil {
		return nil, fmt.Errorf("生成 challenge 失败: %w", err)
	}
	nonce := hex.EncodeToString(nonceBytes)
	now := s.now()
	expires := now.Add(5 * time.Minute)
	message := buildBindMessage(s.domain, s.origin, userID, normalized, nonce, now, expires)

	challenge := &persistence.WalletNonceModel{
		ID:        hex.EncodeToString(idBytes),
		UserID:    userID,
		Address:   normalized,
		ChainID:   chainID,
		Nonce:     nonce,
		Message:   message,
		ExpiresAt: expires,
		CreatedAt: now,
	}
	if err := repo.CreateChallenge(challenge); err != nil {
		return nil, fmt.Errorf("保存钱包签名挑战失败: %w", err)
	}
	return &WalletChallenge{
		ID:        challenge.ID,
		Address:   normalized,
		ChainID:   chainID,
		Domain:    s.domain,
		Message:   message,
		ExpiresAt: expires,
	}, nil
}

// Bind 在单个事务内完成「验签 → 落库 → 消费 challenge」。
func (s *WalletService) Bind(userID, challengeID, address, signature string, chainID uint64) (*WalletView, error) {
	if !s.Configured() {
		return nil, ErrWalletUnavailable
	}
	if chainID != SepoliaChainID {
		return nil, ErrChainUnsupported
	}
	normalized, err := NormalizeEVMAddress(address)
	if err != nil {
		return nil, err
	}
	// 平台固定资金钱包绝不能绑定到普通用户账户：即使绕过前端，也必须在后端拒绝。
	if s.IsPlatformSenderAddress(normalized) {
		return nil, ErrPlatformSenderAddress
	}
	repo := persistence.NewWalletRepo(s.db)

	var view *WalletView
	err = s.db.Transaction(func(tx *gorm.DB) error {
		challenge, err := repo.LockChallengeTx(tx, strings.TrimSpace(challengeID))
		if err != nil {
			if errors.Is(err, persistence.ErrChallengeNotFound) {
				return ErrChallengeInvalid
			}
			return err
		}
		if challenge.UserID != userID || challenge.ChainID != chainID ||
			!strings.EqualFold(challenge.Address, normalized) {
			return ErrChallengeInvalid
		}
		if challenge.ConsumedAt != nil || !challenge.ExpiresAt.After(s.now()) {
			return ErrChallengeInvalid
		}
		recovered, err := RecoverPersonalSign([]byte(challenge.Message), signature)
		if err != nil {
			return ErrSignatureInvalid
		}
		if !strings.EqualFold(recovered, challenge.Address) {
			return ErrSignatureInvalid
		}

		var existing persistence.WalletModel
		err = tx.Where("chain_id = ? AND address = ?", chainID, challenge.Address).Take(&existing).Error
		if err == nil {
			if !strings.EqualFold(existing.UserID, userID) {
				return ErrAddressBound
			}
			// 同一用户重复绑定同一地址：幂等返回，仍然消费 challenge。
			if err := repo.ConsumeChallengeTx(tx, challenge.ID, s.now()); err != nil {
				return err
			}
			view = &WalletView{ID: existing.ID, Address: existing.Address, ChainID: existing.ChainID, VerifiedAt: existing.VerifiedAt}
			return nil
		}
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			return fmt.Errorf("查询钱包绑定失败: %w", err)
		}

		now := s.now()
		wallet := &persistence.WalletModel{
			UserID:     userID,
			ChainID:    chainID,
			Address:    challenge.Address,
			Status:     "ACTIVE",
			VerifiedAt: now,
			CreatedAt:  now,
			UpdatedAt:  now,
		}
		if err := repo.CreateWalletTx(tx, wallet); err != nil {
			if errors.Is(err, persistence.ErrAddressBound) {
				return ErrAddressBound
			}
			return fmt.Errorf("保存钱包绑定失败: %w", err)
		}
		if err := repo.ConsumeChallengeTx(tx, challenge.ID, now); err != nil {
			return err
		}
		view = &WalletView{ID: wallet.ID, Address: wallet.Address, ChainID: wallet.ChainID, VerifiedAt: wallet.VerifiedAt}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return view, nil
}

// ListWallets 返回当前用户已绑定的钱包。
// Unbind 只停用当前用户拥有的钱包，历史充值记录保持不变。
func (s *WalletService) Unbind(userID, id string) error {
	result := s.db.Model(&persistence.WalletModel{}).
		Where("id = ? AND user_id = ? AND status = ?", id, userID, "ACTIVE").
		Updates(map[string]interface{}{"status": "REVOKED", "updated_at": s.now()})
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected != 1 {
		return gorm.ErrRecordNotFound
	}
	return nil
}

func (s *WalletService) ListWallets(userID string) ([]WalletView, error) {
	if s == nil || s.db == nil {
		return nil, ErrWalletUnavailable
	}
	rows, err := persistence.NewWalletRepo(s.db).ListByUser(userID)
	if err != nil {
		return nil, fmt.Errorf("查询钱包绑定失败: %w", err)
	}
	out := make([]WalletView, 0, len(rows))
	for _, row := range rows {
		out = append(out, WalletView{ID: row.ID, Address: row.Address, ChainID: row.ChainID, VerifiedAt: row.VerifiedAt})
	}
	return out, nil
}

// RecoverPersonalSign 用 secp256k1 公钥恢复校验 EIP-191 personal_sign 签名。
//
// 调用方提供的 message 必须是服务端保存的完整原文；本函数只做密码学验证，
// 不解析消息内容，避免「自己实现的签名算法」带来的风险。
func RecoverPersonalSign(message []byte, signature string) (string, error) {
	raw, err := hex.DecodeString(strings.TrimPrefix(strings.TrimSpace(signature), "0x"))
	if err != nil || len(raw) != 65 {
		return "", errors.New("签名格式非法")
	}
	recid := raw[64]
	if recid >= 27 {
		recid -= 27
	}
	if recid > 1 {
		return "", errors.New("签名恢复标识非法")
	}
	// decred/secp256k1 的 compact 格式：header || R || S，header = 27 + recid。
	compact := make([]byte, 65)
	compact[0] = 27 + recid
	copy(compact[1:33], raw[0:32])
	copy(compact[33:65], raw[32:64])

	pub, _, err := ecdsa.RecoverCompact(compact, personalMessageHash(message))
	if err != nil {
		return "", fmt.Errorf("签名恢复失败: %w", err)
	}
	serialized := pub.SerializeUncompressed()
	addrHash := keccak256(serialized[1:])
	return NormalizeEVMAddress("0x" + hex.EncodeToString(addrHash[12:]))
}

func personalMessageHash(message []byte) []byte {
	prefix := fmt.Sprintf("\x19Ethereum Signed Message:\n%d", len(message))
	return keccak256(append([]byte(prefix), message...))
}

func keccak256(data []byte) []byte {
	h := sha3.NewLegacyKeccak256()
	_, _ = h.Write(data)
	return h.Sum(nil)
}

func buildBindMessage(domain, origin, userID, address, nonce string, issued, expires time.Time) string {
	return strings.Join([]string{
		fmt.Sprintf("%s wants you to sign in with your Ethereum account:", domain),
		address,
		"",
		"FELIX CEX 钱包绑定",
		"",
		fmt.Sprintf("URI: %s", origin),
		"Version: 1",
		fmt.Sprintf("Chain ID: %d", SepoliaChainID),
		fmt.Sprintf("Nonce: %s", nonce),
		fmt.Sprintf("Issued At: %s", issued.Format(time.RFC3339)),
		fmt.Sprintf("Expiration Time: %s", expires.Format(time.RFC3339)),
		fmt.Sprintf("Resources:\n- CEX User: %s\n- Purpose: Bind Sepolia wallet for ETH deposits", userID),
	}, "\n")
}

// ValidateOrigin 校验请求 Origin 与配置一致，防止其他网站复用签名。
func (s *WalletService) ValidateOrigin(origin string) bool {
	if s == nil || s.origin == "" {
		return false
	}
	text := strings.TrimRight(strings.TrimSpace(origin), "/")
	if text == "" {
		// 非浏览器请求（如 curl）没有 Origin 头，此时完全依赖服务端生成的消息 +
		// 一次性 nonce，不影响安全性。
		return true
	}
	parsed, err := url.Parse(text)
	if err != nil {
		return false
	}
	return strings.EqualFold(parsed.Scheme+"://"+parsed.Host, s.origin)
}
