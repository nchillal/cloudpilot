package tui

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/textinput"
	"github.com/charmbracelet/bubbles/viewport"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

// tableBrowserEntry is a row in a tableBrowser.
type tableBrowserEntry struct {
	Indicator    string    // e.g., "[ENC] ", "[SEC] ", or "      "
	Name         string
	Columns      []string  // additional columns rendered after Name
	Region       string
	LastModified time.Time

	// Opaque data for the reveal callback.
	RevealKey string
}

// tableBrowserConfig parameterizes a tableBrowser.
type tableBrowserConfig struct {
	Title      string
	ColumnDefs []columnDef
	HelpKeys   string
}

type columnDef struct {
	Header string
	Width  int
}

// tableBrowserState tracks whether the user is browsing or viewing a detail.
type tableBrowserState int

const (
	tbStateTable  tableBrowserState = iota
	tbStateDetail
)

// tbInputMode tracks the active input mode for the table view.
type tbInputMode int

const (
	tbModeNormal     tbInputMode = iota
	tbModeSearching
	tbModeSortSelect
)

const (
	tbColIndicator = 6
	tbColName      = 40
	tbColModified  = 20
	tbHeaderLines  = 5
	tbPerPage      = 20
)

// tbSortState tracks the active sort column and direction.
type tbSortState struct {
	columnIndex int  // -1 = no sort; 0 = Name; 1..N = Columns[0..N-1]; N+1 = LastModified; N+2 = Region
	ascending   bool
}

// tableBrowser provides shared search, sort, cursor/scroll, and detail-pane
// logic for table-based browsing views.
type tableBrowser struct {
	cfg      tableBrowserConfig
	state    tableBrowserState
	mode     tbInputMode
	entries  []tableBrowserEntry
	filtered []tableBrowserEntry
	cursor   int
	page     int

	searchInput textinput.Model
	sort        tbSortState

	// Sort selector state.
	sortColumns []string // human-readable column names for the selector
	sortCursor  int      // cursor within the sort selector

	errors    []error
	fetchedAt time.Time
	statusMsg string

	// Detail pane.
	revealedName  string
	revealedValue string
	revealErr     error
	detailVP      viewport.Model
	detailReady   bool
	revealing     bool

	width, height int
	pendingG      bool
}

func newTableBrowser(cfg tableBrowserConfig, entries []tableBrowserEntry, errors []error) tableBrowser {
	ti := textinput.New()
	ti.Placeholder = "Search..."
	ti.CharLimit = 128

	filtered := make([]tableBrowserEntry, len(entries))
	copy(filtered, entries)

	// Build sortable column names: Name, [custom columns...], Last Modified, Region.
	sortCols := []string{"Name"}
	for _, col := range cfg.ColumnDefs {
		sortCols = append(sortCols, col.Header)
	}
	sortCols = append(sortCols, "Last Modified", "Region")

	return tableBrowser{
		cfg:         cfg,
		state:       tbStateTable,
		mode:        tbModeNormal,
		entries:     entries,
		filtered:    filtered,
		searchInput: ti,
		sort:        tbSortState{columnIndex: -1, ascending: true},
		sortColumns: sortCols,
		errors:      errors,
		fetchedAt:   time.Now(),
	}
}

func (tb *tableBrowser) SetSize(w, h int) {
	tb.width = w
	tb.height = h
}

func (tb *tableBrowser) tbTotalPages() int {
	if len(tb.filtered) == 0 {
		return 1
	}
	return (len(tb.filtered) + tbPerPage - 1) / tbPerPage
}

func (tb *tableBrowser) tbPageStart() int { return tb.page * tbPerPage }

func (tb *tableBrowser) tbPageEnd() int {
	end := tb.tbPageStart() + tbPerPage
	if end > len(tb.filtered) {
		end = len(tb.filtered)
	}
	return end
}

func (tb *tableBrowser) ClearRevealedValue() {
	tb.revealedValue = ""
	tb.revealedName = ""
	tb.revealErr = nil
}

func (tb *tableBrowser) SetRevealResult(name, value string, err error) {
	tb.revealing = false
	tb.revealedName = name
	tb.revealedValue = value
	tb.revealErr = err
	tb.state = tbStateDetail
	tb.detailVP = viewport.New(tb.width, max(tb.height-6, 4))
	tb.detailVP.SetContent(tb.renderDetailContent())
	tb.detailReady = true
}

func (tb *tableBrowser) CurrentEntry() *tableBrowserEntry {
	if len(tb.filtered) == 0 || tb.cursor >= len(tb.filtered) {
		return nil
	}
	e := tb.filtered[tb.cursor]
	return &e
}

