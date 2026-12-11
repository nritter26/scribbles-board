// Package config loads Moscovy configuration from the environment.
package config

import (
	"net/url"
	"os"
	"strconv"
	"strings"
)

// Config is the full runtime configuration for the board.
type Config struct {
	Addr         string
	DBPath       string
	DataDir      string
	PasswordHash string
	APIToken     string

	S3Endpoint  string
	S3Region    string
	S3Bucket    string
	S3AccessKey string
	S3SecretKey string

	GitHubToken string

	// External shortcuts shown in the sidebar. They are ordinary links, not
	// integrations, so they only need to be valid http(s) URLs.
	HubURL       string
	ScribblesURL string

	MaxUploadMB int64

	NtfyURL   string
	NtfyTopic string
}

// Load reads configuration from environment variables. Defaults are chosen so
// the binary can run locally without any external services.
func Load() Config {
	c := Config{
		Addr:         env("BOARD_ADDR", ":8080"),
		DBPath:       env("BOARD_DB_PATH", "./data/board.db"),
		DataDir:      env("BOARD_DATA_DIR", "./data"),
		PasswordHash: normalizeHash(os.Getenv("BOARD_PASSWORD_HASH")),
		APIToken:     os.Getenv("BOARD_API_TOKEN"),
		S3Endpoint:   os.Getenv("S3_ENDPOINT"),
		S3Region:     env("S3_REGION", "garage"),
		S3Bucket:     env("S3_BUCKET", "board-uploads"),
		S3AccessKey:  os.Getenv("S3_ACCESS_KEY"),
		S3SecretKey:  os.Getenv("S3_SECRET_KEY"),
		GitHubToken:  os.Getenv("GITHUB_TOKEN"),
		HubURL:       externalURL("BOARD_HUB_URL", "http://192.168.1.121:9088/hub"),
		ScribblesURL: externalURL("BOARD_SCRIBBLES_URL", "http://192.168.1.121:8181/main"),
		NtfyURL:      os.Getenv("NTFY_URL"),
		NtfyTopic:    os.Getenv("NTFY_TOPIC"),
	}
	mb, err := strconv.ParseInt(env("MAX_UPLOAD_MB", "20"), 10, 64)
	if err != nil || mb <= 0 {
		mb = 20
	}
	c.MaxUploadMB = mb
	return c
}

// normalizeHash accepts a bcrypt hash that a compose file may have escaped
// ($$2a$$10$$...). A real bcrypt hash never contains a double dollar sign, so
// this is a safe, deployment-friendly normalization.
func normalizeHash(v string) string {
	v = strings.TrimSpace(v)
	if strings.HasPrefix(v, "'") && strings.HasSuffix(v, "'") && len(v) > 1 {
		v = strings.Trim(v, "'")
	}
	return strings.ReplaceAll(v, "$$", "$")
}

// MaxUploadBytes returns the configured upload limit in bytes.
func (c Config) MaxUploadBytes() int64 { return c.MaxUploadMB * 1024 * 1024 }

// UseS3 reports whether a Garage/S3 endpoint is configured.
func (c Config) UseS3() bool {
	return strings.TrimSpace(c.S3Endpoint) != "" && c.S3AccessKey != "" && c.S3SecretKey != ""
}

// AuthEnabled reports whether web login is configured.
func (c Config) AuthEnabled() bool { return strings.TrimSpace(c.PasswordHash) != "" }

func env(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

// externalURL reads an http(s) link from the environment. Anything else is
// ignored so a malformed value (or a javascript: URL) cannot reach a template.
func externalURL(key, def string) string {
	v := strings.TrimSpace(os.Getenv(key))
	if v == "" {
		return def
	}
	u, err := url.Parse(v)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return def
	}
	return v
}
