package tui

import (
	tea "github.com/charmbracelet/bubbletea"

	awsClient "github.pie.apple.com/nchillalemohan/cloudpilot/internal/aws"
)

// SecretsManagerModel presents a searchable table of Secrets Manager secrets.
type SecretsManagerModel struct {
	browser tableBrowser
}

func NewSecretsManagerModel(secrets []awsClient.SecretEntry, errors []error) SecretsManagerModel {
	entries := make([]tableBrowserEntry, 0, len(secrets))
	for _, s := range secrets {
		rotation := "No"
		if s.RotationEnabled {
			rotation = "Yes"
		}
		lastRotated := "-"
		if s.LastRotatedDate != nil {
			lastRotated = s.LastRotatedDate.Format("2006-01-02")
		}

		entries = append(entries, tableBrowserEntry{
			Indicator:    "[SEC] ",
			Name:         s.Name,
			Columns:      []string{rotation, lastRotated},
			Region:       s.Region,
			LastModified: s.LastModified,
			RevealKey:    s.Name,
		})
	}

	cfg := tableBrowserConfig{
		Title: "Secrets Manager",
		ColumnDefs: []columnDef{
			{Header: "Rotation", Width: 8},
			{Header: "Rotated", Width: 11},
		},
		HelpKeys: "↑↓ navigate | v reveal value | s sort | / search | r refresh | esc back | q quit",
	}

	return SecretsManagerModel{
		browser: newTableBrowser(cfg, entries, errors),
	}
}

func (m *SecretsManagerModel) SetSize(w, h int) {
	m.browser.SetSize(w, h)
}

func (m *SecretsManagerModel) Init() tea.Cmd { return nil }

func (m *SecretsManagerModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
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
				return m, func() tea.Msg {
					return SecretRevealMsg{
						Name:   entry.Name,
						Region: entry.Region,
					}
				}
			}
		case tbActionRefresh:
			return m, func() tea.Msg { return RefreshSecretMsg{} }
		}
		return m, cmd
	}

	// Forward non-key messages (cursor blink, viewport scroll, etc.)
	cmd := m.browser.HandleMsg(msg)
	return m, cmd
}

func (m *SecretsManagerModel) View() string {
	return m.browser.View()
}
