package tui

import (
	tea "github.com/charmbracelet/bubbletea"

	awsClient "github.pie.apple.com/nchillalemohan/cloudpilot/internal/aws"
)

// ParamStoreModel presents a searchable table of SSM Parameter Store parameters.
type ParamStoreModel struct {
	browser tableBrowser
	params  []awsClient.ParamEntry // original data for reveal lookups
}

func NewParamStoreModel(params []awsClient.ParamEntry, errors []error) ParamStoreModel {
	entries := make([]tableBrowserEntry, 0, len(params))
	for _, p := range params {
		indicator := "      "
		if p.Type == "SecureString" {
			indicator = "[ENC] "
		}
		entries = append(entries, tableBrowserEntry{
			Indicator:    indicator,
			Name:         p.Name,
			Columns:      []string{p.Type},
			Region:       p.Region,
			LastModified: p.LastModified,
			RevealKey:    p.Name,
		})
	}

	cfg := tableBrowserConfig{
		Title: "Parameter Store",
		ColumnDefs: []columnDef{
			{Header: "Type", Width: 14},
		},
		HelpKeys: "↑↓ navigate | v reveal value | s sort | / search | r refresh | esc back | q quit",
	}

	return ParamStoreModel{
		browser: newTableBrowser(cfg, entries, errors),
		params:  params,
	}
}

func (m *ParamStoreModel) SetSize(w, h int) {
	m.browser.SetSize(w, h)
}

func (m *ParamStoreModel) Init() tea.Cmd { return nil }

func (m *ParamStoreModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	if keyMsg, ok := msg.(tea.KeyMsg); ok {
		action, cmd := m.browser.HandleKey(keyMsg)
		switch action {
		case tbActionBack:
			return m, func() tea.Msg { return GoBackMsg{} }
		case tbActionQuit:
			return m, tea.Quit
		case tbActionReveal:
			entry := m.browser.CurrentEntry()
			if entry != nil {
				// Find the original param to check if SecureString.
				isSecure := false
				for _, p := range m.params {
					if p.Name == entry.Name && p.Region == entry.Region {
						isSecure = p.Type == "SecureString"
						break
					}
				}
				return m, func() tea.Msg {
					return ParamRevealMsg{
						Name:           entry.Name,
						Region:         entry.Region,
						IsSecureString: isSecure,
					}
				}
			}
		case tbActionRefresh:
			return m, func() tea.Msg { return RefreshParamMsg{} }
		}
		return m, cmd
	}

	// Forward non-key messages (cursor blink, viewport scroll, etc.)
	cmd := m.browser.HandleMsg(msg)
	return m, cmd
}

func (m *ParamStoreModel) View() string {
	return m.browser.View()
}
