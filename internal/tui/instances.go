package tui

import (
	"cmp"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	awsClient "github.pie.apple.com/nchillalemohan/cloudpilot/internal/aws"
	"github.pie.apple.com/nchillalemohan/cloudpilot/internal/config"
)

// Column widths for the instance table.
const (
	colWidthName       = 25
	colWidthInstanceID = 22
	colWidthIP         = 16
	colWidthAZ         = 16
	colWidthType       = 14
	colWidthCheckbox   = 4
	colWidthLT         = 14 // Launch Template version column
	colFixedTotal      = colWidthCheckbox + colWidthName + colWidthInstanceID + colWidthIP + colWidthAZ + colWidthType
)

const headerLines = 5
const instancesPerPage = 20

// instInputMode tracks the active input mode.
type instInputMode int

const (
	instModeNormal instInputMode = iota
	instModeSearching
	instModeSortSelect
	instModeDetail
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
	instSortLT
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
	{"LT", instSortLT},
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

	// Launch template version info (populated async by Phase 2).
	templateInfo    map[string]awsClient.LaunchTemplateInfo  // keyed by template ID
	ltResolved      bool                                     // true once Phase 2 completes
	ltError         string                                   // persistent LT fetch error
	ltDetailCache   map[string]*awsClient.LaunchTemplateDetail // key: "templateID:version"
	ltDetailLoading bool
	ltDetailError   string
	showUserData    bool // toggled with 'u' in detail view
	detailScroll    int  // scroll offset for detail view

	instanceDetailCache   map[string]*awsClient.InstanceDetailInfo
	instanceDetailLoading bool
	instanceDetailError   string
	mountInfoLoading      bool
	pendingG              bool
}

