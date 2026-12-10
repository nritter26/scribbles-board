package auth

import (
	"net/http/httptest"
	"testing"

	"golang.org/x/crypto/bcrypt"
)

func TestPasswordSessionAndAPI(t *testing.T) {
	hash, err := bcrypt.GenerateFromPassword([]byte("correct horse"), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	m := New(string(hash), "api-token")

	if !m.VerifyPassword("correct horse") {
		t.Fatal("correct password rejected")
	}
	if m.VerifyPassword("wrong") {
		t.Fatal("wrong password accepted")
	}

	s := m.NewSession()
	if s.CSRF == "" || s.Value == "" {
		t.Fatal("empty session")
	}
	parsed, err := m.ParseSession(s.Value)
	if err != nil {
		t.Fatal(err)
	}
	if !CheckCSRF(parsed, s.CSRF) {
		t.Fatal("valid CSRF rejected")
	}
	if CheckCSRF(parsed, "other") {
		t.Fatal("invalid CSRF accepted")
	}
	if _, err := m.ParseSession(s.Value + "x"); err == nil {
		t.Fatal("tampered session accepted")
	}

	good := httptest.NewRequest("GET", "/api/v1/projects", nil)
	good.Header.Set("Authorization", "Bearer api-token")
	if !m.CheckAPI(good) {
		t.Fatal("valid bearer rejected")
	}
	bad := httptest.NewRequest("GET", "/api/v1/projects", nil)
	bad.Header.Set("Authorization", "Bearer nope")
	if m.CheckAPI(bad) {
		t.Fatal("invalid bearer accepted")
	}
}

func TestAuthDisabled(t *testing.T) {
	m := New("", "")
	if !m.VerifyPassword("anything") {
		t.Fatal("auth-disabled manager should accept the form")
	}
	if m.Enabled {
		t.Fatal("expected auth disabled")
	}
}
