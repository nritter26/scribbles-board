package web

import (
	"bytes"
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"scribbles/internal/config"
	"scribbles/internal/github"
	"scribbles/internal/store"
)

func TestStaticAssetsAreEmbedded(t *testing.T) {
	for _, name := range []string{
		"static/muscovy.png",
		"static/fonts/JetBrainsMonoNerdFont-Regular.ttf",
		"static/fonts/JetBrainsMonoNerdFont-Bold.ttf",
		"static/fonts/JetBrainsMonoNerdFont-Italic.ttf",
	} {
		if _, err := assets.ReadFile(name); err != nil {
			t.Errorf("%s is not embedded: %v", name, err)
		}
	}
}

func TestInfrastructurePagesRender(t *testing.T) {
	s, err := New(config.Config{
		DBPath:  filepath.Join(t.TempDir(), "board.db"),
		DataDir: t.TempDir(),
	})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	gauge := Gauge{Label: "CPU", Value: 42, HasValue: true, Display: "42.0%", Percent: 42, Tone: "ok"}
	base := PageData{Title: "test", Path: "/cluster", CSRF: "token", Now: "today"}
	cases := []struct {
		page string
		data any
	}{
		{"cluster", ClusterView{NodeCards: []ClusterNode{{
			Name: "mallard-server", Status: "busy", StatusLabel: "Busy", HasMetrics: true,
			CPU: gauge, RAM: gauge, Disk: gauge, Load: "1.2",
			GPUs: []NodeGPU{{Name: "GTX 1650 SUPER", Arch: "Turing", Util: gauge, VRAM: gauge, Temp: gauge, Power: "60 W"}},
		}}}},
		{"gpus", GPUSView{Devices: []GPUDevice{{Name: "GTX 1650 SUPER", UUID: "GPU-1", Arch: "Turing", Node: "mallard-server", Util: gauge, VRAM: gauge, Temp: gauge, Spark: "0,26 100,2"}}, Profiles: gpuProfiles()}},
		{"efficiency", EfficiencyView{Nodes: []NodeEfficiency{{Name: "mallard-server", CPU: gauge, RAM: gauge, GPU: gauge}}}},
		{"storage", StorageView{Kind: "local", Models: 2, Datasets: 3, Nodes: []StorageNode{{Name: "mallard-server", Used: gauge, Read: "1.2 MiB/s", Written: "300 KiB/s"}}}},
		{"network", NetworkView{Nodes: []NetworkNode{{Name: "mallard-server", RX: "1.2 MiB/s", TX: "300 KiB/s", RXErrors: "0/s", HasErrors: true}}}},
		{"fleet", FleetView{Workers: []store.Worker{{ID: "mallard-server2", Online: true, JobSlots: 2}},
			Alloc: map[string][]store.JobRow{"mallard-server2": {{Key: "ML-9", Title: "MNIST", URL: "/items/9", Job: store.JobInfo{ScribblesJobID: 9, LastStatus: "RUNNING", WorkerID: "mallard-server2"}}}}}},
		{"runs", RunsView{HasActive: true, Runs: []store.JobRow{{Key: "ML-9", Title: "MNIST", URL: "/items/9", Job: store.JobInfo{ScribblesJobID: 9, LastStatus: "RUNNING"}}}}},
		{"workspace", WorkspaceView{Projects: []store.Project{{Key: "ML", Name: "Scribbles AI"}}, Presets: workspacePresets(),
			Configs: []WorkspaceConfig{{Run: store.JobRow{Key: "ML-1", Title: "MNIST", URL: "/items/1", Job: store.JobInfo{ScribblesJobID: 1, LastStatus: "SUCCEEDED"}}, Config: "{}"}}}},
		{"power", PowerView{Configured: true, Nodes: []PowerNode{{Name: "mallardhub", Power: "on", Reachable: true, Protected: true}, {Name: "mallard-server2", Power: "off", ActiveJobs: 2}}}},
		{"templates", TemplatesView{Templates: []store.JobTemplate{{Name: "MNIST CUDA", Config: `{"type":"mnist_mlp"}`, Priority: 2, Target: "worker", Requirements: `{"accelerator":"cuda"}`, UpdatedAt: "2026-12-13T00:00:00Z"}}}},
		{"models", ModelsView{Models: []store.Model{{ID: 1, Name: "mnist-mlp", Version: "2", Status: "production",
			ArtifactURI: "s3://models/mnist/v2", CreatedAt: "2026-12-13T00:00:00Z", UpdatedAt: "2026-12-13T00:00:00Z"}}}},
		{"datasets", DatasetsView{
			Total: 2, TotalLabel: "23.2 MB",
			Groups: []store.DatasetGroup{{
				Name: "MNIST",
				Versions: []store.Dataset{{
					ID: 1, Name: "MNIST", Version: "v1", SizeBytes: 12 * 1024 * 1024,
					Checksum:   "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef",
					StorageURI: "s3://datasets/mnist/v1", Retention: "keep 90 days",
					Metadata: map[string]string{"classes": "10"}, CreatedAt: "2026-12-13T00:00:00Z",
				}},
			}},
		}},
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
			if buf.Len() == 0 {
				t.Fatal("empty page")
			}
			if strings.Contains(buf.String(), "ZgotmplZ") {
				t.Fatal("template sanitised a style or attribute value")
			}
		})
	}
}

