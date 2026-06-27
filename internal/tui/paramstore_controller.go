package tui

import (
	"context"
	"errors"

	"github.com/charmbracelet/bubbles/spinner"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	awsClient "github.pie.apple.com/nchillalemohan/cloudpilot/internal/aws"
	"github.pie.apple.com/nchillalemohan/cloudpilot/internal/config"
)

// Parameter Store message types.
type (
	ParamDataLoadedMsg struct {
		Params []awsClient.ParamEntry
		Errors []error
	}
	ParamRevealMsg struct {
		Name           string
		Region         string
		IsSecureString bool
	}
	ParamValueRevealedMsg struct {
		Name  string
		Value string
		Err   error
	}
	RefreshParamMsg struct{}
)

// ParamStoreController owns the SSM Parameter Store browsing flow.
type ParamStoreController struct {
	pool    *awsClient.ClientPool
	regions []string
	config  *config.Config

	state   paramCtrlState
	spinner spinner.Model
	viewer  ParamStoreModel
	done    bool

	width, height int
}

type paramCtrlState int

const (
	paramCtrlLoading paramCtrlState = iota
	paramCtrlViewing
)

func NewParamStoreController(pool *awsClient.ClientPool, regions []string, cfg *config.Config) *ParamStoreController {
	s := spinner.New()
	s.Spinner = spinner.Dot
	s.Style = lipgloss.NewStyle().Foreground(spinnerColor)

	return &ParamStoreController{
		pool:    pool,
		regions: regions,
		config:  cfg,
		state:   paramCtrlLoading,
		spinner: s,
	}
}

func (c *ParamStoreController) Init() tea.Cmd {
	return tea.Batch(c.spinner.Tick, c.fetchParams())
}

func (c *ParamStoreController) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		c.width = msg.Width
		c.height = msg.Height
		c.viewer.SetSize(msg.Width, msg.Height)
		return c, nil

	case ParamDataLoadedMsg:
		c.state = paramCtrlViewing
		c.viewer = NewParamStoreModel(msg.Params, msg.Errors)
		c.viewer.SetSize(c.width, c.height)
		return c, nil

	case ParamRevealMsg:
		return c, c.fetchValue(msg)

	case ParamValueRevealedMsg:
		c.viewer.browser.SetRevealResult(msg.Name, msg.Value, msg.Err)
		return c, nil

	case RefreshParamMsg:
		c.state = paramCtrlLoading
		return c, tea.Batch(c.spinner.Tick, c.fetchParams())

	case GoBackMsg:
		c.viewer.browser.ClearRevealedValue()
		c.done = true
		return c, nil

	case spinner.TickMsg:
		if c.state == paramCtrlLoading {
			var cmd tea.Cmd
			c.spinner, cmd = c.spinner.Update(msg)
			return c, cmd
		}
		return c, nil
	}

	if c.state == paramCtrlViewing {
		_, cmd := c.viewer.Update(msg)
		return c, cmd
	}

	return c, nil
}

func (c *ParamStoreController) View() string {
	switch c.state {
	case paramCtrlLoading:
		return "\n  " + c.spinner.View() + " Fetching parameters...\n"
	case paramCtrlViewing:
		return c.viewer.View()
	}
	return ""
}

func (c *ParamStoreController) SetSize(w, h int) {
	c.width = w
	c.height = h
	c.viewer.SetSize(w, h)
}

func (c *ParamStoreController) Done() bool { return c.done }
func (c *ParamStoreController) Result() any { return nil }

func (c *ParamStoreController) HelpKeys() string {
	if c.state == paramCtrlLoading {
		return "ctrl+c quit"
	}
	if c.viewer.browser.IsDetailState() {
		return "↑↓ scroll | esc back"
	}
	return "↑↓ navigate | ←→ pages | v reveal value | s sort | / search | r refresh | esc back | q quit"
}

func (c *ParamStoreController) fetchParams() tea.Cmd {
	pool := c.pool
	regions := c.regions
	prefixes := c.config.ParamStore.PathPrefixes
	return func() tea.Msg {
		if pool == nil {
			return ParamDataLoadedMsg{Errors: []error{errors.New("AWS client not initialized")}}
		}
		ctx := context.Background()
		params, errs := awsClient.FetchParameters(ctx, pool, regions, prefixes)
		return ParamDataLoadedMsg{Params: params, Errors: errs}
	}
}

func (c *ParamStoreController) fetchValue(req ParamRevealMsg) tea.Cmd {
	pool := c.pool
	return func() tea.Msg {
		ctx := context.Background()
		result := awsClient.GetParameterValue(ctx, pool, req.Region, req.Name, req.IsSecureString)
		return ParamValueRevealedMsg{Name: req.Name, Value: result.Value, Err: result.Err}
	}
}
