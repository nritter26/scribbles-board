package store

import (
	"context"
	"testing"
)

func TestModelLifecyclePromotionAndRollback(t *testing.T) {
	s, closeFn := testStore(t)
	defer closeFn()
	ctx := context.Background()

	v1, err := s.CreateModel(ctx, Model{Name: "mnist-mlp", Version: "1"})
	if err != nil {
		t.Fatal(err)
	}
	v2, err := s.CreateModel(ctx, Model{Name: "mnist-mlp", Version: "2"})
	if err != nil {
		t.Fatal(err)
	}
	if v1.Status != ModelCandidate || v2.Status != ModelCandidate {
		t.Fatalf("new versions should be candidates: %q %q", v1.Status, v2.Status)
	}

	if _, err := s.PromoteModel(ctx, v2.ID); err != nil {
		t.Fatal(err)
	}
	models, err := s.ListModels(ctx)
	if err != nil {
		t.Fatal(err)
	}
	status := map[int64]string{}
	for _, m := range models {
		status[m.ID] = m.Status
	}
	if status[v2.ID] != ModelProduction || status[v1.ID] != ModelCandidate {
		t.Fatalf("after promote: %+v", status)
	}

	// Promoting the older version is the rollback path and archives v2.
	if _, err := s.PromoteModel(ctx, v1.ID); err != nil {
		t.Fatal(err)
	}
	models, _ = s.ListModels(ctx)
	status = map[int64]string{}
	for _, m := range models {
		status[m.ID] = m.Status
	}
	if status[v1.ID] != ModelProduction || status[v2.ID] != ModelArchived {
		t.Fatalf("after rollback: %+v", status)
	}

	archived, err := s.ArchiveModel(ctx, v1.ID)
	if err != nil || archived.Status != ModelArchived {
		t.Fatalf("archive = %+v, err = %v", archived, err)
	}
}
