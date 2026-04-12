package tui

import (
	"context"
	"errors"

	"github.com/charmbracelet/bubbles/spinner"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	awsClient "github.com/nchillal/cloudpilot/internal/aws"
	"github.com/nchillal/cloudpilot/internal/config"
)

// EC2Controller owns the EC2 instance discovery and selection flow,
// including loading state, search, multi-select, and SSH request.
type EC2Controller struct {
	pool    *awsClient.ClientPool
	regions []string
	config  *config.Config

	state   ec2CtrlState
	spinner spinner.Model

	instances InstancesModel

	// done is set when the user navigates back.
	done bool

	// sshInstances holds the selection when the user confirms SSH.
	sshInstances []awsClient.EC2Instance

	width, height int
}

type ec2CtrlState int

const (
	ec2StateLoading   ec2CtrlState = iota
	ec2StateInstances
)

// NewEC2Controller creates an EC2Controller that immediately starts
// fetching instances.
func NewEC2Controller(pool *awsClient.ClientPool, regions []string, cfg *config.Config) *EC2Controller {
	s := spinner.New()
	s.Spinner = spinner.Dot
	s.Style = lipgloss.NewStyle().Foreground(spinnerColor)

	return &EC2Controller{
		pool:    pool,
		regions: regions,
		config:  cfg,
		state:   ec2StateLoading,
		spinner: s,
	}
}

func (c *EC2Controller) Init() tea.Cmd {
	return tea.Batch(c.spinner.Tick, c.fetchInstances())
}

func (c *EC2Controller) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		c.width = msg.Width
		c.height = msg.Height
		c.instances.SetSize(msg.Width, msg.Height)
		return c, nil

	case InstancesLoadedMsg:
		c.state = ec2StateInstances
		c.instances = NewInstancesModel(msg.Instances, msg.Errors, c.config)
		c.instances.SetSize(c.width, c.height)
		return c, nil

	case RefreshInstancesMsg:
		c.state = ec2StateLoading
		return c, tea.Batch(c.spinner.Tick, c.fetchInstances())

	case SSHRequestedMsg:
		c.sshInstances = msg.Instances
		c.done = true
		return c, tea.Quit

	case GoBackMsg:
		if c.state == ec2StateInstances {
			c.done = true
			return c, nil
		}
		return c, nil

	case spinner.TickMsg:
		if c.state == ec2StateLoading {
			var cmd tea.Cmd
			c.spinner, cmd = c.spinner.Update(msg)
			return c, cmd
		}
		return c, nil
	}

	// Dispatch to instances model when in that state.
	if c.state == ec2StateInstances {
		im, cmd := c.instances.Update(msg)
		if v, ok := im.(InstancesModel); ok {
			c.instances = v
		}
		return c, cmd
	}

	return c, nil
}

func (c *EC2Controller) View() string {
	switch c.state {
	case ec2StateLoading:
		return "\n  " + c.spinner.View() + " Fetching EC2 instances...\n"
	case ec2StateInstances:
		return c.instances.View()
	}
	return ""
}

func (c *EC2Controller) SetSize(w, h int) {
	c.width = w
	c.height = h
	c.instances.SetSize(w, h)
}

func (c *EC2Controller) Done() bool {
	return c.done
}

func (c *EC2Controller) Result() any {
	return c.sshInstances
}

func (c *EC2Controller) HelpKeys() string {
	if c.state == ec2StateLoading {
		return "ctrl+c quit"
	}
	if c.instances.singleSelect {
		return "↑↓ navigate | ←→ pages | enter select | s sort | / search | r refresh | esc back | q quit"
	}
	return "↑↓ navigate | ←→ pages | space select | ctrl+a all | enter SSH | s sort | / search | r refresh | esc back | q quit"
}

func (c *EC2Controller) fetchInstances() tea.Cmd {
	pool := c.pool
	regions := c.regions
	return func() tea.Msg {
		if pool == nil {
			return InstancesLoadedMsg{Errors: []error{errors.New("AWS client not initialized — go back and select a profile")}}
		}
		ctx := context.Background()
		instances, errs := awsClient.FetchInstances(ctx, pool, regions)
		return InstancesLoadedMsg{Instances: instances, Errors: errs}
	}
}
