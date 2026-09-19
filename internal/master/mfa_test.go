package master

import (
	"bytes"
	"encoding/base32"
	"encoding/json"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/golang-jwt/jwt/v5"
	"gorm.io/gorm"
)

func securityApp(t *testing.T) (*App, *gin.Engine, *User, string) {
	t.Helper()
	db, err := OpenDB(filepath.Join(t.TempDir(), "security.db"))
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, _ := db.DB()
	t.Cleanup(func() { _ = sqlDB.Close() })
	cfg := DefaultConfig()
	cfg.JWTSecret = "local-unit-test-secret"
	a := &App{DB: db, Cfg: cfg, Hub: NewHub(), limiters: newLimiters(cfg)}
	hash, err := HashPassword("admin123")
	if err != nil {
		t.Fatal(err)
	}
	u := &User{Username: t.Name(), PasswordHash: hash, Status: "active"}
	if err := db.Create(u).Error; err != nil {
		t.Fatal(err)
	}
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.POST("/api/v1/login", a.handleLogin)
	g := r.Group("/api/v1", a.requireJWT())
	g.GET("/me", a.handleMe)
	g.POST("/password", a.handleChangePassword)
	g.GET("/protected", func(c *gin.Context) { c.Status(204) })
	a.RegisterMFARoutes(g)
	a.RegisterTokenRoutes(g)
	token, err := SignJWT(cfg.JWTSecret, u.ID, u.Username, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	return a, r, u, token
}

func securityRequest(t *testing.T, r *gin.Engine, method, path, token string, body any, want int) map[string]any {
	t.Helper()
	data, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(method, path, bytes.NewReader(data))
	req.Header.Set("Content-Type", "application/json")
	req.RemoteAddr = "198.51.100.17:12345"
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != want {
		t.Fatalf("%s %s: want %d got %d: %s", method, path, want, w.Code, w.Body.String())
	}
	out := map[string]any{}
	if w.Body.Len() > 0 {
		if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
	}
	return out
}

func TestMFARFC6238SHA1Vectors(t *testing.T) {
	key := []byte("12345678901234567890")
	for _, v := range []struct {
		at   int64
		code string
	}{
		{59, "94287082"}, {1111111109, "07081804"}, {1111111111, "14050471"},
		{1234567890, "89005924"}, {2000000000, "69279037"}, {20000000000, "65353130"},
	} {
		if got := totp(key, v.at/30, 8); got != v.code {
			t.Errorf("time %d: got %s want %s", v.at, got, v.code)
		}
	}
}

func TestMFAMustChangeAndJWTVersion(t *testing.T) {
	a, r, u, token := securityApp(t)
	// Genuine pre-version claim (not merely a version=0 signed by the new helper).
	old := jwt.NewWithClaims(jwt.SigningMethodHS256, jwt.MapClaims{"uid": u.ID, "name": u.Username, "exp": time.Now().Add(time.Hour).Unix()})
	legacy, _ := old.SignedString([]byte(a.Cfg.JWTSecret))
	securityRequest(t, r, "GET", "/api/v1/protected", legacy, nil, 204)
	a.DB.Model(u).Update("must_change", true)
	securityRequest(t, r, "GET", "/api/v1/protected", token, nil, 403)
	securityRequest(t, r, "GET", "/api/v1/me", token, nil, 200)
	securityRequest(t, r, "GET", "/api/v1/mfa/status", token, nil, 200)
	out := securityRequest(t, r, "POST", "/api/v1/password", token, map[string]string{"old": "admin123", "new": "changed123"}, 200)
	fresh := out["token"].(string)
	securityRequest(t, r, "GET", "/api/v1/me", legacy, nil, 401)
	securityRequest(t, r, "GET", "/api/v1/protected", fresh, nil, 204)
	a.DB.Model(u).Update("status", "disabled")
	securityRequest(t, r, "GET", "/api/v1/me", fresh, nil, 401)
}

func TestMFASetupRecoveryAndReplay(t *testing.T) {
	a, r, u, token := securityApp(t)
	setup := securityRequest(t, r, "POST", "/api/v1/mfa/setup", token, map[string]string{"password": "admin123"}, 200)
	var current User
	a.DB.First(&current, u.ID)
	if current.MFAEnabled {
		t.Fatal("unconfirmed setup enabled MFA")
	}
	status := securityRequest(t, r, "GET", "/api/v1/mfa/status", token, nil, 200)
	if _, ok := status["secret"]; ok {
		t.Fatal("status leaked secret")
	}
	// Ordinary user serialization must never leak secret/pending material.
	data, _ := json.Marshal(current)
	if strings.Contains(string(data), setup["secret"].(string)) {
		t.Fatal("user leaked secret")
	}
	key, _ := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(setup["secret"].(string))
	code := totp(key, time.Now().Unix()/30, 6)
	enabled := securityRequest(t, r, "POST", "/api/v1/mfa/enable", token, map[string]string{"password": "admin123", "code": code}, 200)
	token = enabled["token"].(string)
	recovery := enabled["recovery_codes"].([]any)
	if len(recovery) != 8 {
		t.Fatal("missing recovery codes")
	}
	a.DB.First(&current, u.ID)
	err := a.DB.Transaction(func(tx *gorm.DB) error { return consumeMFA(tx, &current, code, true) })
	if err == nil {
		t.Fatal("setup OTP replay accepted")
	}
	loginBody := map[string]string{"username": u.Username, "password": "admin123", "otp": recovery[0].(string)}
	logged := securityRequest(t, r, "POST", "/api/v1/login", "", loginBody, 200)
	securityRequest(t, r, "POST", "/api/v1/login", "", loginBody, 401)
	securityRequest(t, r, "POST", "/api/v1/login", "", map[string]string{"username": u.Username, "password": "admin123"}, 401)
	var stored MFARecoveryCode
	a.DB.Where("user_id = ?", u.ID).First(&stored)
	if stored.CodeHash == recovery[0] || len(stored.CodeHash) != 64 {
		t.Fatal("recovery code not hashed")
	}
	disabled := securityRequest(t, r, "POST", "/api/v1/mfa/disable", token, map[string]string{"password": "admin123", "code": recovery[1].(string)}, 200)
	securityRequest(t, r, "GET", "/api/v1/me", logged["token"].(string), nil, 401)
	securityRequest(t, r, "GET", "/api/v1/me", disabled["token"].(string), nil, 200)
}

func TestMFAStepCASAndRecoveryRollback(t *testing.T) {
	a, _, u, _ := securityApp(t)
	key := []byte("12345678901234567890")
	u.MFAEnabled = true
	u.MFASecret = base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(key)
	a.DB.Save(u)
	stale := *u
	code := totp(key, time.Now().Unix()/30, 6)
	if err := a.DB.Transaction(func(tx *gorm.DB) error { return consumeMFA(tx, u, code, true) }); err != nil {
		t.Fatal(err)
	}
	if err := a.DB.Transaction(func(tx *gorm.DB) error { return consumeMFA(tx, &stale, code, true) }); err == nil {
		t.Fatal("stale reader bypassed replay CAS")
	}
	codes, _ := newRecoveryCodes()
	if err := saveRecoveryCodes(a.DB, u.ID, codes); err != nil {
		t.Fatal(err)
	}
	_ = a.DB.Transaction(func(tx *gorm.DB) error {
		if err := consumeMFA(tx, u, codes[0], true); err != nil {
			t.Fatal(err)
		}
		return errMFAInvalid
	})
	if err := a.DB.Transaction(func(tx *gorm.DB) error { return consumeMFA(tx, u, codes[0], true) }); err != nil {
		t.Fatal("rollback consumed recovery", err)
	}
}
