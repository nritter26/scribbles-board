// Package config loads Scribbles Board configuration from the environment.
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

	// Developer workspace links. Jupyter is an external environment, not an
	// IDE embedded in the Board, so it is a plain configurable link.
	JupyterURL string

	// External shortcuts shown in the sidebar. They are ordinary links, not
	// integrations, so they only need to be valid http(s) URLs.
	HubURL       string
	ScribblesURL string

	MaxUploadMB int64

	NtfyURL   string
	NtfyTopic string

	// Telegram is optional. The bot token and chat id seed the settings row on
	// first start; notifications stay off until enabled in the UI.
	TelegramBotToken string
	TelegramChatID   string

	// Mode is "pm" for the plain Moscovy board or "ai" for the Scribbles
	// Board, which adds job cards, runs, fleet and model views.
	Mode string

	// Scribbles API integration. The board never talks to the scheduler's
	// database directly; everything goes through this API.
	ScribblesAPIURL   string
	ScribblesAPIToken string

	// Webhook listener. It is served on its own address so it can be
	// firewalled to the Scribbles API host.
	HookListen string
	HookSecret string

	// Project that receives automatic job cards in AI mode.
	ProjectKey  string
	ProjectName string

	// URL templates for the links shown on job cards. Empty templates hide
	// the corresponding button. Supported placeholders: {job_id},
	// {run_id}, {worker_id}, {group_id}.
	LinkMLflow  string
	LinkGrafana string
	LinkLoki    string
	LinkWorkers string

	// Internal Loki HTTP API endpoint, reachable from the Board container.
	LokiURL string

	// Alert thresholds in minutes. A worker is reported offline only after
	// this long without a heartbeat, and a queued job only after it has been
	// waiting this long with no compatible worker.
	AlertWorkerOfflineMin int
	AlertQueuedMin        int

	// ESP32-C power bridge. Only the Board talks to it; each host is switched
	// through the opto coupler. Protected nodes cannot be powered off from the
	// UI, which keeps the control plane reachable.
	PowerURL       string
	PowerToken     string
	PowerNodes     []string
	PowerProtected []string

	// Infrastructure alert thresholds. The alert loop only reports a crossing
	// once, so a hot GPU or a low battery does not spam the channels.
	GPUTempAlertC       float64
	BatteryAlertPercent float64

	// Prometheus powers the minimal cluster dashboard. The queries are the
	// checks taken from cluster-dashboard.md; when the endpoint is unreachable
	// the page reports that instead of failing.
	PrometheusURL string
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
		S3Region:     env("S3_REGION", "us-east-1"),
		S3Bucket:     env("S3_BUCKET", "board-uploads"),
		S3AccessKey:  firstNonEmpty(os.Getenv("S3_ACCESS_KEY"), os.Getenv("MINIO_ROOT_USER")),
		S3SecretKey:  firstNonEmpty(os.Getenv("S3_SECRET_KEY"), os.Getenv("MINIO_ROOT_PASSWORD")),
		GitHubToken:  os.Getenv("GITHUB_TOKEN"),
		JupyterURL:   externalURL("BOARD_JUPYTER_URL", ""),
		HubURL:       externalURL("BOARD_HUB_URL", "http://192.168.1.121:9088/hub"),
		ScribblesURL: externalURL("BOARD_SCRIBBLES_URL", "http://192.168.1.121:8181/main"),
		// The hosted ntfy instance is prefilled so the channel only needs a
		// topic and an explicit enable; NTFY_URL still overrides it.
		NtfyURL:          env("NTFY_URL", "http://192.168.1.121:8091"),
		NtfyTopic:        os.Getenv("NTFY_TOPIC"),
		TelegramBotToken: os.Getenv("TELEGRAM_BOT_TOKEN"),
		TelegramChatID:   os.Getenv("TELEGRAM_CHAT_ID"),

		Mode:            boardMode(os.Getenv("BOARD_MODE")),
		ScribblesAPIURL: strings.TrimRight(env("SCRIBBLES_API_URL", "http://127.0.0.1:8181"), "/"),
		// The Scribbles API authenticates worker routes with WORKER_TOKEN. A
		// dedicated SCRIBBLES_API_TOKEN wins when an operator provisions one.
		ScribblesAPIToken:     firstNonEmpty(os.Getenv("SCRIBBLES_API_TOKEN"), os.Getenv("WORKER_TOKEN")),
		HookListen:            strings.TrimSpace(os.Getenv("HOOK_LISTEN")),
		HookSecret:            os.Getenv("HOOK_SECRET"),
		ProjectKey:            env("BOARD_PROJECT_KEY", "ML"),
		ProjectName:           env("BOARD_PROJECT_NAME", "Scribbles AI"),
		LinkMLflow:            linkTemplate("BOARD_LINK_MLFLOW"),
		LinkGrafana:           linkTemplate("BOARD_LINK_GRAFANA"),
		LinkLoki:              linkTemplate("BOARD_LINK_LOKI"),
		LinkWorkers:           linkTemplate("BOARD_LINK_WORKERS"),
		AlertWorkerOfflineMin: envInt("ALERT_WORKER_OFFLINE_MINUTES", 10),
		AlertQueuedMin:        envInt("ALERT_QUEUED_MINUTES", 15),
		PrometheusURL:         externalURL("BOARD_PROMETHEUS_URL", "http://192.168.1.121:9090"),
		GPUTempAlertC:         envFloat("BOARD_GPU_TEMP_ALERT_C", 85),
		BatteryAlertPercent:   envFloat("BOARD_BATTERY_ALERT_PERCENT", 20),
		PowerURL:              strings.TrimRight(strings.TrimSpace(os.Getenv("BOARD_POWER_URL")), "/"),
		PowerToken:            os.Getenv("BOARD_POWER_TOKEN"),
		PowerNodes:            envList("BOARD_POWER_NODES", "mallardhub,mallard-server2,mallard-server3,mallard-i7-mpc"),
		PowerProtected:        envList("BOARD_POWER_PROTECTED", "mallardhub"),
		LokiURL:               strings.TrimRight(strings.TrimSpace(os.Getenv("LOKI_URL")), "/"),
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

