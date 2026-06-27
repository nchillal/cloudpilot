package tui

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/charmbracelet/bubbles/spinner"
	"github.com/charmbracelet/bubbles/viewport"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	awsClient "github.pie.apple.com/nchillalemohan/cloudpilot/internal/aws"
	"github.pie.apple.com/nchillalemohan/cloudpilot/internal/config"
)

// KMS message types.
type (
	KMSKeysLoadedMsg struct {
		Keys   []awsClient.KMSKeyEntry
		Errors []error
	}
	KMSKeyDetailRequestMsg struct {
		KeyID  string
		Region string
	}
	KMSKeyDetailLoadedMsg struct {
		Detail *awsClient.KMSKeyDetail
		Err    error
	}
	RefreshKMSMsg struct{}
)

// KMSController owns the KMS Key browsing flow.
type KMSController struct {
	pool    *awsClient.ClientPool
	regions []string
	config  *config.Config

	state   kmsCtrlState
	spinner spinner.Model
	viewer  KMSKeysModel
	done    bool

	detailVP    viewport.Model
	detailReady bool

	width, height int
}

type kmsCtrlState int

const (
	kmsCtrlLoading       kmsCtrlState = iota
	kmsCtrlViewing
	kmsCtrlLoadingDetail
	kmsCtrlDetail
)

func NewKMSController(pool *awsClient.ClientPool, regions []string, cfg *config.Config) *KMSController {
	s := spinner.New()
	s.Spinner = spinner.Dot
	s.Style = lipgloss.NewStyle().Foreground(spinnerColor)

	return &KMSController{
		pool:    pool,
		regions: regions,
		config:  cfg,
		state:   kmsCtrlLoading,
		spinner: s,
	}
}

func (c *KMSController) Init() tea.Cmd {
	return tea.Batch(c.spinner.Tick, c.fetchKeys())
}

func (c *KMSController) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		c.width = msg.Width
		c.height = msg.Height
		c.viewer.SetSize(msg.Width, msg.Height)
		return c, nil

	case KMSKeysLoadedMsg:
		c.state = kmsCtrlViewing
		c.viewer = NewKMSKeysModel(msg.Keys, msg.Errors)
		c.viewer.SetSize(c.width, c.height)
		return c, nil

	case KMSKeyDetailRequestMsg:
		c.state = kmsCtrlLoadingDetail
		return c, tea.Batch(c.spinner.Tick, c.fetchKeyDetail(msg.KeyID, msg.Region))

	case KMSKeyDetailLoadedMsg:
		if msg.Err != nil {
			// On error, go back to viewing and show nothing.
			c.state = kmsCtrlViewing
			return c, nil
		}
		c.state = kmsCtrlDetail
		c.detailVP = viewport.New(c.width, max(c.height-4, 4))
		c.detailVP.SetContent(renderKMSDetail(msg.Detail))
		c.detailReady = true
		return c, nil

	case RefreshKMSMsg:
		c.state = kmsCtrlLoading
		return c, tea.Batch(c.spinner.Tick, c.fetchKeys())

	case GoBackMsg:
		c.done = true
		return c, nil

	case spinner.TickMsg:
		if c.state == kmsCtrlLoading || c.state == kmsCtrlLoadingDetail {
			var cmd tea.Cmd
			c.spinner, cmd = c.spinner.Update(msg)
			return c, cmd
		}
		return c, nil
	}

	switch c.state {
	case kmsCtrlViewing:
		_, cmd := c.viewer.Update(msg)
		return c, cmd
	case kmsCtrlDetail:
		if keyMsg, ok := msg.(tea.KeyMsg); ok {
			switch keyMsg.String() {
			case "esc":
				c.state = kmsCtrlViewing
				c.detailReady = false
				return c, nil
			case "q":
				return c, tea.Quit
			}
		}
		if c.detailReady {
			var cmd tea.Cmd
			c.detailVP, cmd = c.detailVP.Update(msg)
			return c, cmd
		}
	}

	return c, nil
}

func (c *KMSController) View() string {
	switch c.state {
	case kmsCtrlLoading:
		return "\n  " + c.spinner.View() + " Fetching KMS keys...\n"
	case kmsCtrlViewing:
		return c.viewer.View()
	case kmsCtrlLoadingDetail:
		return "\n  " + c.spinner.View() + " Loading key details...\n"
	case kmsCtrlDetail:
		var b strings.Builder
		if c.detailReady {
			b.WriteString(c.detailVP.View())
		}
		return b.String()
	}
	return ""
}

func (c *KMSController) SetSize(w, h int) {
	c.width = w
	c.height = h
	c.viewer.SetSize(w, h)
	if c.detailReady {
		c.detailVP.Width = w
		c.detailVP.Height = max(h-4, 4)
	}
}

func (c *KMSController) Done() bool    { return c.done }
func (c *KMSController) Result() any   { return nil }

func (c *KMSController) HelpKeys() string {
	switch c.state {
	case kmsCtrlLoading:
		return "ctrl+c quit"
	case kmsCtrlViewing:
		return "↑↓ navigate | ←→ pages | v view detail | s sort | / search | r refresh | esc back | q quit"
	case kmsCtrlLoadingDetail:
		return "ctrl+c quit"
	case kmsCtrlDetail:
		return "↑↓ scroll | esc back | q quit"
	}
	return ""
}

