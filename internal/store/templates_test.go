package store

import (
	"context"
	"testing"
)

func TestJobTemplatesPriorityAndDelete(t *testing.T) {
	s, closeFn := testStore(t)
	defer closeFn()
	ctx := context.Background()

	if err := s.SaveJobTemplate(ctx, JobTemplate{
		Name: "MNIST CUDA", Config: `{"type":"mnist_mlp"}`, Priority: 2,
		Target: "worker", Requirements: `{"accelerator":"cuda"}`,
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveJobTemplate(ctx, JobTemplate{Name: "MNIST CPU", Config: `{"type":"mnist_mlp"}`, Priority: -1}); err != nil {
		t.Fatal(err)
	}
	list, err := s.ListJobTemplates(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 2 || list[0].Name != "MNIST CUDA" {
		t.Fatalf("templates = %+v", list)
	}
	if list[0].PriorityLabel() != "high" || list[1].PriorityLabel() != "low" {
		t.Fatalf("labels = %q %q", list[0].PriorityLabel(), list[1].PriorityLabel())
	}
	got, err := s.GetJobTemplate(ctx, "MNIST CUDA")
	if err != nil || got.Target != "worker" || got.Requirements != `{"accelerator":"cuda"}` {
		t.Fatalf("template = %+v, err = %v", got, err)
	}

	// Saving the same name updates in place.
	if err := s.SaveJobTemplate(ctx, JobTemplate{Name: "MNIST CUDA", Config: `{"epochs":2}`, Priority: 1}); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.ListJobTemplates(ctx); len(got) != 2 || got[0].Priority != 1 {
		t.Fatalf("after update: %+v", got)
	}
	if err := s.DeleteJobTemplate(ctx, "MNIST CUDA"); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteJobTemplate(ctx, "missing"); err == nil {
		t.Fatal("expected deleting an unknown template to fail")
	}
}
