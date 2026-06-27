package tui

import (
	"context"
	"os/exec"
	"strings"

	"github.com/charmbracelet/bubbles/spinner"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	awsClient "github.pie.apple.com/nchillalemohan/cloudpilot/internal/aws"
	"github.pie.apple.com/nchillalemohan/cloudpilot/internal/config"
)

// Navigation messages emitted by child models.
type (
	MainMenuSelectedMsg string
	ProfileSelectedMsg  struct{ Profile string }
	RegionsSelectedMsg  struct{ Regions []string }
	RefreshInstancesMsg struct{} // emitted by "r" key in instance table
	InstancesLoadedMsg  struct {
		Instances []awsClient.EC2Instance
		Errors    []error
	}
	SubnetsLoadedMsg struct {
		Data []awsClient.RegionSubnetInfo
		Err  error
	}
	SSHRequestedMsg struct{ Instances []awsClient.EC2Instance }
	GoBackMsg       struct{}
	ErrorMsg        struct{ Err error }
)

// InstanceChosenMsg is emitted by the instance table in single-select mode
// (used by EBS Storage and other features that target one instance).
type InstanceChosenMsg struct{ Instance awsClient.EC2Instance }

// ssoLoginFinishedMsg is sent after `aws sso login` completes (success or failure).
type ssoLoginFinishedMsg struct{ Err error }

// clientPoolReadyMsg carries the client pool and region list after initial
// setup completes. This avoids storing the pool from within a tea.Cmd.
type clientPoolReadyMsg struct {
	Pool    *awsClient.ClientPool
	Regions []string
	Err     error
}

// AppState represents the current screen in the navigation flow.
type AppState int

const (
	StateMainMenu AppState = iota
	StateProfiles
	StateLoadingRegions
	StateRegions
	StateFeature // Active FeatureController handles everything from here
)

// AppModel is the root Bubble Tea model. It manages navigation state and
// delegates rendering/input to the active child model or FeatureController.
type AppModel struct {
	state      AppState
	config     *config.Config
	clientPool *awsClient.ClientPool

	// Shared state carried across navigation steps.
	profile    string
	regions    []string
	allRegions []string // full list for back-navigation

	// Child models for pre-feature navigation.
	mainMenu  MainMenuModel
	profiles  ProfilesModel
	regionSel RegionsModel

	// Active feature controller (used when state == StateFeature).
	activeFeature FeatureController

	// Loading
	spinner    spinner.Model
	loadingMsg string

	// Terminal size
	width, height int

	// Error display
	err error

	// Help overlay
	showHelp bool

	// SSH result — populated when user confirms instance selection.
	sshInstances []awsClient.EC2Instance
}

// SSHInstances returns the instances selected for SSH, available after
// the TUI exits via SSHRequestedMsg.
func (m AppModel) SSHInstances() []awsClient.EC2Instance {
	return m.sshInstances
}

// Profile returns the selected AWS profile.
func (m AppModel) Profile() string {
	return m.profile
}

// NewAppModel creates the root model for the application.
func NewAppModel(cfg *config.Config) AppModel {
	s := spinner.New()
	s.Spinner = spinner.Dot
	s.Style = lipgloss.NewStyle().Foreground(spinnerColor)

	return AppModel{
		state:    StateMainMenu,
		config:   cfg,
		mainMenu: NewMainMenuModel(cfg.ParamStore.SecretsManagerEnabled()),
		spinner:  s,
	}
}

// Init starts the spinner tick.
func (m AppModel) Init() tea.Cmd {
	return m.spinner.Tick
}

