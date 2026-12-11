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

func TestS3DefaultsForSilo(t *testing.T) {
	t.Setenv("S3_REGION", "")
	t.Setenv("S3_BUCKET", "")
	c := Load()
	if c.S3Region != "us-east-1" {
		t.Fatalf("S3Region = %q, want us-east-1", c.S3Region)
	}
	if c.S3Bucket != "board-uploads" {
		t.Fatalf("S3Bucket = %q, want board-uploads", c.S3Bucket)
	}
}

func TestS3CredentialsFallBackToMinioRoot(t *testing.T) {
	t.Setenv("S3_ACCESS_KEY", "")
	t.Setenv("S3_SECRET_KEY", "")
	t.Setenv("MINIO_ROOT_USER", "silo-user")
	t.Setenv("MINIO_ROOT_PASSWORD", "silo-password")

	c := Load()
	if c.S3AccessKey != "silo-user" || c.S3SecretKey != "silo-password" {
		t.Fatalf("credentials = %q/%q, want the MINIO_ROOT_* fallback", c.S3AccessKey, c.S3SecretKey)
	}

	t.Setenv("S3_ACCESS_KEY", "s3-key")
	t.Setenv("S3_SECRET_KEY", "s3-secret")
	c = Load()
	if c.S3AccessKey != "s3-key" || c.S3SecretKey != "s3-secret" {
		t.Fatalf("credentials = %q/%q, want S3_* to win", c.S3AccessKey, c.S3SecretKey)
	}
}
