// Package middleware 提供 API 层通用 Gin 中间件。
package middleware

import (
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
)

// ContextUserIDKey 是认证中间件写入 Gin Context 的用户标识键。
// 业务 Handler 必须以该值为唯一可信的用户身份来源。
const ContextUserIDKey = "auth_user_id"

const authorizationScheme = "bearer "

var (
	ErrTokenNotConfigured = errors.New("令牌密钥未配置")
	ErrTokenMalformed     = errors.New("令牌格式非法")
	ErrTokenSignature     = errors.New("令牌签名无效")
	ErrTokenExpired       = errors.New("令牌已过期")
	ErrTokenNoUser        = errors.New("令牌缺少用户标识")
)

// Claims 是令牌载荷：用户标识、签发时间与过期时间（Unix 秒）。
type Claims struct {
	UserID    string `json:"uid"`
	IssuedAt  int64  `json:"iat"`
	ExpiresAt int64  `json:"exp"`
}

// SignToken 使用 HMAC-SHA256 签发令牌。
// 令牌格式为 base64url(payload).base64url(signature)，密钥为空时拒绝签发。
func SignToken(secret []byte, userID string, ttl time.Duration, now time.Time) (string, time.Time, error) {
	if len(secret) == 0 {
		return "", time.Time{}, ErrTokenNotConfigured
	}
	if strings.TrimSpace(userID) == "" {
		return "", time.Time{}, ErrTokenNoUser
	}
	if ttl <= 0 {
		return "", time.Time{}, errors.New("令牌有效期必须为正")
	}

	expiresAt := now.Add(ttl)
	payload, err := json.Marshal(Claims{
		UserID:    userID,
		IssuedAt:  now.Unix(),
		ExpiresAt: expiresAt.Unix(),
	})
	if err != nil {
		return "", time.Time{}, err
	}

	encodedPayload := base64.RawURLEncoding.EncodeToString(payload)
	token := encodedPayload + "." + encodeSignature(encodedPayload, secret)
	return token, expiresAt, nil
}

// VerifyToken 校验令牌签名与过期时间，成功时返回载荷。
// 密钥未配置、格式错误、签名不符、缺少用户标识或已过期都会返回错误。
func VerifyToken(secret []byte, token string, now time.Time) (Claims, error) {
	if len(secret) == 0 {
		return Claims{}, ErrTokenNotConfigured
	}

	parts := strings.Split(token, ".")
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
		return Claims{}, ErrTokenMalformed
	}

	expected := encodeSignature(parts[0], secret)
	if subtle.ConstantTimeCompare([]byte(expected), []byte(parts[1])) != 1 {
		return Claims{}, ErrTokenSignature
	}

	raw, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return Claims{}, ErrTokenMalformed
	}

	var claims Claims
	if err := json.Unmarshal(raw, &claims); err != nil {
		return Claims{}, ErrTokenMalformed
	}
	if strings.TrimSpace(claims.UserID) == "" {
		return Claims{}, ErrTokenNoUser
	}
	if claims.ExpiresAt <= 0 || now.Unix() >= claims.ExpiresAt {
		return Claims{}, ErrTokenExpired
	}

	return claims, nil
}

// RequireAuth 强制要求携带有效 Bearer 令牌，并把 user_id 写入 Gin Context。
// 密钥未配置时一律返回 401（fail closed），不会静默放行。
func RequireAuth(secret []byte) gin.HandlerFunc {
	return func(c *gin.Context) {
		if len(secret) == 0 {
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": "认证未配置"})
			return
		}

		token, ok := bearerToken(c.GetHeader("Authorization"))
		if !ok {
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": "缺少访问令牌"})
			return
		}

		claims, err := VerifyToken(secret, token, time.Now())
		if err != nil {
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": "访问令牌无效或已过期"})
			return
		}

		c.Set(ContextUserIDKey, claims.UserID)
		c.Next()
	}
}

// UserIDFromContext 读取认证中间件写入的用户标识。
func UserIDFromContext(c *gin.Context) (string, bool) {
	value, exists := c.Get(ContextUserIDKey)
	if !exists {
		return "", false
	}
	userID, ok := value.(string)
	if !ok || strings.TrimSpace(userID) == "" {
		return "", false
	}
	return userID, true
}

func encodeSignature(encodedPayload string, secret []byte) string {
	mac := hmac.New(sha256.New, secret)
	mac.Write([]byte(encodedPayload))
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

func bearerToken(header string) (string, bool) {
	header = strings.TrimSpace(header)
	if len(header) <= len(authorizationScheme) {
		return "", false
	}
	if !strings.EqualFold(header[:len(authorizationScheme)], authorizationScheme) {
		return "", false
	}
	token := strings.TrimSpace(header[len(authorizationScheme):])
	if token == "" {
		return "", false
	}
	return token, true
}
