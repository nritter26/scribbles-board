package web

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"scribbles/internal/config"
	"scribbles/internal/scribbles"
	"scribbles/internal/store"
)

func testAIServer(t *testing.T) *Server {
	t.Helper()
	s, err := New(config.Config{
		DBPath:          filepath.Join(t.TempDir(), "board.db"),
		DataDir:         t.TempDir(),
		Mode:            "ai",
		ProjectKey:      "ML",
		ProjectName:     "Scribbles AI",
		ScribblesAPIURL: "http://127.0.0.1:1",
		HookListen:      ":0",
		HookSecret:      "test-secret",
		LinkMLflow:      "http://mlflow/#/runs/{run_id}",
		LinkGrafana:     "",
		LinkLoki:        "",
		LinkWorkers:     "",
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	return s
}

func seedJob(t *testing.T, s *Server) store.JobRow {
	t.Helper()
	ctx := context.Background()
	start := time.Now().UTC().Add(-2 * time.Minute).Format(time.RFC3339)
	_, err := s.store.UpsertJobCard(ctx, store.JobCardInput{
		ProjectID: s.aiProject.ID, ScribblesJobID: 21, Title: "mnist 1650 test",
		Body: "job body", StateName: "Needs attention", StateGroup: "in_progress",
		JobType: "mnist_mlp", WorkerID: "mallard-server2", Accelerator: "cuda",
		Attempts: 2, LastStatus: "FAILED", MLFlowRunID: "run-1", GitCommit: "abcdef123456",
		Seed: "42", StartedAt: &start, LastSeq: 4, LabelNames: []string{"job", "failed"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.store.SaveRunSnapshot(ctx, store.RunSnapshot{
		JobID: 21, Metrics: map[string]float64{"test_acc": 0.91, "test_loss": 0.3},
		DurationSeconds: 120, Hardware: "GTX 1650", GitCommit: "abcdef123456", Seed: "42",
	}); err != nil {
		t.Fatal(err)
	}
	jobs, err := s.store.ListJobs(ctx, store.JobFilter{})
	if err != nil || len(jobs) != 1 {
		t.Fatalf("jobs = %d, err = %v", len(jobs), err)
	}
	return jobs[0]
}

func TestAIPagesRender(t *testing.T) {
	s := testAIServer(t)
	ctx := context.Background()
	row := seedJob(t, s)
	project := s.aiProject
	it, err := s.store.GetItem(ctx, row.ItemID)
	if err != nil {
		t.Fatal(err)
	}

	base := PageData{
		Title: "Test", CSRF: "token", AI: true,
		Theme: s.ResolveTheme(ctx), Version: "test", Now: "today",
	}
	cases := []struct {
		page  string
		data  any
		wants []string
	}{
		{
			page:  "runs",
			data:  RunsView{Runs: []store.JobRow{row}, AIEnabled: true},
			wants: []string{"mnist 1650 test", "FAILED", "mallard-server2", "test_acc 0.91"},
		},
		{
			page: "compare",
			data: CompareView{
				Runs: []store.JobRow{row}, Rows: compareRows([]store.JobRow{row}, []string{"test_acc"}),
				Detail: detailRows([]store.JobRow{row}), All: []store.JobRow{row}, AIEnabled: true,
			},
			wants: []string{"Compare runs", "test_acc", "GTX 1650", "Reproducibility"},
		},
		{
			page: "fleet",
			data: FleetView{
				Workers: []store.Worker{{ID: "mallard-server2", Online: true, JobSlots: 2, FreeRAMMB: 8000}},
				Jobs:    []store.JobRow{row}, Online: 1, AIEnabled: true,
			},
			wants: []string{"mallard-server2", "online", "8000 MB"},
		},
		{
			page: "models",
			data: ModelsView{
				Models: []store.Model{{ID: 1, Name: "mnist-mlp", Version: "v1", MLFlowURL: "http://mlflow/m1", UpdatedAt: row.UpdatedAt}},
				Runs:   []store.JobRow{row}, AIEnabled: true,
			},
			wants: []string{"mnist-mlp", "v1", "http://mlflow/m1"},
		},
		{
			page: "board",
			data: BoardView{
				Project: project, CSRF: "token", Total: 1, Done: 0,
				Columns: []BoardColumn{{
					State:     store.State{ID: 1, Name: "Needs attention"},
					Items:     s.itemViews([]store.Item{it}),
					Attention: true,
				}},
			},
			wants: []string{"Needs attention", "SCRIBBLES", "mnist 1650 test", "FAILED", "attempt 2"},
		},
		{
			page: "item",
			data: ItemPageView{
				Item: s.itemView(it), JobLinks: s.jobLinks(*it.Job), AIEnabled: true,
			},
			wants: []string{"Scribbles job #21", "MLflow run", "mlflow/#/runs/run-1", "Write-up"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.page, func(t *testing.T) {
			tmpl, ok := s.pages[tc.page]
			if !ok {
				t.Fatalf("missing template %q", tc.page)
			}
			pd := base
			pd.Data = tc.data
			var buf bytes.Buffer
			if err := tmpl.ExecuteTemplate(&buf, "layout.html", pd); err != nil {
				t.Fatal(err)
			}
			body := buf.String()
			for _, want := range tc.wants {
				if !strings.Contains(body, want) {
					t.Errorf("rendered %s is missing %q", tc.page, want)
				}
			}
			if tc.page != "item" && !strings.Contains(body, "Infrastructure") {
				t.Errorf("sidebar infrastructure section missing on %s", tc.page)
			}
		})
	}
}

func TestHookListenerVerifiesSignature(t *testing.T) {
	s := testAIServer(t)
	h := s.HookHandler()
	body := []byte(`{"id":"evt_9","seq":9,"type":"job.succeeded","job":{"id":21,"status":"SUCCEEDED"}}`)

	unsigned := httptest.NewRequest(http.MethodPost, "/hooks/scribbles", bytes.NewReader(body))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, unsigned)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("unsigned status = %d, want 401", rec.Code)
	}

	signed := httptest.NewRequest(http.MethodPost, "/hooks/scribbles", bytes.NewReader(body))
	signed.Header.Set("X-Scribbles-Signature", scribbles.Sign("test-secret", body))
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, signed)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("signed status = %d, want 204", rec.Code)
	}

	health := httptest.NewRecorder()
	h.ServeHTTP(health, httptest.NewRequest(http.MethodGet, "/healthz", nil))
	if health.Code != http.StatusOK {
		t.Fatalf("hook health = %d", health.Code)
	}
}

func TestBoardCollapsesGroupJobCards(t *testing.T) {
	s := testAIServer(t)
	ctx := context.Background()
	groupItem, err := s.store.EnsureGroupCard(ctx, s.aiProject.ID, "sweep-77", "nightly seeds", "3 configs")
	if err != nil {
		t.Fatal(err)
	}
	for i, jobID := range []int64{71, 72} {
		_, err := s.store.UpsertJobCard(ctx, store.JobCardInput{
			ProjectID: s.aiProject.ID, ScribblesJobID: jobID,
			Title: "child job " + strconv.Itoa(i), StateName: "In Progress",
			StateGroup: "in_progress", GroupID: "sweep-77", JobType: "mnist_mlp",
			LastStatus: "RUNNING", Attempts: 1, ParentID: &groupItem,
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	if err := s.store.RefreshGroupCard(ctx, "sweep-77"); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(s.Handler())
	defer srv.Close()
	resp, err := http.Get(srv.URL + "/projects/ML")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	page := string(body)
	if !strings.Contains(page, "nightly seeds") {
		t.Fatal("group card is missing from the board")
	}
	if !strings.Contains(page, "2 jobs") {
		t.Fatal("group card summary is missing")
	}
	if strings.Contains(page, "child job 0") || strings.Contains(page, "child job 1") {
		t.Fatal("group children should be collapsed, not shown as cards")
	}
}

func TestExpandSweepCombinations(t *testing.T) {
	combos, keys, err := expandSweep(
		map[string]any{"epochs": float64(5)},
		map[string][]any{
			"seed": {float64(1), float64(2)},
			"lr":   {0.1, 0.01, 0.001},
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	if len(combos) != 6 {
		t.Fatalf("combos = %d, want 6", len(combos))
	}
	if len(keys) != 2 || keys[0] != "lr" {
		t.Fatalf("keys = %v", keys)
	}
	for _, c := range combos {
		if c["epochs"] != float64(5) {
			t.Fatalf("base config lost: %+v", c)
		}
	}
	big := map[string][]any{}
	for i := 0; i < 5; i++ {
		vals := make([]any, 0, 10)
		for j := 0; j < 10; j++ {
			vals = append(vals, j)
		}
		big[string(rune('a'+i))] = vals
	}
	combos, _, err = expandSweep(nil, big)
	if err != nil {
		t.Fatal(err)
	}
	if len(combos) != 50 {
		t.Fatalf("sweep cap = %d, want 50", len(combos))
	}
	if _, _, err := expandSweep(nil, map[string][]any{"empty": {}}); err == nil {
		t.Fatal("empty grid parameter should error")
	}
}

func TestNormalizeExecutionTarget(t *testing.T) {
	// The API enum is worker | kubernetes.
	cases := map[string]string{
		"":           "",
		"pull":       "worker",
		" PULL ":     "worker",
		"worker":     "worker",
		"api":        "worker",
		"k8s":        "kubernetes",
		"Kubernetes": "kubernetes",
		"controller": "kubernetes",
		"something":  "",
	}
	for in, want := range cases {
		if got := normalizeExecutionTarget(in); got != want {
			t.Errorf("normalizeExecutionTarget(%q) = %q, want %q", in, got, want)
		}
	}
}
