package tui

import (
	"context"
	"errors"

	"github.com/charmbracelet/bubbles/spinner"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	awsClient "github.pie.apple.com/nchillalemohan/cloudpilot/internal/aws"
)

// Secrets Manager message types.
type (
	SecretDataLoadedMsg struct {
		Secrets []awsClient.SecretEntry
		Errors  []error
	}
	SecretRevealMsg struct {
		Name   string
		Region string
	}
	SecretValueRevealedMsg struct {
		Name  string
		Value string
		Err   error
	}
	RefreshSecretMsg struct{}
)

// SecretsManagerController owns the Secrets Manager browsing flow.
type SecretsManagerController struct {
	pool    *awsClient.ClientPool
	regions []string

	state   smCtrlState
	spinner spinner.Model
	viewer  SecretsManagerModel
	done    bool

	width, height int
}

type smCtrlState int

const (
	smCtrlLoading smCtrlState = iota
	smCtrlViewing
)

func NewSecretsManagerController(pool *awsClient.ClientPool, regions []string) *SecretsManagerController {
	s := spinner.New()
	s.Spinner = spinner.Dot
	s.Style = lipgloss.NewStyle().Foreground(spinnerColor)

	return &SecretsManagerController{
		pool:    pool,
		regions: regions,
		state:   smCtrlLoading,
		spinner: s,
	}
}

func (c *SecretsManagerController) Init() tea.Cmd {
	return tea.Batch(c.spinner.Tick, c.fetchSecrets())
}

func (c *SecretsManagerController) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		c.width = msg.Width
		c.height = msg.Height
		c.viewer.SetSize(msg.Width, msg.Height)
		return c, nil

	case SecretDataLoadedMsg:
		c.state = smCtrlViewing
		c.viewer = NewSecretsManagerModel(msg.Secrets, msg.Errors)
		c.viewer.SetSize(c.width, c.height)
		return c, nil

	case SecretRevealMsg:
		return c, c.fetchValue(msg)

	case SecretValueRevealedMsg:
		c.viewer.browser.SetRevealResult(msg.Name, msg.Value, msg.Err)
		return c, nil

	case RefreshSecretMsg:
		c.state = smCtrlLoading
		return c, tea.Batch(c.spinner.Tick, c.fetchSecrets())

	case GoBackMsg:
		c.viewer.browser.ClearRevealedValue()
		c.done = true
		return c, nil

	case spinner.TickMsg:
		if c.state == smCtrlLoading {
			var cmd tea.Cmd
			c.spinner, cmd = c.spinner.Update(msg)
			return c, cmd
		}
		return c, nil
	}

	if c.state == smCtrlViewing {
		_, cmd := c.viewer.Update(msg)
		return c, cmd
	}

	return c, nil
}

func (c *SecretsManagerController) View() string {
	switch c.state {
	case smCtrlLoading:
		return "\n  " + c.spinner.View() + " Fetching secrets...\n"
	case smCtrlViewing:
		return c.viewer.View()
	}
	return ""
}

func (c *SecretsManagerController) SetSize(w, h int) {
	c.width = w
	c.height = h
	c.viewer.SetSize(w, h)
}

func (c *SecretsManagerController) Done() bool { return c.done }
func (c *SecretsManagerController) Result() any { return nil }

func (c *SecretsManagerController) HelpKeys() string {
	if c.state == smCtrlLoading {
		return "ctrl+c quit"
	}
	if c.viewer.browser.IsDetailState() {
		return "↑↓ scroll | esc back"
	}
	return "↑↓ navigate | ←→ pages | v reveal value | s sort | / search | r refresh | esc back | q quit"
}

func (c *SecretsManagerController) fetchSecrets() tea.Cmd {
	pool := c.pool
	regions := c.regions
	return func() tea.Msg {
		if pool == nil {
			return SecretDataLoadedMsg{Errors: []error{errors.New("AWS client not initialized")}}
		}
		ctx := context.Background()
		secrets, errs := awsClient.FetchSecrets(ctx, pool, regions)
		return SecretDataLoadedMsg{Secrets: secrets, Errors: errs}
	}
}

func (c *SecretsManagerController) fetchValue(req SecretRevealMsg) tea.Cmd {
	pool := c.pool
	return func() tea.Msg {
		ctx := context.Background()
		result := awsClient.GetSecretValue(ctx, pool, req.Region, req.Name)
		return SecretValueRevealedMsg{Name: req.Name, Value: result.Value, Err: result.Err}
	}
}
