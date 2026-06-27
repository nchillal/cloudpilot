package tui

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/spinner"
	"github.com/charmbracelet/bubbles/textinput"
	"github.com/charmbracelet/bubbles/viewport"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/huh"
	"github.com/charmbracelet/lipgloss"

	awsClient "github.pie.apple.com/nchillalemohan/cloudpilot/internal/aws"
	"github.pie.apple.com/nchillalemohan/cloudpilot/internal/config"
	"github.pie.apple.com/nchillalemohan/cloudpilot/internal/ebs"
)

// ── Messages ───────────────────────────────────────────────────────────────

type ebsInstancesLoadedMsg struct {
	Instances []awsClient.EC2Instance
	Errors    []error
}

type ebsSSMProbeResultMsg struct{ Err error }

type ebsVolumeCreatedMsg struct {
	Volume *awsClient.EBSVolume
	Err    error
}

type ebsVolumeAttachedMsg struct{ Err error }

type ebsSSMStartedMsg struct {
	CommandID string
	Err       error
}

type ebsSSMPollTickMsg struct{}

type ebsSSMPollResultMsg struct {
	Result *awsClient.SSMCommandResult
	Err    error
}

type ebsDiscoveryDoneMsg struct {
	Output string
	Err    error
}

type ebsCleanupDoneMsg struct {
	Output string
	Err    error
}

type ebsDetachDeleteDoneMsg struct{ Err error }

// ── State ──────────────────────────────────────────────────────────────────

type ebsState int

const (
	ebsStateMenu             ebsState = iota // Setup / Discover / Cleanup
	ebsStateLoadInstances                     // Fetching instances
	ebsStateSelectInstance                    // Single-select instance table
	ebsStateForm                              // Simple Mount form wizard
	ebsStateDryRun                            // Summary + type-to-confirm
	ebsStateSSMProbe                          // Pre-flight SSM check
	ebsStateCreatingVolume                    // Creating EBS volume
	ebsStateAttachingVolume                   // Attaching volume
	ebsStateRunningScript                     // SSM script executing
	ebsStateResult                            // Success/failure display
	ebsStateDiscoverLoading                   // Discovery running
	ebsStateDiscoverView                      // Discovery results
	ebsStateCleanupPreview                    // Cleanup dry-run
	ebsStateCleanupExecuting                  // Cleanup in progress
	ebsStateCleanupResult                     // Cleanup done
)

// ── Provisioning tracker for rollback ──────────────────────────────────────

type provisioningTracker struct {
	createdVolumeID  string
	attachedVolumeID string
	device           string
	region           string
	instanceID       string
}

func (t *provisioningTracker) rollback(ctx context.Context, pool *awsClient.ClientPool) []error {
	var errs []error
	if t.attachedVolumeID != "" {
		if err := awsClient.DetachVolume(ctx, pool, t.region, t.attachedVolumeID, t.instanceID); err != nil {
			errs = append(errs, err)
		}
	}
	if t.createdVolumeID != "" {
		if err := awsClient.DeleteVolume(ctx, pool, t.region, t.createdVolumeID); err != nil {
			errs = append(errs, err)
		}
	}
	return errs
}

// ── EBS Controller ─────────────────────────────────────────────────────────

type EBSController struct {
	pool    *awsClient.ClientPool
	regions []string
	config  *config.Config
	profile string

	state   ebsState
	done    bool
	spinner spinner.Model

	// Sub-menu.
	menuChoices []string
	menuLabels  []string
	menuCursor  int
	menuAction  string // "setup", "discover", "cleanup"

	// Instance selection (single-select).
	instances      InstancesModel
	selectedInst   awsClient.EC2Instance
	instanceRegion string
	instanceAZ     string

	// Form fields for Simple Mount (huh form).
	huhForm       *huh.Form
	formVolName   string
	formVolSize   string
	formVolType   string
	formMountPt   string
	formFS        string
	formEncrypt   bool

	// Dry-run confirm.
	confirmInput textinput.Model
	mountConfig  *ebs.SimpleMountConfig

	// Execution progress.
	progressSteps []progressStep
	tracker       provisioningTracker
	ssmCommandID  string
	ssmOutput     string

	// Discovery view.
	discoveryVP    viewport.Model
	discoveryReady bool
	discoveryData  *ebs.DiscoveryResult

	// Cleanup.
	managedVolumes []awsClient.EBSVolume
	cleanupOutput  string
	cleanupErr     error

	// Result.
	resultMsg string
	resultErr error

	width, height int
}

type progressStep struct {
	label  string
	status string // "pending", "running", "done", "failed"
	detail string
}

func NewEBSController(pool *awsClient.ClientPool, regions []string, cfg *config.Config, profile string) *EBSController {
	s := spinner.New()
	s.Spinner = spinner.Dot
	s.Style = lipgloss.NewStyle().Foreground(spinnerColor)

	return &EBSController{
		pool:    pool,
		regions: regions,
		config:  cfg,
		profile: profile,
		state:   ebsStateMenu,
		spinner: s,
		menuChoices: []string{"setup", "discover", "cleanup"},
		menuLabels: []string{
			"Setup      --  Create new EBS storage (Simple Mount)",
			"Discover   --  Inspect existing storage on an instance",
			"Cleanup    --  Remove managed EBS storage",
		},
	}
}

func (c *EBSController) Init() tea.Cmd {
	return c.spinner.Tick
}

func (c *EBSController) SetSize(w, h int) {
	c.width = w
	c.height = h
	c.instances.SetSize(w, h)
}

func (c *EBSController) Done() bool    { return c.done }
func (c *EBSController) Result() any { return nil }

