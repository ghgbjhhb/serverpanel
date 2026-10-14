package master

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base32"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

// MFARecoveryCode stores only high-entropy recovery-code hashes. Plaintext is shown once.
type MFARecoveryCode struct {
	ID        uint       `gorm:"primaryKey" json:"-"`
	UserID    uint       `gorm:"index;not null" json:"-"`
	CodeHash  string     `gorm:"size:64;not null" json:"-"`
	UsedAt    *time.Time `json:"-"`
	CreatedAt time.Time  `json:"-"`
}

var errMFAInvalid = errors.New("invalid or already used verification code")
var accountAttempts = newBucket(10, time.Minute)

// mfaFailStore OTP 多次失败锁定：同一账号 15 分钟内失败满 5 次即锁定 15 分钟。
// 之前仅靠可被一键破解的图片验证码兜底，第二因子形同虚设；这里才是硬性额度。
var mfaFailStore = struct {
	mu sync.Mutex
	m  map[string][]time.Time
}{m: map[string][]time.Time{}}

const mfaFailLimit = 5

func mfaLocked(username, ip string) bool {
	k := normalizeLimitKey(username) + "\x00" + normalizeLimitKey(ip)
	mfaFailStore.mu.Lock()
	defer mfaFailStore.mu.Unlock()
	now := time.Now()
	kept := make([]time.Time, 0, len(mfaFailStore.m[k]))
	for _, t := range mfaFailStore.m[k] {
		if now.Sub(t) < 15*time.Minute {
			kept = append(kept, t)
		}
	}
	mfaFailStore.m[k] = kept
	return len(kept) >= mfaFailLimit
}

func recordMFAFail(username, ip string) {
	k := normalizeLimitKey(username) + "\x00" + normalizeLimitKey(ip)
	mfaFailStore.mu.Lock()
	defer mfaFailStore.mu.Unlock()
	now := time.Now()
	kept := make([]time.Time, 0, len(mfaFailStore.m[k]))
	for _, t := range mfaFailStore.m[k] {
		if now.Sub(t) < 15*time.Minute {
			kept = append(kept, t)
		}
	}
	mfaFailStore.m[k] = append(kept, now)
}

func clearMFAFail(username, ip string) {
	k := normalizeLimitKey(username) + "\x00" + normalizeLimitKey(ip)
	mfaFailStore.mu.Lock()
	defer mfaFailStore.mu.Unlock()
	delete(mfaFailStore.m, k)
}

// totp implements RFC 6238 / RFC 4226 dynamic truncation with HMAC-SHA1.
// Production uses six digits; eight digits are supported for the RFC test vectors.
func totp(secret []byte, step int64, digits int) string {
	mac := hmac.New(sha1.New, secret)
	var counter [8]byte
	binary.BigEndian.PutUint64(counter[:], uint64(step))
	_, _ = mac.Write(counter[:])
	sum := mac.Sum(nil)
	offset := sum[len(sum)-1] & 15
	value := binary.BigEndian.Uint32(sum[offset:offset+4]) & 0x7fffffff
	modulus := uint32(1000000)
	if digits == 8 {
		modulus = 100000000
	}
	return fmt.Sprintf("%0*d", digits, value%modulus)
}

func matchingStep(secret, code string, now time.Time) (int64, bool) {
	if len(code) != 6 {
		return 0, false
	}
	for _, ch := range code {
		if ch < '0' || ch > '9' {
			return 0, false
		}
	}
	key, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(secret)
	if err != nil || len(key) < 20 {
		return 0, false
	}
	step := now.Unix() / 30
	// Permit one step of clock drift in either direction. A database CAS prevents replay.
	for _, delta := range []int64{0, -1, 1} {
		candidate := step + delta
		if subtle.ConstantTimeCompare([]byte(totp(key, candidate, 6)), []byte(code)) == 1 {
			return candidate, true
		}
	}
	return 0, false
}

func recoveryHash(code string) string {
	sum := sha256.Sum256([]byte(strings.ToLower(strings.TrimSpace(code))))
	return hex.EncodeToString(sum[:])
}

func newRecoveryCodes() ([]string, error) {
	codes := make([]string, 8)
	for i := range codes {
		var b [16]byte
		if _, err := rand.Read(b[:]); err != nil {
			return nil, err
		}
		codes[i] = hex.EncodeToString(b[:])
	}
	return codes, nil
}

func saveRecoveryCodes(tx *gorm.DB, uid uint, codes []string) error {
	if err := tx.Where("user_id = ?", uid).Delete(&MFARecoveryCode{}).Error; err != nil {
		return err
	}
	for _, code := range codes {
		if err := tx.Create(&MFARecoveryCode{UserID: uid, CodeHash: recoveryHash(code)}).Error; err != nil {
			return err
		}
	}
	return nil
}

