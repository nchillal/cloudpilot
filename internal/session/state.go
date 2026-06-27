// Package session holds per-invocation state shared across the TUI:
// profile/region context, dry-run vs apply mode, IAM capability cache,
// pinned-resources persistence, and the audit log writer.
//
// State is constructed once after profile/region selection and threaded
// through FeatureController constructors. It is owned by AppModel.
package session

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"

	"github.pie.apple.com/nchillalemohan/cloudpilot/internal/audit"
)

// Mode controls whether actions actually call AWS APIs.
type Mode int

const (
	// DryRun is the default; actions print what they would do.
	DryRun Mode = iota
	// Apply executes actions against AWS.
	Apply
)

func (m Mode) String() string {
	if m == Apply {
		return "APPLY"
	}
	return "DRY-RUN"
}

// ResourceRef identifies one AWS resource for pinning. Profile and Region
// are stored so the pin survives profile/region switches and the user can
// see which (account, region) the pin belongs to.
type ResourceRef struct {
	Service  string `json:"service"`
	Resource string `json:"resource"`
	Profile  string `json:"profile"`
	Region   string `json:"region"`
	Label    string `json:"label,omitempty"`
}

// State is the session-wide mutable context. It is NOT safe for concurrent
// mutation; all mutators must be called from the Bubble Tea update loop.
// Reads from background tea.Cmds are fine for the IAMCaps and IAMArn fields
// (set once during Init), but never for Pinned (use snapshot helpers).
type State struct {
	Profile string
	Region  string // empty if user selected multiple

	Mode    Mode
	IAMCaps map[string]bool // iam-action -> allowed; nil if Simulate failed
	IAMArn  string          // arn:aws:sts::... — caller identity

	Pinned []ResourceRef

	Audit *audit.Writer

	pinPath string // ~/.cloudpilot/pinned.json — internal
}

// New constructs an empty State with paths derived from the user's HOME.
// It does not load pinned resources or open the audit log; call Load and
// OpenAudit explicitly after construction.
func New(profile, region string) (*State, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, fmt.Errorf("session: home dir: %w", err)
	}
	dir := filepath.Join(home, ".cloudpilot")
	return &State{
		Profile: profile,
		Region:  region,
		Mode:    DryRun,
		pinPath: filepath.Join(dir, "pinned.json"),
	}, nil
}

// LoadPinned reads ~/.cloudpilot/pinned.json into State.Pinned.
// Returns nil (no error) if the file does not yet exist.
func (s *State) LoadPinned() error {
	data, err := os.ReadFile(s.pinPath)
	if err != nil {
		if os.IsNotExist(err) {
			s.Pinned = nil
			return nil
		}
		return fmt.Errorf("session: read pinned: %w", err)
	}
	if len(data) == 0 {
		s.Pinned = nil
		return nil
	}
	var pins []ResourceRef
	if err := json.Unmarshal(data, &pins); err != nil {
		return fmt.Errorf("session: parse pinned: %w", err)
	}
	s.Pinned = pins
	return nil
}

// SavePinned writes State.Pinned back to disk atomically (write-temp-rename).
func (s *State) SavePinned() error {
	if err := os.MkdirAll(filepath.Dir(s.pinPath), 0o755); err != nil {
		return fmt.Errorf("session: mkdir pinned: %w", err)
	}
	data, err := json.MarshalIndent(s.Pinned, "", "  ")
	if err != nil {
		return fmt.Errorf("session: marshal pinned: %w", err)
	}
	tmp := s.pinPath + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return fmt.Errorf("session: write tmp: %w", err)
	}
	if err := os.Rename(tmp, s.pinPath); err != nil {
		return fmt.Errorf("session: rename: %w", err)
	}
	return nil
}

// PinsFor returns the subset of State.Pinned belonging to the current
// (Profile, Region). When Region is empty (multi-region session) all
// pins for the profile are returned.
func (s *State) PinsFor() []ResourceRef {
	out := make([]ResourceRef, 0, len(s.Pinned))
	for _, p := range s.Pinned {
		if p.Profile != s.Profile {
			continue
		}
		if s.Region != "" && p.Region != s.Region {
			continue
		}
		out = append(out, p)
	}
	return out
}

// Pin appends r to State.Pinned and persists. Idempotent: a duplicate
// (Service+Resource+Profile+Region) is not added a second time.
func (s *State) Pin(r ResourceRef) error {
	for _, existing := range s.Pinned {
		if existing.Service == r.Service && existing.Resource == r.Resource &&
			existing.Profile == r.Profile && existing.Region == r.Region {
			return nil
		}
	}
	s.Pinned = append(s.Pinned, r)
	return s.SavePinned()
}

// Unpin removes any matching pin and persists.
func (s *State) Unpin(service, resource string) error {
	kept := s.Pinned[:0]
	for _, p := range s.Pinned {
		if p.Service == service && p.Resource == resource &&
			p.Profile == s.Profile && (s.Region == "" || p.Region == s.Region) {
			continue
		}
		kept = append(kept, p)
	}
	s.Pinned = kept
	return s.SavePinned()
}

// OpenAudit opens ~/.cloudpilot/audit.jsonl for append. Failures are
// returned but callers should continue; audit is fail-open (spec §8.6).
func (s *State) OpenAudit() error {
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	w, err := audit.Open(filepath.Join(home, ".cloudpilot", "audit.jsonl"))
	if err != nil {
		return err
	}
	s.Audit = w
	return nil
}

// Close releases held resources (audit file). Safe to call on a nil pointer.
func (s *State) Close(_ context.Context) error {
	if s == nil {
		return nil
	}
	if s.Audit != nil {
		err := s.Audit.Close()
		s.Audit = nil
		return err
	}
	return nil
}
