package tui

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/dustin/go-humanize"

	awsClient "github.pie.apple.com/nchillalemohan/cloudpilot/internal/aws"
)

// S3 contents navigation messages.
type (
	S3NavigateIntoMsg struct{ Prefix string }
	S3NavigateUpMsg   struct{}
	S3LoadMoreMsg     struct{}
)

// S3ContentsModel is a custom view for browsing objects inside an S3 bucket.
// It supports folder navigation via prefix stacking and paginated loading.
type S3ContentsModel struct {
	bucketName        string
	region            string
	prefixStack       []string
	currentPrefix     string
	objects           []awsClient.S3Object
	filtered          []awsClient.S3Object
	continuationToken *string
	cursor            int
	width, height     int
	searchInput       textinput.Model
	searching         bool
	pendingG          bool
}

// NewS3ContentsModel creates a contents browser for the given bucket and prefix.
func NewS3ContentsModel(bucketName, region, prefix string, result awsClient.S3ListResult) S3ContentsModel {
	ti := textinput.New()
	ti.Placeholder = "Search objects..."
	ti.CharLimit = 128

	filtered := make([]awsClient.S3Object, len(result.Objects))
	copy(filtered, result.Objects)

	m := S3ContentsModel{
		bucketName:        bucketName,
		region:            region,
		currentPrefix:     prefix,
		objects:           result.Objects,
		filtered:          filtered,
		continuationToken: result.ContinuationToken,
		searchInput:       ti,
	}
	return m
}

// AppendResults appends a new page of objects and updates the continuation token.
func (m *S3ContentsModel) AppendResults(result awsClient.S3ListResult) {
	m.objects = append(m.objects, result.Objects...)
	m.continuationToken = result.ContinuationToken
	m.applyFilter()
}

// NavigateInto pushes the current prefix onto the stack and sets the new prefix.
func (m *S3ContentsModel) NavigateInto(prefix string) {
	m.prefixStack = append(m.prefixStack, m.currentPrefix)
	m.currentPrefix = prefix
	m.cursor = 0
	m.objects = nil
	m.filtered = nil
	m.continuationToken = nil
	m.searching = false
	m.searchInput.SetValue("")
	m.searchInput.Blur()
}

// NavigateUp pops the prefix stack and returns the parent prefix.
func (m *S3ContentsModel) NavigateUp() string {
	if len(m.prefixStack) == 0 {
		return ""
	}
	n := len(m.prefixStack)
	parent := m.prefixStack[n-1]
	m.prefixStack = m.prefixStack[:n-1]
	m.currentPrefix = parent
	m.cursor = 0
	m.objects = nil
	m.filtered = nil
	m.continuationToken = nil
	m.searching = false
	m.searchInput.SetValue("")
	m.searchInput.Blur()
	return parent
}

// SetSize stores the terminal dimensions.
func (m *S3ContentsModel) SetSize(w, h int) {
	m.width = w
	m.height = h
}

