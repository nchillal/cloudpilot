package tui

import (
	tea "github.com/charmbracelet/bubbletea"

	awsClient "github.pie.apple.com/nchillalemohan/cloudpilot/internal/aws"
)

// KMSKeysModel presents a searchable table of KMS keys.
type KMSKeysModel struct {
	browser tableBrowser
	keys    []awsClient.KMSKeyEntry
}

func NewKMSKeysModel(keys []awsClient.KMSKeyEntry, errors []error) KMSKeysModel {
	entries := make([]tableBrowserEntry, 0, len(keys))
	for _, k := range keys {
		indicator := "      "
		if k.KeyManager == "AWS" {
			indicator = "[AWS] "
		}

		name := k.Alias
		if name == "" {
			name = truncate(k.KeyID, tbColName)
		}

		entries = append(entries, tableBrowserEntry{
			Indicator:    indicator,
			Name:         name,
			Columns:      []string{k.KeyState, k.KeySpec, k.KeyUsage},
			Region:       k.Region,
			LastModified: k.CreationDate,
			RevealKey:    k.KeyID,
		})
	}

	cfg := tableBrowserConfig{
		Title: "KMS Keys",
		ColumnDefs: []columnDef{
			{Header: "State", Width: 16},
			{Header: "Spec", Width: 18},
			{Header: "Usage", Width: 16},
		},
		HelpKeys: "↑↓ navigate | v view detail | s sort | / search | r refresh | esc back | q quit",
	}

	return KMSKeysModel{
		browser: newTableBrowser(cfg, entries, errors),
		keys:    keys,
	}
}

func (m *KMSKeysModel) SetSize(w, h int) {
	m.browser.SetSize(w, h)
}

func (m *KMSKeysModel) Init() tea.Cmd { return nil }

func (m *KMSKeysModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	if keyMsg, ok := msg.(tea.KeyMsg); ok {
		// Intercept enter key in table state to emit detail request (same as v).
		if keyMsg.String() == "enter" && m.browser.state == tbStateTable && m.browser.mode == tbModeNormal {
			entry := m.browser.CurrentEntry()
			if entry != nil {
				keyID := entry.RevealKey
				region := entry.Region
				return m, func() tea.Msg {
					return KMSKeyDetailRequestMsg{KeyID: keyID, Region: region}
				}
			}
		}

		action, cmd := m.browser.HandleKey(keyMsg)
		switch action {
		case tbActionBack:
			return m, func() tea.Msg { return GoBackMsg{} }
		case tbActionQuit:
			return m, tea.Quit
		case tbActionReveal:
			entry := m.browser.CurrentEntry()
			if entry != nil {
				keyID := entry.RevealKey
				region := entry.Region
				return m, func() tea.Msg {
					return KMSKeyDetailRequestMsg{KeyID: keyID, Region: region}
				}
			}
		case tbActionRefresh:
			return m, func() tea.Msg { return RefreshKMSMsg{} }
		}
		return m, cmd
	}

	// Forward non-key messages (cursor blink, viewport scroll, etc.)
	cmd := m.browser.HandleMsg(msg)
	return m, cmd
}

func (m *KMSKeysModel) View() string {
	return m.browser.View()
}
