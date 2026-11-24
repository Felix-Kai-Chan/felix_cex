package service

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"cex-backend/internal/persistence"
	"golang.org/x/crypto/bcrypt"
)

var usernamePattern = regexp.MustCompile(`^[a-zA-Z0-9_]{3,32}$`)
var ErrInvalidCredentials = errors.New("用户名或密码错误")

// UserService 处理注册、登录与用户资料。
type UserService struct{ users *persistence.UserRepo }

func NewUserService(users *persistence.UserRepo) *UserService { return &UserService{users: users} }

func (s *UserService) Register(username, password string) (*persistence.UserModel, error) {
	username = strings.TrimSpace(username)
	if !usernamePattern.MatchString(username) {
		return nil, errors.New("用户名必须为 3-32 位字母、数字或下划线")
	}
	if len(password) < 10 || len(password) > 72 {
		return nil, errors.New("密码长度必须在 10 到 72 字节之间")
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return nil, fmt.Errorf("密码哈希失败: %w", err)
	}
	id, err := randomID()
	if err != nil {
		return nil, err
	}
	now := time.Now().UTC()
	user := &persistence.UserModel{UserID: "usr_" + id, Username: username, PasswordHash: string(hash), Status: "ACTIVE", CreatedAt: now, UpdatedAt: now}
	if err := s.users.Create(user); err != nil {
		return nil, err
	}
	return user, nil
}

func (s *UserService) Authenticate(username, password string) (*persistence.UserModel, error) {
	user, err := s.users.ByUsername(strings.TrimSpace(username))
	if err != nil || user.Status != "ACTIVE" || bcrypt.CompareHashAndPassword([]byte(user.PasswordHash), []byte(password)) != nil {
		return nil, ErrInvalidCredentials
	}
	return user, nil
}

func randomID() (string, error) {
	var raw [16]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", fmt.Errorf("生成随机标识失败: %w", err)
	}
	return hex.EncodeToString(raw[:]), nil
}
