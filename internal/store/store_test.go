package store

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"scribbles/internal/db"
)

func testStore(t *testing.T) (*Store, func()) {
	t.Helper()
	d, err := db.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	return New(d), func() { _ = d.Close() }
}

func TestProjectItemsAndInboxNumbering(t *testing.T) {
	s, closeFn := testStore(t)
	defer closeFn()
	ctx := context.Background()

	p, err := s.CreateProject(ctx, "board", "Board", "desc")
	if err != nil {
		t.Fatal(err)
	}
	if p.Key != "BOARD" {
		t.Fatalf("key = %q", p.Key)
	}
	states, err := s.ListStates(ctx, p.ID)
	if err != nil || len(states) != 4 {
		t.Fatalf("states = %d, err = %v", len(states), err)
	}
	if states[0].Name != "Backlog" || states[3].Group != "done" {
		t.Fatalf("unexpected defaults: %+v", states)
	}

	a, err := s.CreateItem(ctx, ItemInput{ProjectID: &p.ID, Title: "one"})
	if err != nil {
		t.Fatal(err)
	}
	b, err := s.CreateItem(ctx, ItemInput{ProjectID: &p.ID, Title: "two"})
	if err != nil {
		t.Fatal(err)
	}
	if a.Number != 1 || b.Number != 2 {
		t.Fatalf("numbers = %d, %d", a.Number, b.Number)
	}
	if a.Key() != "BOARD-1" {
		t.Fatalf("key = %q", a.Key())
	}

	i1, _ := s.CreateItem(ctx, ItemInput{Title: "inbox one"})
	i2, _ := s.CreateItem(ctx, ItemInput{Title: "inbox two"})
	if i1.Number != 1 || i2.Number != 2 || i1.Key() != "INBOX-1" {
		t.Fatalf("inbox numbering: %+v %+v", i1, i2)
	}
	got, err := s.GetItemByKey(ctx, "INBOX-2")
	if err != nil || got.ID != i2.ID {
		t.Fatalf("inbox key lookup: %+v %v", got, err)
	}
}

func TestMoveRenumbersTinyGaps(t *testing.T) {
	s, closeFn := testStore(t)
	defer closeFn()
	ctx := context.Background()
	p, err := s.CreateProject(ctx, "BB", "Board", "")
	if err != nil {
		t.Fatal(err)
	}
	states, _ := s.ListStates(ctx, p.ID)
	state := states[2].ID
	for _, title := range []string{"a", "b", "c"} {
		if _, err := s.CreateItem(ctx, ItemInput{ProjectID: &p.ID, Title: title, StateID: &state}); err != nil {
			t.Fatal(err)
		}
	}
	items, _ := s.ListItemsByProject(ctx, p.ID)
	var target Item
	for _, it := range items {
		if it.Title == "c" {
			target = it
		}
	}
	if err := s.MoveItem(ctx, target.ID, state, 1000.0005); err != nil {
		t.Fatal(err)
	}
	rows, err := s.R.QueryContext(ctx,
		`SELECT position FROM items WHERE state_id = ? AND deleted_at IS NULL ORDER BY position, id`, state)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var positions []float64
	for rows.Next() {
		var p float64
		if err := rows.Scan(&p); err != nil {
			t.Fatal(err)
		}
		positions = append(positions, p)
	}
	if len(positions) != 3 || positions[0] != 1000 || positions[1] != 2000 || positions[2] != 3000 {
		t.Fatalf("positions = %v", positions)
	}
}