// consumeMFA runs in the caller's transaction so a failed state change does not consume a code.
func consumeMFA(tx *gorm.DB, u *User, code string, recovery bool) error {
	code = strings.TrimSpace(code)
	if !u.MFAEnabled {
		return errMFAInvalid
	}
	if step, ok := matchingStep(u.MFASecret, code, time.Now()); ok && step > u.MFALastStep {
		result := tx.Model(&User{}).Where("id = ? AND token_version = ? AND mfa_enabled = ? AND mfa_last_step < ?", u.ID, u.TokenVersion, true, step).Update("mfa_last_step", step)
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected == 1 {
			u.MFALastStep = step
			return nil
		}
	}
	if recovery && len(code) == 32 {
		result := tx.Model(&MFARecoveryCode{}).Where("user_id = ? AND code_hash = ? AND used_at IS NULL", u.ID, recoveryHash(code)).Update("used_at", time.Now())
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected == 1 {
			return nil
		}
	}
	return errMFAInvalid
}

func mfaRequiredPath(method, path string) bool {
	if method == "GET" && path == "/api/v1/mfa/status" {
		return true
	}
	if method != "POST" {
		return false
	}
	switch path {
	case "/api/v1/mfa/setup", "/api/v1/mfa/enable", "/api/v1/mfa/disable", "/api/v1/mfa/recovery-codes":
		return true
	}
	return false
}

// RegisterMFARoutes must be called with the requireJWT-protected /api/v1 group.
func (a *App) RegisterMFARoutes(authed *gin.RouterGroup) {
	authed.GET("/mfa/status", a.handleMFAStatus)
	authed.POST("/mfa/setup", a.handleMFASetup)
	authed.POST("/mfa/enable", a.handleMFAEnable)
	authed.POST("/mfa/disable", a.handleMFADisable)
	authed.POST("/mfa/recovery-codes", a.handleMFARecoveryRegen)
}

func (a *App) sessionResponse(c *gin.Context, u *User, extra gin.H) {
	token, err := SignJWT(a.Cfg.JWTSecret, u.ID, u.Username, a.Cfg.TokenTTL, u.TokenVersion)
	if err != nil {
		c.JSON(500, gin.H{"error": "session changed; please log in again"})
		return
	}
	if extra == nil {
		extra = gin.H{}
	}
	extra["ok"], extra["token"], extra["must_change"], extra["mfa_enabled"] = true, token, u.MustChange, u.MFAEnabled
	c.Header("Cache-Control", "no-store")
	c.JSON(200, extra)
}

func (a *App) accountUser(c *gin.Context) (*User, bool) {
	uid := c.GetUint("uid")
	if !accountAttempts.allow(strconv.FormatUint(uint64(uid), 10)) {
		c.JSON(429, gin.H{"error": "too many attempts; retry in a minute"})
		return nil, false
	}
	var u User
	if err := a.DB.First(&u, uid).Error; err != nil {
		c.JSON(500, gin.H{"error": "db fail"})
		return nil, false
	}
	if version, ok := c.Get("token_version"); ok && version != u.TokenVersion {
		c.JSON(401, gin.H{"error": "session revoked"})
		return nil, false
	}
	return &u, true
}

type mfaInput struct {
	Password string `json:"password"`
	Code     string `json:"code"`
}

func (a *App) mfaInput(c *gin.Context) (*User, mfaInput, bool) {
	var in mfaInput
	if err := c.ShouldBindJSON(&in); err != nil {
		c.JSON(400, gin.H{"error": "bad request"})
		return nil, in, false
	}
	u, ok := a.accountUser(c)
	if !ok {
		return nil, in, false
	}
	// Use 403 for a failed step-up so the frontend doesn't log the user out on a typo.
	if !CheckPassword(u.PasswordHash, in.Password) {
		c.JSON(403, gin.H{"error": "password or verification code incorrect"})
		return nil, in, false
	}
	return u, in, true
}

func (a *App) handleMFAStatus(c *gin.Context) {
	var u User
	if err := a.DB.First(&u, c.GetUint("uid")).Error; err != nil {
		c.JSON(500, gin.H{"error": "db fail"})
		return
	}
	var count int64
	if err := a.DB.Model(&MFARecoveryCode{}).Where("user_id = ? AND used_at IS NULL", u.ID).Count(&count).Error; err != nil {
		c.JSON(500, gin.H{"error": "db fail"})
		return
	}
	c.Header("Cache-Control", "no-store")
	c.JSON(200, gin.H{"enabled": u.MFAEnabled, "recovery_remaining": count})
}

