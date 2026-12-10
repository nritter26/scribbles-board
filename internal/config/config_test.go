package config

import "testing"

func TestNormalizeHash(t *testing.T) {
	cases := map[string]string{
		"$2a$10$abc":              "$2a$10$abc",
		"$$2a$$10$$abc":           "$2a$10$abc",
		"'$2a$10$abc'":            "$2a$10$abc",
		"  $2a$10$YCvCRrlKH2ry  ": "$2a$10$YCvCRrlKH2ry",
		"$2a$10$abc$def$ghi":      "$2a$10$abc$def$ghi",
	}
	for in, want := range cases {
		if got := normalizeHash(in); got != want {
			t.Errorf("normalizeHash(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestUploadLimit(t *testing.T) {
	c := Config{MaxUploadMB: 20}
	if c.MaxUploadBytes() != 20*1024*1024 {
		t.Fatalf("bytes = %d", c.MaxUploadBytes())
	}
}
