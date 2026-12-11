// Package collector reads runs, workers, experiment metadata and hardware
// metrics from the Scribbles stack. It never writes to any source.
package collector

import (
	"net/http"
	"strings"
	"time"
)

// Options configures the collectors. Empty URLs disable one source without
// failing the others.
type Options struct {
	ScribblesURL   string
	ScribblesToken string
	MLflowURL      string
	PrometheusURL  string
	LokiURL        string
	HTTPTimeout    time.Duration
	LogTailLines   int
}

// Collector owns one client per backend.
type Collector struct {
	Scribbles  *ScribblesClient
	MLflow     *MLflowClient
	Prometheus *PrometheusClient
	Loki       *LokiClient
	LogTail    int
}

// New builds the collectors with a bounded HTTP timeout.
func New(opts Options) *Collector {
	timeout := opts.HTTPTimeout
	if timeout <= 0 {
		timeout = 15 * time.Second
	}
	httpClient := func() *http.Client { return &http.Client{Timeout: timeout} }
	tail := opts.LogTailLines
	if tail <= 0 {
		tail = 80
	}
	return &Collector{
		Scribbles: &ScribblesClient{
			BaseURL: strings.TrimRight(strings.TrimSpace(opts.ScribblesURL), "/"),
			Token:   strings.TrimSpace(opts.ScribblesToken),
			HTTP:    httpClient(),
		},
		MLflow: &MLflowClient{
			BaseURL: strings.TrimRight(strings.TrimSpace(opts.MLflowURL), "/"),
			HTTP:    httpClient(),
		},
		Prometheus: &PrometheusClient{
			BaseURL: strings.TrimRight(strings.TrimSpace(opts.PrometheusURL), "/"),
			HTTP:    httpClient(),
		},
		Loki: &LokiClient{
			BaseURL: strings.TrimRight(strings.TrimSpace(opts.LokiURL), "/"),
			HTTP:    httpClient(),
		},
		LogTail: tail,
	}
}

// Run is the normalized view of one training job. Missing values stay zero or
// nil and are rendered as "not reported"; the service never invents data.
type Run struct {
	JobID        int64
	Experiment   string
	Status       string
	Worker       string
	Hardware     string
	StartedAt    time.Time
	FinishedAt   time.Time
	Duration     time.Duration
	Config       map[string]any
	Params       map[string]string
	Metrics      map[string]Series
	Requirements map[string]any
	MLflowRunID  string
	Artifacts    []Artifact
	Logs         []string
	Error        string
	GroupID      string
	GroupName    string
	CreatedAt    time.Time
}

// Series is one ordered metric curve.
type Series struct {
	Key    string
	Points []Point
}

// Point is one metric sample.
type Point struct {
	Step      int
	Value     float64
	Timestamp time.Time
}

// Artifact is one file listed for an MLflow run.
type Artifact struct {
	Path     string
	IsDir    bool
	FileSize int64
}

// Series returns the first available key in priority order.
func (r Run) Series(keys ...string) (Series, bool) {
	for _, key := range keys {
		if s, ok := r.Metrics[key]; ok && len(s.Points) > 0 {
			return s, true
		}
	}
	return Series{}, false
}

// Param returns a normalized hyperparameter value.
func (r Run) Param(key string) (string, bool) {
	if r.Params == nil {
		return "", false
	}
	v, ok := r.Params[key]
	return v, ok
}

// Job is a scheduler job in the API's shape.
type Job struct {
	ID              int64
	Status          string
	Type            string
	WorkerID        string
	Hardware        string
	Error           string
	MLflowRunID     string
	CreatedAt       time.Time
	StartedAt       time.Time
	FinishedAt      time.Time
	DurationSeconds float64
	Config          map[string]any
	Requirements    map[string]any
	GroupID         string
	GroupName       string
	Title           string
}

// Terminal reports whether a job can produce a report.
func (j Job) Terminal() bool {
	switch strings.ToUpper(strings.TrimSpace(j.Status)) {
	case "SUCCEEDED", "FAILED", "CANCELLED":
		return true
	default:
		return false
	}
}

// Worker is a fleet heartbeat.
type Worker struct {
	ID          string
	Status      string
	Online      bool
	Slots       int
	FreeRAMMB   int
	FreeVRAMMB  int
	LastSeen    time.Time
	Platform    string
	Runtime     string
	GPU         string
	GPUMemoryMB int
	CPU         string
}

// MetricPoint is an API metric sample.
type MetricPoint struct {
	Key   string
	Step  int
	Value float64
	TS    time.Time
}

// MLflowRun is the normalized MLflow run.
type MLflowRun struct {
	ID           string
	Name         string
	Status       string
	ExperimentID string
	StartTime    time.Time
	EndTime      time.Time
	Metrics      []MetricPoint
	Params       map[string]string
	Tags         map[string]string
	ArtifactURI  string
}
