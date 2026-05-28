package tui

import (
	"fmt"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/bubbles/textinput"
	"github.com/charmbracelet/lipgloss"
)

const regionsPerPage = 10

// RegionsModel presents a multi-select, searchable, paginated region list
// with preferred regions shown first.
type RegionsModel struct {
	regions          []string
	filtered         []string
	selected         map[string]bool
	cursor           int
	page             int
	searchInput      textinput.Model
	searching        bool
	preferredRegions []string
	pendingG         bool
}

// NewRegionsModel creates a RegionsModel. Preferred regions appear first,
// separated from the rest by a visual divider.
func NewRegionsModel(regions []string, preferred []string) RegionsModel {
	ti := textinput.New()
	ti.Placeholder = "Search regions..."
	ti.CharLimit = 64

	ordered := orderRegions(regions, preferred)
	sel := make(map[string]bool, len(ordered))

	return RegionsModel{
		regions:          ordered,
		filtered:         ordered,
		selected:         sel,
		searchInput:      ti,
		preferredRegions: preferred,
	}
}

func (m RegionsModel) totalPages() int {
	if len(m.filtered) == 0 {
		return 1
	}
	return (len(m.filtered) + regionsPerPage - 1) / regionsPerPage
}

func (m RegionsModel) pageStart() int { return m.page * regionsPerPage }

func (m RegionsModel) pageEnd() int {
	end := m.pageStart() + regionsPerPage
	if end > len(m.filtered) {
		end = len(m.filtered)
	}
	return end
}

// Init is a no-op; regions are provided at construction time.
func (m RegionsModel) Init() tea.Cmd { return nil }

// Update handles key events for navigation, search, toggling, and confirmation.
func (m RegionsModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.KeyMsg:
		if m.searching {
			return m.updateSearching(msg)
		}
		return m.updateNormal(msg)
	}
	return m, nil
}

func (m RegionsModel) updateSearching(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "esc":
		m.searching = false
		m.searchInput.Blur()
		m.searchInput.SetValue("")
		m.filtered = m.regions
		m.cursor = 0
		m.page = 0
		return m, nil
	case "enter":
		m.searching = false
		m.searchInput.Blur()
		return m, nil
	case "up":
		if m.cursor > 0 {
			m.cursor--
			m.page = m.cursor / regionsPerPage
		}
		return m, nil
	case "down":
		if m.cursor < len(m.filtered)-1 {
			m.cursor++
			m.page = m.cursor / regionsPerPage
		}
		return m, nil
	case " ":
		if len(m.filtered) > 0 {
			r := m.filtered[m.cursor]
			m.selected[r] = !m.selected[r]
			if !m.selected[r] {
				delete(m.selected, r)
			}
		}
		return m, nil
	case "ctrl+a":
		m.toggleAll()
		return m, nil
	default:
		var cmd tea.Cmd
		m.searchInput, cmd = m.searchInput.Update(msg)
		m.applyFilter()
		return m, cmd
	}
}

func (m RegionsModel) updateNormal(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	wasG := m.pendingG
	m.pendingG = false

	switch msg.String() {
	case "q":
		return m, tea.Quit
	case "esc":
		return m, func() tea.Msg { return GoBackMsg{} }
	case "/":
		m.searching = true
		m.searchInput.Focus()
		return m, textinput.Blink
	case "g":
		if wasG {
			m.cursor = 0
			m.page = 0
		} else {
			m.pendingG = true
		}
	case "G":
		if len(m.filtered) > 0 {
			m.cursor = len(m.filtered) - 1
			m.page = m.cursor / regionsPerPage
		}
	case "up", "k":
		if m.cursor > 0 {
			m.cursor--
			m.page = m.cursor / regionsPerPage
		}
	case "down", "j":
		if m.cursor < len(m.filtered)-1 {
			m.cursor++
			m.page = m.cursor / regionsPerPage
		}
	case "left", "h", "pgup":
		if m.page > 0 {
			m.page--
			m.cursor = m.pageStart()
		}
	case "right", "l", "pgdown":
		if m.page < m.totalPages()-1 {
			m.page++
			m.cursor = m.pageStart()
		}
	case " ":
		if len(m.filtered) > 0 {
			r := m.filtered[m.cursor]
			m.selected[r] = !m.selected[r]
			if !m.selected[r] {
				delete(m.selected, r)
			}
		}
	case "ctrl+a":
		m.toggleAll()
	case "enter":
		selected := m.selectedRegions()
		if len(selected) == 0 {
			return m, nil
		}
		return m, func() tea.Msg {
			return RegionsSelectedMsg{Regions: selected}
		}
	}
	return m, nil
}

