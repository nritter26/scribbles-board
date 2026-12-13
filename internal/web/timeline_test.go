package web

import (
	"testing"

	"scribbles/internal/store"
)

func TestBuildJobTimeline(t *testing.T) {
	started := "2026-12-13T10:00:02Z"
	finished := "2026-12-13T10:00:09Z"
	job := store.JobInfo{
		ScribblesJobID: 42, LastStatus: "FAILED", WorkerID: "mallard-server2",
		StartedAt: &started, FinishedAt: &finished, Attempts: 2,
		UpdatedAt: finished,
		LastError: "artifact upload failed", Priority: 2,
	}
	events := []store.JobEvent{
		{EventID: "e2", Seq: 2, Type: "job.failed", ReceivedAt: "2026-12-13T10:00:08Z"},
		{EventID: "e1", Seq: 1, Type: "job.running", ReceivedAt: "2026-12-13T10:00:03Z"},
	}
	got := buildJobTimeline(job, "2026-12-13T10:00:00Z", events)
	if len(got) != 6 {
		t.Fatalf("entries = %d: %+v", len(got), got)
	}
	if got[0].Label != "Job created" || got[len(got)-1].Label != "Error" {
		t.Fatalf("order = %+v", got)
	}
	if got[len(got)-1].Tone != "bad" || got[len(got)-1].Detail != "artifact upload failed" {
		t.Fatalf("error entry = %+v", got[len(got)-1])
	}
	var foundFinished bool
	for _, e := range got {
		if e.Label == "Finished" && e.Tone == "bad" {
			foundFinished = true
		}
	}
	if !foundFinished {
		t.Fatalf("finished entry missing: %+v", got)
	}
	if label := humanEvent("job.retry_scheduled"); label != "Event · Retry Scheduled" {
		t.Fatalf("humanEvent = %q", label)
	}
}