func (c *EBSController) HelpKeys() string {
	switch c.state {
	case ebsStateMenu:
		return "enter select | esc back | q quit"
	case ebsStateLoadInstances, ebsStateDiscoverLoading, ebsStateCleanupExecuting:
		return "ctrl+c quit"
	case ebsStateSelectInstance:
		return c.instances.helpKeys()
	case ebsStateForm:
		return "tab/enter next | shift+tab prev | ←→ change | esc back"
	case ebsStateDryRun, ebsStateCleanupPreview:
		return "enter confirm | esc back"
	case ebsStateResult, ebsStateCleanupResult:
		return "enter/esc return"
	case ebsStateDiscoverView:
		return "↑↓ scroll | esc back"
	default:
		return "ctrl+c quit"
	}
}

// ── Update ─────────────────────────────────────────────────────────────────

func (c *EBSController) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		c.width = msg.Width
		c.height = msg.Height
		c.instances.SetSize(msg.Width, msg.Height)
		return c, nil

	case spinner.TickMsg:
		var cmd tea.Cmd
		c.spinner, cmd = c.spinner.Update(msg)
		return c, cmd

	// ── Instance loading ───────────────────────────────────────────────
	case ebsInstancesLoadedMsg:
		c.state = ebsStateSelectInstance
		c.instances = NewInstancesModel(msg.Instances, msg.Errors, c.config)
		c.instances.singleSelect = true
		c.instances.SetSize(c.width, c.height)
		return c, nil

	case InstanceChosenMsg:
		c.selectedInst = msg.Instance
		c.instanceRegion = regionFromAZ(msg.Instance.AvailabilityZone)
		c.instanceAZ = msg.Instance.AvailabilityZone
		switch c.menuAction {
		case "setup":
			c.initForm()
			c.state = ebsStateForm
		case "discover":
			c.state = ebsStateDiscoverLoading
			return c, tea.Batch(c.spinner.Tick, c.runDiscovery())
		case "cleanup":
			c.state = ebsStateDiscoverLoading
			return c, tea.Batch(c.spinner.Tick, c.findManagedVolumes())
		}
		return c, nil

	// ── SSM Probe ──────────────────────────────────────────────────────
	case ebsSSMProbeResultMsg:
		if msg.Err != nil {
			c.resultErr = msg.Err
			c.resultMsg = "SSM probe failed — cannot execute setup script"
			c.state = ebsStateResult
			return c, nil
		}
		c.updateProgress("SSM connectivity verified", "done", "")
		c.state = ebsStateCreatingVolume
		return c, c.createVolume()

	// ── Volume creation ────────────────────────────────────────────────
	case ebsVolumeCreatedMsg:
		if msg.Err != nil {
			c.updateProgress("Create volume", "failed", msg.Err.Error())
			c.resultErr = msg.Err
			c.state = ebsStateResult
			return c, nil
		}
		c.tracker.createdVolumeID = msg.Volume.VolumeID
		c.updateProgress(fmt.Sprintf("Volume %s created (%d GB %s)", msg.Volume.VolumeID, msg.Volume.Size, msg.Volume.VolumeType), "done", "")
		c.state = ebsStateAttachingVolume
		return c, c.attachVolume()

	// ── Volume attachment ──────────────────────────────────────────────
	case ebsVolumeAttachedMsg:
		if msg.Err != nil {
			c.updateProgress("Attach volume", "failed", msg.Err.Error())
			c.resultErr = msg.Err
			c.state = ebsStateResult
			// Rollback: delete the created volume.
			return c, c.rollbackCmd()
		}
		c.tracker.attachedVolumeID = c.tracker.createdVolumeID
		c.updateProgress(fmt.Sprintf("Volume attached as %s", c.tracker.device), "done", "")
		c.state = ebsStateRunningScript
		return c, c.startSetupScript()

	// ── SSM script execution ───────────────────────────────────────────
	case ebsSSMStartedMsg:
		if msg.Err != nil {
			c.updateProgress("Run setup script", "failed", msg.Err.Error())
			c.resultErr = msg.Err
			c.state = ebsStateResult
			return c, nil
		}
		c.ssmCommandID = msg.CommandID
		c.updateProgress("Running setup script...", "running", "")
		return c, tea.Tick(5*time.Second, func(time.Time) tea.Msg { return ebsSSMPollTickMsg{} })

	case ebsSSMPollTickMsg:
		return c, c.pollSSM()

	case ebsSSMPollResultMsg:
		if msg.Err != nil {
			c.updateProgress("Setup script", "failed", msg.Err.Error())
			c.resultErr = msg.Err
			c.state = ebsStateResult
			return c, nil
		}
		c.ssmOutput = msg.Result.Stdout
		switch msg.Result.Status {
		case "Success":
			c.updateProgress("Setup script completed", "done", "")
			c.resultMsg = "EBS volume provisioned successfully"
			c.state = ebsStateResult
			return c, nil
		case "Failed", "TimedOut", "Cancelled":
			detail := msg.Result.Stderr
			if detail == "" {
				detail = msg.Result.Stdout
			}
			c.updateProgress("Setup script "+strings.ToLower(msg.Result.Status), "failed", detail)
			if detail != "" {
				c.resultErr = fmt.Errorf("script %s: %s", msg.Result.Status, detail)
			} else {
				c.resultErr = fmt.Errorf("script %s (no output captured — check instance logs)", msg.Result.Status)
			}
			c.state = ebsStateResult
			return c, nil
		default:
			// InProgress — schedule next poll.
			return c, tea.Tick(5*time.Second, func(time.Time) tea.Msg { return ebsSSMPollTickMsg{} })
		}

	// ── Discovery ──────────────────────────────────────────────────────
	case ebsDiscoveryDoneMsg:
		if msg.Err != nil {
			c.resultErr = msg.Err
			c.resultMsg = "Discovery failed"
			c.state = ebsStateResult
			return c, nil
		}
		// If we came from cleanup, parse and transition to cleanup preview.
		if c.menuAction == "cleanup" {
			return c, c.findManagedVolumes()
		}
		c.parseDiscovery(msg.Output)
		c.state = ebsStateDiscoverView
		c.discoveryVP = viewport.New(c.width, max(c.height-6, 4))
		c.discoveryVP.SetContent(c.renderDiscoveryContent())
		c.discoveryReady = true
		return c, nil

	// ── Cleanup ────────────────────────────────────────────────────────
	case ebsCleanupDoneMsg:
		if msg.Err != nil {
			c.cleanupErr = msg.Err
		}
		c.cleanupOutput = msg.Output
		c.state = ebsStateCleanupResult
		return c, nil

	case ebsDetachDeleteDoneMsg:
		if msg.Err != nil {
			c.cleanupErr = msg.Err
		}
		c.state = ebsStateCleanupResult
		return c, nil

	case cleanupVolumesFoundMsg:
		c.managedVolumes = msg.Volumes
		if len(msg.Volumes) == 0 {
			c.state = ebsStateCleanupPreview // will show "no volumes found"
			return c, nil
		}
		ti := textinput.New()
		ti.Placeholder = "Type instance ID to confirm..."
		ti.CharLimit = 25
		ti.Focus()
		c.confirmInput = ti
		c.state = ebsStateCleanupPreview
		return c, textinput.Blink
	}

	// ── Key handling per state ─────────────────────────────────────────
	if keyMsg, ok := msg.(tea.KeyMsg); ok {
		return c.handleKey(keyMsg)
	}

	// Forward non-key messages to huh form when in form state.
	if c.state == ebsStateForm && c.huhForm != nil {
		model, cmd := c.huhForm.Update(msg)
		if m, ok := model.(*huh.Form); ok {
			c.huhForm = m
		}
		if c.huhForm.State == huh.StateCompleted {
			return c.submitForm()
		}
		return c, cmd
	}

	// Forward to instances model if in selection.
	if c.state == ebsStateSelectInstance {
		im, cmd := c.instances.Update(msg)
		if v, ok := im.(InstancesModel); ok {
			c.instances = v
		}
		return c, cmd
	}

	return c, nil
}

