package tui

import (
	tea "github.com/charmbracelet/bubbletea"

	awsClient "github.pie.apple.com/nchillalemohan/cloudpilot/internal/aws"
)

// S3BucketSelectMsg is emitted when the user selects a bucket from the list.
type S3BucketSelectMsg struct {
	Bucket awsClient.S3Bucket
}

// S3BucketListModel wraps a tableBrowser to display S3 buckets.
type S3BucketListModel struct {
	browser tableBrowser
	buckets []awsClient.S3Bucket
}

// NewS3BucketListModel creates a new bucket list view from the fetched buckets.
func NewS3BucketListModel(buckets []awsClient.S3Bucket, errors []error) S3BucketListModel {
	entries := make([]tableBrowserEntry, 0, len(buckets))
	for _, b := range buckets {
		indicator := "      "
		if b.IsPublic {
			indicator = "[PUB] "
		}
		entries = append(entries, tableBrowserEntry{
			Indicator:    indicator,
			Name:         b.Name,
			Columns:      []string{b.Region},
			Region:       b.Region,
			LastModified: b.CreationDate,
			RevealKey:    b.Name,
		})
	}

	cfg := tableBrowserConfig{
		Title: "S3 Buckets",
		ColumnDefs: []columnDef{
			{Header: "Region", Width: 16},
		},
		HelpKeys: "enter select | s sort | / search | r refresh | esc back | q quit",
	}

	return S3BucketListModel{
		browser: newTableBrowser(cfg, entries, errors),
		buckets: buckets,
	}
}

func (m *S3BucketListModel) SetSize(w, h int) {
	m.browser.SetSize(w, h)
}

func (m *S3BucketListModel) Init() tea.Cmd { return nil }

func (m *S3BucketListModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	if keyMsg, ok := msg.(tea.KeyMsg); ok {
		action, cmd := m.browser.HandleKey(keyMsg)
		switch action {
		case tbActionBack:
			return m, func() tea.Msg { return GoBackMsg{} }
		case tbActionQuit:
			return m, tea.Quit
		case tbActionReveal:
			// Treat reveal (v) the same as enter — select the bucket.
			entry := m.browser.CurrentEntry()
			if entry != nil {
				bucket := m.findBucket(entry.Name, entry.Region)
				if bucket != nil {
					b := *bucket
					return m, func() tea.Msg { return S3BucketSelectMsg{Bucket: b} }
				}
			}
		case tbActionRefresh:
			return m, func() tea.Msg { return RefreshS3Msg{} }
		}

		// Intercept enter key for bucket selection.
		if keyMsg.String() == "enter" {
			entry := m.browser.CurrentEntry()
			if entry != nil {
				bucket := m.findBucket(entry.Name, entry.Region)
				if bucket != nil {
					b := *bucket
					return m, func() tea.Msg { return S3BucketSelectMsg{Bucket: b} }
				}
			}
		}

		return m, cmd
	}

	// Forward non-key messages.
	cmd := m.browser.HandleMsg(msg)
	return m, cmd
}

func (m *S3BucketListModel) View() string {
	return m.browser.View()
}

// findBucket locates the original S3Bucket by name and region.
func (m *S3BucketListModel) findBucket(name, region string) *awsClient.S3Bucket {
	for _, b := range m.buckets {
		if b.Name == name && b.Region == region {
			return &b
		}
	}
	return nil
}