func (tb *tableBrowser) IsDetailState() bool {
	return tb.state == tbStateDetail
}

// HandleMsg processes non-key messages (blink, viewport scroll, window resize).
// Must be called from the view model's Update for any msg that isn't tea.KeyMsg.
func (tb *tableBrowser) HandleMsg(msg tea.Msg) tea.Cmd {
	if mouseMsg, ok := msg.(tea.MouseMsg); ok {
		switch mouseMsg.Type {
		case tea.MouseWheelUp:
			if tb.state == tbStateDetail && tb.detailReady {
				var cmd tea.Cmd
				tb.detailVP, cmd = tb.detailVP.Update(msg)
				return cmd
			}
			if tb.cursor > 0 {
				tb.cursor--
				tb.page = tb.cursor / tbPerPage
			}
		case tea.MouseWheelDown:
			if tb.state == tbStateDetail && tb.detailReady {
				var cmd tea.Cmd
				tb.detailVP, cmd = tb.detailVP.Update(msg)
				return cmd
			}
			if tb.cursor < len(tb.filtered)-1 {
				tb.cursor++
				tb.page = tb.cursor / tbPerPage
			}
		}
		return nil
	}
	if tb.state == tbStateDetail && tb.detailReady {
		var cmd tea.Cmd
		tb.detailVP, cmd = tb.detailVP.Update(msg)
		return cmd
	}
	if tb.mode == tbModeSearching {
		var cmd tea.Cmd
		tb.searchInput, cmd = tb.searchInput.Update(msg)
		return cmd
	}
	return nil
}

// ── Key handling ───────────────────────────────────────────────────────────

type tbAction int

const (
	tbActionNone    tbAction = iota
	tbActionReveal
	tbActionRefresh
	tbActionBack
	tbActionQuit
)

func (tb *tableBrowser) HandleKey(msg tea.KeyMsg) (tbAction, tea.Cmd) {
	if tb.state == tbStateDetail {
		return tb.handleDetailKey(msg)
	}
	switch tb.mode {
	case tbModeSearching:
		return tb.handleSearchingKey(msg)
	case tbModeSortSelect:
		return tb.handleSortSelectKey(msg)
	default:
		return tb.handleNormalKey(msg)
	}
}

func (tb *tableBrowser) handleDetailKey(msg tea.KeyMsg) (tbAction, tea.Cmd) {
	switch msg.String() {
	case "esc", "q":
		tb.ClearRevealedValue()
		tb.state = tbStateTable
		return tbActionNone, nil
	}
	if tb.detailReady {
		var cmd tea.Cmd
		tb.detailVP, cmd = tb.detailVP.Update(msg)
		return tbActionNone, cmd
	}
	return tbActionNone, nil
}

func (tb *tableBrowser) handleSearchingKey(msg tea.KeyMsg) (tbAction, tea.Cmd) {
	switch msg.String() {
	case "esc":
		var currentName string
		if tb.cursor < len(tb.filtered) {
			currentName = tb.filtered[tb.cursor].Name
		}
		tb.mode = tbModeNormal
		tb.searchInput.Blur()
		tb.searchInput.SetValue("")
		tb.applyFilter()
		tb.restoreCursorByName(currentName)
		return tbActionNone, nil
	case "enter":
		tb.mode = tbModeNormal
		tb.searchInput.Blur()
		return tbActionNone, nil
	case "up":
		if tb.cursor > 0 {
			tb.cursor--
			tb.page = tb.cursor / tbPerPage
		}
		return tbActionNone, nil
	case "down":
		if tb.cursor < len(tb.filtered)-1 {
			tb.cursor++
			tb.page = tb.cursor / tbPerPage
		}
		return tbActionNone, nil
	default:
		var cmd tea.Cmd
		tb.searchInput, cmd = tb.searchInput.Update(msg)
		tb.applyFilter()
		return tbActionNone, cmd
	}
}

func (tb *tableBrowser) handleSortSelectKey(msg tea.KeyMsg) (tbAction, tea.Cmd) {
	switch msg.String() {
	case "esc":
		tb.mode = tbModeNormal
		return tbActionNone, nil
	case "/":
		// Cancel sort select, enter search.
		tb.mode = tbModeSearching
		tb.searchInput.Focus()
		return tbActionNone, textinput.Blink
	case "left", "h":
		if tb.sortCursor > 0 {
			tb.sortCursor--
		}
	case "right", "l":
		if tb.sortCursor < len(tb.sortColumns)-1 {
			tb.sortCursor++
		}
	case "enter":
		tb.applySortSelection()
		tb.mode = tbModeNormal
		return tbActionNone, nil
	}
	return tbActionNone, nil
}