func (c *EBSController) handleKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	key := msg.String()

	switch c.state {
	case ebsStateMenu:
		return c.handleMenuKey(key)
	case ebsStateSelectInstance:
		return c.handleInstanceKey(msg)
	case ebsStateForm:
		return c.handleFormKey(msg)
	case ebsStateDryRun:
		return c.handleDryRunKey(msg)
	case ebsStateResult, ebsStateCleanupResult:
		if key == "esc" || key == "enter" {
			c.done = true
			return c, func() tea.Msg { return GoBackMsg{} }
		}
	case ebsStateDiscoverView:
		if key == "esc" {
			c.done = true
			return c, func() tea.Msg { return GoBackMsg{} }
		}
		var cmd tea.Cmd
		c.discoveryVP, cmd = c.discoveryVP.Update(msg)
		return c, cmd
	case ebsStateCleanupPreview:
		return c.handleCleanupPreviewKey(msg)
	}

	return c, nil
}

// ── Menu ───────────────────────────────────────────────────────────────────

func (c *EBSController) handleMenuKey(key string) (tea.Model, tea.Cmd) {
	switch key {
	case "esc":
		c.done = true
		return c, func() tea.Msg { return GoBackMsg{} }
	case "q":
		return c, tea.Quit
	case "up", "k":
		if c.menuCursor > 0 {
			c.menuCursor--
		}
	case "down", "j":
		if c.menuCursor < len(c.menuChoices)-1 {
			c.menuCursor++
		}
	case "enter":
		c.menuAction = c.menuChoices[c.menuCursor]
		c.state = ebsStateLoadInstances
		return c, tea.Batch(c.spinner.Tick, c.fetchInstances())
	}
	return c, nil
}

// ── Instance selection ─────────────────────────────────────────────────────

func (c *EBSController) handleInstanceKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	// Forward to instances model.
	im, cmd := c.instances.Update(msg)
	if v, ok := im.(InstancesModel); ok {
		c.instances = v
	}
	return c, cmd
}

// ── Form ───────────────────────────────────────────────────────────────────

func (c *EBSController) initForm() {
	cfg := c.config.EBSStorage

	c.formVolName = "data"
	c.formVolSize = "100"
	c.formVolType = cfg.DefaultVolumeType
	c.formMountPt = "/mnt/data"
	c.formFS = cfg.DefaultFilesystem
	c.formEncrypt = cfg.EncryptionEnabled()

	c.huhForm = huh.NewForm(
		huh.NewGroup(
			huh.NewInput().
				Title("Volume Name").
				Value(&c.formVolName),
			huh.NewInput().
				Title("Volume Size (GB)").
				Value(&c.formVolSize),
			huh.NewSelect[string]().
				Title("Volume Type").
				Options(
					huh.NewOption("gp3", "gp3"),
					huh.NewOption("gp2", "gp2"),
					huh.NewOption("io1", "io1"),
					huh.NewOption("io2", "io2"),
					huh.NewOption("st1", "st1"),
					huh.NewOption("sc1", "sc1"),
				).
				Value(&c.formVolType),
			huh.NewInput().
				Title("Mount Point").
				Value(&c.formMountPt),
			huh.NewSelect[string]().
				Title("Filesystem").
				Options(
					huh.NewOption("xfs", "xfs"),
					huh.NewOption("ext4", "ext4"),
				).
				Value(&c.formFS),
			huh.NewConfirm().
				Title("Enable Encryption").
				Value(&c.formEncrypt),
		),
	).WithTheme(huh.ThemeCatppuccin()).
		WithWidth(60).
		WithShowHelp(true).
		WithShowErrors(true)

	c.huhForm.Init()
}

func (c *EBSController) handleFormKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	if msg.String() == "esc" {
		c.state = ebsStateMenu
		return c, nil
	}

	// Delegate to huh form.
	model, cmd := c.huhForm.Update(msg)
	if m, ok := model.(*huh.Form); ok {
		c.huhForm = m
	}

	// Check if form completed.
	if c.huhForm.State == huh.StateCompleted {
		return c.submitForm()
	}

	return c, cmd
}

