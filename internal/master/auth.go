package master

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"golang.org/x/crypto/bcrypt"
)

// HashPassword bcrypt 存口令。
func HashPassword(pw string) (string, error) {
	b, err := bcrypt.GenerateFromPassword([]byte(pw), bcrypt.DefaultCost)
	return string(b), err
}

// CheckPassword 校验口令。
func CheckPassword(hash, pw string) bool {
	return bcrypt.CompareHashAndPassword([]byte(hash), []byte(pw)) == nil
}

// NewInstallToken 生成一次性安装/注册 token（返回原文 + sha256 hex 存库）。
func NewInstallToken() (raw, hash string, err error) {
	var b [32]byte
	if _, err = rand.Read(b[:]); err != nil {
		return "", "", err
	}
	raw = hex.EncodeToString(b[:])
	sum := sha256.Sum256([]byte(raw))
	return raw, hex.EncodeToString(sum[:]), nil
}

// dummyPasswordHash 定时枚举缓解专用：格式合法、口令随机，Compare 跑满完整 cost。
// 真用户不存在时也比一次，把“用户不存在”的回包耗时与“密码错误”对齐。
const dummyPasswordHash = "$2b$10$uyODGuk2DmFKLWd5ugsk7OlGjLid40.Jknlumv/eT2jIWfoZvFOVC"

// CheckToken 常量时间比对 token。
func CheckToken(raw, hash string) bool {
	sum := sha256.Sum256([]byte(raw))
	got := hex.EncodeToString(sum[:])
	return subtle.ConstantTimeCompare([]byte(got), []byte(hash)) == 1
}

// Claims JWT 内容。
type Claims struct {
	UID          uint   `json:"uid"`
	Name         string `json:"name"`
	TokenVersion uint   `json:"token_version"`
	jwt.RegisteredClaims
}

// SignJWT 签发后台登录 JWT。
func SignJWT(secret string, uid uint, name string, ttl time.Duration, version ...uint) (string, error) {
	var tokenVersion uint
	if len(version) > 0 {
		tokenVersion = version[0]
	}
	now := time.Now()
	tk := jwt.NewWithClaims(jwt.SigningMethodHS256, Claims{
		UID:          uid,
		TokenVersion: tokenVersion,
		Name:         name,
		RegisteredClaims: jwt.RegisteredClaims{
			IssuedAt:  jwt.NewNumericDate(now),
			ExpiresAt: jwt.NewNumericDate(now.Add(ttl)),
		},
	})
	return tk.SignedString([]byte(secret))
}

// ParseJWT 解析校验 JWT。
func ParseJWT(secret, raw string) (*Claims, error) {
	tk, err := jwt.ParseWithClaims(raw, &Claims{}, func(t *jwt.Token) (any, error) {
		if t.Method != jwt.SigningMethodHS256 {
			return nil, errors.New("unexpected signing method")
		}
		return []byte(secret), nil
	})
	if err != nil {
		return nil, err
	}
	c, ok := tk.Claims.(*Claims)
	if !ok || !tk.Valid {
		return nil, errors.New("invalid token")
	}
	return c, nil
}
