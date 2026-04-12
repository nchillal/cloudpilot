package tui

import (
	"github.com/charmbracelet/lipgloss"
)

var (
	// ── Core text styles ──────────────────────────────────────────────────

	titleStyle = lipgloss.NewStyle().
			Bold(true).
			Foreground(catMauve)

	activeItemStyle = lipgloss.NewStyle().
			Foreground(catBlue).
			Bold(true)

	inactiveItemStyle = lipgloss.NewStyle().
				Foreground(catSubtext1)

	selectedStyle = lipgloss.NewStyle().
			Foreground(catGreen).
			Bold(true)

	errorStyle = lipgloss.NewStyle().
			Foreground(catRed)

	warningStyle = lipgloss.NewStyle().
			Foreground(catYellow)

	helpStyle = lipgloss.NewStyle().
			Foreground(catOverlay0)

	statusBarStyle = lipgloss.NewStyle().
			Foreground(catOverlay0).
			MarginTop(1)

	// ── Table styles ──────────────────────────────────────────────────────

	tableHeaderStyle = lipgloss.NewStyle().
				Foreground(catSubtext0).
				Bold(true)

	// cursorStyle highlights the row the cursor is on.
	cursorStyle = lipgloss.NewStyle().
			Foreground(catText).
			Background(catSurface0)

	// cursorSelectedStyle highlights a selected row that also has the cursor.
	cursorSelectedStyle = lipgloss.NewStyle().
				Foreground(catGreen).
				Bold(true).
				Background(catSurface0)

	// tableRowEven / tableRowOdd for alternating rows.
	tableRowEven = lipgloss.NewStyle().
			Foreground(catSubtext1)

	tableRowOdd = lipgloss.NewStyle().
			Foreground(catText)

	// ── Search ────────────────────────────────────────────────────────────

	searchBoxStyle = lipgloss.NewStyle().
			Border(lipgloss.RoundedBorder()).
			BorderForeground(catBlue).
			Padding(0, 1)

	searchLabelStyle = lipgloss.NewStyle().
				Foreground(catBlue).
				Bold(true)

	// ── Panel / Layout ────────────────────────────────────────────────────

	panelBorderStyle = lipgloss.NewStyle().
				Border(lipgloss.RoundedBorder()).
				BorderForeground(catSurface2)

	panelActiveBorderStyle = lipgloss.NewStyle().
				Border(lipgloss.RoundedBorder()).
				BorderForeground(catBlue)

	panelTitleStyle = lipgloss.NewStyle().
			Foreground(catMauve).
			Bold(true).
			Padding(0, 1)

	breadcrumbSepStyle = lipgloss.NewStyle().
				Foreground(catOverlay0)

	breadcrumbActiveStyle = lipgloss.NewStyle().
				Foreground(catBlue).
				Bold(true)

	breadcrumbInactiveStyle = lipgloss.NewStyle().
				Foreground(catSubtext0)

	footerStyle = lipgloss.NewStyle().
			Foreground(catOverlay1).
			Background(catMantle)

	// ── Checkboxes ────────────────────────────────────────────────────────

	checkboxChecked   = selectedStyle.Render("[x]")
	checkboxUnchecked = lipgloss.NewStyle().Foreground(catOverlay0).Render("[ ]")

	// ── Radio buttons (single-select) ────────────────────────────────────

	radioSelected   = selectedStyle.Render("(●)")
	radioUnselected = lipgloss.NewStyle().Foreground(catOverlay0).Render("( )")

	// ── Loading / Spinner ─────────────────────────────────────────────────

	spinnerColor = catBlue
)

// renderSearchBox wraps a textinput view in a styled bordered box with a label.
func renderSearchBox(inputView string) string {
	label := searchLabelStyle.Render("/ Search")
	box := searchBoxStyle.Render(inputView)
	return label + "\n" + box
}