func (c *EBSController) submitForm() (tea.Model, tea.Cmd) {
	size, err := strconv.ParseInt(c.formVolSize, 10, 32)
	if err != nil {
		c.resultErr = fmt.Errorf("invalid volume size: %s", c.formVolSize)
		c.state = ebsStateResult
		return c, nil
	}

	cfg := &ebs.SimpleMountConfig{
		VolumeName: c.formVolName,
		VolumeSize: int32(size),
		VolumeType: c.formVolType,
		MountPoint: c.formMountPt,
		Filesystem: c.formFS,
		Encrypted:  c.formEncrypt,
		KMSKeyID:   c.config.EBSStorage.DefaultKMSKeyID,
	}

	if err := cfg.Validate(); err != nil {
		c.resultErr = err
		c.resultMsg = "Validation failed"
		c.state = ebsStateResult
		return c, nil
	}

	c.mountConfig = cfg

	// Initialize confirm input.
	ti := textinput.New()
	ti.Placeholder = "Type instance ID to confirm..."
	ti.CharLimit = 25
	ti.Focus()
	c.confirmInput = ti

	c.state = ebsStateDryRun
	return c, textinput.Blink
}

// ── Dry Run ────────────────────────────────────────────────────────────────

func (c *EBSController) handleDryRunKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	key := msg.String()

	switch key {
	case "esc":
		c.state = ebsStateForm
		return c, nil
	case "enter":
		// Check if typed ID matches.
		if c.confirmInput.Value() == c.selectedInst.InstanceID {
			return c, c.startExecution()
		}
		return c, nil
	}

	var cmd tea.Cmd
	c.confirmInput, cmd = c.confirmInput.Update(msg)
	return c, cmd
}

// ── Cleanup Preview ────────────────────────────────────────────────────────

func (c *EBSController) handleCleanupPreviewKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	key := msg.String()

	switch key {
	case "esc":
		c.done = true
		return c, func() tea.Msg { return GoBackMsg{} }
	case "enter":
		if c.confirmInput.Value() == c.selectedInst.InstanceID {
			c.state = ebsStateCleanupExecuting
			return c, c.executeCleanup()
		}
	}

	var cmd tea.Cmd
	c.confirmInput, cmd = c.confirmInput.Update(msg)
	return c, cmd
}

// ── Execution start ────────────────────────────────────────────────────────

func (c *EBSController) startExecution() tea.Cmd {
	c.progressSteps = []progressStep{
		{label: "SSM connectivity check", status: "running"},
		{label: "Create volume", status: "pending"},
		{label: "Attach volume", status: "pending"},
		{label: "Run setup script", status: "pending"},
	}
	c.tracker = provisioningTracker{
		region:     c.instanceRegion,
		instanceID: c.selectedInst.InstanceID,
	}

	// Idempotency: check for existing managed volume with the same name.
	existing, _ := awsClient.FindManagedVolumes(
		context.Background(), c.pool, c.instanceRegion, c.selectedInst.InstanceID,
	)
	for _, vol := range existing {
		if vol.Tags["Name"] == c.mountConfig.VolumeName && vol.Tags["Mode"] == "simple-mount" {
			// Found an existing volume — verify config matches.
			if vol.Size != c.mountConfig.VolumeSize || vol.VolumeType != c.mountConfig.VolumeType {
				c.resultErr = fmt.Errorf(
					"existing volume %s has mismatched config (size=%dGB type=%s) vs requested (size=%dGB type=%s) — "+
						"use Cleanup to remove it first, or choose a different volume name",
					vol.VolumeID, vol.Size, vol.VolumeType,
					c.mountConfig.VolumeSize, c.mountConfig.VolumeType,
				)
				c.resultMsg = "Volume conflict detected"
				c.state = ebsStateResult
				return nil
			}
			// Config matches — reuse existing volume.
			c.tracker.createdVolumeID = vol.VolumeID
			if vol.State == "in-use" {
				// Already attached — skip straight to script.
				c.tracker.attachedVolumeID = vol.VolumeID
				c.updateProgress("SSM connectivity check", "done", "")
				c.updateProgress(fmt.Sprintf("Volume %s already exists (%d GB %s)", vol.VolumeID, vol.Size, vol.VolumeType), "done", "")
				c.updateProgress(fmt.Sprintf("Volume already attached"), "done", "")
				c.state = ebsStateRunningScript
				return tea.Batch(c.spinner.Tick, c.startSetupScript())
			}
			// Exists but not attached — skip creation, go to attach.
			c.updateProgress("SSM connectivity check", "done", "")
			c.updateProgress(fmt.Sprintf("Volume %s already exists (%d GB %s)", vol.VolumeID, vol.Size, vol.VolumeType), "done", "")
			c.state = ebsStateAttachingVolume
			return tea.Batch(c.spinner.Tick, c.attachVolume())
		}
	}

	c.state = ebsStateSSMProbe
	return tea.Batch(c.spinner.Tick, c.probeSSM())
}

// ── View ───────────────────────────────────────────────────────────────────

func (c *EBSController) View() string {
	switch c.state {
	case ebsStateMenu:
		return c.viewMenu()
	case ebsStateLoadInstances:
		return "\n  " + c.spinner.View() + " Fetching EC2 instances...\n"
	case ebsStateSelectInstance:
		return c.instances.View()
	case ebsStateForm:
		return c.viewForm()
	case ebsStateDryRun:
		return c.viewDryRun()
	case ebsStateSSMProbe, ebsStateCreatingVolume, ebsStateAttachingVolume, ebsStateRunningScript:
		return c.viewProgress()
	case ebsStateResult:
		return c.viewResult()
	case ebsStateDiscoverLoading:
		return "\n  " + c.spinner.View() + " Running storage discovery...\n"
	case ebsStateDiscoverView:
		return c.viewDiscovery()
	case ebsStateCleanupPreview:
		return c.viewCleanupPreview()
	case ebsStateCleanupExecuting:
		return "\n  " + c.spinner.View() + " Cleaning up storage...\n"
	case ebsStateCleanupResult:
		return c.viewCleanupResult()
	}
	return ""
}

