package tui

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	awsClient "github.com/nchillal/cloudpilot/internal/aws"
	"github.com/nchillal/cloudpilot/internal/config"
)

// Column widths for the instance table.
const (
	colWidthName       = 25
	colWidthInstanceID = 22
	colWidthIP         = 16
	colWidthAZ         = 16
	colWidthType       = 14
	colWidthCheckbox   = 4
	colFixedTotal      = colWidthCheckbox + colWidthName + colWidthInstanceID + colWidthIP + colWidthAZ + colWidthType
)

const headerLines = 5
const instancesPerPage = 20

// instInputMode tracks the active input mode.
type instInputMode int

const (
	instModeNormal     instInputMode = iota
	instModeSearching
	instModeSortSelect
)

// instSortField identifies which column to sort by.
type instSortField int

const (
	instSortNone instSortField = iota
	instSortName
	instSortID
	instSortIP
	instSortAZ
	instSortType
	instSortASG
)

var instSortColumns = []struct {
	label string
	field instSortField
}{
	{"Name", instSortName},
	{"ID", instSortID},
	{"IP", instSortIP},
	{"AZ", instSortAZ},
	{"Type", instSortType},
	{"ASG", instSortASG},
}

// InstancesModel presents a searchable, multi-select table of EC2 instances.
type InstancesModel struct {
	instances    []awsClient.EC2Instance
	filtered     []awsClient.EC2Instance
	selected     map[string]bool
	cursor       int
	page         int
	searchInput  textinput.Model
	mode         instInputMode
	singleSelect bool
	config       *config.Config
	errors       []error
	fetchedAt    time.Time
	width        int
	height       int
	statusMsg    string

	// Sort state.
	sortField  instSortField
	sortAsc    bool
	sortCursor int // cursor within sort selector
}

func NewInstancesModel(instances []awsClient.EC2Instance, errors []error, cfg *config.Config) InstancesModel {
	ti := textinput.New()
	ti.Placeholder = "Search instances..."
	ti.CharLimit = 128

	filtered := make([]awsClient.EC2Instance, len(instances))
	copy(filtered, instances)

	return InstancesModel{
		instances:   instances,
		filtered:    filtered,
		selected:    make(map[string]bool),
		searchInput: ti,
		mode:        instModeNormal,
		config:      cfg,
		errors:      errors,
		fetchedAt:   time.Now(),
		sortField:   instSortNone,
		sortAsc:     true,
	}
}

func (m *InstancesModel) SetSize(w, h int) {
	m.width = w
	m.height = h
}

func (m *InstancesModel) helpKeys() string {
	if m.singleSelect {
		return "↑↓ navigate | ←→ pages | enter select | s sort | / search | esc back | q quit"
	}
	return "↑↓ navigate | ←→ pages | space select | ctrl+a all | enter SSH | s sort | / search | r refresh | esc back | q quit"
}

func (m InstancesModel) instTotalPages() int {
	if len(m.filtered) == 0 {
		return 1
	}
	return (len(m.filtered) + instancesPerPage - 1) / instancesPerPage
}

func (m InstancesModel) instPageStart() int { return m.page * instancesPerPage }

func (m InstancesModel) instPageEnd() int {
	end := m.instPageStart() + instancesPerPage
	if end > len(m.filtered) {
		end = len(m.filtered)
	}
	return end
}

func (m *InstancesModel) asgColWidth() int {
	w := m.width - colFixedTotal - 2
	if w < 10 {
		return 10
	}
	return w
}

func (m InstancesModel) Init() tea.Cmd {
	return nil
}

func (m InstancesModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width = msg.Width
		m.height = msg.Height
		return m, nil

	case tea.KeyMsg:
		m.statusMsg = ""

		switch m.mode {
		case instModeSearching:
			return m.updateSearching(msg)
		case instModeSortSelect:
			return m.updateSortSelect(msg)
		default:
			return m.updateNormal(msg)
		}
	}

	return m, nil
}

func (m InstancesModel) updateSearching(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "esc":
		var currentID string
		if m.cursor < len(m.filtered) {
			currentID = m.filtered[m.cursor].InstanceID
		}
		m.mode = instModeNormal
		m.searchInput.Blur()
		m.searchInput.SetValue("")
		m.applyFilter()
		m.restoreCursorByID(currentID)
		return m, nil
	case "enter":
		m.mode = instModeNormal
		m.searchInput.Blur()
		return m, nil
	case " ":
		if !m.singleSelect && len(m.filtered) > 0 {
			id := m.filtered[m.cursor].InstanceID
			m.selected[id] = !m.selected[id]
			if !m.selected[id] {
				delete(m.selected, id)
			}
		}
		return m, nil
	case "ctrl+a":
		if !m.singleSelect {
			m.toggleSelectAll()
		}
		return m, nil
	case "up":
		if m.cursor > 0 {
			m.cursor--
			m.page = m.cursor / instancesPerPage
		}
		return m, nil
	case "down":
		if m.cursor < len(m.filtered)-1 {
			m.cursor++
			m.page = m.cursor / instancesPerPage
		}
		return m, nil
	default:
		var cmd tea.Cmd
		m.searchInput, cmd = m.searchInput.Update(msg)
		m.applyFilter()
		return m, cmd
	}
}

