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
