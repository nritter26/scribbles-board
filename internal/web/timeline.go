package web

import (
	"sort"
	"strings"
	"time"

	"scribbles/internal/store"
)

// buildJobTimeline merges the card's own timestamps with the recorded
// scheduler events so one panel answers "what happened to this job".
func buildJobTimeline(j store.JobInfo, created string, events []store.JobEvent) []TimelineEntry {
	var out []TimelineEntry
	if created != "" {
		out = append(out, TimelineEntry{At: created, Label: "Job created", Detail: statusDetail(j.LastStatus)})
	}
	for _, ev := range events {
		label := humanEvent(ev.Type)
		if label == "" {
			continue
		}
		out = append(out, TimelineEntry{At: ev.ReceivedAt, Label: label, Detail: eventDetail(ev)})
	}
	if j.StartedAt != nil {
		detail := "Worker " + j.WorkerID
		if j.WorkerID == "" {
			detail = "Claimed by the scheduler"
		}
		if j.Accelerator != "" {
			detail += " · " + j.Accelerator
		}
		out = append(out, TimelineEntry{At: *j.StartedAt, Label: "Started", Detail: detail})
	}
	if j.RetryScheduled {
		out = append(out, TimelineEntry{At: j.UpdatedAt, Label: "Retry scheduled", Detail: "The scheduler will requeue this job"})
	}
	if j.FinishedAt != nil {
		tone := ""
		switch strings.ToUpper(j.LastStatus) {
		case "SUCCEEDED":
			tone = "good"
		case "FAILED":
			tone = "bad"
		case "CANCELLED":
			tone = "muted"
		}
		out = append(out, TimelineEntry{At: *j.FinishedAt, Label: "Finished", Detail: strings.ToUpper(j.LastStatus), Tone: tone})
	}
	if j.LastError != "" {
		at := j.UpdatedAt
		if j.FinishedAt != nil {
			at = *j.FinishedAt
		}
		out = append(out, TimelineEntry{At: at, Label: "Error", Detail: j.LastError, Tone: "bad"})
	}
	sort.SliceStable(out, func(i, k int) bool {
		if out[i].At == "" {
			return false
		}
		if out[k].At == "" {
			return true
		}
		return out[i].At < out[k].At
	})
	return out
}

// humanEvent turns an event type such as job.failed into a readable label.
func humanEvent(typ string) string {
	typ = strings.TrimSpace(typ)
	typ = strings.TrimPrefix(typ, "job.")
	typ = strings.ReplaceAll(typ, "_", " ")
	typ = strings.ReplaceAll(typ, ".", " ")
	if typ == "" {
		return ""
	}
	words := strings.Fields(typ)
	for i, w := range words {
		if len(w) > 0 {
			words[i] = strings.ToUpper(w[:1]) + w[1:]
		}
	}
	return "Event · " + strings.Join(words, " ")
}

func eventDetail(ev store.JobEvent) string {
	at := ev.ReceivedAt
	if t, err := time.Parse(time.RFC3339, at); err == nil {
		at = t.UTC().Format("15:04:05 UTC")
	}
	return "seq " + itoa64(ev.Seq) + " · recorded " + at
}

func statusDetail(status string) string {
	status = strings.ToUpper(strings.TrimSpace(status))
	if status == "" {
		return ""
	}
	return status
}

func itoa64(v int64) string {
	if v == 0 {
		return "0"
	}
	neg := v < 0
	if neg {
		v = -v
	}
	var buf [20]byte
	i := len(buf)
	for v > 0 {
		i--
		buf[i] = byte('0' + v%10)
		v /= 10
	}
	if neg {
		i--
		buf[i] = '-'
	}
	return string(buf[i:])
}