func (m InstancesModel) updateSortSelect(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "esc":
		m.mode = instModeNormal
		return m, nil
	case "/":
		m.mode = instModeSearching
		m.searchInput.Focus()
		return m, textinput.Blink
	case "left", "h":
		if m.sortCursor > 0 {
			m.sortCursor--
		}
	case "right", "l":
		if m.sortCursor < len(instSortColumns)-1 {
			m.sortCursor++
		}
	case "enter":
		chosen := instSortColumns[m.sortCursor].field
		if chosen == m.sortField {
			m.sortAsc = !m.sortAsc
		} else {
			m.sortField = chosen
			m.sortAsc = true
		}
		m.sortAndPreserveCursor()
		m.mode = instModeNormal
		return m, nil
	}
	return m, nil
}

func (m InstancesModel) updateNormal(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "q":
		return m, tea.Quit
	case "esc":
		return m, func() tea.Msg { return GoBackMsg{} }
	case "/":
		m.mode = instModeSearching
		m.searchInput.Focus()
		return m, textinput.Blink
	case "s":
		m.mode = instModeSortSelect
		// Position cursor on active column.
		m.sortCursor = 0
		for i, sc := range instSortColumns {
			if sc.field == m.sortField {
				m.sortCursor = i
				break
			}
		}
		return m, nil
	case "up", "k":
		if m.cursor > 0 {
			m.cursor--
			m.page = m.cursor / instancesPerPage
		}
	case "down", "j":
		if m.cursor < len(m.filtered)-1 {
			m.cursor++
			m.page = m.cursor / instancesPerPage
		}
	case "left", "h", "pgup":
		if m.page > 0 {
			m.page--
			m.cursor = m.instPageStart()
		}
	case "right", "l", "pgdown":
		if m.page < m.instTotalPages()-1 {
			m.page++
			m.cursor = m.instPageStart()
		}
	case " ":
		if !m.singleSelect && len(m.filtered) > 0 {
			id := m.filtered[m.cursor].InstanceID
			m.selected[id] = !m.selected[id]
			if !m.selected[id] {
				delete(m.selected, id)
			}
		}
	case "ctrl+a":
		if !m.singleSelect {
			m.toggleSelectAll()
		}
	case "enter":
		return m.handleEnter()
	case "r":
		return m, func() tea.Msg { return RefreshInstancesMsg{} }
	}

	return m, nil
}

func (m InstancesModel) handleEnter() (tea.Model, tea.Cmd) {
	if m.singleSelect {
		if len(m.filtered) == 0 {
			m.statusMsg = "No instances available."
			return m, nil
		}
		inst := m.filtered[m.cursor]
		return m, func() tea.Msg {
			return InstanceChosenMsg{Instance: inst}
		}
	}

	count := m.selectedCount()
	if count == 0 {
		m.statusMsg = "No instances selected. Use space to select."
		return m, nil
	}
	if count > m.config.MaxPanes {
		m.statusMsg = fmt.Sprintf(
			"Maximum %d instances for SSH. You selected %d. Please narrow your selection.",
			m.config.MaxPanes, count,
		)
		return m, nil
	}

	selected := m.selectedInstances()
	return m, func() tea.Msg {
		return SSHRequestedMsg{Instances: selected}
	}
}

// ── Sort ───────────────────────────────────────────────────────────────────

func (m *InstancesModel) sortAndPreserveCursor() {
	var cursorID string
	if m.cursor < len(m.filtered) {
		cursorID = m.filtered[m.cursor].InstanceID
	}

	m.sortInstances()

	m.restoreCursorByID(cursorID)
}