// AI reports whether the AI integration modules are enabled.
func (c Config) AI() bool { return c.Mode == "ai" }

// HooksEnabled reports whether the webhook listener should start.
func (c Config) HooksEnabled() bool { return c.AI() && c.HookListen != "" }

// MLflowBase is the MLflow server root derived from BOARD_LINK_MLFLOW. Both a
// UI link template ("http://host:5000/#/runs/{run_id}") and a bare base URL
// ("http://host:5000") work.
func (c Config) MLflowBase() string { return linkBase(c.LinkMLflow) }

// LokiBase returns the internal Loki API root used by the logs integration.
func (c Config) LokiBase() string { return linkBase(c.LokiURL) }

// LinkBase strips placeholders and UI suffixes from a link template, returning
// the service root. It is exported through Config so the integrations and the
// page handlers share one rule.
func linkBase(tpl string) string {
	tpl = strings.TrimSpace(tpl)
	if tpl == "" {
		return ""
	}
	if i := strings.Index(tpl, "{"); i > 0 {
		tpl = tpl[:i]
	}
	u, err := url.Parse(tpl)
	if err != nil || u.Host == "" {
		return strings.TrimRight(tpl, "/")
	}
	// Grafana frontend links (explore, dashboards) are not an API root, so
	// collapse them to the origin. Path-prefixed API proxies keep their path.
	for _, prefix := range []string{"/explore", "/d/", "/dashboards"} {
		if strings.HasPrefix(u.Path, prefix) {
			return u.Scheme + "://" + u.Host
		}
	}
	return strings.TrimRight(u.Scheme+"://"+u.Host+u.Path, "/")
}

// MaxUploadBytes returns the configured upload limit in bytes.
func (c Config) MaxUploadBytes() int64 { return c.MaxUploadMB * 1024 * 1024 }

// UseS3 reports whether a Silo/S3 endpoint is configured.
func (c Config) UseS3() bool {
	return strings.TrimSpace(c.S3Endpoint) != "" && c.S3AccessKey != "" && c.S3SecretKey != ""
}

// AuthEnabled reports whether web login is configured.
func (c Config) AuthEnabled() bool { return strings.TrimSpace(c.PasswordHash) != "" }

// envFloat reads a float setting with a default.
func envFloat(key string, def float64) float64 {
	v, err := strconv.ParseFloat(strings.TrimSpace(os.Getenv(key)), 64)
	if err != nil || v <= 0 {
		return def
	}
	return v
}

// envList reads a comma separated list, dropping blanks.
func envList(key, def string) []string {
	raw := strings.TrimSpace(os.Getenv(key))
	if raw == "" {
		raw = def
	}
	var out []string
	for _, part := range strings.Split(raw, ",") {
		part = strings.TrimSpace(part)
		if part != "" {
			out = append(out, part)
		}
	}
	return out
}

// boardMode normalizes BOARD_MODE. Anything unknown falls back to the plain
// project-management board, which keeps existing deployments unchanged.
func boardMode(v string) string {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "ai":
		return "ai"
	default:
		return "pm"
	}
}

// linkTemplate reads a URL template. Only absolute http(s) templates are
// accepted; placeholders in braces are preserved for the template layer.
func linkTemplate(key string) string {
	v := strings.TrimSpace(os.Getenv(key))
	for _, prefix := range []string{"http://", "https://"} {
		if strings.HasPrefix(v, prefix) {
			return v
		}
	}
	return ""
}

// envInt parses a positive integer, falling back to def.
func envInt(key string, def int) int {
	n, err := strconv.Atoi(strings.TrimSpace(os.Getenv(key)))
	if err != nil || n <= 0 {
		return def
	}
	return n
}

func env(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

// firstNonEmpty returns the first value that is not blank. Silo deployments
// set MINIO_ROOT_USER / MINIO_ROOT_PASSWORD, while direct S3 deployments can
// keep using S3_ACCESS_KEY / S3_SECRET_KEY.
func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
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
