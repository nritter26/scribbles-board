package store

import (
	"context"
	"testing"
)

func TestDatasetRegistryRoundTrip(t *testing.T) {
	s, closeFn := testStore(t)
	defer closeFn()
	ctx := context.Background()

	job := int64(7)
	saved, err := s.CreateDataset(ctx, Dataset{
		Name: "MNIST", Version: "v1", Description: "digits", SizeBytes: 11 * 1024 * 1024,
		Checksum:   "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef",
		StorageURI: "s3://datasets/mnist/v1", SchemaName: "images", Profile: "60k",
		Metadata: map[string]string{"classes": "10"}, Retention: "keep 90 days",
		SourceJobID: &job, MLflowRunID: "run-1",
	})
	if err != nil {
		t.Fatal(err)
	}
	if saved.ID == 0 || saved.Version != "v1" {
		t.Fatalf("saved = %+v", saved)
	}
	if saved.SizeLabel() != "11.0 MB" {
		t.Fatalf("size label = %q", saved.SizeLabel())
	}
	if saved.Metadata["classes"] != "10" {
		t.Fatalf("metadata = %+v", saved.Metadata)
	}

	// Saving the same name/version updates instead of duplicating.
	saved, err = s.CreateDataset(ctx, Dataset{Name: "MNIST", Version: "v1", SizeBytes: 12 * 1024 * 1024})
	if err != nil {
		t.Fatal(err)
	}
	rows, err := s.ListDatasets(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 || rows[0].SizeBytes != 12*1024*1024 {
		t.Fatalf("rows = %+v", rows)
	}
	groups := GroupDatasets(rows)
	if len(groups) != 1 || len(groups[0].Versions) != 1 {
		t.Fatalf("groups = %+v", groups)
	}
	if err := s.DeleteDataset(ctx, saved.ID); err != nil {
		t.Fatal(err)
	}
	if rows, _ := s.ListDatasets(ctx); len(rows) != 0 {
		t.Fatalf("expected empty registry, got %d", len(rows))
	}
}

func TestDatasetMetadataAndValidation(t *testing.T) {
	s, closeFn := testStore(t)
	defer closeFn()
	ctx := context.Background()

	meta, err := DatasetMetadata("rows=60000\nclasses=10")
	if err != nil || meta["rows"] != "60000" || meta["classes"] != "10" {
		t.Fatalf("meta = %+v, err = %v", meta, err)
	}
	if _, err := DatasetMetadata(`{"rows":"60000"}`); err != nil {
		t.Fatalf("JSON metadata rejected: %v", err)
	}
	if _, err := DatasetMetadata("not a pair"); err == nil {
		t.Fatal("expected invalid metadata to fail")
	}
	if _, err := s.CreateDataset(ctx, Dataset{Version: "v1"}); err == nil {
		t.Fatal("expected a dataset without a name to fail")
	}
	if _, err := s.CreateDataset(ctx, Dataset{Name: "MNIST", Checksum: "abc"}); err == nil {
		t.Fatal("expected an invalid checksum to fail")
	}
}
