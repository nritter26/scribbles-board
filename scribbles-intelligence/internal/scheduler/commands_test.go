package scheduler

import (
	"context"
	"strings"
	"testing"
	"time"

	"scribbles-intelligence/internal/collector"
)

func TestHandleCommands(t *testing.T) {
	now := time.Now()
	old := sampleRun(1, "SUCCEEDED", now.Add(-2*time.Hour))
	newer := sampleRun(2, "SUCCEEDED", now.Add(-time.Hour))
	source := &fakeSource{
		jobs: []collector.Job{
			{ID: 1, Type: "mnist_mlp", Status: "SUCCEEDED", CreatedAt: now.Add(-2 * time.Hour)},
			{ID: 2, Type: "mnist_mlp", Status: "SUCCEEDED", CreatedAt: now.Add(-time.Hour)},
		},
		workers: []collector.Worker{{ID: "mallard", Online: true, Slots: 1}},
		runs:    map[int64]collector.Run{1: old, 2: newer},
	}
	sender := &fakeSender{enabled: true}
	s, _ := newTestScheduler(t, source, sender, now)
	ctx := context.Background()

	cases := []struct {
		command string
		args    []string
		want    string
	}{
		{"status", nil, "Scribbles Intelligence"},
		{"help", nil, "/session <job_id>"},
		{"session", []string{"2"}, "Training Report"},
		{"compare", []string{"1", "2"}, "Run Comparison"},
		{"fleet", nil, "Fleet Report"},
		{"daily", nil, "Daily Report"},
	}
	for _, tc := range cases {
		got, err := s.HandleCommand(ctx, tc.command, tc.args)
		if err != nil {
			t.Errorf("%s: %v", tc.command, err)
			continue
		}
		if !strings.Contains(got, tc.want) {
			t.Errorf("%s output missing %q:\n%s", tc.command, tc.want, got)
		}
	}
	if _, err := s.HandleCommand(ctx, "session", nil); err == nil {
		t.Error("expected usage error")
	}
	if _, err := s.HandleCommand(ctx, "nope", nil); err == nil {
		t.Error("expected unknown command error")
	}
	if len(sender.sent) != 0 {
		t.Error("on-demand commands should not push extra messages")
	}
}