func (m *InstancesModel) sortInstances() {
	if m.sortField == instSortNone {
		return
	}

	asc := m.sortAsc
	field := m.sortField

	slices.SortStableFunc(m.filtered, func(a, b awsClient.EC2Instance) int {
		var va, vb string
		switch field {
		case instSortName:
			va, vb = a.Name, b.Name
		case instSortID:
			va, vb = a.InstanceID, b.InstanceID
		case instSortIP:
			va, vb = a.IPAddress, b.IPAddress
		case instSortAZ:
			va, vb = a.AvailabilityZone, b.AvailabilityZone
		case instSortType:
			va, vb = a.InstanceType, b.InstanceType
		case instSortASG:
			va, vb = a.ASGName, b.ASGName
		}
		c := cmp.Compare(strings.ToLower(va), strings.ToLower(vb))
		if !asc {
			c = -c
		}
		return c
	})
}

func (m *InstancesModel) restoreCursorByID(id string) {
	if id == "" {
		return
	}
	for i, inst := range m.filtered {
		if inst.InstanceID == id {
			m.cursor = i
			m.page = i / instancesPerPage
			return
		}
	}
}

func (m *InstancesModel) instSortHeader(field instSortField, header string) string {
	if m.sortField == field {
		if m.sortAsc {
			return header + "▲"
		}
		return header + "▼"
	}
	return header
}

// ── Selection helpers ──────────────────────────────────────────────────────

func (m *InstancesModel) toggleSelectAll() {
	allSelected := true
	for _, inst := range m.filtered {
		if !m.selected[inst.InstanceID] {
			allSelected = false
			break
		}
	}

	if allSelected {
		for _, inst := range m.filtered {
			delete(m.selected, inst.InstanceID)
		}
	} else {
		for _, inst := range m.filtered {
			m.selected[inst.InstanceID] = true
		}
	}
}

func (m *InstancesModel) selectedCount() int {
	count := 0
	for _, v := range m.selected {
		if v {
			count++
		}
	}
	return count
}

func (m *InstancesModel) selectedInstances() []awsClient.EC2Instance {
	result := make([]awsClient.EC2Instance, 0, m.selectedCount())
	for _, inst := range m.instances {
		if m.selected[inst.InstanceID] {
			result = append(result, inst)
		}
	}
	return result
}

// ── Filter ─────────────────────────────────────────────────────────────────

func (m *InstancesModel) applyFilter() {
	query := strings.ToLower(m.searchInput.Value())
	if query == "" {
		m.filtered = make([]awsClient.EC2Instance, len(m.instances))
		copy(m.filtered, m.instances)
	} else {
		m.filtered = m.filtered[:0]
		for _, inst := range m.instances {
			if m.instanceMatches(inst, query) {
				m.filtered = append(m.filtered, inst)
			}
		}
	}
	m.sortInstances()
	m.cursor = 0
	m.page = 0
}

func (m *InstancesModel) instanceMatches(inst awsClient.EC2Instance, query string) bool {
	fields := []string{
		inst.Name, inst.InstanceID, inst.IPAddress,
		inst.AvailabilityZone, inst.InstanceType, inst.ASGName,
	}
	for _, f := range fields {
		if strings.Contains(strings.ToLower(f), query) {
			return true
		}
	}
	return false
}

// ── View ───────────────────────────────────────────────────────────────────

