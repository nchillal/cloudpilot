package tui

import (
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

// MainMenuModel presents the top-level menu with navigation choices.
type MainMenuModel struct {
	choices  []string
	labels   []string
	cursor   int
	selected string
	pendingG bool
}

// NewMainMenuModel creates a MainMenuModel with the default menu items.
// If secretsManagerEnabled is false, the Secrets Manager item is hidden.
func NewMainMenuModel(secretsManagerEnabled ...bool) MainMenuModel {
	smEnabled := true
	if len(secretsManagerEnabled) > 0 {
		smEnabled = secretsManagerEnabled[0]
	}

	choices := []string{"ec2", "subnets", "paramstore"}
	labels := []string{
		"EC2 Instances      --  Search, select, and SSH with broadcast",
		"Subnet Viewer      --  Browse VPCs and subnets across regions",
		"Param Store        --  Browse SSM Parameter Store parameters",
	}

	if smEnabled {
		choices = append(choices, "secretsmanager")
		labels = append(labels, "Secrets Manager    --  Browse Secrets Manager secrets")
	}

	choices = append(choices, "ebsstorage")
	labels = append(labels, "EBS Storage        --  Provision, discover, and manage EBS volumes")

	choices = append(choices, "iamroles")
	labels = append(labels, "IAM Roles          --  Browse IAM roles and their policies")

	choices = append(choices, "s3")
	labels = append(labels, "S3 Buckets         --  Browse S3 buckets, details, and contents")

	choices = append(choices, "kms")
	labels = append(labels, "KMS Keys           --  Browse KMS encryption keys and policies")

	return MainMenuModel{
		choices: choices,
		labels:  labels,
	}
}

// Init is a no-op; the main menu requires no async initialization.
func (m MainMenuModel) Init() tea.Cmd {
	return nil
}

// Update handles navigation and selection input.
func (m MainMenuModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.KeyMsg:
		wasG := m.pendingG
		m.pendingG = false

		switch msg.String() {
		case "q", "ctrl+c":
			return m, tea.Quit
		case "g":
			if wasG {
				m.cursor = 0
			} else {
				m.pendingG = true
			}
		case "G":
			m.cursor = len(m.choices) - 1
		case "up", "k":
			if m.cursor > 0 {
				m.cursor--
			}
		case "down", "j":
			if m.cursor < len(m.choices)-1 {
				m.cursor++
			}
		case "enter":
			m.selected = m.choices[m.cursor]
			return m, func() tea.Msg {
				return MainMenuSelectedMsg(m.selected)
			}
		}
	}
	return m, nil
}

// View renders the main menu with ASCII art banner and cursor indicator.
func (m MainMenuModel) View() string {
	var b strings.Builder

	// ASCII art banner with Catppuccin gradient.
	banner := `
 ██████╗██╗      ██████╗ ██╗   ██╗██████╗ ██████╗ ██╗██╗      ██████╗ ████████╗
██╔════╝██║     ██╔═══██╗██║   ██║██╔══██╗██╔══██╗██║██║     ██╔═══██╗╚══██╔══╝
██║     ██║     ██║   ██║██║   ██║██║  ██║██████╔╝██║██║     ██║   ██║   ██║
██║     ██║     ██║   ██║██║   ██║██║  ██║██╔═══╝ ██║██║     ██║   ██║   ██║
╚██████╗███████╗╚██████╔╝╚██████╔╝██████╔╝██║     ██║███████╗╚██████╔╝   ██║
 ╚═════╝╚══════╝ ╚═════╝  ╚═════╝ ╚═════╝ ╚═╝     ╚═╝╚══════╝ ╚═════╝   ╚═╝
`
	lines := strings.Split(strings.TrimRight(banner, "\n"), "\n")
	colors := []lipgloss.Color{catMauve, catBlue, catSky, catTeal, catGreen, catMauve}
	for i, line := range lines {
		if strings.TrimSpace(line) == "" {
			continue
		}
		color := colors[i%len(colors)]
		b.WriteString(lipgloss.NewStyle().Foreground(color).Bold(true).Render(line))
		b.WriteString("\n")
	}
	b.WriteString("\n")

	for i, label := range m.labels {
		if i == m.cursor {
			b.WriteString("  " + activeItemStyle.Render("▸ "+label))
		} else {
			b.WriteString("    " + inactiveItemStyle.Render(label))
		}
		b.WriteString("\n")
	}

	return b.String()
}