func NewInstancesModel(instances []awsClient.EC2Instance, errors []error, cfg *config.Config) InstancesModel {
	ti := textinput.New()
	ti.Placeholder = "Search instances..."
	ti.CharLimit = 128

	filtered := make([]awsClient.EC2Instance, len(instances))
	copy(filtered, instances)

	return InstancesModel{
		instances:    instances,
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

// SetTemplateInfo sets the resolved launch template version info from
// Phase 2. This is the ONLY entry point for async template data — it
// does NOT mutate instances or filtered slices. Errors from the API
// are stored persistently (not cleared on keypress).
func (m *InstancesModel) SetTemplateInfo(info map[string]awsClient.LaunchTemplateInfo, errs []error) {
	m.templateInfo = info
	m.ltResolved = true
	if len(errs) > 0 {
		m.ltError = fmt.Sprintf("⚠ LT lookup failed: %v", errs[0])
	}
}

// SetLTDetail stores the fetched launch template detail in the cache.
func (m *InstancesModel) SetLTDetail(cacheKey string, detail *awsClient.LaunchTemplateDetail, err error) {
	m.ltDetailLoading = false
	if err != nil {
		m.ltDetailError = err.Error()
		return
	}
	if m.ltDetailCache == nil {
		m.ltDetailCache = make(map[string]*awsClient.LaunchTemplateDetail)
	}
	m.ltDetailCache[cacheKey] = detail
	m.ltDetailError = ""
}

// SetInstanceDetail stores the fetched instance detail in the cache.
func (m *InstancesModel) SetInstanceDetail(cacheKey string, detail *awsClient.InstanceDetailInfo, err error) {
	m.instanceDetailLoading = false
	if err != nil {
		m.instanceDetailError = err.Error()
		return
	}
	if m.instanceDetailCache == nil {
		m.instanceDetailCache = make(map[string]*awsClient.InstanceDetailInfo)
	}
	m.instanceDetailCache[cacheKey] = detail
	m.instanceDetailError = ""
}

// SetMountInfo merges SSM-derived mount info into the cached instance detail.
func (m *InstancesModel) SetMountInfo(instanceID string, mounts []awsClient.MountInfo, err error) {
	m.mountInfoLoading = false
	if err != nil {
		if m.instanceDetailCache != nil {
			if detail, ok := m.instanceDetailCache[instanceID]; ok && detail != nil {
				detail.MountInfoError = err.Error()
			}
		}
		return
	}
	if m.instanceDetailCache == nil {
		return
	}
	detail, ok := m.instanceDetailCache[instanceID]
	if !ok || detail == nil {
		return
	}
	mountMap := make(map[string]awsClient.MountInfo)
	serialMap := make(map[string]awsClient.MountInfo) // vol ID → mount info (NVMe)
	for _, mi := range mounts {
		mountMap[mi.DeviceName] = mi
		short := strings.TrimPrefix(mi.DeviceName, "/dev/")
		mountMap[short] = mi
		// Xen remapping: xvd* ↔ sd* (kernel remaps /dev/sdk → /dev/xvdk)
		if strings.HasPrefix(short, "xvd") {
			sdName := "sd" + strings.TrimPrefix(short, "xvd")
			mountMap["/dev/"+sdName] = mi
			mountMap[sdName] = mi
		} else if strings.HasPrefix(short, "sd") {
			xvdName := "xvd" + strings.TrimPrefix(short, "sd")
			mountMap["/dev/"+xvdName] = mi
			mountMap[xvdName] = mi
		}
		// NVMe serial contains volume ID without dash (e.g., "vol0abc123def")
		if mi.Serial != "" {
			normalized := strings.ReplaceAll(mi.Serial, "-", "")
			serialMap[normalized] = mi
		}
	}
	for i := range detail.Volumes {
		devName := detail.Volumes[i].DeviceName
		if mi, ok := mountMap[devName]; ok {
			detail.Volumes[i].MountPoint = mi.MountPoint
			detail.Volumes[i].FsUsage = mi.UsedPct
		} else {
			short := strings.TrimPrefix(devName, "/dev/")
			if mi, ok := mountMap[short]; ok {
				detail.Volumes[i].MountPoint = mi.MountPoint
				detail.Volumes[i].FsUsage = mi.UsedPct
			} else if detail.Volumes[i].VolumeID != "" {
				// NVMe fallback: match by volume ID in serial field
				volNorm := strings.ReplaceAll(detail.Volumes[i].VolumeID, "-", "")
				if mi, ok := serialMap[volNorm]; ok {
					detail.Volumes[i].MountPoint = mi.MountPoint
					detail.Volumes[i].FsUsage = mi.UsedPct
				}
			}
		}
	}
}

// fixedTotal returns the total fixed column width including the LT column.
func (m *InstancesModel) fixedTotal() int {
	return colFixedTotal + colWidthLT
}

func (m *InstancesModel) helpKeys() string {
	if m.singleSelect {
		return "↑↓ navigate | ←→ pages | enter select | s sort | / search | i detail | esc back | q quit"
	}
	return "↑↓ navigate | ←→ pages | space select | ctrl+a all | enter SSH | s sort | / search | i detail | r refresh | esc back | q quit"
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
	w := m.width - m.fixedTotal() - 2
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

	case tea.MouseMsg:
		switch msg.Type {
		case tea.MouseWheelUp:
			if m.mode == instModeDetail {
				if m.detailScroll > 0 {
					m.detailScroll--
				}
			} else if m.mode == instModeNormal {
				if m.cursor > 0 {
					m.cursor--
					m.page = m.cursor / instancesPerPage
				}
			}
		case tea.MouseWheelDown:
			if m.mode == instModeDetail {
				m.detailScroll++
			} else if m.mode == instModeNormal {
				if m.cursor < len(m.filtered)-1 {
					m.cursor++
					m.page = m.cursor / instancesPerPage
				}
			}
		}
		return m, nil

	case tea.KeyMsg:
		m.statusMsg = ""

		switch m.mode {
		case instModeSearching:
			return m.updateSearching(msg)
		case instModeSortSelect:
			return m.updateSortSelect(msg)
		case instModeDetail:
			switch msg.String() {
			case "u":
				m.showUserData = !m.showUserData
				m.detailScroll = 0
			case "up", "k":
				if m.detailScroll > 0 {
					m.detailScroll--
				}
			case "down", "j":
				m.detailScroll++
			case "pgup":
				m.detailScroll -= 10
				if m.detailScroll < 0 {
					m.detailScroll = 0
				}
			case "pgdown":
				m.detailScroll += 10
			case "esc", "i", "enter", "q":
				m.mode = instModeNormal
				m.showUserData = false
				m.detailScroll = 0
			}
			return m, nil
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
	wasG := m.pendingG
	m.pendingG = false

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
		m.sortCursor = 0
		for i, sc := range instSortColumns {
			if sc.field == m.sortField {
				m.sortCursor = i
				break
			}
		}
		return m, nil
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
			m.page = m.cursor / instancesPerPage
		}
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
	case "i":
		if len(m.filtered) > 0 {
			inst := m.filtered[m.cursor]
			m.mode = instModeDetail
			m.ltDetailError = ""
			m.instanceDetailError = ""
			m.detailScroll = 0
			m.showUserData = false

			var cmds []tea.Cmd

			if m.instanceDetailCache == nil || m.instanceDetailCache[inst.InstanceID] == nil {
				m.instanceDetailLoading = true
				m.mountInfoLoading = true
				cmds = append(cmds, func() tea.Msg {
					return FetchInstanceDetailMsg{
						InstanceID: inst.InstanceID,
						Region:     inst.Region,
					}
				})
			}

			if inst.LaunchTemplateID != "" {
				cacheKey := inst.LaunchTemplateID + ":" + inst.LaunchTemplateVersion
				if m.ltDetailCache == nil || m.ltDetailCache[cacheKey] == nil {
					m.ltDetailLoading = true
					cmds = append(cmds, func() tea.Msg {
						return FetchLTDetailMsg{
							TemplateID: inst.LaunchTemplateID,
							Version:    inst.LaunchTemplateVersion,
							Region:     inst.Region,
						}
					})
				}
			}

			if len(cmds) > 0 {
				return m, tea.Batch(cmds...)
			}
			return m, nil
		}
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

// ── Launch Template helpers ──────────────────────────────────────────────

// formatLTVersion renders the launch template version cell content.
// Reads from the side map at render time — no instance mutation.
func (m *InstancesModel) formatLTVersion(inst awsClient.EC2Instance) string {
	if inst.LaunchTemplateID == "" {
		return "-"
	}

	ver := "v" + inst.LaunchTemplateVersion

	if !m.ltResolved {
		return ver + " ..."
	}

	info, ok := m.templateInfo[inst.LaunchTemplateID]
	if !ok {
		return ver + " ?"
	}

	if info.Deleted {
		return ver + " [DEL]"
	}

	latest := strconv.FormatInt(info.LatestVersion, 10)
	if inst.LaunchTemplateVersion == latest {
		return ver
	}

	return ver + "/v" + latest + " !"
}

// isStale returns true if the instance's launch template version is
// behind the latest version.
func (m *InstancesModel) isStale(inst awsClient.EC2Instance) bool {
	if inst.LaunchTemplateID == "" || !m.ltResolved || m.templateInfo == nil {
		return false
	}
	info, ok := m.templateInfo[inst.LaunchTemplateID]
	if !ok || info.Deleted {
		return false
	}
	return inst.LaunchTemplateVersion != strconv.FormatInt(info.LatestVersion, 10)
}

// driftCount returns the number of filtered instances with stale launch
// template versions.
func (m *InstancesModel) driftCount() int {
	if !m.ltResolved || m.templateInfo == nil {
		return 0
	}
	count := 0
	for _, inst := range m.filtered {
		if m.isStale(inst) {
			count++
		}
	}
	return count
}

// hasAnyLaunchTemplate returns true if any instance has a launch template ID.
func (m *InstancesModel) hasAnyLaunchTemplate() bool {
	for _, inst := range m.instances {
		if inst.LaunchTemplateID != "" {
			return true
		}
	}
	return false
}

// ltTemplateName returns the template name for an instance from the side map.
func (m *InstancesModel) ltTemplateName(inst awsClient.EC2Instance) string {
	if m.templateInfo == nil || inst.LaunchTemplateID == "" {
		return ""
	}
	if info, ok := m.templateInfo[inst.LaunchTemplateID]; ok {
		return info.Name
	}
	return ""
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
		case instSortLT:
			// Sort by stale status first (drifted before current), then by template name.
			aStale := m.isStale(a)
			bStale := m.isStale(b)
			if aStale != bStale {
				c := 1
				if aStale {
					c = -1
				}
				if !asc {
					c = -c
				}
				return c
			}
			va, vb = m.ltTemplateName(a), m.ltTemplateName(b)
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
	// Include template name from side map if resolved.
	if m.ltResolved && m.templateInfo != nil {
		if info, ok := m.templateInfo[inst.LaunchTemplateID]; ok {
			fields = append(fields, info.Name)
		}
	}
	for _, f := range fields {
		if strings.Contains(strings.ToLower(f), query) {
			return true
		}
	}
	for _, f := range fields {
		if fuzzyMatch(f, query) {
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

	// Unified instance detail overlay (instance info + volumes + NICs + LT).
	if m.mode == instModeDetail && m.cursor < len(m.filtered) {
		inst := m.filtered[m.cursor]

		sep := "  ─────────────────────────────────────────────────────────────────────────────────"
		encStyle := lipgloss.NewStyle().Foreground(catYellow).Bold(true)

		section := func(title string) {
			b.WriteString("\n")
			b.WriteString(titleStyle.Render("  "+title) + "\n")
			b.WriteString(helpStyle.Render(sep) + "\n")
		}
		row := func(label, value string) {
			fmt.Fprintf(&b, "  %-24s %s\n", activeItemStyle.Render(label), value)
		}
		warnRow := func(label, value string) {
			fmt.Fprintf(&b, "  %-24s %s\n", activeItemStyle.Render(label), warningStyle.Render(value))
		}

		section("Instance Details")
		row("Instance:", inst.Name+" ("+inst.InstanceID+")")
		row("Type:", inst.InstanceType)
		row("AZ:", inst.AvailabilityZone)
		row("Private IP:", inst.IPAddress)

		instDetail, instCached := m.instanceDetailCache[inst.InstanceID]

		section("EBS Volumes")

		if m.instanceDetailLoading && !instCached {
			b.WriteString(helpStyle.Render("  Loading...") + "\n")
		} else if m.instanceDetailError != "" && !instCached {
			warnRow("Error:", m.instanceDetailError)
		} else if instCached && instDetail != nil {
			if len(instDetail.Volumes) == 0 {
				b.WriteString(helpStyle.Render("  (none)") + "\n")
			} else {
				volHeader := fmt.Sprintf("  %-14s %-22s %8s  %-6s %-10s  %-12s %-7s  %s",
					"Device", "Volume ID", "Size", "Type", "State", "Mount", "Used", "Perf")
				b.WriteString(tableHeaderStyle.Render(volHeader) + "\n")

				for _, v := range instDetail.Volumes {
					mount := v.MountPoint
					if mount == "" {
						mount = "-"
					}
					usage := v.FsUsage
					if usage == "" {
						usage = "-"
					}
					perf := ""
					if v.IOPS > 0 {
						perf = fmt.Sprintf("%d IOPS", v.IOPS)
					}
					if v.Throughput > 0 {
						if perf != "" {
							perf += " · "
						}
						perf += fmt.Sprintf("%d MB/s", v.Throughput)
					}
					if v.Encrypted {
						if perf != "" {
							perf += "  "
						}
						perf += encStyle.Render("⚿ enc")
					}
					line := fmt.Sprintf("  %-14s %-22s %4d GiB  %-6s %-10s  %-12s %-7s  %s",
						v.DeviceName, v.VolumeID, v.Size, v.VolumeType, v.AttachState,
						mount, usage, perf)
					b.WriteString(line + "\n")
				}

				if m.mountInfoLoading {
					b.WriteString(helpStyle.Render("  fetching mounts via SSM...") + "\n")
				}
			}
			if instDetail.MountInfoError != "" {
				warnRow("Mount info:", "unavailable: "+instDetail.MountInfoError)
			}
		}

		section("Network Interfaces")

		if m.instanceDetailLoading && !instCached {
			b.WriteString(helpStyle.Render("  Loading...") + "\n")
		} else if instCached && instDetail != nil {
			if len(instDetail.NetworkInterfaces) == 0 {
				b.WriteString(helpStyle.Render("  (none)") + "\n")
			} else {
				niHeader := fmt.Sprintf("  %-22s %-16s %-16s %-22s %s",
					"Interface ID", "Private IP", "Public IP", "Subnet", "Status")
				b.WriteString(tableHeaderStyle.Render(niHeader) + "\n")

				for _, ni := range instDetail.NetworkInterfaces {
					pub := ni.PublicIP
					if pub == "" {
						pub = "-"
					}
					line := fmt.Sprintf("  %-22s %-16s %-16s %-22s %s",
						ni.InterfaceID, ni.PrivateIP, pub, ni.SubnetID, ni.Status)
					b.WriteString(line + "\n")
					if len(ni.SecurityGroups) > 0 {
						fmt.Fprintf(&b, "    %-22s %s\n",
							helpStyle.Render("Security Groups:"),
							strings.Join(ni.SecurityGroups, ", "))
					}
					if ni.Description != "" {
						fmt.Fprintf(&b, "    %-22s %s\n",
							helpStyle.Render("Description:"), ni.Description)
					}
				}
			}
		}

		if inst.LaunchTemplateID != "" {
			section("Launch Template")

			row("Template ID:", inst.LaunchTemplateID)
			row("Launched Version:", "v"+inst.LaunchTemplateVersion)

			if m.ltResolved && m.templateInfo != nil {
				if info, ok := m.templateInfo[inst.LaunchTemplateID]; ok && !info.Deleted {
					row("Template Name:", info.Name)
					row("Latest Version:", "v"+strconv.FormatInt(info.LatestVersion, 10))
					if m.isStale(inst) {
						warnRow("Drift Status:", "DRIFTED — instance is behind latest")
					} else {
						fmt.Fprintf(&b, "  %-24s %s\n", activeItemStyle.Render("Drift Status:"), selectedStyle.Render("Current"))
					}
				}
			}

			cacheKey := inst.LaunchTemplateID + ":" + inst.LaunchTemplateVersion
			ltDetail, ltCached := m.ltDetailCache[cacheKey]

			if m.ltDetailLoading && !ltCached {
				b.WriteString(helpStyle.Render("  Loading template configuration...") + "\n")
			} else if m.ltDetailError != "" && !ltCached {
				warnRow("Config Error:", m.ltDetailError)
			} else if ltCached && ltDetail != nil {
				if ltDetail.ImageID != "" {
					row("AMI:", ltDetail.ImageID)
				}
				if ltDetail.InstanceType != "" {
					row("Instance Type:", ltDetail.InstanceType)
				}
				if ltDetail.KeyName != "" {
					row("Key Pair:", ltDetail.KeyName)
				}
				if ltDetail.IAMInstanceProfile != "" {
					row("IAM Profile:", ltDetail.IAMInstanceProfile)
				}
				row("EBS Optimized:", boolYesNo(ltDetail.EBSOptimized))
				row("Monitoring:", boolYesNo(ltDetail.Monitoring))
				row("IMDSv2 Required:", boolYesNo(ltDetail.MetadataV2Required))
				row("Termination Protect:", boolYesNo(ltDetail.TerminationProtection))

				if len(ltDetail.SecurityGroupIDs) > 0 {
					row("Security Groups:", strings.Join(ltDetail.SecurityGroupIDs, ", "))
				}
				if len(ltDetail.BlockDevices) > 0 {
					for i, bd := range ltDetail.BlockDevices {
						if i == 0 {
							row("Block Devices:", bd)
						} else {
							fmt.Fprintf(&b, "  %-24s %s\n", "", bd)
						}
					}
				}
				if len(ltDetail.NetworkInterfaces) > 0 {
					for i, ni := range ltDetail.NetworkInterfaces {
						if i == 0 {
							row("Network Interfaces:", ni)
						} else {
							fmt.Fprintf(&b, "  %-24s %s\n", "", ni)
						}
					}
				}
				if ltDetail.UserDataPresent {
					if m.showUserData {
						row("User Data:", "Press u to hide")
						b.WriteString("\n")
						for _, line := range strings.Split(ltDetail.UserData, "\n") {
							b.WriteString("    " + line + "\n")
						}
						b.WriteString("\n")
					} else {
						row("User Data:", "Present (press u to show)")
					}
				}
				if ltDetail.VersionDescription != "" {
					row("Version Description:", ltDetail.VersionDescription)
				}
				if ltDetail.CreatedBy != "" {
					row("Created By:", ltDetail.CreatedBy)
				}
				if ltDetail.CreateTime != "" {
					row("Created At:", ltDetail.CreateTime)
				}
			}
		}

		b.WriteString("\n")
		b.WriteString(helpStyle.Render(sep) + "\n")
		b.WriteString(helpStyle.Render("  u toggle user data  ·  ↑↓ scroll  ·  esc/i/enter close") + "\n")
		b.WriteString("\n")

		content := b.String()
		lines := strings.Split(content, "\n")
		viewHeight := m.height - 2
		if viewHeight < 5 {
			viewHeight = 5
		}
		maxScroll := len(lines) - viewHeight
		if maxScroll < 0 {
			maxScroll = 0
		}
		if m.detailScroll > maxScroll {
			m.detailScroll = maxScroll
		}
		end := m.detailScroll + viewHeight
		if end > len(lines) {
			end = len(lines)
		}
		return strings.Join(lines[m.detailScroll:end], "\n")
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

	if m.ltError != "" {
		b.WriteString(warningStyle.Render("  " + m.ltError))
		b.WriteString("\n")
	}

	if m.statusMsg != "" {
		b.WriteString(warningStyle.Render("  "+m.statusMsg) + "\n")
	}

	asgWidth := m.asgColWidth()

	// Header row with sort indicators.
	ltHeader := m.instSortHeader(instSortLT, "LT Version")
	if !m.ltResolved && m.hasAnyLaunchTemplate() {
		ltHeader = m.instSortHeader(instSortLT, "LT Ver...")
	}
	header := fmt.Sprintf("  %-*s %-*s %-*s %-*s %-*s %-*s %-*s %-*s",
		colWidthCheckbox, "",
		colWidthName, m.instSortHeader(instSortName, "Name"),
		colWidthInstanceID, m.instSortHeader(instSortID, "Instance ID"),
		colWidthIP, m.instSortHeader(instSortIP, "IP Address"),
		colWidthAZ, m.instSortHeader(instSortAZ, "AZ"),
		colWidthType, m.instSortHeader(instSortType, "Type"),
		colWidthLT, ltHeader,
		asgWidth, m.instSortHeader(instSortASG, "ASG"),
	)
	b.WriteString(tableHeaderStyle.Render(header))
	b.WriteString("\n")

	// Separator.
	sepLen := m.fixedTotal() + asgWidth + 7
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
		ltVer := truncate(m.formatLTVersion(inst), colWidthLT)
		asg := truncate(inst.ASGName, asgWidth)

		prefix := "  "
		if i == m.cursor {
			prefix = activeItemStyle.Render("▸ ")
		}

		row := fmt.Sprintf("%s %-*s %-*s %-*s %-*s %-*s %-*s %-*s",
			checkbox,
			colWidthName, name,
			colWidthInstanceID, iid,
			colWidthIP, ip,
			colWidthAZ, az,
			colWidthType, itype,
			colWidthLT, ltVer,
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
		if total > 10 {
			dots.WriteString(activeItemStyle.Render(fmt.Sprintf("[%d/%d]", m.page+1, total)))
			dots.WriteString("  ")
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
			dots.WriteString("  ")
		}
	}

	selectedInfo := ""
	if !m.singleSelect {
		selectedInfo = fmt.Sprintf("%d selected | ", m.selectedCount())
	}

	ltInfo := ""
	if dc := m.driftCount(); dc > 0 {
		ltInfo = fmt.Sprintf(" | %d drifted", dc)
	}

	stats := fmt.Sprintf("  %s%spage %d/%d | %d total%s%s | fetched %s ago",
		dots.String(), selectedInfo, m.page+1, total, len(m.instances), sortInfo, ltInfo, age,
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

func boolYesNo(b bool) string {
	if b {
		return "Yes"
	}
	return "No"
}
