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

func TestExternalURL(t *testing.T) {
	const def = "http://192.168.1.121:9088/hub"
	t.Setenv("BOARD_HUB_URL", "")
	if got := externalURL("BOARD_HUB_URL", def); got != def {
		t.Fatalf("unset = %q, want %q", got, def)
	}
	t.Setenv("BOARD_HUB_URL", " https://hub.example.test/hub ")
	if got := externalURL("BOARD_HUB_URL", def); got != "https://hub.example.test/hub" {
		t.Fatalf("trimmed = %q", got)
	}
	for _, bad := range []string{"javascript:alert(1)", "not a url", "/relative/path", "ftp://hub.test/hub"} {
		t.Setenv("BOARD_HUB_URL", bad)
		if got := externalURL("BOARD_HUB_URL", def); got != def {
			t.Errorf("externalURL(%q) = %q, want default", bad, got)
		}
	}
}

func TestLoadExternalURLs(t *testing.T) {
	t.Setenv("BOARD_HUB_URL", "http://hub.test/hub")
	t.Setenv("BOARD_SCRIBBLES_URL", "http://scribbles.test/main")
	c := Load()
	if c.HubURL != "http://hub.test/hub" {
		t.Fatalf("HubURL = %q", c.HubURL)
	}
	if c.ScribblesURL != "http://scribbles.test/main" {
		t.Fatalf("ScribblesURL = %q", c.ScribblesURL)
	}
}

func TestUploadLimit(t *testing.T) {
	c := Config{MaxUploadMB: 20}
	if c.MaxUploadBytes() != 20*1024*1024 {
		t.Fatalf("bytes = %d", c.MaxUploadBytes())
	}
}