func TestProjectTemplatesRenderGitHubAndLinks(t *testing.T) {
	s, err := New(config.Config{
		DBPath:  filepath.Join(t.TempDir(), "board.db"),
		DataDir: t.TempDir(),
	})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	now := time.Now().UTC().Format(time.RFC3339)
	project := store.Project{
		ID: 1, Key: "BOARD", Name: "Board", GitHubFullName: "acme/rocket",
		GitHubHTMLURL: "https://github.com/acme/rocket",
	}
	activity := &github.Activity{
		Repo: github.Repo{
			FullName: "acme/rocket", HTMLURL: "https://github.com/acme/rocket",
			Description: "Launch things", Stars: 12, Forks: 3, OpenIssues: 4,
			Language: "Go", DefaultBranch: "main", PushedAt: now,
		},
		Commits: []github.Commit{{
			SHA: "abc", Message: "Add telemetry", Author: "mallard",
			Date: now, HTMLURL: "https://github.com/acme/rocket/commit/abc",
		}},
		Issues: []github.Issue{{
			Number: 4, Title: "Hatch opens early", Author: "nina",
			UpdatedAt: now, HTMLURL: "https://github.com/acme/rocket/issues/4",
		}},
		Pulls: []github.Issue{{
			Number: 9, Title: "Add telemetry", Author: "mallard", IsPull: true,
			UpdatedAt: now, HTMLURL: "https://github.com/acme/rocket/pull/9",
		}},
		FetchedAt: now,
	}

	base := PageData{
		Title: "Board", Path: "/projects/BOARD", CSRF: "token",
		Theme: s.ResolveTheme(context.Background()), Projects: []store.Project{project},
		HubURL: "http://192.168.1.121:9088/hub", ScribblesURL: "http://192.168.1.121:8181/main",
		Version: "test", Now: "today",
	}

	cases := []struct {
		name string
		page string
		data any
	}{
		{
			name: "board",
			page: "board",
			data: BoardView{
				Project: project, CSRF: "token", ReturnTo: "/projects/BOARD",
				GitHub: activity,
			},
		},
		{
			name: "board with GitHub error",
			page: "board",
			data: BoardView{
				Project: project, CSRF: "token", ReturnTo: "/projects/BOARD",
				GitHubError: "GitHub is unavailable",
			},
		},
		{
			name: "project settings",
			page: "project_settings",
			data: ProjectSettingsView{
				Project: project, CSRF: "token", ReturnTo: "/projects/BOARD/settings",
				GitHubConfigured: true, GitHub: activity,
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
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
			if !strings.Contains(body, "Mallard's Hub") || !strings.Contains(body, "Scribbles") {
				t.Fatal("external links missing from layout")
			}
			if tc.name == "board" && !strings.Contains(body, "acme/rocket") {
				t.Fatal("GitHub panel missing from board")
			}
			if tc.name == "board with GitHub error" && !strings.Contains(body, "GitHub is unavailable") {
				t.Fatal("GitHub error is not shown")
			}
		})
	}
}