func (tb *tableBrowser) handleNormalKey(msg tea.KeyMsg) (tbAction, tea.Cmd) {
	tb.statusMsg = ""
	wasG := tb.pendingG
	tb.pendingG = false

	switch msg.String() {
	case "q":
		return tbActionQuit, nil
	case "esc":
		return tbActionBack, nil
	case "/":
		tb.mode = tbModeSearching
		tb.searchInput.Focus()
		return tbActionNone, textinput.Blink
	case "s":
		tb.mode = tbModeSortSelect
		if tb.sort.columnIndex >= 0 {
			tb.sortCursor = tb.sort.columnIndex
		} else {
			tb.sortCursor = 0
		}
		return tbActionNone, nil
	case "g":
		if wasG {
			tb.cursor = 0
			tb.page = 0
		} else {
			tb.pendingG = true
		}
	case "G":
		if len(tb.filtered) > 0 {
			tb.cursor = len(tb.filtered) - 1
			tb.page = tb.cursor / tbPerPage
		}
	case "up", "k":
		if tb.cursor > 0 {
			tb.cursor--
			tb.page = tb.cursor / tbPerPage
		}
	case "down", "j":
		if tb.cursor < len(tb.filtered)-1 {
			tb.cursor++
			tb.page = tb.cursor / tbPerPage
		}
	case "left", "pgup":
		if tb.mode != tbModeSortSelect && tb.page > 0 {
			tb.page--
			tb.cursor = tb.tbPageStart()
		}
	case "right", "pgdown":
		if tb.mode != tbModeSortSelect && tb.page < tb.tbTotalPages()-1 {
			tb.page++
			tb.cursor = tb.tbPageStart()
		}
	case "v":
		if len(tb.filtered) > 0 && !tb.revealing {
			tb.revealing = true
			tb.statusMsg = "Fetching value..."
			return tbActionReveal, nil
		}
	case "r":
		return tbActionRefresh, nil
	}
	return tbActionNone, nil
}

// ── Sort ───────────────────────────────────────────────────────────────────

func (tb *tableBrowser) applySortSelection() {
	colIdx := tb.sortCursor
	if colIdx == tb.sort.columnIndex {
		// Toggle direction.
		tb.sort.ascending = !tb.sort.ascending
	} else {
		tb.sort.columnIndex = colIdx
		tb.sort.ascending = true
	}
	tb.sortAndPreserveCursor()
}

func (tb *tableBrowser) sortAndPreserveCursor() {
	// Snapshot cursor identity.
	var cursorName, cursorRegion string
	if tb.cursor < len(tb.filtered) {
		cursorName = tb.filtered[tb.cursor].Name
		cursorRegion = tb.filtered[tb.cursor].Region
	}

	tb.sortEntries()

	// Restore cursor.
	if cursorName != "" {
		for i, e := range tb.filtered {
			if e.Name == cursorName && e.Region == cursorRegion {
				tb.cursor = i
				tb.page = i / tbPerPage
				return
			}
		}
	}
}

func (tb *tableBrowser) sortEntries() {
	if tb.sort.columnIndex < 0 {
		return
	}

	numCustom := len(tb.cfg.ColumnDefs)
	colIdx := tb.sort.columnIndex
	asc := tb.sort.ascending

	slices.SortStableFunc(tb.filtered, func(a, b tableBrowserEntry) int {
		var va, vb string

		switch {
		case colIdx == 0:
			// Name
			va, vb = a.Name, b.Name
		case colIdx >= 1 && colIdx <= numCustom:
			// Custom column.
			ci := colIdx - 1
			if ci < len(a.Columns) {
				va = a.Columns[ci]
			}
			if ci < len(b.Columns) {
				vb = b.Columns[ci]
			}
		case colIdx == numCustom+1:
			// Last Modified — compare as time.
			c := a.LastModified.Compare(b.LastModified)
			if !asc {
				c = -c
			}
			return c
		case colIdx == numCustom+2:
			// Region.
			va, vb = a.Region, b.Region
		}

		c := cmp.Compare(strings.ToLower(va), strings.ToLower(vb))
		if !asc {
			c = -c
		}
		return c
	})
}

// sortColumnHeader returns the header string with sort indicator if active.
func (tb *tableBrowser) sortColumnHeader(headerIdx int, header string) string {
	if tb.sort.columnIndex == headerIdx {
		if tb.sort.ascending {
			return header + "▲"
		}
		return header + "▼"
	}
	return header
}

