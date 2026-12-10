package markdown

import (
	"context"
	"strings"
	"testing"
)

func TestRenderWikiAndItemLinks(t *testing.T) {
	r := New()
	res := Resolver{
		Wiki: func(title string) (string, bool) {
			if title == "Design" {
				return "/docs/7", true
			}
			return "", false
		},
		Item: func(key string) (string, bool) {
			if key == "BOARD-2" {
				return "/items/2", true
			}
			return "", false
		},
	}
	html, err := r.Render(context.Background(), "See [[Design]] and BOARD-2, not [[Missing]] or BOARD-999.", res)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(html, `href="/docs/7"`) {
		t.Errorf("wiki link missing: %s", html)
	}
	if !strings.Contains(html, `href="/items/2"`) {
		t.Errorf("item link missing: %s", html)
	}
	if strings.Contains(html, `/items/999`) {
		t.Errorf("unresolved key linked: %s", html)
	}
	if !strings.Contains(html, "[[Missing]]") {
		t.Errorf("unresolved wiki should stay literal: %s", html)
	}
}

func TestChecklistCounts(t *testing.T) {
	done, total := ChecklistCounts("- [ ] one\n- [x] two\n- [X] three\n```\n- [ ] ignored\n```\n")
	if done != 2 || total != 3 {
		t.Fatalf("got %d/%d", done, total)
	}
}

func TestRenderSanitizes(t *testing.T) {
	r := New()
	html, err := r.Render(context.Background(), `**ok** <script>alert(1)</script> <img src=x onerror=alert(1)>`, Resolver{})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(html, "script") || strings.Contains(html, "onerror") {
		t.Fatalf("unsafe html survived: %s", html)
	}
	if !strings.Contains(html, "<strong>ok</strong>") {
		t.Fatalf("safe markdown missing: %s", html)
	}
}
