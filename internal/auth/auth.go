// Package auth implements single-user password login, signed session cookies,
// CSRF tokens and the static bearer token used by /api/v1.
package auth

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"golang.org/x/crypto/bcrypt"
)

// CookieName is the session cookie name.
const CookieName = "moscovy_session"

const sessionTTL = 30 * 24 * time.Hour

// Manager handles credentials and sessions.
type Manager struct {
	PasswordHash string
	APIToken     string
	Enabled      bool
	secret       []byte
}

// New builds an auth manager. The signing key is derived from the configured
// secrets so sessions survive restarts without an extra env var.
func New(passwordHash, apiToken string) *Manager {
	m := &Manager{PasswordHash: passwordHash, APIToken: apiToken, Enabled: passwordHash != ""}
	h := sha256.Sum256([]byte("moscovy-session-v1|" + passwordHash + "|" + apiToken))
	m.secret = h[:]
	return m
}

// Session holds the CSRF token and expiry stored in the signed cookie.
type Session struct {
	Expiry time.Time
	CSRF   string
	Value  string
}

// VerifyPassword compares a submitted password against the bcrypt hash.
func (m *Manager) VerifyPassword(pw string) bool {
	if !m.Enabled {
		return true
	}
	return bcrypt.CompareHashAndPassword([]byte(m.PasswordHash), []byte(pw)) == nil
}

// NewSession creates a signed session cookie value.
func (m *Manager) NewSession() Session {
	buf := make([]byte, 16)
	_, _ = rand.Read(buf)
	s := Session{Expiry: time.Now().Add(sessionTTL), CSRF: hex.EncodeToString(buf)}
	payload := strconv.FormatInt(s.Expiry.Unix(), 10) + "|" + s.CSRF
	s.Value = m.sign(payload)
	return s
}

func (m *Manager) sign(payload string) string {
	mac := hmac.New(sha256.New, m.secret)
	mac.Write([]byte(payload))
	enc := base64.RawURLEncoding
	return enc.EncodeToString([]byte(payload)) + "." + enc.EncodeToString(mac.Sum(nil))
}

// ParseSession validates a cookie value.
func (m *Manager) ParseSession(value string) (Session, error) {
	var s Session
	parts := strings.Split(value, ".")
	if len(parts) != 2 {
		return s, errors.New("malformed session")
	}
	enc := base64.RawURLEncoding
	payload, err := enc.DecodeString(parts[0])
	if err != nil {
		return s, err
	}
	sig, err := enc.DecodeString(parts[1])
	if err != nil {
		return s, err
	}
	mac := hmac.New(sha256.New, m.secret)
	mac.Write(payload)
	if !hmac.Equal(sig, mac.Sum(nil)) {
		return s, errors.New("bad signature")
	}
	fields := strings.SplitN(string(payload), "|", 2)
	if len(fields) != 2 {
		return s, errors.New("malformed payload")
	}
	exp, err := strconv.ParseInt(fields[0], 10, 64)
	if err != nil {
		return s, err
	}
	s.Expiry = time.Unix(exp, 0)
	if time.Now().After(s.Expiry) {
		return s, errors.New("expired")
	}
	s.CSRF = fields[1]
	s.Value = value
	return s, nil
}

// SetCookie writes the session cookie.
func SetCookie(w http.ResponseWriter, s Session, secure bool) {
	http.SetCookie(w, &http.Cookie{
		Name:     CookieName,
		Value:    s.Value,
		Path:     "/",
		HttpOnly: true,
		Secure:   secure,
		SameSite: http.SameSiteLaxMode,
		Expires:  s.Expiry,
	})
}

// ClearCookie removes the session cookie.
func ClearCookie(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{
		Name:     CookieName,
		Value:    "",
		Path:     "/",
		MaxAge:   -1,
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
	})
}

// CheckAPI verifies a constant-time bearer token from the Authorization header.
func (m *Manager) CheckAPI(r *http.Request) bool {
	if m.APIToken == "" {
		return false
	}
	h := r.Header.Get("Authorization")
	if !strings.HasPrefix(h, "Bearer ") {
		return false
	}
	got := strings.TrimSpace(strings.TrimPrefix(h, "Bearer "))
	a := sha256.Sum256([]byte(got))
	b := sha256.Sum256([]byte(m.APIToken))
	return subtle.ConstantTimeCompare(a[:], b[:]) == 1
}

// CheckCSRF compares a submitted token with the session token.
func CheckCSRF(s Session, token string) bool {
	if token == "" || s.CSRF == "" {
		return false
	}
	a := sha256.Sum256([]byte(token))
	b := sha256.Sum256([]byte(s.CSRF))
	return subtle.ConstantTimeCompare(a[:], b[:]) == 1
}