func (c *EBSController) viewMenu() string {
	var b strings.Builder
	b.WriteString(titleStyle.Render(" EBS Storage Manager"))
	b.WriteString("\n")

	for i, label := range c.menuLabels {
		if i == c.menuCursor {
			b.WriteString("  " + activeItemStyle.Render("▸ "+label))
		} else {
			b.WriteString("    " + inactiveItemStyle.Render(label))
		}
		b.WriteString("\n")
	}

	return b.String()
}

func (c *EBSController) viewForm() string {
	var b strings.Builder
	b.WriteString(titleStyle.Render(" EBS Simple Mount — Configuration"))
	b.WriteString("\n")
	b.WriteString(helpStyle.Render(fmt.Sprintf("  Instance: %s (%s)", c.selectedInst.InstanceID, c.instanceAZ)))
	b.WriteString("\n\n")

	if c.huhForm != nil {
		b.WriteString(c.huhForm.View())
	}

	b.WriteString("\n")
	b.WriteString(helpStyle.Render("  esc back"))
	return b.String()
}

func (c *EBSController) viewDryRun() string {
	var b strings.Builder
	cfg := c.mountConfig
	cost := ebs.EstimateMonthlyCost(cfg.VolumeType, cfg.VolumeSize, cfg.IOPS, cfg.Throughput)

	b.WriteString(titleStyle.Render("EBS Storage Setup — Confirm"))
	b.WriteString("\n\n")

	box := fmt.Sprintf(`  Instance:  %s (%s)
  Mode:      Simple Mount

  Volume:    %s
  Size:      %d GB
  Type:      %s
  Mount:     %s
  FS:        %s
  Encrypted: %s

  Estimated cost: %s (approx.)`,
		c.selectedInst.InstanceID, c.instanceAZ,
		cfg.VolumeName, cfg.VolumeSize, cfg.VolumeType,
		cfg.MountPoint, cfg.Filesystem,
		boolToYesNo(cfg.Encrypted),
		ebs.FormatCost(cost),
	)

	b.WriteString(box)
	b.WriteString("\n\n")

	b.WriteString(warningStyle.Render("  Type instance ID to confirm:"))
	b.WriteString("\n  " + c.confirmInput.View())

	match := c.confirmInput.Value() == c.selectedInst.InstanceID
	if match {
		b.WriteString("\n  " + selectedStyle.Render("✓ ID matches — press Enter to proceed"))
	}

	b.WriteString("\n\n")
	b.WriteString(helpStyle.Render("  enter confirm | esc back"))

	return b.String()
}

func (c *EBSController) viewProgress() string {
	var b strings.Builder
	b.WriteString(titleStyle.Render("EBS Storage Setup — " + c.selectedInst.InstanceID))
	b.WriteString("\n\n")

	for _, step := range c.progressSteps {
		var icon string
		switch step.status {
		case "done":
			icon = selectedStyle.Render("[✓]")
		case "running":
			icon = c.spinner.View()
		case "failed":
			icon = errorStyle.Render("[✗]")
		default:
			icon = helpStyle.Render("[ ]")
		}

		b.WriteString(fmt.Sprintf("  %s %s\n", icon, step.label))
		if step.detail != "" {
			for _, line := range strings.Split(step.detail, "\n") {
				if line != "" {
					b.WriteString("      " + helpStyle.Render(line) + "\n")
				}
			}
		}
	}

	if c.ssmOutput != "" {
		b.WriteString("\n")
		lines := strings.Split(c.ssmOutput, "\n")
		// Show last 5 lines of output.
		start := 0
		if len(lines) > 5 {
			start = len(lines) - 5
		}
		for _, line := range lines[start:] {
			if line != "" {
				b.WriteString("  " + helpStyle.Render("> "+line) + "\n")
			}
		}
	}

	return b.String()
}

func (c *EBSController) viewResult() string {
	var b strings.Builder

	if c.resultErr != nil {
		b.WriteString(titleStyle.Render("EBS Storage Setup — Failed"))
		b.WriteString("\n\n")
		for _, step := range c.progressSteps {
			var icon string
			switch step.status {
			case "done":
				icon = selectedStyle.Render("[✓]")
			case "failed":
				icon = errorStyle.Render("[✗]")
			default:
				icon = helpStyle.Render("[ ]")
			}
			b.WriteString(fmt.Sprintf("  %s %s\n", icon, step.label))
			if step.detail != "" {
				for _, line := range strings.Split(step.detail, "\n") {
					if line != "" {
						b.WriteString("      " + helpStyle.Render(line) + "\n")
					}
				}
			}
		}
		if c.ssmOutput != "" {
			b.WriteString("\n")
			b.WriteString(helpStyle.Render("  Script output:") + "\n")
			for _, line := range strings.Split(c.ssmOutput, "\n") {
				if line != "" {
					b.WriteString("  " + helpStyle.Render("> "+line) + "\n")
				}
			}
		}
		b.WriteString("\n")
		b.WriteString(errorStyle.Render("  Error: " + c.resultErr.Error()))
	} else {
		b.WriteString(titleStyle.Render("EBS Storage Setup — Complete"))
		b.WriteString("\n\n")
		for _, step := range c.progressSteps {
			b.WriteString(fmt.Sprintf("  %s %s\n", selectedStyle.Render("[✓]"), step.label))
		}
		b.WriteString("\n")
		b.WriteString(selectedStyle.Render("  " + c.resultMsg))
	}

	b.WriteString("\n\n")
	b.WriteString(helpStyle.Render("  Press Enter or Esc to return"))
	return b.String()
}

func (c *EBSController) viewDiscovery() string {
	var b strings.Builder

	b.WriteString(titleStyle.Render("Storage Discovery — " + c.selectedInst.InstanceID))
	b.WriteString("\n")

	if c.discoveryReady {
		b.WriteString(c.discoveryVP.View())
	}

	b.WriteString("\n")
	b.WriteString(helpStyle.Render("  ↑↓/j/k scroll | esc back"))
	return b.String()
}