func (a *App) handleMFASetup(c *gin.Context) {
	u, _, ok := a.mfaInput(c)
	if !ok {
		return
	}
	if u.MFAEnabled {
		c.JSON(409, gin.H{"error": "MFA already enabled; disable it first"})
		return
	}
	var b [20]byte
	if _, err := rand.Read(b[:]); err != nil {
		c.JSON(500, gin.H{"error": "random generation failed"})
		return
	}
	secret := base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(b[:])
	now := time.Now()
	result := a.DB.Model(&User{}).Where("id = ? AND token_version = ? AND mfa_enabled = ?", u.ID, u.TokenVersion, false).Updates(map[string]any{"mfa_pending": secret, "mfa_pending_at": now})
	if result.Error != nil || result.RowsAffected != 1 {
		c.JSON(409, gin.H{"error": "account changed; retry"})
		return
	}
	query := url.Values{"secret": {secret}, "issuer": {"ServerPanel"}, "algorithm": {"SHA1"}, "digits": {"6"}, "period": {"30"}}
	uri := "otpauth://totp/" + url.PathEscape("ServerPanel:"+u.Username) + "?" + query.Encode()
	c.Header("Cache-Control", "no-store")
	c.JSON(200, gin.H{"secret": secret, "otpauth_url": uri, "expires_in": 600})
}

func (a *App) handleMFAEnable(c *gin.Context) {
	u, in, ok := a.mfaInput(c)
	if !ok {
		return
	}
	if u.MFAEnabled || u.MFAPendingAt == nil || time.Since(*u.MFAPendingAt) > 10*time.Minute {
		c.JSON(409, gin.H{"error": "setup missing or expired; start again"})
		return
	}
	step, ok := matchingStep(u.MFAPending, strings.TrimSpace(in.Code), time.Now())
	if !ok {
		c.JSON(403, gin.H{"error": "invalid verification code"})
		return
	}
	codes, err := newRecoveryCodes()
	if err != nil {
		c.JSON(500, gin.H{"error": "random generation failed"})
		return
	}
	err = a.DB.Transaction(func(tx *gorm.DB) error {
		result := tx.Model(&User{}).Where("id = ? AND token_version = ? AND mfa_enabled = ? AND mfa_pending = ?", u.ID, u.TokenVersion, false, u.MFAPending).Updates(map[string]any{"mfa_enabled": true, "mfa_secret": u.MFAPending, "mfa_pending": "", "mfa_pending_at": nil, "mfa_last_step": step, "token_version": u.TokenVersion + 1})
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected != 1 {
			return errMFAInvalid
		}
		return saveRecoveryCodes(tx, u.ID, codes)
	})
	if err != nil {
		c.JSON(409, gin.H{"error": "account change failed; retry"})
		return
	}
	u.TokenVersion++
	u.MFAEnabled = true
	a.sessionResponse(c, u, gin.H{"recovery_codes": codes})
}

func (a *App) handleMFADisable(c *gin.Context)       { a.changeMFA(c, false) }
func (a *App) handleMFARecoveryRegen(c *gin.Context) { a.changeMFA(c, true) }

func (a *App) changeMFA(c *gin.Context, regen bool) {
	u, in, ok := a.mfaInput(c)
	if !ok {
		return
	}
	if !u.MFAEnabled {
		c.JSON(409, gin.H{"error": "MFA is not enabled"})
		return
	}
	var codes []string
	var err error
	if regen {
		codes, err = newRecoveryCodes()
		if err != nil {
			c.JSON(500, gin.H{"error": "random generation failed"})
			return
		}
	}
	err = a.DB.Transaction(func(tx *gorm.DB) error {
		// A recovery code substitutes for a lost authenticator, with the current password.
		if err := consumeMFA(tx, u, in.Code, true); err != nil {
			return err
		}
		changes := map[string]any{"token_version": u.TokenVersion + 1, "mfa_pending": "", "mfa_pending_at": nil}
		if !regen {
			changes["mfa_enabled"], changes["mfa_secret"], changes["mfa_last_step"] = false, "", 0
		}
		result := tx.Model(&User{}).Where("id = ? AND token_version = ? AND mfa_enabled = ?", u.ID, u.TokenVersion, true).Updates(changes)
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected != 1 {
			return errMFAInvalid
		}
		return saveRecoveryCodes(tx, u.ID, codes)
	})
	if err != nil {
		c.JSON(403, gin.H{"error": "invalid, reused code or account changed; retry"})
		return
	}
	u.TokenVersion++
	u.MFAEnabled = regen
	extra := gin.H{}
	if regen {
		extra["recovery_codes"] = codes
	}
	a.sessionResponse(c, u, extra)
}
