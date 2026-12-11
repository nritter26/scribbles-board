package state

import (
	"path/filepath"
	"testing"
)

func TestSeenJobsAndBootstrap(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	if ok, err := s.Bootstrapped(); err != nil || ok {
		t.Fatalf("Bootstrapped = %v %v", ok, err)
	}
	if err := s.MarkBootstrapped(); err != nil {
		t.Fatal(err)
	}
	if ok, _ := s.Bootstrapped(); !ok {
		t.Error("bootstrap flag not persisted")
	}
	if _, ok, err := s.Seen(7); err != nil || ok {
		t.Fatalf("Seen(7) = %v %v", ok, err)
	}
	if err := s.MarkSeen(7, "RUNNING", false); err != nil {
		t.Fatal(err)
	}
	status, ok, err := s.Seen(7)
	if err != nil || !ok || status != "RUNNING" {
		t.Fatalf("Seen(7) = %q %v %v", status, ok, err)
	}
	if err := s.MarkSeen(7, "SUCCEEDED", true); err != nil {
		t.Fatal(err)
	}
	status, _, _ = s.Seen(7)
	if status != "SUCCEEDED" {
		t.Errorf("status = %q", status)
	}
}

func TestReportClaims(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	ok, err := s.ClaimReport("session:1", "session")
	if err != nil || !ok {
		t.Fatalf("first claim = %v %v", ok, err)
	}
	ok, err = s.ClaimReport("session:1", "session")
	if err != nil || ok {
		t.Fatalf("second claim = %v %v", ok, err)
	}
	if sent, _ := s.WasSent("session:1"); sent {
		t.Error("claim should not count as sent")
	}
	if err := s.ReportSent("session:1", 99); err != nil {
		t.Fatal(err)
	}
	if sent, _ := s.WasSent("session:1"); !sent {
		t.Error("report should be marked sent")
	}
	if n, err := s.CountReports(); err != nil || n != 1 {
		t.Fatalf("CountReports = %d %v", n, err)
	}

	if ok, _ := s.ClaimReport("daily:2026-12-12", "daily"); !ok {
		t.Fatal("daily claim failed")
	}
	if err := s.ReleaseReport("daily:2026-12-12"); err != nil {
		t.Fatal(err)
	}
	if ok, _ := s.ClaimReport("daily:2026-12-12", "daily"); !ok {
		t.Error("released claim should be claimable again")
	}
}

func TestMarkerClaims(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	if ok, _ := s.ClaimMarker("group:abc"); !ok {
		t.Fatal("first marker claim failed")
	}
	if ok, _ := s.ClaimMarker("group:abc"); ok {
		t.Error("duplicate marker claim succeeded")
	}
	if err := s.ReleaseMarker("group:abc"); err != nil {
		t.Fatal(err)
	}
	if ok, _ := s.ClaimMarker("group:abc"); !ok {
		t.Error("released marker should be claimable again")
	}
}