func (c *EBSController) viewCleanupPreview() string {
	var b strings.Builder

	b.WriteString(titleStyle.Render("EBS Cleanup Preview — " + c.selectedInst.InstanceID))
	b.WriteString("\n\n")

	if len(c.managedVolumes) == 0 {
		b.WriteString(helpStyle.Render("  No cloudpilot managed volumes found on this instance."))
		b.WriteString("\n\n")
		b.WriteString(helpStyle.Render("  Press Esc to return"))
		return b.String()
	}

	b.WriteString(warningStyle.Render(fmt.Sprintf("  Volumes to detach and delete: %d", len(c.managedVolumes))))
	b.WriteString("\n\n")

	for _, vol := range c.managedVolumes {
		name := vol.Tags["Name"]
		mode := vol.Tags["Mode"]
		b.WriteString(fmt.Sprintf("    %s  %d GB  %s  %s  [%s]\n",
			vol.VolumeID, vol.Size, vol.VolumeType, name, mode))
	}

	b.WriteString("\n")
	b.WriteString(warningStyle.Render("  Type instance ID to confirm deletion:"))
	b.WriteString("\n  " + c.confirmInput.View())

	if c.confirmInput.Value() == c.selectedInst.InstanceID {
		b.WriteString("\n  " + selectedStyle.Render("✓ ID matches — press Enter to proceed"))
	}

	b.WriteString("\n\n")
	b.WriteString(helpStyle.Render("  enter confirm | esc cancel"))
	return b.String()
}

func (c *EBSController) viewCleanupResult() string {
	var b strings.Builder

	if c.cleanupErr != nil {
		b.WriteString(titleStyle.Render("EBS Cleanup — Error"))
		b.WriteString("\n\n")
		b.WriteString(errorStyle.Render("  " + c.cleanupErr.Error()))
	} else {
		b.WriteString(titleStyle.Render("EBS Cleanup — Complete"))
		b.WriteString("\n\n")
		b.WriteString(selectedStyle.Render("  Storage cleaned up successfully"))
	}

	if c.cleanupOutput != "" {
		b.WriteString("\n\n")
		for _, line := range strings.Split(c.cleanupOutput, "\n") {
			if line != "" {
				b.WriteString("  " + helpStyle.Render(line) + "\n")
			}
		}
	}

	b.WriteString("\n\n")
	b.WriteString(helpStyle.Render("  Press Enter or Esc to return"))
	return b.String()
}

// ── Helpers ────────────────────────────────────────────────────────────────

func (c *EBSController) updateProgress(label, status, detail string) {
	for i := range c.progressSteps {
		if c.progressSteps[i].status == "running" {
			c.progressSteps[i].label = label
			c.progressSteps[i].status = status
			c.progressSteps[i].detail = detail
			// Activate next pending step.
			if status == "done" && i+1 < len(c.progressSteps) {
				c.progressSteps[i+1].status = "running"
			}
			return
		}
	}
}

func (c *EBSController) parseDiscovery(output string) {
	c.discoveryData = &ebs.DiscoveryResult{}
	_ = json.Unmarshal([]byte(output), c.discoveryData)
}

func (c *EBSController) renderDiscoveryContent() string {
	if c.discoveryData == nil {
		return helpStyle.Render("  No storage data available.")
	}

	var b strings.Builder

	b.WriteString("\n  " + activeItemStyle.Render("Mounted Filesystems:") + "\n")
	if len(c.discoveryData.Filesystems) == 0 {
		b.WriteString("    (none detected)\n")
	} else {
		for _, fs := range c.discoveryData.Filesystems {
			volInfo := ""
			if fs.VolumeID != "" {
				volInfo = fmt.Sprintf(" [EBS: %s]", fs.VolumeID)
			}
			b.WriteString(fmt.Sprintf("    %s  %s  %s  %s  %s%s\n",
				fs.Device, fs.Size, fs.Filesystem, fs.MountPoint, fs.UsePercent, volInfo))
		}
	}

	b.WriteString("\n  " + activeItemStyle.Render("RAID Arrays:") + "\n")
	if len(c.discoveryData.RAIDArrays) == 0 {
		b.WriteString("    (none detected)\n")
	} else {
		for _, raid := range c.discoveryData.RAIDArrays {
			b.WriteString(fmt.Sprintf("    %s  %s  %s  devices: %s\n",
				raid.Device, raid.Level, raid.State, strings.Join(raid.Devices, ", ")))
		}
	}

	b.WriteString("\n  " + activeItemStyle.Render("LVM:") + "\n")
	if len(c.discoveryData.LVMGroups) == 0 {
		b.WriteString("    (none detected)\n")
	} else {
		for _, vg := range c.discoveryData.LVMGroups {
			b.WriteString(fmt.Sprintf("    VG: %s  Size: %s\n", vg.VGName, vg.VGSize))
			for _, lv := range vg.LogicalVolumes {
				b.WriteString(fmt.Sprintf("      LV: %s  Size: %s  Mount: %s\n",
					lv.LVName, lv.LVSize, lv.MountPoint))
			}
		}
	}

	return b.String()
}

// ── Async commands ─────────────────────────────────────────────────────────

func (c *EBSController) fetchInstances() tea.Cmd {
	pool := c.pool
	regions := c.regions
	return func() tea.Msg {
		ctx := context.Background()
		instances, errs := awsClient.FetchInstances(ctx, pool, regions)
		return ebsInstancesLoadedMsg{Instances: instances, Errors: errs}
	}
}

func (c *EBSController) probeSSM() tea.Cmd {
	pool := c.pool
	region := c.instanceRegion
	instanceID := c.selectedInst.InstanceID
	return func() tea.Msg {
		err := awsClient.ProbeSSM(context.Background(), pool, region, instanceID)
		return ebsSSMProbeResultMsg{Err: err}
	}
}

