package store

import (
	"context"
	"testing"
)

func TestPowerEventAuditLog(t *testing.T) {
	s, closeFn := testStore(t)
	defer closeFn()
	ctx := context.Background()

	for _, e := range []PowerEvent{
		{Node: "mallardhub", Action: "off", Outcome: "refused", Detail: "protected node", Actor: "127.0.0.1"},
		{Node: "mallard-server2", Action: "restart", Outcome: "sent", Detail: "ok", Actor: "127.0.0.1"},
	} {
		if err := s.RecordPowerEvent(ctx, e); err != nil {
			t.Fatal(err)
		}
	}
	events, err := s.ListPowerEvents(ctx, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 2 {
		t.Fatalf("events = %+v", events)
	}
	if events[0].Node != "mallard-server2" || events[1].Outcome != "refused" {
		t.Fatalf("unexpected order: %+v", events)
	}
}