// View renders the region list with checkboxes, search bar, pagination.
func (m RegionsModel) View() string {
	var b strings.Builder

	count := len(m.selectedRegions())
	if count > 0 {
		b.WriteString(titleStyle.Render(fmt.Sprintf(" Select Regions (%d selected)", count)))
	} else {
		b.WriteString(titleStyle.Render(" Select Regions"))
	}
	b.WriteString("\n")

	if m.searching {
		b.WriteString("  " + renderSearchBox(m.searchInput.View()))
		b.WriteString("\n\n")
	}

	if len(m.regions) == 0 {
		b.WriteString(helpStyle.Render("  No regions available"))
		return b.String()
	}

	preferredSet := make(map[string]bool, len(m.preferredRegions))
	for _, p := range m.preferredRegions {
		preferredSet[p] = true
	}

	showDivider := !m.searching && len(m.preferredRegions) > 0

	// Paginated region list.
	start := m.pageStart()
	end := m.pageEnd()
	pastPreferred := false

	// Check if all items before this page are preferred (for divider logic).
	if showDivider {
		for i := 0; i < start; i++ {
			if !preferredSet[m.filtered[i]] {
				pastPreferred = true
				break
			}
		}
	}

	for i := start; i < end; i++ {
		r := m.filtered[i]

		// Insert divider between preferred and other regions.
		if showDivider && !pastPreferred && !preferredSet[r] {
			pastPreferred = true
			sepStyle := lipgloss.NewStyle().Foreground(catSurface2)
			b.WriteString(sepStyle.Render("  ──────────────────────"))
			b.WriteString("\n")
		}

		checkbox := checkboxUnchecked
		if m.selected[r] {
			checkbox = checkboxChecked
		}

		if i == m.cursor {
			prefix := activeItemStyle.Render("▸ ")
			b.WriteString(prefix + checkbox + " " + activeItemStyle.Render(r))
		} else {
			b.WriteString("    " + checkbox + " " + inactiveItemStyle.Render(r))
		}
		b.WriteString("\n")
	}

	if len(m.filtered) == 0 {
		b.WriteString(helpStyle.Render("  No matching regions."))
		b.WriteString("\n")
	}

	// Pagination indicator.
	b.WriteString("\n")
	b.WriteString(m.renderPagination())

	return b.String()
}

// renderPagination renders a dot-style page indicator.
func (m RegionsModel) renderPagination() string {
	total := m.totalPages()
	if total <= 1 {
		return helpStyle.Render(fmt.Sprintf("  %d region(s)", len(m.filtered)))
	}

	var dots strings.Builder
	if total > 10 {
		dots.WriteString(activeItemStyle.Render(fmt.Sprintf("[%d/%d]", m.page+1, total)))
	} else {
		for i := 0; i < total; i++ {
			if i == m.page {
				dots.WriteString(activeItemStyle.Render("●"))
			} else {
				dots.WriteString(helpStyle.Render("○"))
			}
			if i < total-1 {
				dots.WriteString(" ")
			}
		}
	}

	return fmt.Sprintf("  %s  %s",
		dots.String(),
		helpStyle.Render(fmt.Sprintf("page %d/%d | %d region(s) | ←→ pages", m.page+1, total, len(m.filtered))),
	)
}

// selectedRegions returns the list of currently selected region names.
func (m RegionsModel) selectedRegions() []string {
	var result []string
	for _, r := range m.regions {
		if m.selected[r] {
			result = append(result, r)
		}
	}
	return result
}

// toggleAll selects all visible regions if any are unselected, or deselects
// all if every visible region is already selected.
func (m *RegionsModel) toggleAll() {
	allSelected := true
	for _, r := range m.filtered {
		if !m.selected[r] {
			allSelected = false
			break
		}
	}

	for _, r := range m.filtered {
		if allSelected {
			delete(m.selected, r)
		} else {
			m.selected[r] = true
		}
	}
}

// applyFilter updates the filtered list based on the current search input.
func (m *RegionsModel) applyFilter() {
	query := strings.ToLower(m.searchInput.Value())
	if query == "" {
		m.filtered = m.regions
		m.cursor = 0
		m.page = 0
		return
	}

	filtered := make([]string, 0, len(m.regions))
	for _, r := range m.regions {
		if strings.Contains(strings.ToLower(r), query) {
			filtered = append(filtered, r)
		}
	}
	m.filtered = filtered
	if m.cursor >= len(m.filtered) {
		m.cursor = max(0, len(m.filtered)-1)
	}
	m.page = m.cursor / regionsPerPage
}

// orderRegions returns regions with preferred ones first, followed by the rest.
func orderRegions(regions []string, preferred []string) []string {
	if len(preferred) == 0 || len(regions) == 0 {
		return regions
	}

	preferredSet := make(map[string]bool, len(preferred))
	for _, p := range preferred {
		preferredSet[p] = true
	}

	ordered := make([]string, 0, len(regions))
	for _, p := range preferred {
		for _, r := range regions {
			if r == p {
				ordered = append(ordered, r)
				break
			}
		}
	}
	for _, r := range regions {
		if !preferredSet[r] {
			ordered = append(ordered, r)
		}
	}

	return ordered
}