func (c *EBSController) createVolume() tea.Cmd {
	pool := c.pool
	region := c.instanceRegion
	cfg := c.mountConfig
	instanceID := c.selectedInst.InstanceID
	az := c.instanceAZ
	return func() tea.Msg {
		vol, err := awsClient.CreateVolume(context.Background(), pool, region, awsClient.CreateVolumeInput{
			Name:             cfg.VolumeName,
			Size:             cfg.VolumeSize,
			VolumeType:       cfg.VolumeType,
			IOPS:             cfg.IOPS,
			Throughput:       cfg.Throughput,
			AvailabilityZone: az,
			Encrypted:        cfg.Encrypted,
			KMSKeyID:         cfg.KMSKeyID,
			InstanceID:       instanceID,
			Mode:             "simple-mount",
			MountPoint:       cfg.MountPoint,
		})
		return ebsVolumeCreatedMsg{Volume: vol, Err: err}
	}
}

func (c *EBSController) attachVolume() tea.Cmd {
	pool := c.pool
	region := c.instanceRegion
	volumeID := c.tracker.createdVolumeID
	instanceID := c.selectedInst.InstanceID
	return func() tea.Msg {
		ctx := context.Background()
		// Find next available device.
		devices, _ := awsClient.GetInstanceBlockDevices(ctx, pool, region, instanceID)
		device := awsClient.NextAvailableDevice(devices)
		err := awsClient.AttachVolume(ctx, pool, region, volumeID, instanceID, device)
		return ebsVolumeAttachedMsg{Err: err}
	}
}

func (c *EBSController) startSetupScript() tea.Cmd {
	pool := c.pool
	region := c.instanceRegion
	instanceID := c.selectedInst.InstanceID
	cfg := c.mountConfig
	volumeID := c.tracker.createdVolumeID

	// Get device name.
	devices, _ := awsClient.GetInstanceBlockDevices(context.Background(), pool, region, instanceID)
	device := awsClient.NextAvailableDevice(devices)
	// The device we actually used was found during attach — use the last assigned one.
	// For simplicity, re-derive it (it's deterministic).
	c.tracker.device = device

	return func() tea.Msg {
		script, err := ebs.SimpleMountScript(volumeID, device, cfg.MountPoint, cfg.Filesystem)
		if err != nil {
			return ebsSSMStartedMsg{Err: err}
		}

		timeout := 600 // 10 minutes
		cmdID, err := awsClient.StartSSMCommand(context.Background(), pool, region, instanceID, script, timeout)
		return ebsSSMStartedMsg{CommandID: cmdID, Err: err}
	}
}

func (c *EBSController) pollSSM() tea.Cmd {
	pool := c.pool
	region := c.instanceRegion
	commandID := c.ssmCommandID
	instanceID := c.selectedInst.InstanceID
	return func() tea.Msg {
		result, err := awsClient.PollSSMCommand(context.Background(), pool, region, commandID, instanceID)
		return ebsSSMPollResultMsg{Result: result, Err: err}
	}
}

func (c *EBSController) runDiscovery() tea.Cmd {
	pool := c.pool
	region := c.instanceRegion
	instanceID := c.selectedInst.InstanceID
	return func() tea.Msg {
		script, err := ebs.DiscoveryScript()
		if err != nil {
			return ebsDiscoveryDoneMsg{Err: err}
		}

		cmdID, err := awsClient.StartSSMCommand(context.Background(), pool, region, instanceID, script, 120)
		if err != nil {
			return ebsDiscoveryDoneMsg{Err: err}
		}

		// Poll until done (blocking in this goroutine is fine — it's a tea.Cmd).
		deadline := time.Now().Add(2 * time.Minute)
		for time.Now().Before(deadline) {
			time.Sleep(3 * time.Second)
			result, err := awsClient.PollSSMCommand(context.Background(), pool, region, cmdID, instanceID)
			if err != nil {
				return ebsDiscoveryDoneMsg{Err: err}
			}
			switch result.Status {
			case "Success":
				return ebsDiscoveryDoneMsg{Output: result.Stdout}
			case "Failed", "TimedOut":
				return ebsDiscoveryDoneMsg{Err: fmt.Errorf("discovery script %s: %s", result.Status, result.Stderr)}
			}
		}
		return ebsDiscoveryDoneMsg{Err: fmt.Errorf("discovery timed out")}
	}
}

func (c *EBSController) findManagedVolumes() tea.Cmd {
	pool := c.pool
	region := c.instanceRegion
	instanceID := c.selectedInst.InstanceID
	return func() tea.Msg {
		volumes, err := awsClient.FindManagedVolumes(context.Background(), pool, region, instanceID)
		if err != nil {
			return ebsDiscoveryDoneMsg{Err: err}
		}
		// Store and transition to cleanup preview — return as a special msg.
		// We'll handle this in a custom way.
		return cleanupVolumesFoundMsg{Volumes: volumes}
	}
}

type cleanupVolumesFoundMsg struct {
	Volumes []awsClient.EBSVolume
}

