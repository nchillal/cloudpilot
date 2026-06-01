package session

import (
	"path/filepath"
	"testing"
)

func newTestState(t *testing.T, profile, region string) *State {
	t.Helper()
	dir := t.TempDir()
	return &State{
		Profile: profile,
		Region:  region,
		Mode:    DryRun,
		pinPath: filepath.Join(dir, "pinned.json"),
	}
}

func TestLoadPinned_MissingFileReturnsNoError(t *testing.T) {
	s := newTestState(t, "p1", "us-west-2")
	if err := s.LoadPinned(); err != nil {
		t.Fatalf("expected nil, got %v", err)
	}
	if len(s.Pinned) != 0 {
		t.Errorf("expected empty pins, got %d", len(s.Pinned))
	}
}

func TestPin_PersistsAndRoundTrips(t *testing.T) {
	s := newTestState(t, "p1", "us-west-2")
	r := ResourceRef{Service: "ec2", Resource: "i-0abc", Profile: "p1", Region: "us-west-2"}
	if err := s.Pin(r); err != nil {
		t.Fatalf("Pin: %v", err)
	}

	// Reopen and load.
	s2 := &State{Profile: "p1", Region: "us-west-2", pinPath: s.pinPath}
	if err := s2.LoadPinned(); err != nil {
		t.Fatalf("LoadPinned: %v", err)
	}
	if len(s2.Pinned) != 1 || s2.Pinned[0] != r {
		t.Errorf("got %+v, want [%+v]", s2.Pinned, r)
	}
}

func TestPin_Idempotent(t *testing.T) {
	s := newTestState(t, "p1", "us-west-2")
	r := ResourceRef{Service: "ec2", Resource: "i-0abc", Profile: "p1", Region: "us-west-2"}
	for i := 0; i < 3; i++ {
		if err := s.Pin(r); err != nil {
			t.Fatalf("Pin %d: %v", i, err)
		}
	}
	if len(s.Pinned) != 1 {
		t.Errorf("expected 1 pin after 3 calls, got %d", len(s.Pinned))
	}
}

func TestUnpin_RemovesOnlyMatching(t *testing.T) {
	s := newTestState(t, "p1", "us-west-2")
	r1 := ResourceRef{Service: "ec2", Resource: "i-0abc", Profile: "p1", Region: "us-west-2"}
	r2 := ResourceRef{Service: "s3", Resource: "my-bucket", Profile: "p1", Region: "us-west-2"}
	_ = s.Pin(r1)
	_ = s.Pin(r2)

	if err := s.Unpin("ec2", "i-0abc"); err != nil {
		t.Fatalf("Unpin: %v", err)
	}
	if len(s.Pinned) != 1 || s.Pinned[0] != r2 {
		t.Errorf("expected only r2 to remain, got %+v", s.Pinned)
	}
}

func TestPinsFor_FiltersByProfileAndRegion(t *testing.T) {
	s := newTestState(t, "p1", "us-west-2")
	s.Pinned = []ResourceRef{
		{Service: "ec2", Resource: "i-aaa", Profile: "p1", Region: "us-west-2"},
		{Service: "ec2", Resource: "i-bbb", Profile: "p1", Region: "us-east-1"},
		{Service: "ec2", Resource: "i-ccc", Profile: "p2", Region: "us-west-2"},
	}
	got := s.PinsFor()
	if len(got) != 1 || got[0].Resource != "i-aaa" {
		t.Errorf("expected only i-aaa, got %+v", got)
	}
}

func TestPinsFor_EmptyRegionReturnsAllProfileMatches(t *testing.T) {
	s := newTestState(t, "p1", "")
	s.Pinned = []ResourceRef{
		{Service: "ec2", Resource: "i-aaa", Profile: "p1", Region: "us-west-2"},
		{Service: "ec2", Resource: "i-bbb", Profile: "p1", Region: "us-east-1"},
		{Service: "ec2", Resource: "i-ccc", Profile: "p2", Region: "us-west-2"},
	}
	got := s.PinsFor()
	if len(got) != 2 {
		t.Errorf("expected 2 (both p1), got %d: %+v", len(got), got)
	}
}

func TestMode_String(t *testing.T) {
	if DryRun.String() != "DRY-RUN" {
		t.Errorf("DryRun.String = %q, want DRY-RUN", DryRun.String())
	}
	if Apply.String() != "APPLY" {
		t.Errorf("Apply.String = %q, want APPLY", Apply.String())
	}
}
