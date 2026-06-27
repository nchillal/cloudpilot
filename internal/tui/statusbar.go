package tui

import (
	"github.com/charmbracelet/lipgloss"

	"github.pie.apple.com/nchillalemohan/cloudpilot/internal/session"
)

// dryRunBadgeStyle renders the DRY-RUN badge in green (safe).
var dryRunBadgeStyle = lipgloss.NewStyle().
	Foreground(lipgloss.Color("#a6e3a1")).
	Bold(true)

// applyBadgeStyle renders the APPLY badge in red (destructive).
var applyBadgeStyle = lipgloss.NewStyle().
	Foreground(lipgloss.Color("#f38ba8")).
	Bold(true)

// RenderModeIndicator returns a colored short string suitable for inclusion
// in the AppModel status bar footer.
//
// Returns an empty string if s is nil (no session yet — e.g., pre-feature).
func RenderModeIndicator(s *session.State) string {
	if s == nil {
		return ""
	}
	if s.Mode == session.Apply {
		return applyBadgeStyle.Render("APPLY")
	}
	return dryRunBadgeStyle.Render("DRY-RUN")
}