// ── Filter ─────────────────────────────────────────────────────────────────

func (tb *tableBrowser) applyFilter() {
	query := strings.ToLower(tb.searchInput.Value())
	if query == "" {
		tb.filtered = make([]tableBrowserEntry, len(tb.entries))
		copy(tb.filtered, tb.entries)
	} else {
		tb.filtered = tb.filtered[:0]
		for _, e := range tb.entries {
			if tb.entryMatches(e, query) {
				tb.filtered = append(tb.filtered, e)
			}
		}
	}
	// Re-apply sort to the filtered list.
	tb.sortEntries()
	tb.cursor = 0
	tb.page = 0
}

func (tb *tableBrowser) entryMatches(e tableBrowserEntry, query string) bool {
	if strings.Contains(strings.ToLower(e.Name), query) {
		return true
	}
	if strings.Contains(strings.ToLower(e.Region), query) {
		return true
	}
	for _, col := range e.Columns {
		if strings.Contains(strings.ToLower(col), query) {
			return true
		}
	}
	if fuzzyMatch(e.Name, query) {
		return true
	}
	if fuzzyMatch(e.Region, query) {
		return true
	}
	for _, col := range e.Columns {
		if fuzzyMatch(col, query) {
			return true
		}
	}
	return false
}

func (tb *tableBrowser) restoreCursorByName(name string) {
	if name == "" {
		return
	}
	for i, e := range tb.filtered {
		if e.Name == name {
			tb.cursor = i
			tb.page = i / tbPerPage
			return
		}
	}
}

func (tb *tableBrowser) regionColWidth() int {
	fixedTotal := tbColIndicator + tbColName + tbColModified
	for _, col := range tb.cfg.ColumnDefs {
		fixedTotal += col.Width
	}
	w := tb.width - fixedTotal - 2
	if w < 14 {
		return 14
	}
	return w
}

// ── View ───────────────────────────────────────────────────────────────────

func (tb *tableBrowser) View() string {
	if tb.state == tbStateDetail {
		return tb.viewDetail()
	}
	return tb.viewTable()
}

