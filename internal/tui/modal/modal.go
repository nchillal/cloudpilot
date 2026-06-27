// Package modal provides a small modal-overlay stack for the CloudPilot TUI.
// Modals receive every key/mouse message before any underlying view does,
// and may render themselves over the body. AppModel holds one Stack; modals
// are pushed by feature controllers and popped by user dismissal.
package modal

import tea "github.com/charmbracelet/bubbletea"

// Modal is one overlay. It receives messages, may emit commands, and renders
// its own body. When Done returns true the stack pops it on the next Update.
type Modal interface {
	// Update returns the (possibly mutated) modal, a command, and a flag
	// indicating whether the message should also be forwarded to the
	// underlying view. Most modals return false (modal is exclusive).
	Update(msg tea.Msg) (Modal, tea.Cmd, bool)

	// View renders the modal body. The caller is responsible for centering
	// or positioning the result inside the terminal.
	View() string

	// Done reports whether this modal should be popped.
	Done() bool
}

// Stack is a LIFO of Modals. Only the top modal receives input.
type Stack struct {
	items []Modal
}

// Push adds a modal to the top of the stack.
func (s *Stack) Push(m Modal) {
	s.items = append(s.items, m)
}

// Pop removes and returns the top modal, or nil if empty.
func (s *Stack) Pop() Modal {
	n := len(s.items)
	if n == 0 {
		return nil
	}
	top := s.items[n-1]
	s.items = s.items[:n-1]
	return top
}

// Active returns the top modal or nil.
func (s *Stack) Active() Modal {
	if len(s.items) == 0 {
		return nil
	}
	return s.items[len(s.items)-1]
}

// Len returns the stack depth.
func (s *Stack) Len() int { return len(s.items) }

// Update forwards msg to the active modal and returns whether the message
// should also reach the underlying view. If no modal is active, returns
// (nil, true) so the caller dispatches normally.
func (s *Stack) Update(msg tea.Msg) (tea.Cmd, bool) {
	top := s.Active()
	if top == nil {
		return nil, true
	}
	next, cmd, forward := top.Update(msg)
	s.items[len(s.items)-1] = next
	if next.Done() {
		s.Pop()
	}
	return cmd, forward
}