// Update processes messages and delegates to child models.
func (m AppModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width = msg.Width
		m.height = msg.Height
		if m.activeFeature != nil {
			m.activeFeature.SetSize(msg.Width, msg.Height-layoutChrome)
		}
		return m, nil

	case tea.KeyMsg:
		// Help overlay is modal — only allow "?" and "ctrl+c" while shown.
		if m.showHelp {
			switch msg.String() {
			case "?":
				m.showHelp = false
			case "ctrl+c":
				return m, tea.Quit
			}
			return m, nil
		}

		switch msg.String() {
		case "ctrl+c":
			return m, tea.Quit
		case "?":
			m.showHelp = true
			return m, nil
		}
		// Clear error on any keypress when not on the main menu.
		if m.err != nil && m.state != StateMainMenu {
			m.err = nil
		}

	// ── Navigation messages ────────────────────────────────────────────

	case MainMenuSelectedMsg:
		m.mainMenu.selected = string(msg)
		m.state = StateProfiles
		if m.config.DefaultProfile != "" {
			m.profiles = NewProfilesModelWithDefault(m.config.DefaultProfile)
		} else {
			m.profiles = NewProfilesModel()
		}
		return m, m.profiles.Init()

	case ProfileSelectedMsg:
		m.profile = msg.Profile
		m.state = StateLoadingRegions
		m.loadingMsg = "Fetching regions..."
		return m, tea.Batch(m.spinner.Tick, m.fetchRegions())

	case clientPoolReadyMsg:
		if msg.Err != nil {
			// Detect SSO token expiry and offer to re-authenticate.
			if awsClient.IsSSORenewError(msg.Err) {
				m.state = StateLoadingRegions
				m.loadingMsg = "SSO session expired — launching aws sso login..."
				return m, m.ssoLoginCmd()
			}
			m.err = msg.Err
			m.state = StateProfiles
			return m, nil
		}
		m.clientPool = msg.Pool
		m.allRegions = msg.Regions
		m.state = StateRegions
		m.regionSel = NewRegionsModel(msg.Regions, m.config.PreferredRegions)
		// Pre-select default region if configured.
		if m.config.DefaultRegion != "" {
			for _, r := range msg.Regions {
				if r == m.config.DefaultRegion {
					m.regionSel.selected[r] = true
					break
				}
			}
		}
		return m, nil

	case ssoLoginFinishedMsg:
		if msg.Err != nil {
			m.err = msg.Err
			m.state = StateProfiles
			return m, nil
		}
		// SSO login succeeded — retry fetching regions with fresh credentials.
		m.clientPool = nil
		m.state = StateLoadingRegions
		m.loadingMsg = "SSO login successful — fetching regions..."
		return m, tea.Batch(m.spinner.Tick, m.fetchRegions())

	case RegionsSelectedMsg:
		m.regions = msg.Regions
		return m.launchFeature()

	case SSHRequestedMsg:
		m.sshInstances = msg.Instances
		return m, tea.Quit

	case GoBackMsg:
		return m.goBack()

	case ErrorMsg:
		m.err = msg.Err
		return m, nil

	case spinner.TickMsg:
		if m.state != StateFeature {
			var cmd tea.Cmd
			m.spinner, cmd = m.spinner.Update(msg)
			return m, cmd
		}
	}

	// ── Feature controller dispatch ────────────────────────────────────
	if m.state == StateFeature && m.activeFeature != nil {
		// Intercept GoBackMsg — the feature is signaling it wants to exit.
		if _, ok := msg.(GoBackMsg); ok {
			m.activeFeature = nil
			m.state = StateRegions
			m.regionSel = NewRegionsModel(m.allRegions, m.config.PreferredRegions)
			return m, nil
		}

		fm, cmd := m.activeFeature.Update(msg)
		if fc, ok := fm.(FeatureController); ok {
			m.activeFeature = fc
		}

		// Check if the feature completed (e.g., SSH request causes quit).
		if m.activeFeature.Done() {
			if result := m.activeFeature.Result(); result != nil {
				if instances, ok := result.([]awsClient.EC2Instance); ok && len(instances) > 0 {
					m.sshInstances = instances
					return m, tea.Quit
				}
			}
			m.activeFeature = nil
			m.state = StateRegions
			m.regionSel = NewRegionsModel(m.allRegions, m.config.PreferredRegions)
			return m, nil
		}

		return m, cmd
	}

	// Dispatch to pre-feature child models.
	var cmd tea.Cmd
	switch m.state {
	case StateMainMenu:
		mm, c := m.mainMenu.Update(msg)
		if v, ok := mm.(MainMenuModel); ok {
			m.mainMenu = v
		}
		cmd = c
	case StateProfiles:
		pm, c := m.profiles.Update(msg)
		if v, ok := pm.(ProfilesModel); ok {
			m.profiles = v
		}
		cmd = c
	case StateRegions:
		rm, c := m.regionSel.Update(msg)
		if v, ok := rm.(RegionsModel); ok {
			m.regionSel = v
		}
		cmd = c
	}

	return m, cmd
}

