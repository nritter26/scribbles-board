package web

import (
	"testing"

	"scribbles/internal/prometheus"
)

func TestHotGPUsAndLowBatteries(t *testing.T) {
	gpus := []prometheus.Sample{
		{Labels: map[string]string{"gpu": "GTX 1650 SUPER", "node": "mallard-server"}, Value: 91},
		{Labels: map[string]string{"gpu": "GTX 1060", "node": "mallard-i7"}, Value: 61},
	}
	hot := hotGPUs(gpus, 85)
	if len(hot) != 1 || hot[0].Label != "GTX 1650 SUPER" {
		t.Fatalf("hot = %+v", hot)
	}
	if hot[0].Key != "gpu_temp_mallard-server_GTX 1650 SUPER" {
		t.Fatalf("key = %q", hot[0].Key)
	}

	batt := []prometheus.Sample{
		{Labels: map[string]string{"node": "android-01"}, Value: 14},
		{Labels: map[string]string{"node": "android-02"}, Value: 88},
		{Labels: map[string]string{"node": "android-03"}, Value: 0},
	}
	low := lowBatteries(batt, 20)
	if len(low) != 1 || low[0].Label != "android-01" || low[0].Value != 14 {
		t.Fatalf("low = %+v", low)
	}
}

func TestUnreadyNodes(t *testing.T) {
	samples := []prometheus.Sample{
		{Labels: map[string]string{"node": "mallardhub"}, Value: 0},
		{Labels: map[string]string{"node": "mallard-server2"}, Value: 1},
	}
	got := unreadyNodes(samples)
	if len(got) != 1 || got[0] != "mallard-server2" {
		t.Fatalf("unready = %+v", got)
	}
}