func (c *EBSController) executeCleanup() tea.Cmd {
	pool := c.pool
	region := c.instanceRegion
	instanceID := c.selectedInst.InstanceID
	volumes := c.managedVolumes

	return func() tea.Msg {
		ctx := context.Background()

		// ── Step 1: Unmount filesystems on the instance ────────────────
		// Must complete before detaching, otherwise the kernel holds stale mounts.

		// Collect mount points from tags.
		var mountPoints []string
		for _, v := range volumes {
			if mp, ok := v.Tags["MountPoint"]; ok && mp != "" {
				mountPoints = append(mountPoints, mp)
			}
		}

		// Fallback: if no mount point tags exist (older volumes), discover
		// mount points on the instance by matching volume IDs.
		if len(mountPoints) == 0 {
			mountPoints = c.discoverMountPointsForVolumes(ctx, volumes)
		}

		var scriptOutput string
		if len(mountPoints) > 0 {
			script, err := ebs.CleanupScript(mountPoints)
			if err != nil {
				return ebsCleanupDoneMsg{Err: fmt.Errorf("generate cleanup script: %w", err)}
			}

			cmdID, err := awsClient.StartSSMCommand(ctx, pool, region, instanceID, script, 120)
			if err != nil {
				return ebsCleanupDoneMsg{Err: fmt.Errorf("start cleanup script: %w", err)}
			}

			unmountOK := false
			deadline := time.Now().Add(2 * time.Minute)
			for time.Now().Before(deadline) {
				time.Sleep(3 * time.Second)
				result, err := awsClient.PollSSMCommand(ctx, pool, region, cmdID, instanceID)
				if err != nil {
					return ebsCleanupDoneMsg{Err: fmt.Errorf("poll cleanup script: %w", err)}
				}
				if result.Status == "Success" {
					scriptOutput = result.Stdout
					unmountOK = true
					break
				}
				if result.Status == "Failed" || result.Status == "TimedOut" {
					return ebsCleanupDoneMsg{
						Err: fmt.Errorf("unmount failed (script %s): %s — volumes NOT detached to avoid data loss",
							result.Status, result.Stderr),
					}
				}
			}
			if !unmountOK {
				return ebsCleanupDoneMsg{
					Err: fmt.Errorf("unmount timed out — volumes NOT detached to avoid data loss"),
				}
			}
		}

		// ── Step 2: Detach volumes ────────────────────────────────────
		// Only after unmount succeeds. DetachVolume waits for "available" state.

		var detachedIDs []string
		for _, vol := range volumes {
			if vol.State == "in-use" {
				if err := awsClient.DetachVolume(ctx, pool, region, vol.VolumeID, instanceID); err != nil {
					return ebsCleanupDoneMsg{
						Output: scriptOutput,
						Err:    fmt.Errorf("detach %s: %w — remaining volumes left attached", vol.VolumeID, err),
					}
				}
			}
			detachedIDs = append(detachedIDs, vol.VolumeID)
		}

		// ── Step 3: Delete volumes ────────────────────────────────────
		// Only after all detaches succeed.

		for _, volID := range detachedIDs {
			if err := awsClient.DeleteVolume(ctx, pool, region, volID); err != nil {
				return ebsCleanupDoneMsg{
					Output: scriptOutput,
					Err:    fmt.Errorf("delete %s: %w", volID, err),
				}
			}
		}

		scriptOutput += fmt.Sprintf("\n%d volume(s) unmounted, detached, and deleted", len(volumes))
		return ebsCleanupDoneMsg{Output: scriptOutput}
	}
}

func (c *EBSController) rollbackCmd() tea.Cmd {
	pool := c.pool
	tracker := c.tracker
	return func() tea.Msg {
		errs := tracker.rollback(context.Background(), pool)
		if len(errs) > 0 {
			return ebsDetachDeleteDoneMsg{Err: errs[0]}
		}
		return ebsDetachDeleteDoneMsg{}
	}
}

// discoverMountPointsForVolumes runs a small script on the instance to find
// mount points for volumes that lack a MountPoint tag (pre-tag volumes).
func (c *EBSController) discoverMountPointsForVolumes(ctx context.Context, volumes []awsClient.EBSVolume) []string {
	// Build a script that checks each NVMe device serial against the volume IDs
	// and reports the mount point if mounted.
	var volIDs []string
	for _, v := range volumes {
		volIDs = append(volIDs, v.VolumeID)
	}

	script := `#!/bin/bash
set -euo pipefail
for nvme_dev in /dev/nvme*n1; do
    [ -e "$nvme_dev" ] || continue
    serial=""
    if command -v nvme &>/dev/null; then
        serial=$(nvme id-ctrl "$nvme_dev" 2>/dev/null | grep -i '^sn' | awk '{print $NF}' | tr -d ' ')
    elif command -v lsblk &>/dev/null; then
        dev_name=$(basename "$nvme_dev")
        serial=$(lsblk -dn -o SERIAL "$nvme_dev" 2>/dev/null | tr -d ' ')
    fi
    [ -z "$serial" ] && continue
    mp=$(findmnt -n -o TARGET "$nvme_dev" 2>/dev/null || true)
    [ -z "$mp" ] && continue
    echo "$serial $mp"
done
`
	cmdID, err := awsClient.StartSSMCommand(ctx, c.pool, c.instanceRegion, c.selectedInst.InstanceID, script, 30)
	if err != nil {
		return nil
	}

	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		time.Sleep(2 * time.Second)
		result, err := awsClient.PollSSMCommand(ctx, c.pool, c.instanceRegion, cmdID, c.selectedInst.InstanceID)
		if err != nil {
			return nil
		}
		if result.Status == "Success" {
			return matchMountPoints(result.Stdout, volIDs)
		}
		if result.Status == "Failed" || result.Status == "TimedOut" {
			return nil
		}
	}
	return nil
}

// matchMountPoints parses "serial mountpoint" lines and returns mount points
// that correspond to the given volume IDs.
func matchMountPoints(output string, volIDs []string) []string {
	// Build a set of expected serials (vol-xxx -> volxxx).
	serialToVol := make(map[string]bool)
	for _, id := range volIDs {
		serial := strings.Replace(id, "vol-", "vol", 1)
		serial = strings.ReplaceAll(serial, "-", "")
		serialToVol[serial] = true
	}

	var mounts []string
	for _, line := range strings.Split(output, "\n") {
		parts := strings.SplitN(strings.TrimSpace(line), " ", 2)
		if len(parts) != 2 {
			continue
		}
		if serialToVol[parts[0]] {
			mounts = append(mounts, parts[1])
		}
	}
	return mounts
}

// ── Utility ────────────────────────────────────────────────────────────────

func regionFromAZ(az string) string {
	// us-east-1a -> us-east-1
	if len(az) > 0 {
		return az[:len(az)-1]
	}
	return az
}

func boolToOnOff(b bool) string {
	if b {
		return "on"
	}
	return "off"
}

func boolToYesNo(b bool) string {
	if b {
		return "Yes"
	}
	return "No"
}
