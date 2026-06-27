package tui

import (
	"fmt"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/bubbles/textinput"

	awsClient "github.pie.apple.com/nchillalemohan/cloudpilot/internal/aws"
)

// profilesLoadedMsg carries the result of async profile loading.
type profilesLoadedMsg struct {
	profiles []string
	err      error
}

const profilesPerPage = 10

// ProfilesModel presents a searchable, paginated list of AWS profiles.
type ProfilesModel struct {
	profiles       []string
	filtered       []string
	cursor         int
	page           int
	searchInput    textinput.Model
	searching      bool
	loaded         bool
	defaultProfile string
	err            error
	pendingG       bool
}

// NewProfilesModel creates a ProfilesModel. The actual profile list is loaded
// asynchronously via Init. If defaultProfile is set, the cursor will be
// positioned on that profile after loading.
func NewProfilesModel() ProfilesModel {
	ti := textinput.New()
	ti.Placeholder = "Search profiles..."
	ti.CharLimit = 64

	return ProfilesModel{
		searchInput: ti,
	}
}

// NewProfilesModelWithDefault creates a ProfilesModel that pre-positions the
// cursor on the given default profile.
func NewProfilesModelWithDefault(defaultProfile string) ProfilesModel {
	m := NewProfilesModel()
	m.defaultProfile = defaultProfile
	return m
}

// Init kicks off asynchronous profile loading.
func (m ProfilesModel) Init() tea.Cmd {
	return func() tea.Msg {
		profiles, err := awsClient.ListProfiles()
		if err != nil {
			return profilesLoadedMsg{err: err}
		}
		return profilesLoadedMsg{profiles: profiles}
	}
}

// totalPages returns the number of pages for the current filtered list.
func (m ProfilesModel) totalPages() int {
	if len(m.filtered) == 0 {
		return 1
	}
	return (len(m.filtered) + profilesPerPage - 1) / profilesPerPage
}

// pageStart returns the index of the first item on the current page.
func (m ProfilesModel) pageStart() int {
	return m.page * profilesPerPage
}

// pageEnd returns the index after the last item on the current page.
func (m ProfilesModel) pageEnd() int {
	end := m.pageStart() + profilesPerPage
	if end > len(m.filtered) {
		end = len(m.filtered)
	}
	return end
}

// Update handles key events, search filtering, and profile selection.
func (m ProfilesModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		return m, nil

	case profilesLoadedMsg:
		m.loaded = true
		if msg.err != nil {
			m.err = msg.err
			return m, nil
		}
		m.profiles = msg.profiles
		m.filtered = msg.profiles
		m.cursor = 0
		m.page = 0
		// Pre-position cursor on default profile if configured.
		if m.defaultProfile != "" {
			for i, p := range m.filtered {
				if p == m.defaultProfile {
					m.cursor = i
					m.page = i / profilesPerPage
					break
				}
			}
		}
		return m, nil

	case tea.KeyMsg:
		if m.searching {
			return m.updateSearching(msg)
		}
		return m.updateNormal(msg)
	}

	return m, nil
}

func (m ProfilesModel) updateSearching(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "esc":
		m.searching = false
		m.searchInput.Blur()
		m.searchInput.SetValue("")
		m.filtered = m.profiles
		m.cursor = 0
		m.page = 0
		return m, nil
	case "enter":
		if len(m.filtered) > 0 {
			return m, func() tea.Msg {
				return ProfileSelectedMsg{Profile: m.filtered[m.cursor]}
			}
		}
		return m, nil
	case "up":
		if m.cursor > 0 {
			m.cursor--
			m.page = m.cursor / profilesPerPage
		}
		return m, nil
	case "down":
		if m.cursor < len(m.filtered)-1 {
			m.cursor++
			m.page = m.cursor / profilesPerPage
		}
		return m, nil
	default:
		var cmd tea.Cmd
		m.searchInput, cmd = m.searchInput.Update(msg)
		m.applyFilter()
		return m, cmd
	}
}

func (m ProfilesModel) updateNormal(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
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
			m.page = m.cursor / profilesPerPage
		}
	case "up", "k":
		if m.cursor > 0 {
			m.cursor--
			m.page = m.cursor / profilesPerPage
		}
	case "down", "j":
		if m.cursor < len(m.filtered)-1 {
			m.cursor++
			m.page = m.cursor / profilesPerPage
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
	case "enter":
		if len(m.filtered) > 0 {
			return m, func() tea.Msg {
				return ProfileSelectedMsg{Profile: m.filtered[m.cursor]}
			}
		}
	}
	return m, nil
}

// View renders the profile list with optional search bar and pagination.
func (m ProfilesModel) View() string {
	var b strings.Builder

	b.WriteString(titleStyle.Render(" Select AWS Profile"))
	b.WriteString("\n")

	if m.err != nil {
		b.WriteString(errorStyle.Render(fmt.Sprintf("  Error: %v", m.err)))
		b.WriteString("\n\n")
		b.WriteString(helpStyle.Render("  Press Esc to go back"))
		return b.String()
	}

	if !m.loaded {
		b.WriteString(helpStyle.Render("  Loading profiles..."))
		return b.String()
	}

	if len(m.profiles) == 0 {
		b.WriteString(errorStyle.Render("  No AWS profiles found."))
		b.WriteString("\n")
		b.WriteString(helpStyle.Render("  Check ~/.aws/config or run: aws configure"))
		return b.String()
	}

	if m.searching {
		b.WriteString("  " + renderSearchBox(m.searchInput.View()))
		b.WriteString("\n\n")
	}

	// Paginated profile list.
	start := m.pageStart()
	end := m.pageEnd()

	for i := start; i < end; i++ {
		p := m.filtered[i]
		if i == m.cursor {
			b.WriteString("  " + activeItemStyle.Render("▸ "+p))
		} else if i%2 == 0 {
			b.WriteString("    " + tableRowEven.Render(p))
		} else {
			b.WriteString("    " + tableRowOdd.Render(p))
		}
		b.WriteString("\n")
	}

	if len(m.filtered) == 0 {
		b.WriteString(helpStyle.Render("  No matching profiles."))
		b.WriteString("\n")
	}

	// Pagination indicator.
	b.WriteString("\n")
	b.WriteString(m.renderPagination())

	return b.String()
}

// renderPagination renders a dot-style page indicator.
func (m ProfilesModel) renderPagination() string {
	total := m.totalPages()
	if total <= 1 {
		return helpStyle.Render(fmt.Sprintf("  %d profile(s)", len(m.filtered)))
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
		helpStyle.Render(fmt.Sprintf("page %d/%d | %d profile(s) | ←→ pages", m.page+1, total, len(m.filtered))),
	)
}

// applyFilter updates the filtered list based on the current search input.
func (m *ProfilesModel) applyFilter() {
	query := strings.ToLower(m.searchInput.Value())
	if query == "" {
		m.filtered = m.profiles
		m.cursor = 0
		m.page = 0
		return
	}

	filtered := make([]string, 0, len(m.profiles))
	for _, p := range m.profiles {
		if strings.Contains(strings.ToLower(p), query) {
			filtered = append(filtered, p)
		}
	}
	m.filtered = filtered
	if m.cursor >= len(m.filtered) {
		m.cursor = max(0, len(m.filtered)-1)
	}
	m.page = m.cursor / profilesPerPage
}
