package modal

import (
	"testing"

	tea "github.com/charmbracelet/bubbletea"
)

// fakeModal is a Modal that finishes after one Update call.
type fakeModal struct {
	id    string
	calls int
	done  bool
	pass  bool // whether to forward msg to underlying
}

func (m *fakeModal) Update(_ tea.Msg) (Modal, tea.Cmd, bool) {
	m.calls++
	m.done = true
	return m, nil, m.pass
}
func (m *fakeModal) View() string { return m.id }
func (m *fakeModal) Done() bool   { return m.done }

func TestStack_PushPop(t *testing.T) {
	s := &Stack{}
	if s.Active() != nil {
		t.Fatalf("empty stack should have nil Active")
	}
	a := &fakeModal{id: "a"}
	b := &fakeModal{id: "b"}
	s.Push(a)
	s.Push(b)
	if s.Len() != 2 {
		t.Errorf("Len=%d, want 2", s.Len())
	}
	if got := s.Active().View(); got != "b" {
		t.Errorf("Active=%q, want b", got)
	}
	popped := s.Pop()
	if popped != b {
		t.Errorf("Pop returned wrong modal")
	}
	if s.Active() != a {
		t.Errorf("Active should be a")
	}
}

func TestStack_UpdateForwardsToTopAndAutoPops(t *testing.T) {
	s := &Stack{}
	a := &fakeModal{id: "a"}
	s.Push(a)
	_, forward := s.Update(tea.KeyMsg{})
	if forward {
		t.Errorf("expected non-forwarding modal to suppress msg")
	}
	if a.calls != 1 {
		t.Errorf("expected 1 call to active modal, got %d", a.calls)
	}
	if s.Len() != 0 {
		t.Errorf("expected stack empty after done modal, len=%d", s.Len())
	}
}

func TestStack_UpdateEmptyForwardsTrue(t *testing.T) {
	s := &Stack{}
	_, forward := s.Update(tea.KeyMsg{})
	if !forward {
		t.Errorf("empty stack should forward msg to underlying view")
	}
}