// Update handles keyboard and mouse input for the contents view.
func (m S3ContentsModel) Update(msg tea.Msg) (S3ContentsModel, tea.Cmd) {
	if mouseMsg, ok := msg.(tea.MouseMsg); ok {
		totalRows := m.totalRows()
		switch mouseMsg.Type {
		case tea.MouseWheelUp:
			if m.cursor > 0 {
				m.cursor--
			}
		case tea.MouseWheelDown:
			if m.cursor < totalRows-1 {
				m.cursor++
			}
		}
		return m, nil
	}

	keyMsg, ok := msg.(tea.KeyMsg)
	if !ok {
		return m, nil
	}

	if m.searching {
		return m.updateSearching(keyMsg)
	}

	totalRows := m.totalRows()
	wasG := m.pendingG
	m.pendingG = false

	switch keyMsg.String() {
	case "g":
		if wasG {
			m.cursor = 0
		} else {
			m.pendingG = true
		}
	case "G":
		if totalRows > 0 {
			m.cursor = totalRows - 1
		}
	case "up", "k":
		if m.cursor > 0 {
			m.cursor--
		}
	case "down", "j":
		if m.cursor < totalRows-1 {
			m.cursor++
		}
	case "/":
		m.searching = true
		m.searchInput.Focus()
		return m, textinput.Blink
	case "enter":
		row := m.rowAtCursor()
		if row == nil {
			return m, nil
		}
		if row.isUpRow {
			return m, func() tea.Msg { return S3NavigateUpMsg{} }
		}
		if row.object != nil && row.object.IsPrefix {
			prefix := row.object.Key
			return m, func() tea.Msg { return S3NavigateIntoMsg{Prefix: prefix} }
		}
	case "backspace":
		if m.currentPrefix != "" {
			return m, func() tea.Msg { return S3NavigateUpMsg{} }
		}
	case "n":
		if m.continuationToken != nil {
			return m, func() tea.Msg { return S3LoadMoreMsg{} }
		}
	case "esc":
		return m, func() tea.Msg { return GoBackMsg{} }
	case "q":
		return m, tea.Quit
	}

	return m, nil
}

func (m S3ContentsModel) updateSearching(msg tea.KeyMsg) (S3ContentsModel, tea.Cmd) {
	switch msg.String() {
	case "esc":
		m.searching = false
		m.searchInput.Blur()
		m.searchInput.SetValue("")
		m.applyFilter()
		m.cursor = 0
		return m, nil
	case "enter":
		m.searching = false
		m.searchInput.Blur()
		return m, nil
	case "up":
		if m.cursor > 0 {
			m.cursor--
		}
		return m, nil
	case "down":
		if m.cursor < m.totalRows()-1 {
			m.cursor++
		}
		return m, nil
	default:
		var cmd tea.Cmd
		m.searchInput, cmd = m.searchInput.Update(msg)
		m.applyFilter()
		return m, cmd
	}
}

// View renders the contents table.
func (m S3ContentsModel) View() string {
	var b strings.Builder

	// Breadcrumb: bucketName / prefix / parts /
	breadcrumb := m.buildBreadcrumb()
	b.WriteString(titleStyle.Render("  " + breadcrumb))
	b.WriteString("\n")

	sepLen := m.width - 4
	if sepLen < 20 {
		sepLen = 20
	}
	sepStyle := lipgloss.NewStyle().Foreground(catSurface2)
	b.WriteString(sepStyle.Render("  " + strings.Repeat("-", sepLen)))
	b.WriteString("\n\n")

	// Search bar.
	if m.searching {
		b.WriteString("  " + renderSearchBox(m.searchInput.View()))
		b.WriteString("\n\n")
	}

	// Column widths.
	colName := 44
	colSize := 12
	colDate := 14
	colStorage := 12

	// Header.
	header := fmt.Sprintf("  %-*s %-*s %-*s %-*s",
		colName, "Name",
		colSize, "Size",
		colDate, "Modified",
		colStorage, "Storage",
	)
	b.WriteString(tableHeaderStyle.Render(header))
	b.WriteString("\n")

	hasUpRow := m.currentPrefix != "" && !m.searching
	rowIdx := 0

	// ".." row for navigating up.
	if hasUpRow {
		prefix := "  "
		row := fmt.Sprintf("%-*s %-*s %-*s %-*s",
			colName, "..",
			colSize, "",
			colDate, "",
			colStorage, "(up)",
		)
		if m.cursor == rowIdx {
			prefix = activeItemStyle.Render("▸ ")
			b.WriteString(prefix + cursorStyle.Render(row))
		} else {
			b.WriteString(prefix + helpStyle.Render(row))
		}
		b.WriteString("\n")
		rowIdx++
	}

	// Object rows.
	for i, obj := range m.filtered {
		prefix := "  "
		var name, size, modified, storage string

		if obj.IsPrefix {
			name = "DIR " + obj.DisplayName + "/"
			size = "-"
			modified = "-"
			storage = "-"
		} else {
			name = "    " + obj.DisplayName
			if obj.Size > 0 {
				size = humanize.Bytes(uint64(obj.Size))
			} else {
				size = "0 B"
			}
			if !obj.LastModified.IsZero() {
				modified = obj.LastModified.Format("2006-01-02")
			} else {
				modified = "-"
			}
			storage = obj.StorageClass
			if storage == "" {
				storage = "-"
			}
		}

		name = truncate(name, colName)

		row := fmt.Sprintf("%-*s %-*s %-*s %-*s",
			colName, name,
			colSize, size,
			colDate, modified,
			colStorage, storage,
		)

		currentRow := rowIdx + i
		if m.cursor == currentRow {
			prefix = activeItemStyle.Render("▸ ")
			b.WriteString(prefix + cursorStyle.Render(row))
		} else if obj.IsPrefix {
			b.WriteString(prefix + activeItemStyle.Render(row))
		} else if i%2 == 0 {
			b.WriteString(prefix + tableRowEven.Render(row))
		} else {
			b.WriteString(prefix + tableRowOdd.Render(row))
		}
		b.WriteString("\n")
	}

	if len(m.filtered) == 0 && !hasUpRow {
		b.WriteString(helpStyle.Render("  (empty)"))
		b.WriteString("\n")
	}

	// Footer.
	b.WriteString("\n")
	footer := fmt.Sprintf("  Showing %d objects", len(m.filtered))
	if m.continuationToken != nil {
		footer += " | [n] load more"
	}
	footer += " | esc back"
	b.WriteString(statusBarStyle.Render(footer))

	return b.String()
}