func (c *KMSController) fetchKeys() tea.Cmd {
	pool := c.pool
	regions := c.regions
	showAWSManaged := c.config.KMS.ShowAWSManaged()
	return func() tea.Msg {
		if pool == nil {
			return KMSKeysLoadedMsg{Errors: []error{errors.New("AWS client not initialized")}}
		}
		ctx := context.Background()
		keys, errs := awsClient.FetchKMSKeys(ctx, pool, regions, showAWSManaged)
		return KMSKeysLoadedMsg{Keys: keys, Errors: errs}
	}
}

func (c *KMSController) fetchKeyDetail(keyID, region string) tea.Cmd {
	pool := c.pool
	return func() tea.Msg {
		ctx := context.Background()
		detail, err := awsClient.FetchKMSKeyDetail(ctx, pool, region, keyID)
		return KMSKeyDetailLoadedMsg{Detail: detail, Err: err}
	}
}

// renderKMSDetail builds the full detail view content for a KMS key.
func renderKMSDetail(detail *awsClient.KMSKeyDetail) string {
	var b strings.Builder

	// Header: alias or key ID.
	headerName := detail.KeyID
	if len(detail.Aliases) > 0 {
		headerName = "alias/" + detail.Aliases[0]
	}
	b.WriteString(titleStyle.Render(" KMS Key: " + headerName))
	b.WriteString("\n")
	b.WriteString(helpStyle.Render(" " + strings.Repeat("─", 40)))
	b.WriteString("\n")

	// Key metadata.
	writeField := func(label, value string) {
		b.WriteString(fmt.Sprintf(" %s  %s\n",
			activeItemStyle.Render(fmt.Sprintf("%-14s", label+":")),
			helpStyle.Render(value)))
	}

	writeField("Key ID", detail.KeyID)
	writeField("ARN", detail.ARN)

	// Color-code KeyState.
	var stateStyled string
	switch detail.KeyState {
	case "Enabled":
		stateStyled = selectedStyle.Render(detail.KeyState)
	case "Disabled":
		stateStyled = errorStyle.Render(detail.KeyState)
	case "PendingDeletion":
		stateStyled = warningStyle.Render(detail.KeyState)
	default:
		stateStyled = helpStyle.Render(detail.KeyState)
	}
	b.WriteString(fmt.Sprintf(" %s  %s\n",
		activeItemStyle.Render(fmt.Sprintf("%-14s", "State:")),
		stateStyled))

	writeField("Key Spec", detail.KeySpec)
	writeField("Usage", detail.KeyUsage)
	writeField("Origin", detail.Origin)
	writeField("Manager", detail.KeyManager)

	created := "-"
	if !detail.CreationDate.IsZero() {
		created = detail.CreationDate.Format("2006-01-02 15:04")
	}
	writeField("Created", created)
	writeField("Region", detail.Region)

	if detail.Description != "" {
		writeField("Description", detail.Description)
	}

	// Key Rotation.
	b.WriteString("\n")
	b.WriteString(activeItemStyle.Render(" Key Rotation:"))
	b.WriteString("\n")
	rotEnabled := "No"
	if detail.RotationEnabled {
		rotEnabled = "Yes"
	}
	b.WriteString(fmt.Sprintf("   %s %s\n",
		activeItemStyle.Render("Enabled:"),
		helpStyle.Render(rotEnabled)))
	if detail.NextRotationDate != nil {
		b.WriteString(fmt.Sprintf("   %s %s\n",
			activeItemStyle.Render("Next Rotation:"),
			helpStyle.Render(detail.NextRotationDate.Format("2006-01-02"))))
	}

	// Key Policy.
	if detail.Policy != "" {
		b.WriteString("\n")
		b.WriteString(activeItemStyle.Render(" Key Policy:"))
		b.WriteString("\n")
		for _, line := range strings.Split(detail.Policy, "\n") {
			b.WriteString("   " + helpStyle.Render(line) + "\n")
		}
	}

	// Aliases.
	if len(detail.Aliases) > 0 {
		b.WriteString("\n")
		b.WriteString(activeItemStyle.Render(" Aliases:"))
		b.WriteString("\n")
		for _, alias := range detail.Aliases {
			b.WriteString(fmt.Sprintf("   %s %s\n",
				helpStyle.Render("*"),
				helpStyle.Render("alias/"+alias)))
		}
	}

	// Grants.
	if len(detail.Grants) > 0 {
		b.WriteString("\n")
		b.WriteString(activeItemStyle.Render(fmt.Sprintf(" Grants (%d):", len(detail.Grants))))
		b.WriteString("\n")
		b.WriteString(fmt.Sprintf("   %-40s %s\n",
			activeItemStyle.Render("GranteePrincipal"),
			activeItemStyle.Render("Operations")))
		for _, grant := range detail.Grants {
			principal := grant.GranteePrincipal
			ops := strings.Join(grant.Operations, ", ")
			b.WriteString(fmt.Sprintf("   %-40s %s\n",
				helpStyle.Render(principal),
				helpStyle.Render(ops)))
		}
	}

	// Tags.
	if len(detail.Tags) > 0 {
		b.WriteString("\n")
		b.WriteString(activeItemStyle.Render(" Tags:"))
		b.WriteString("\n")
		// Sort tag keys for consistent display.
		tagKeys := make([]string, 0, len(detail.Tags))
		for k := range detail.Tags {
			tagKeys = append(tagKeys, k)
		}
		sort.Strings(tagKeys)
		for _, k := range tagKeys {
			b.WriteString(fmt.Sprintf("   %s = %s\n",
				activeItemStyle.Render(k),
				helpStyle.Render(detail.Tags[k])))
		}
	}

	return b.String()
}