// launchFeature creates the appropriate FeatureController based on the
// selected main menu item and transitions to StateFeature.
func (m AppModel) launchFeature() (AppModel, tea.Cmd) {
	switch m.mainMenu.selected {
	case "ec2":
		ctrl := NewEC2Controller(m.clientPool, m.regions, m.config)
		ctrl.SetSize(m.width, m.height-layoutChrome)
		m.activeFeature = ctrl
		m.state = StateFeature
		return m, ctrl.Init()

	case "subnets":
		ctrl := NewSubnetsController(m.clientPool, m.regions)
		ctrl.SetSize(m.width, m.height-layoutChrome)
		m.activeFeature = ctrl
		m.state = StateFeature
		return m, ctrl.Init()

	case "paramstore":
		ctrl := NewParamStoreController(m.clientPool, m.regions, m.config)
		ctrl.SetSize(m.width, m.height-layoutChrome)
		m.activeFeature = ctrl
		m.state = StateFeature
		return m, ctrl.Init()

	case "secretsmanager":
		ctrl := NewSecretsManagerController(m.clientPool, m.regions)
		ctrl.SetSize(m.width, m.height-layoutChrome)
		m.activeFeature = ctrl
		m.state = StateFeature
		return m, ctrl.Init()

	case "ebsstorage":
		ctrl := NewEBSController(m.clientPool, m.regions, m.config, m.profile)
		ctrl.SetSize(m.width, m.height-layoutChrome)
		m.activeFeature = ctrl
		m.state = StateFeature
		return m, ctrl.Init()

	case "iamroles":
		ctrl := NewIAMController(m.clientPool, m.config)
		ctrl.SetSize(m.width, m.height-layoutChrome)
		m.activeFeature = ctrl
		m.state = StateFeature
		return m, ctrl.Init()

	case "s3":
		ctrl := NewS3Controller(m.clientPool, m.config)
		ctrl.SetSize(m.width, m.height-layoutChrome)
		m.activeFeature = ctrl
		m.state = StateFeature
		return m, ctrl.Init()

	case "kms":
		ctrl := NewKMSController(m.clientPool, m.regions, m.config)
		ctrl.SetSize(m.width, m.height-layoutChrome)
		m.activeFeature = ctrl
		m.state = StateFeature
		return m, ctrl.Init()
	}

	return m, nil
}

// View renders the current screen wrapped in the persistent layout.
func (m AppModel) View() string {
	if m.showHelp {
		return m.renderHelp()
	}

	breadcrumb := m.buildBreadcrumb()
	footer := renderFooter(m.contextFooter(), m.width)
	body := m.renderBody()

	return renderLayout(breadcrumb, body, footer, m.width, m.height)
}

// renderBody returns the inner content for the current state.
func (m AppModel) renderBody() string {
	switch m.state {
	case StateMainMenu:
		return m.mainMenu.View()
	case StateProfiles:
		v := m.profiles.View()
		if m.err != nil {
			v += "\n" + errorStyle.Render(m.err.Error())
		}
		return v
	case StateLoadingRegions:
		return "\n  " + m.spinner.View() + " " + m.loadingMsg + "\n"
	case StateRegions:
		return m.regionSel.View()
	case StateFeature:
		if m.activeFeature != nil {
			return m.activeFeature.View()
		}
	}
	return ""
}

// buildBreadcrumb returns the navigation breadcrumb for the current state.
func (m AppModel) buildBreadcrumb() string {
	// No breadcrumb on main menu — the ASCII banner is the title.
	if m.state == StateMainMenu {
		return ""
	}

	segments := []string{"cloudpilot"}

	if m.mainMenu.selected != "" {
		segments = append(segments, featureLabel(m.mainMenu.selected))
	}
	if m.state >= StateLoadingRegions && m.profile != "" {
		segments = append(segments, m.profile)
	}
	if m.state >= StateFeature && len(m.regions) > 0 {
		segments = append(segments, regionsLabel(m.regions))
	}

	return renderBreadcrumb(segments...)
}