func (m InstancesModel) View() string {
	var b strings.Builder

	b.WriteString(titleStyle.Render(" EC2 Instances"))
	b.WriteString("\n")

	if len(m.instances) == 0 && len(m.errors) == 0 {
		b.WriteString(helpStyle.Render("  No instances found."))
		b.WriteString("\n\n")
		b.WriteString(helpStyle.Render("  Press Esc to go back"))
		return b.String()
	}

	// Sort selector.
	if m.mode == instModeSortSelect {
		b.WriteString("  " + activeItemStyle.Render("Sort by:") + " ")
		for i, sc := range instSortColumns {
			if i == m.sortCursor {
				b.WriteString(selectedStyle.Render("▸ " + sc.label))
			} else {
				b.WriteString(helpStyle.Render("  " + sc.label))
			}
			if i < len(instSortColumns)-1 {
				b.WriteString("  ")
			}
		}
		b.WriteString("\n")
		b.WriteString(helpStyle.Render("  ←→ select | enter confirm | esc cancel"))
		b.WriteString("\n")
	}

	// Search bar.
	if m.mode == instModeSearching {
		b.WriteString("  " + renderSearchBox(m.searchInput.View()))
		b.WriteString("\n\n")
	}

	if len(m.errors) > 0 {
		warning := fmt.Sprintf("  ⚠ %d region(s) had errors (results may be incomplete)", len(m.errors))
		b.WriteString(warningStyle.Render(warning))
		b.WriteString("\n")
	}

	if m.statusMsg != "" {
		b.WriteString(warningStyle.Render("  "+m.statusMsg) + "\n")
	}

	asgWidth := m.asgColWidth()

	// Header row with sort indicators.
	header := fmt.Sprintf("  %-*s %-*s %-*s %-*s %-*s %-*s %-*s",
		colWidthCheckbox, "",
		colWidthName, m.instSortHeader(instSortName, "Name"),
		colWidthInstanceID, m.instSortHeader(instSortID, "Instance ID"),
		colWidthIP, m.instSortHeader(instSortIP, "IP Address"),
		colWidthAZ, m.instSortHeader(instSortAZ, "AZ"),
		colWidthType, m.instSortHeader(instSortType, "Type"),
		asgWidth, m.instSortHeader(instSortASG, "ASG"),
	)
	b.WriteString(tableHeaderStyle.Render(header))
	b.WriteString("\n")

	// Separator.
	sepLen := colWidthCheckbox + colWidthName + colWidthInstanceID + colWidthIP + colWidthAZ + colWidthType + asgWidth + 6
	if sepLen > m.width-2 && m.width > 4 {
		sepLen = m.width - 2
	}
	sepStyle := lipgloss.NewStyle().Foreground(catSurface2)
	b.WriteString(sepStyle.Render("  " + strings.Repeat("─", sepLen)))
	b.WriteString("\n")

	// Data rows (paginated).
	start := m.instPageStart()
	end := m.instPageEnd()

	for i := start; i < end; i++ {
		inst := m.filtered[i]

		var checkbox string
		if m.singleSelect {
			if i == m.cursor {
				checkbox = radioSelected
			} else {
				checkbox = radioUnselected
			}
		} else {
			checkbox = checkboxUnchecked
			if m.selected[inst.InstanceID] {
				checkbox = checkboxChecked
			}
		}

		name := truncate(inst.Name, colWidthName)
		iid := truncate(inst.InstanceID, colWidthInstanceID)
		ip := truncate(inst.IPAddress, colWidthIP)
		az := truncate(inst.AvailabilityZone, colWidthAZ)
		itype := truncate(inst.InstanceType, colWidthType)
		asg := truncate(inst.ASGName, asgWidth)

		prefix := "  "
		if i == m.cursor {
			prefix = activeItemStyle.Render("▸ ")
		}

		row := fmt.Sprintf("%s %-*s %-*s %-*s %-*s %-*s %-*s",
			checkbox,
			colWidthName, name,
			colWidthInstanceID, iid,
			colWidthIP, ip,
			colWidthAZ, az,
			colWidthType, itype,
			asgWidth, asg,
		)

		if i == m.cursor && m.selected[inst.InstanceID] {
			b.WriteString(prefix + cursorSelectedStyle.Render(row))
		} else if i == m.cursor {
			b.WriteString(prefix + cursorStyle.Render(row))
		} else if m.selected[inst.InstanceID] {
			b.WriteString("  " + selectedStyle.Render(row))
		} else if i%2 == 0 {
			b.WriteString("  " + tableRowEven.Render(row))
		} else {
			b.WriteString("  " + tableRowOdd.Render(row))
		}
		b.WriteString("\n")
	}

	if len(m.filtered) == 0 {
		b.WriteString(helpStyle.Render("  No matching instances."))
		b.WriteString("\n")
	}

	// Pagination + status.
	b.WriteString("\n")
	b.WriteString(m.instRenderPagination())

	return b.String()
}

// instRenderPagination renders dot-style page indicator with stats.
func (m InstancesModel) instRenderPagination() string {
	age := time.Since(m.fetchedAt).Truncate(time.Second)
	total := m.instTotalPages()

	sortInfo := ""
	if m.sortField != instSortNone {
		dir := "asc"
		if !m.sortAsc {
			dir = "desc"
		}
		for _, sc := range instSortColumns {
			if sc.field == m.sortField {
				sortInfo = fmt.Sprintf(" | sorted by %s %s", sc.label, dir)
				break
			}
		}
	}

	var dots strings.Builder
	if total > 1 {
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
		dots.WriteString("  ")
	}

	selectedInfo := ""
	if !m.singleSelect {
		selectedInfo = fmt.Sprintf("%d selected | ", m.selectedCount())
	}

	stats := fmt.Sprintf("  %s%spage %d/%d | %d total%s | fetched %s ago",
		dots.String(), selectedInfo, m.page+1, total, len(m.instances), sortInfo, age,
	)
	return statusBarStyle.Render(stats)
}

// truncate shortens s to maxLen characters, appending an ellipsis if needed.
func truncate(s string, maxLen int) string {
	if maxLen <= 0 {
		return ""
	}
	if len(s) <= maxLen {
		return s
	}
	if maxLen <= 3 {
		return s[:maxLen]
	}
	return s[:maxLen-3] + "..."
}