func TestDocRevisionsAreThrottled(t *testing.T) {
	s, closeFn := testStore(t)
	defer closeFn()
	ctx := context.Background()
	d, err := s.CreateDoc(ctx, DocInput{Title: "Doc", Body: "v1"})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.UpdateDoc(ctx, d.ID, "Doc", "v2", nil, false); err != nil {
		t.Fatal(err)
	}
	revs, _ := s.ListRevisions(ctx, d.ID)
	if len(revs) != 1 {
		t.Fatalf("expected only the initial revision within a minute, got %d", len(revs))
	}
	// Pretend the last revision is old, then save again.
	old := time.Now().Add(-10 * time.Minute).UTC().Format(time.RFC3339)
	if _, err := s.W.ExecContext(ctx,
		`UPDATE doc_revisions SET created_at = ? WHERE doc_id = ?`, old, d.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.UpdateDoc(ctx, d.ID, "Doc", "v3", nil, false); err != nil {
		t.Fatal(err)
	}
	revs, _ = s.ListRevisions(ctx, d.ID)
	if len(revs) != 2 {
		t.Fatalf("expected a revision after the throttle window, got %d", len(revs))
	}
	if revs[0].Body != "v2" {
		t.Fatalf("newest revision should hold the previous body, got %q", revs[0].Body)
	}
}

func TestSearchTrashAndBacklinks(t *testing.T) {
	s, closeFn := testStore(t)
	defer closeFn()
	ctx := context.Background()
	p, _ := s.CreateProject(ctx, "DOC", "Docs", "")

	target, err := s.CreateDoc(ctx, DocInput{ProjectID: &p.ID, Title: "Runbook", Body: "restart nginx"})
	if err != nil {
		t.Fatal(err)
	}
	item, err := s.CreateItem(ctx, ItemInput{
		ProjectID: &p.ID, Title: "Fix nginx config",
		Body: "See [[Runbook]] and DOC-2 for details.",
	})
	if err != nil {
		t.Fatal(err)
	}
	hits, err := s.Search(ctx, "nginx", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(hits) == 0 {
		t.Fatal("expected FTS hits")
	}
	if _, err := s.Search(ctx, "ng", 10); err != nil {
		t.Fatalf("short query fallback: %v", err)
	}

	if err := s.RebuildLinks(ctx, "item", item.ID, []LinkRef{
		{TargetType: "doc", TargetID: target.ID},
		{TargetType: "item", TargetID: 999},
	}); err != nil {
		t.Fatal(err)
	}
	links, err := s.Backlinks(ctx, "doc", target.ID)
	if err != nil || len(links) != 1 || links[0].SourceID != item.ID {
		t.Fatalf("backlinks = %+v err=%v", links, err)
	}

	if err := s.SoftDeleteItem(ctx, item.ID); err != nil {
		t.Fatal(err)
	}
	hits, _ = s.Search(ctx, "nginx config", 10)
	for _, h := range hits {
		if h.Kind == "item" && h.RefID == item.ID {
			t.Fatalf("deleted item still indexed: %+v", h)
		}
	}
	if err := s.RestoreItem(ctx, item.ID); err != nil {
		t.Fatal(err)
	}
	hits, _ = s.Search(ctx, "nginx config", 10)
	found := false
	for _, h := range hits {
		if h.Kind == "item" && h.RefID == item.ID {
			found = true
		}
	}
	if !found {
		t.Fatal("restored item missing from search index")
	}
}

func TestCompleteAndReopen(t *testing.T) {
	s, closeFn := testStore(t)
	defer closeFn()
	ctx := context.Background()
	p, err := s.CreateProject(ctx, "BB", "Board", "")
	if err != nil {
		t.Fatal(err)
	}
	states, _ := s.ListStates(ctx, p.ID)
	item, _ := s.CreateItem(ctx, ItemInput{ProjectID: &p.ID, Title: "task", StateID: &states[0].ID})

	if _, err := s.CompleteItem(ctx, item.ID); err != nil {
		t.Fatal(err)
	}
	done, _ := s.GetItem(ctx, item.ID)
	if done.CompletedAt == nil || done.StateGroup != "done" {
		t.Fatalf("not completed: %+v", done)
	}
	if err := s.MoveItem(ctx, item.ID, states[1].ID, 1000); err != nil {
		t.Fatal(err)
	}
	open, _ := s.GetItem(ctx, item.ID)
	if open.CompletedAt != nil || open.StateGroup == "done" {
		t.Fatalf("not reopened: %+v", open)
	}
}

func TestNotificationStoreIsIdempotent(t *testing.T) {
	s, closeFn := testStore(t)
	defer closeFn()
	ctx := context.Background()
	mk := func(id, at string) Notification {
		return Notification{ID: id, Source: "ntfy", Topic: "ai", Title: "T", Message: "m", ReceivedAt: at}
	}
	if err := s.SaveNotification(ctx, mk("n1", "2026-12-11T10:00:00Z")); err != nil {
		t.Fatal(err)
	}
	// A second poll of the same window must not duplicate the row.
	if err := s.SaveNotification(ctx, mk("n1", "2026-12-11T10:00:00Z")); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveNotification(ctx, mk("n2", "2026-12-11T11:00:00Z")); err != nil {
		t.Fatal(err)
	}
	list, err := s.ListNotifications(ctx, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 2 {
		t.Fatalf("notifications = %d, want 2", len(list))
	}
	if list[0].ID != "n2" {
		t.Fatalf("newest first, got %q", list[0].ID)
	}
	last, _ := s.LastNotificationTime(ctx)
	if last != "2026-12-11T11:00:00Z" {
		t.Fatalf("last = %q", last)
	}
	if err := s.ClearNotifications(ctx); err != nil {
		t.Fatal(err)
	}
	list, _ = s.ListNotifications(ctx, 10)
	if len(list) != 0 {
		t.Fatalf("after clear = %d", len(list))
	}
}

func TestProjectBrandingLinksAndOrder(t *testing.T) {
	s, closeFn := testStore(t)
	defer closeFn()
	ctx := context.Background()

	first, err := s.CreateProject(ctx, "one", "One", "")
	if err != nil {
		t.Fatal(err)
	}
	second, err := s.CreateProject(ctx, "two", "Two", "")
	if err != nil {
		t.Fatal(err)
	}
	if first.Position == 0 || second.Position <= first.Position {
		t.Fatalf("positions = %v/%v, want increasing", first.Position, second.Position)
	}

	err = s.SetProjectBranding(ctx, first.ID, ProjectBranding{
		Name: "One", Description: "d", Icon: "🚀🚀🚀🚀🚀🚀🚀🚀🚀", Color: "#12ab34",
		BannerURL: "/files/abc",
		Links: []ProjectLink{
			{Label: "Docs", URL: "https://docs.example.test"},
			{Label: "", URL: "http://grafana.test:3000"},
			{Label: "bad", URL: "javascript:alert(1)"},
			{Label: "empty", URL: ""},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	got, err := s.GetProject(ctx, first.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Icon != "🚀🚀🚀🚀🚀🚀🚀🚀" {
		t.Errorf("icon = %q, want 8 runes", got.Icon)
	}
	if got.Color != "#12ab34" || got.BannerURL != "/files/abc" {
		t.Errorf("branding = %+v", got)
	}
	if len(got.Links) != 2 {
		t.Fatalf("links = %+v, want the two http(s) links", got.Links)
	}
	if got.Links[1].Label != "http://grafana.test:3000" {
		t.Errorf("missing label fallback: %+v", got.Links[1])
	}

	// Invalid colors are dropped instead of stored.
	if err := s.SetProjectBranding(ctx, first.ID, ProjectBranding{Name: "One", Color: "red"}); err != nil {
		t.Fatal(err)
	}
	got, _ = s.GetProject(ctx, first.ID)
	if got.Color != "" {
		t.Errorf("invalid color kept: %q", got.Color)
	}

	if err := s.SetProjectPositions(ctx, []int64{second.ID, first.ID}); err != nil {
		t.Fatal(err)
	}
	list, err := s.ListProjects(ctx, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 2 || list[0].ID != second.ID || list[1].ID != first.ID {
		t.Fatalf("order = %+v", list)
	}
	if got.Position == 0 {
		t.Fatal("position must be set")
	}
	if err := s.SetProjectPositions(ctx, nil); err == nil {
		t.Fatal("empty order should be rejected")
	}
}

func TestPollingKeepsBoardOnlyJobMetadata(t *testing.T) {
	s, closeFn := testStore(t)
	defer closeFn()
	ctx := context.Background()
	p, err := s.CreateProject(ctx, "ml", "ML", "")
	if err != nil {
		t.Fatal(err)
	}
	first := JobCardInput{
		ProjectID: p.ID, ScribblesJobID: 5, Title: "sweep 1/2", StateName: "Todo",
		StateGroup: "todo", GroupID: "sweep-1", JobType: "fake", WorkerID: "worker-1",
		Attempts: 2, Config: `{"type":"fake","steps":10}`, MLFlowRunID: "run-1",
		GitCommit: "abc", Seed: "7",
	}
	if _, err := s.UpsertJobCard(ctx, first); err != nil {
		t.Fatal(err)
	}
	// A poll response only carries status/config/timestamps.
	if _, err := s.UpsertJobCard(ctx, JobCardInput{
		ProjectID: p.ID, ScribblesJobID: 5, Title: "fake", StateName: "In Progress",
		StateGroup: "in_progress", Config: `{"type":"fake","steps":10}`,
	}); err != nil {
		t.Fatal(err)
	}
	got, err := s.GetJobByScribblesID(ctx, 5)
	if err != nil {
		t.Fatal(err)
	}
	if got.GroupID != "sweep-1" || got.JobType != "fake" || got.WorkerID != "worker-1" ||
		got.Attempts != 2 || got.MLFlowRunID != "run-1" || got.GitCommit != "abc" || got.Seed != "7" {
		t.Fatalf("metadata cleared by poll: %+v", got)
	}
	it, err := s.GetItem(ctx, got.ItemID)
	if err != nil {
		t.Fatal(err)
	}
	if it.StateID == nil || *it.StateID == 0 {
		t.Fatalf("item state = %+v", it.StateID)
	}
}
