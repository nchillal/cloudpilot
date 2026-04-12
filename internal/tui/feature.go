// Package tui provides the Bubble Tea TUI for cloudpilot.
package tui

import tea "github.com/charmbracelet/bubbletea"

// FeatureController is implemented by each top-level feature (EC2, Subnets,
// ConfigViewer, EBSStorage). It owns its own internal state machine so that
// app.go only dispatches to the active feature, not to individual substates.
type FeatureController interface {
	tea.Model // Init, Update, View

	// SetSize propagates terminal dimensions.
	SetSize(width, height int)

	// Done returns true when the feature has completed (user navigated back).
	Done() bool

	// Result returns any output needed by the parent (e.g., SSH instances).
	Result() any

	// HelpKeys returns context-appropriate keybinding hints for the footer.
	HelpKeys() string
}
