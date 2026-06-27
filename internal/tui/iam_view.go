package tui

import (
	tea "github.com/charmbracelet/bubbletea"

	awsClient "github.pie.apple.com/nchillalemohan/cloudpilot/internal/aws"
)

// IAMRolesListModel presents a searchable table of IAM roles.
type IAMRolesListModel struct {
	browser tableBrowser
	roles   []awsClient.IAMRole
}

func NewIAMRolesListModel(roles []awsClient.IAMRole, errors []error) IAMRolesListModel {
	entries := make([]tableBrowserEntry, 0, len(roles))
	for _, r := range roles {
		region := r.LastUsedRegion
		if region == "" {
			region = "-"
		}

		desc := truncate(r.Description, 30)

		entries = append(entries, tableBrowserEntry{
			Indicator:    "      ",
			Name:         r.RoleName,
			Columns:      []string{desc},
			Region:       region,
			LastModified: r.CreateDate,
			RevealKey:    r.RoleName,
		})
	}

	cfg := tableBrowserConfig{
		Title: "IAM Roles",
		ColumnDefs: []columnDef{
			{Header: "Description", Width: 30},
		},
		HelpKeys: "↑↓ navigate | ←→ pages | s sort | / search | r refresh | esc back | q quit",
	}

	return IAMRolesListModel{
		browser: newTableBrowser(cfg, entries, errors),
		roles:   roles,
	}
}

func (m *IAMRolesListModel) SetSize(w, h int) {
	m.browser.SetSize(w, h)
}

func (m *IAMRolesListModel) Init() tea.Cmd { return nil }

func (m *IAMRolesListModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	if keyMsg, ok := msg.(tea.KeyMsg); ok {
		// Intercept enter/v before delegating to browser when in table state.
		if !m.browser.IsDetailState() {
			switch keyMsg.String() {
			case "enter":
				entry := m.browser.CurrentEntry()
				if entry != nil {
					role := m.findRole(entry.Name)
					if role != nil {
						return m, func() tea.Msg { return IAMRoleSelectMsg{Role: *role} }
					}
				}
				return m, nil
			}
		}

		action, cmd := m.browser.HandleKey(keyMsg)
		switch action {
		case tbActionBack:
			return m, func() tea.Msg { return GoBackMsg{} }
		case tbActionQuit:
			return m, tea.Quit
		case tbActionReveal:
			// Treat reveal (v key) same as enter — view role detail.
			entry := m.browser.CurrentEntry()
			if entry != nil {
				role := m.findRole(entry.Name)
				if role != nil {
					return m, func() tea.Msg { return IAMRoleSelectMsg{Role: *role} }
				}
			}
			return m, nil
		case tbActionRefresh:
			return m, func() tea.Msg { return RefreshIAMRolesMsg{} }
		}
		return m, cmd
	}

	// Forward non-key messages.
	cmd := m.browser.HandleMsg(msg)
	return m, cmd
}

func (m *IAMRolesListModel) View() string {
	return m.browser.View()
}

// findRole looks up the original IAMRole by name.
func (m *IAMRolesListModel) findRole(name string) *awsClient.IAMRole {
	for i := range m.roles {
		if m.roles[i].RoleName == name {
			return &m.roles[i]
		}
	}
	return nil
}