// helpKeys returns context-appropriate keybinding hints.
func (m S3ContentsModel) helpKeys() string {
	keys := "↑↓ navigate | enter open | / search | gg top | G bottom"
	if m.currentPrefix != "" {
		keys += " | backspace up"
	}
	if m.continuationToken != nil {
		keys += " | n load more"
	}
	keys += " | esc back | q quit"
	return keys
}

// ── Internal helpers ──────────────────────────────────────────────────────────

type contentsRow struct {
	isUpRow bool
	object  *awsClient.S3Object
}

func (m S3ContentsModel) totalRows() int {
	total := len(m.filtered)
	if m.currentPrefix != "" && !m.searching {
		total++
	}
	return total
}

func (m S3ContentsModel) rowAtCursor() *contentsRow {
	hasUpRow := m.currentPrefix != "" && !m.searching
	if hasUpRow && m.cursor == 0 {
		return &contentsRow{isUpRow: true}
	}
	objIdx := m.cursor
	if hasUpRow {
		objIdx--
	}
	if objIdx < 0 || objIdx >= len(m.filtered) {
		return nil
	}
	return &contentsRow{object: &m.filtered[objIdx]}
}

func (m S3ContentsModel) buildBreadcrumb() string {
	parts := []string{m.bucketName}
	if m.currentPrefix != "" {
		segments := strings.Split(strings.TrimSuffix(m.currentPrefix, "/"), "/")
		parts = append(parts, segments...)
	}

	var result strings.Builder
	for i, p := range parts {
		if i > 0 {
			result.WriteString(" / ")
		}
		result.WriteString(p)
	}
	if m.currentPrefix != "" {
		result.WriteString(" /")
	}
	return result.String()
}

func (m *S3ContentsModel) applyFilter() {
	query := strings.ToLower(m.searchInput.Value())
	if query == "" {
		m.filtered = make([]awsClient.S3Object, len(m.objects))
		copy(m.filtered, m.objects)
		m.cursor = 0
		return
	}
	m.filtered = make([]awsClient.S3Object, 0)
	for _, obj := range m.objects {
		if strings.Contains(strings.ToLower(obj.DisplayName), query) {
			m.filtered = append(m.filtered, obj)
		}
	}
	if m.cursor >= m.totalRows() {
		m.cursor = max(0, m.totalRows()-1)
	}
}