func (tb *tableBrowser) viewTable() string {
	var b strings.Builder

	b.WriteString(titleStyle.Render(" " + tb.cfg.Title))
	b.WriteString("\n")

	if len(tb.entries) == 0 && len(tb.errors) == 0 {
		b.WriteString(helpStyle.Render("  No entries found."))
		b.WriteString("\n\n")
		b.WriteString(helpStyle.Render("  Press Esc to go back"))
		return b.String()
	}

	// Sort selector (inline).
	if tb.mode == tbModeSortSelect {
		b.WriteString("  " + activeItemStyle.Render("Sort by:") + " ")
		for i, col := range tb.sortColumns {
			if i == tb.sortCursor {
				b.WriteString(selectedStyle.Render("▸ " + col))
			} else {
				b.WriteString(helpStyle.Render("  " + col))
			}
			if i < len(tb.sortColumns)-1 {
				b.WriteString("  ")
			}
		}
		b.WriteString("\n")
		b.WriteString(helpStyle.Render("  ←→ select | enter confirm | esc cancel"))
		b.WriteString("\n")
	}

	// Search bar.
	if tb.mode == tbModeSearching {
		b.WriteString("  " + renderSearchBox(tb.searchInput.View()))
		b.WriteString("\n\n")
	}

	if len(tb.errors) > 0 {
		warning := fmt.Sprintf("  ⚠ %d region(s) had errors (results may be incomplete)", len(tb.errors))
		b.WriteString(warningStyle.Render(warning))
		b.WriteString("\n")
	}

	if tb.statusMsg != "" {
		b.WriteString(helpStyle.Render("  "+tb.statusMsg) + "\n")
	}

	regionWidth := tb.regionColWidth()

	// Header row with sort indicators.
	nameHeader := tb.sortColumnHeader(0, "Name")
	header := fmt.Sprintf("  %-*s %-*s", tbColIndicator, "", tbColName, nameHeader)
	for i, col := range tb.cfg.ColumnDefs {
		colHeader := tb.sortColumnHeader(i+1, col.Header)
		header += fmt.Sprintf(" %-*s", col.Width, colHeader)
	}
	numCustom := len(tb.cfg.ColumnDefs)
	modHeader := tb.sortColumnHeader(numCustom+1, "Last Modified")
	regionHeader := tb.sortColumnHeader(numCustom+2, "Region")
	header += fmt.Sprintf(" %-*s %-*s", tbColModified, modHeader, regionWidth, regionHeader)
	b.WriteString(tableHeaderStyle.Render(header))
	b.WriteString("\n")

	// Separator.
	sepLen := tbColIndicator + tbColName + tbColModified + regionWidth + 6
	for _, col := range tb.cfg.ColumnDefs {
		sepLen += col.Width + 1
	}
	if sepLen > tb.width-2 && tb.width > 4 {
		sepLen = tb.width - 2
	}
	sepStyle := lipgloss.NewStyle().Foreground(catSurface2)
	b.WriteString(sepStyle.Render("  " + strings.Repeat("─", sepLen)))
	b.WriteString("\n")

	// Data rows (paginated).
	start := tb.tbPageStart()
	end := tb.tbPageEnd()

	for i := start; i < end; i++ {
		entry := tb.filtered[i]

		modified := entry.LastModified.Format("2006-01-02 15:04")
		if entry.LastModified.IsZero() {
			modified = "-"
		}

		name := truncate(entry.Name, tbColName)
		region := truncate(entry.Region, regionWidth)

		prefix := "  "
		if i == tb.cursor {
			prefix = activeItemStyle.Render("▸ ")
		}

		row := entry.Indicator + fmt.Sprintf("%-*s", tbColName, name)
		for ci, col := range tb.cfg.ColumnDefs {
			val := ""
			if ci < len(entry.Columns) {
				val = truncate(entry.Columns[ci], col.Width)
			}
			row += fmt.Sprintf(" %-*s", col.Width, val)
		}
		row += fmt.Sprintf(" %-*s %-*s", tbColModified, modified, regionWidth, region)

		if i == tb.cursor {
			b.WriteString(prefix + cursorStyle.Render(row))
		} else if strings.TrimSpace(entry.Indicator) != "" {
			b.WriteString("  " + warningStyle.Render(row))
		} else if i%2 == 0 {
			b.WriteString("  " + tableRowEven.Render(row))
		} else {
			b.WriteString("  " + tableRowOdd.Render(row))
		}
		b.WriteString("\n")
	}

	if len(tb.filtered) == 0 {
		b.WriteString(helpStyle.Render("  No matching entries."))
		b.WriteString("\n")
	}

	// Pagination + status.
	b.WriteString("\n")

	age := time.Since(tb.fetchedAt).Truncate(time.Second)
	total := tb.tbTotalPages()

	sortInfo := ""
	if tb.sort.columnIndex >= 0 && tb.sort.columnIndex < len(tb.sortColumns) {
		dir := "asc"
		if !tb.sort.ascending {
			dir = "desc"
		}
		sortInfo = fmt.Sprintf(" | sorted by %s %s", tb.sortColumns[tb.sort.columnIndex], dir)
	}

	var dots strings.Builder
	if total > 1 {
		if total > 10 {
			dots.WriteString(activeItemStyle.Render(fmt.Sprintf("[%d/%d]", tb.page+1, total)))
			dots.WriteString("  ")
		} else {
			for i := 0; i < total; i++ {
				if i == tb.page {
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
	}

	stats := fmt.Sprintf("  %spage %d/%d | %d total%s | fetched %s ago",
		dots.String(), tb.page+1, total, len(tb.entries), sortInfo, age,
	)
	b.WriteString(statusBarStyle.Render(stats))

	return b.String()
}

func (tb *tableBrowser) viewDetail() string {
	var b strings.Builder

	b.WriteString(titleStyle.Render(" " + tb.cfg.Title + " — Value"))
	b.WriteString("\n")
	b.WriteString(activeItemStyle.Render("  " + tb.revealedName))
	b.WriteString("\n")
	b.WriteString(warningStyle.Render("  ⚠ Value visible in terminal scrollback"))
	b.WriteString("\n\n")

	if tb.detailReady {
		b.WriteString(tb.detailVP.View())
	}

	b.WriteString("\n")
	b.WriteString(helpStyle.Render("  ↑↓ scroll | esc back"))

	return b.String()
}

func (tb *tableBrowser) renderDetailContent() string {
	if tb.revealErr != nil {
		return errorStyle.Render(fmt.Sprintf("  Error: %v", tb.revealErr))
	}
	if tb.revealedValue == "" {
		return helpStyle.Render("  (empty value)")
	}

	var b strings.Builder
	for _, line := range strings.Split(tb.revealedValue, "\n") {
		b.WriteString("  " + line + "\n")
	}
	return b.String()
}
