package modal

import (
	"fmt"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

// AuthExpiredRetryMsg is emitted when the user presses R to retry.
// AppModel handles it by re-issuing the failed fetch.
type AuthExpiredRetryMsg struct{}

// AuthExpiredQuitMsg is emitted when the user presses Q to quit cloudpilot.
type AuthExpiredQuitMsg struct{}

// AuthExpiredModal blocks the UI when AWS credentials have expired and
// prompts the user to run `aws sso login --profile <profile>` then press R.
type AuthExpiredModal struct {
	Profile string
	done    bool
	quit    bool
}

func NewAuthExpired(profile string) *AuthExpiredModal {
	return &AuthExpiredModal{Profile: profile}
}

func (m *AuthExpiredModal) Update(msg tea.Msg) (Modal, tea.Cmd, bool) {
	k, ok := msg.(tea.KeyMsg)
	if !ok {
		return m, nil, false
	}
	switch strings.ToLower(k.String()) {
	case "r":
		m.done = true
		return m, func() tea.Msg { return AuthExpiredRetryMsg{} }, false
	case "q":
		m.done = true
		m.quit = true
		return m, func() tea.Msg { return AuthExpiredQuitMsg{} }, false
	}
	return m, nil, false
}

func (m *AuthExpiredModal) View() string {
	cmd := fmt.Sprintf("aws sso login --profile %s", m.Profile)
	body := fmt.Sprintf(
		"SSO Session Expired\n\nRun this in another terminal, then press R:\n\n    %s\n\n[R] retry    [Q] quit cloudpilot",
		cmd,
	)
	return lipgloss.NewStyle().
		Border(lipgloss.RoundedBorder()).
		Padding(1, 3).
		Render(body)
}

func (m *AuthExpiredModal) Done() bool { return m.done }
func (m *AuthExpiredModal) Quit() bool { return m.quit }
