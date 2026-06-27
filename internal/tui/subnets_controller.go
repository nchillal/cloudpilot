package tui

import (
	"context"
	"errors"

	"github.com/charmbracelet/bubbles/spinner"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	awsClient "github.pie.apple.com/nchillalemohan/cloudpilot/internal/aws"
)

// SubnetsController owns the VPC/subnet browsing flow.
type SubnetsController struct {
	pool    *awsClient.ClientPool
	regions []string

	state   subnetsCtrlState
	spinner spinner.Model

	subnets SubnetsModel
	done    bool

	width, height int
}

type subnetsCtrlState int

const (
	subnetsStateLoading subnetsCtrlState = iota
	subnetsStateView
)

func NewSubnetsController(pool *awsClient.ClientPool, regions []string) *SubnetsController {
	s := spinner.New()
	s.Spinner = spinner.Dot
	s.Style = lipgloss.NewStyle().Foreground(spinnerColor)

	return &SubnetsController{
		pool:    pool,
		regions: regions,
		state:   subnetsStateLoading,
		spinner: s,
	}
}

func (c *SubnetsController) Init() tea.Cmd {
	return tea.Batch(c.spinner.Tick, c.fetchSubnets())
}

func (c *SubnetsController) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		c.width = msg.Width
		c.height = msg.Height
		c.subnets.SetSize(msg.Width, msg.Height)
		return c, nil

	case SubnetsLoadedMsg:
		if msg.Err != nil {
			// On error, mark done so parent navigates back.
			c.done = true
			return c, func() tea.Msg { return ErrorMsg{Err: msg.Err} }
		}
		c.state = subnetsStateView
		c.subnets = NewSubnetsModel(msg.Data)
		c.subnets.SetSize(c.width, c.height)
		return c, nil

	case GoBackMsg:
		c.done = true
		return c, nil

	case spinner.TickMsg:
		if c.state == subnetsStateLoading {
			var cmd tea.Cmd
			c.spinner, cmd = c.spinner.Update(msg)
			return c, cmd
		}
		return c, nil
	}

	if c.state == subnetsStateView {
		sm, cmd := c.subnets.Update(msg)
		if v, ok := sm.(SubnetsModel); ok {
			c.subnets = v
		}
		return c, cmd
	}

	return c, nil
}

func (c *SubnetsController) View() string {
	switch c.state {
	case subnetsStateLoading:
		return "\n  " + c.spinner.View() + " Scanning VPCs and subnets...\n"
	case subnetsStateView:
		return c.subnets.View()
	}
	return ""
}

func (c *SubnetsController) SetSize(w, h int) {
	c.width = w
	c.height = h
	c.subnets.SetSize(w, h)
}

func (c *SubnetsController) Done() bool { return c.done }
func (c *SubnetsController) Result() any { return nil }

func (c *SubnetsController) HelpKeys() string {
	if c.state == subnetsStateLoading {
		return "ctrl+c quit"
	}
	return "↑↓ scroll | esc back | q quit"
}

func (c *SubnetsController) fetchSubnets() tea.Cmd {
	pool := c.pool
	regions := c.regions
	return func() tea.Msg {
		if pool == nil {
			return SubnetsLoadedMsg{Err: errors.New("AWS client not initialized — go back and select a profile")}
		}
		ctx := context.Background()
		data, err := awsClient.FetchSubnets(ctx, pool, regions)
		return SubnetsLoadedMsg{Data: data, Err: err}
	}
}