// contextFooter returns keybinding hints appropriate for the current state.
func (m AppModel) contextFooter() string {
	switch m.state {
	case StateMainMenu:
		return "enter select | q quit | ? help"
	case StateProfiles:
		return "↑↓ navigate | ←→ pages | / search | enter select | esc back | q quit"
	case StateLoadingRegions:
		return "ctrl+c quit"
	case StateRegions:
		return "space toggle | ctrl+a all | ←→ pages | / search | enter confirm | esc back | q quit"
	case StateFeature:
		if m.activeFeature != nil {
			return m.activeFeature.HelpKeys()
		}
		return "? help | ctrl+c quit"
	}
	return "? help"
}

// goBack navigates one step up in the flow.
func (m AppModel) goBack() (AppModel, tea.Cmd) {
	switch m.state {
	case StateProfiles:
		m.state = StateMainMenu
		m.mainMenu = NewMainMenuModel(m.config.ParamStore.SecretsManagerEnabled())
	case StateRegions:
		m.state = StateProfiles
		m.profiles = NewProfilesModel()
		return m, m.profiles.Init()
	case StateFeature:
		m.activeFeature = nil
		m.state = StateRegions
		m.regionSel = NewRegionsModel(m.allRegions, m.config.PreferredRegions)
	}
	return m, nil
}

// renderHelp returns a help overlay listing all key bindings.
func (m AppModel) renderHelp() string {
	var b strings.Builder

	b.WriteString(titleStyle.Render(" Keyboard Shortcuts"))
	b.WriteString("\n\n")

	bindings := []struct {
		key  string
		desc string
	}{
		{"?", "Toggle help"},
		{"Esc", "Back"},
		{"q", "Quit"},
		{"Space", "Toggle select"},
		{"Enter", "Confirm"},
		{"Ctrl+A", "Select all"},
		{"/", "Search"},
		{"r", "Refresh"},
		{"s", "Sort by column"},
		{"v", "Reveal value"},
		{"j/k", "Navigate"},
		{"Ctrl+C", "Force quit"},
	}

	keyStyle := lipgloss.NewStyle().Foreground(catTeal).Bold(true).Width(10).Align(lipgloss.Right)
	descStyle := lipgloss.NewStyle().Foreground(catSubtext1)

	for _, kb := range bindings {
		b.WriteString("  " + keyStyle.Render(kb.key) + "  " + descStyle.Render(kb.desc) + "\n")
	}

	b.WriteString("\n")
	b.WriteString(helpStyle.Render("  Press ? to close"))

	return renderLayout(
		renderBreadcrumb("cloudpilot", "Help"),
		b.String(),
		renderFooter("? close", m.width),
		m.width, m.height,
	)
}

// ── Async commands ─────────────────────────────────────────────────────────

// ssoLoginCmd suspends the TUI and runs `aws sso login --profile <profile>`
// interactively. The TUI resumes once the command finishes.
func (m AppModel) ssoLoginCmd() tea.Cmd {
	profile := m.profile
	c := exec.Command("aws", "sso", "login", "--profile", profile)
	return tea.ExecProcess(c, func(err error) tea.Msg {
		return ssoLoginFinishedMsg{Err: err}
	})
}

// fetchRegions creates the ClientPool and fetches regions concurrently.
func (m AppModel) fetchRegions() tea.Cmd {
	profile := m.profile
	return func() tea.Msg {
		ctx := context.Background()
		pool, err := awsClient.NewClientPool(ctx, profile)
		if err != nil {
			return clientPoolReadyMsg{Err: err}
		}
		regions, err := awsClient.ListRegions(ctx, pool)
		if err != nil {
			return clientPoolReadyMsg{Err: err}
		}
		return clientPoolReadyMsg{Pool: pool, Regions: regions}
	}
}

// errorf returns a tea.Cmd that sends an ErrorMsg.
func errorf(err error) tea.Cmd {
	return func() tea.Msg { return ErrorMsg{Err: err} }
}
