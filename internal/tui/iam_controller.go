package tui

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/charmbracelet/bubbles/spinner"
	"github.com/charmbracelet/bubbles/viewport"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	awsClient "github.pie.apple.com/nchillalemohan/cloudpilot/internal/aws"
	"github.pie.apple.com/nchillalemohan/cloudpilot/internal/config"
)

// IAM message types.
type (
	IAMRolesLoadedMsg struct {
		Roles []awsClient.IAMRole
		Err   error
	}
	IAMRoleDetailLoadedMsg struct {
		Detail *awsClient.IAMRoleDetail
		Err    error
	}
	IAMPolicyDocLoadedMsg struct {
		Policy *awsClient.IAMPolicyVersion
		Err    error
	}
	RefreshIAMRolesMsg struct{}
)

// IAMRoleSelectMsg is emitted by the list view when a role is selected.
type IAMRoleSelectMsg struct {
	Role awsClient.IAMRole
}

// iamPolicyListItem represents a single policy in the role detail view.
type iamPolicyListItem struct {
	Name     string
	Arn      string
	IsInline bool
	Document string // populated for inline policies
}

type iamCtrlState int

const (
	iamCtrlLoading       iamCtrlState = iota
	iamCtrlRolesList
	iamCtrlLoadingDetail
	iamCtrlRoleDetail
	iamCtrlLoadingPolicy
	iamCtrlPolicyDetail
)

// IAMController owns the IAM Roles browsing flow with 3-level drill-down.
type IAMController struct {
	pool   *awsClient.ClientPool
	config *config.Config

	state   iamCtrlState
	spinner spinner.Model
	done    bool

	width, height int

	viewer IAMRolesListModel

	// Role detail state.
	detailCache      map[string]*awsClient.IAMRoleDetail
	selectedRole     *awsClient.IAMRole
	roleDetail       *awsClient.IAMRoleDetail
	roleDetailVP     viewport.Model
	roleDetailReady  bool
	detailPolicies   []iamPolicyListItem
	detailCursor     int

	// Policy detail state.
	selectedPolicyName string
	selectedPolicyArn  string
	policyDetailVP     viewport.Model
	policyDetailReady  bool
}

func NewIAMController(pool *awsClient.ClientPool, cfg *config.Config) *IAMController {
	s := spinner.New()
	s.Spinner = spinner.Dot
	s.Style = lipgloss.NewStyle().Foreground(spinnerColor)

	return &IAMController{
		pool:        pool,
		config:      cfg,
		state:       iamCtrlLoading,
		spinner:     s,
		detailCache: make(map[string]*awsClient.IAMRoleDetail),
	}
}

func (c *IAMController) Init() tea.Cmd {
	return tea.Batch(c.spinner.Tick, c.fetchRoles())
}

func (c *IAMController) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		c.width = msg.Width
		c.height = msg.Height
		c.viewer.SetSize(msg.Width, msg.Height)
		if c.roleDetailReady {
			c.roleDetailVP.Width = msg.Width
			c.roleDetailVP.Height = max(msg.Height-6, 4)
		}
		if c.policyDetailReady {
			c.policyDetailVP.Width = msg.Width
			c.policyDetailVP.Height = max(msg.Height-6, 4)
		}
		return c, nil

	case IAMRolesLoadedMsg:
		if msg.Err != nil {
			c.state = iamCtrlRolesList
			c.viewer = NewIAMRolesListModel(nil, []error{msg.Err})
			c.viewer.SetSize(c.width, c.height)
			return c, nil
		}
		c.state = iamCtrlRolesList
		c.viewer = NewIAMRolesListModel(msg.Roles, nil)
		c.viewer.SetSize(c.width, c.height)
		return c, nil

	case IAMRoleSelectMsg:
		c.selectedRole = &msg.Role
		if cached, ok := c.detailCache[msg.Role.RoleName]; ok {
			c.roleDetail = cached
			c.buildDetailPolicies()
			c.state = iamCtrlRoleDetail
			c.renderRoleDetailViewport()
			return c, nil
		}
		c.state = iamCtrlLoadingDetail
		return c, tea.Batch(c.spinner.Tick, c.fetchRoleDetail(msg.Role.RoleName))

	case IAMRoleDetailLoadedMsg:
		if msg.Err != nil {
			// Go back to the list on error.
			c.state = iamCtrlRolesList
			return c, nil
		}
		c.detailCache[c.selectedRole.RoleName] = msg.Detail
		c.roleDetail = msg.Detail
		c.buildDetailPolicies()
		c.state = iamCtrlRoleDetail
		c.renderRoleDetailViewport()
		return c, nil

	case IAMPolicyDocLoadedMsg:
		if msg.Err != nil {
			c.state = iamCtrlRoleDetail
			return c, nil
		}
		c.state = iamCtrlPolicyDetail
		c.policyDetailVP = viewport.New(c.width, max(c.height-6, 4))
		c.policyDetailVP.SetContent(c.renderPolicyDetail(msg.Policy.PolicyName, msg.Policy.Document))
		c.policyDetailReady = true
		return c, nil

	case RefreshIAMRolesMsg:
		c.detailCache = make(map[string]*awsClient.IAMRoleDetail)
		c.state = iamCtrlLoading
		return c, tea.Batch(c.spinner.Tick, c.fetchRoles())

	case GoBackMsg:
		c.done = true
		return c, nil

	case spinner.TickMsg:
		if c.state == iamCtrlLoading || c.state == iamCtrlLoadingDetail || c.state == iamCtrlLoadingPolicy {
			var cmd tea.Cmd
			c.spinner, cmd = c.spinner.Update(msg)
			return c, cmd
		}
		return c, nil
	}

	switch c.state {
	case iamCtrlRolesList:
		_, cmd := c.viewer.Update(msg)
		return c, cmd

	case iamCtrlRoleDetail:
		return c.handleRoleDetailMsg(msg)

	case iamCtrlPolicyDetail:
		return c.handlePolicyDetailMsg(msg)
	}

	return c, nil
}

func (c *IAMController) handleRoleDetailMsg(msg tea.Msg) (tea.Model, tea.Cmd) {
	keyMsg, ok := msg.(tea.KeyMsg)
	if !ok {
		if c.roleDetailReady {
			var cmd tea.Cmd
			c.roleDetailVP, cmd = c.roleDetailVP.Update(msg)
			return c, cmd
		}
		return c, nil
	}

	switch keyMsg.String() {
	case "q":
		return c, tea.Quit
	case "esc":
		c.state = iamCtrlRolesList
		c.roleDetailReady = false
		return c, nil
	case "up", "k":
		if c.detailCursor > 0 {
			c.detailCursor--
			c.renderRoleDetailViewport()
		}
		return c, nil
	case "down", "j":
		if c.detailCursor < len(c.detailPolicies)-1 {
			c.detailCursor++
			c.renderRoleDetailViewport()
		}
		return c, nil
	case "enter":
		if len(c.detailPolicies) == 0 {
			return c, nil
		}
		p := c.detailPolicies[c.detailCursor]
		if p.IsInline {
			// Inline policy — document is already available.
			c.state = iamCtrlPolicyDetail
			c.selectedPolicyName = p.Name
			c.policyDetailVP = viewport.New(c.width, max(c.height-6, 4))
			c.policyDetailVP.SetContent(c.renderPolicyDetail(p.Name, p.Document))
			c.policyDetailReady = true
			return c, nil
		}
		// Managed policy — fetch the document.
		c.selectedPolicyName = p.Name
		c.selectedPolicyArn = p.Arn
		c.state = iamCtrlLoadingPolicy
		return c, tea.Batch(c.spinner.Tick, c.fetchPolicyDoc(p.Arn))
	}

	return c, nil
}

func (c *IAMController) handlePolicyDetailMsg(msg tea.Msg) (tea.Model, tea.Cmd) {
	keyMsg, ok := msg.(tea.KeyMsg)
	if !ok {
		if c.policyDetailReady {
			var cmd tea.Cmd
			c.policyDetailVP, cmd = c.policyDetailVP.Update(msg)
			return c, cmd
		}
		return c, nil
	}

	switch keyMsg.String() {
	case "q":
		return c, tea.Quit
	case "esc":
		c.state = iamCtrlRoleDetail
		c.policyDetailReady = false
		return c, nil
	}

	if c.policyDetailReady {
		var cmd tea.Cmd
		c.policyDetailVP, cmd = c.policyDetailVP.Update(keyMsg)
		return c, cmd
	}
	return c, nil
}

func (c *IAMController) View() string {
	switch c.state {
	case iamCtrlLoading:
		return "\n  " + c.spinner.View() + " Fetching IAM roles...\n"
	case iamCtrlRolesList:
		return c.viewer.View()
	case iamCtrlLoadingDetail:
		return "\n  " + c.spinner.View() + " Fetching role details...\n"
	case iamCtrlRoleDetail:
		return c.viewRoleDetail()
	case iamCtrlLoadingPolicy:
		return "\n  " + c.spinner.View() + " Fetching policy document...\n"
	case iamCtrlPolicyDetail:
		return c.viewPolicyDetail()
	}
	return ""
}

func (c *IAMController) SetSize(w, h int) {
	c.width = w
	c.height = h
	c.viewer.SetSize(w, h)
}

func (c *IAMController) Done() bool  { return c.done }
func (c *IAMController) Result() any { return nil }

func (c *IAMController) HelpKeys() string {
	switch c.state {
	case iamCtrlLoading, iamCtrlLoadingDetail, iamCtrlLoadingPolicy:
		return "ctrl+c quit"
	case iamCtrlRolesList:
		return "↑↓ navigate | ←→ pages | s sort | / search | r refresh | esc back | q quit"
	case iamCtrlRoleDetail:
		return "↑↓ select policy | enter view policy | esc back | q quit"
	case iamCtrlPolicyDetail:
		return "↑↓ scroll | esc back | q quit"
	}
	return ""
}

// buildDetailPolicies constructs the combined list of managed + inline policies.
func (c *IAMController) buildDetailPolicies() {
	c.detailPolicies = nil
	c.detailCursor = 0

	if c.roleDetail == nil {
		return
	}

	for _, p := range c.roleDetail.AttachedPolicies {
		c.detailPolicies = append(c.detailPolicies, iamPolicyListItem{
			Name: p.PolicyName,
			Arn:  p.PolicyArn,
		})
	}
	for _, p := range c.roleDetail.InlinePolicies {
		c.detailPolicies = append(c.detailPolicies, iamPolicyListItem{
			Name:     p.PolicyName,
			IsInline: true,
			Document: p.PolicyDocument,
		})
	}
}

// policyTag returns the display tag for a policy: [AWS], [CUS], or [INL].
func policyTag(item iamPolicyListItem) string {
	if item.IsInline {
		return "[INL]"
	}
	if strings.Contains(item.Arn, ":aws:policy/") {
		return "[AWS]"
	}
	return "[CUS]"
}

// renderRoleDetailViewport builds and sets the role detail viewport content.
func (c *IAMController) renderRoleDetailViewport() {
	content := c.buildRoleDetailContent()
	c.roleDetailVP = viewport.New(c.width, max(c.height-6, 4))
	c.roleDetailVP.SetContent(content)
	c.roleDetailReady = true
}

func (c *IAMController) buildRoleDetailContent() string {
	role := c.selectedRole
	if role == nil {
		return ""
	}

	var b strings.Builder

	// Role metadata.
	b.WriteString(activeItemStyle.Render("  ARN:") + helpStyle.Render("            "+role.Arn) + "\n")
	b.WriteString(activeItemStyle.Render("  Created:") + helpStyle.Render("        "+role.CreateDate.Format("2006-01-02 15:04")) + "\n")

	lastUsed := "-"
	if !role.LastUsedDate.IsZero() {
		lastUsed = role.LastUsedDate.Format("2006-01-02")
		if role.LastUsedRegion != "" {
			lastUsed += " (" + role.LastUsedRegion + ")"
		}
	}
	b.WriteString(activeItemStyle.Render("  Last Used:") + helpStyle.Render("      "+lastUsed) + "\n")

	b.WriteString(activeItemStyle.Render("  Max Session:") + helpStyle.Render(fmt.Sprintf("    %ds", role.MaxSessionDuration)) + "\n")
	b.WriteString(activeItemStyle.Render("  Path:") + helpStyle.Render("           "+role.Path) + "\n")

	if role.Description != "" {
		b.WriteString(activeItemStyle.Render("  Description:") + helpStyle.Render("    "+role.Description) + "\n")
	}

	b.WriteString("\n")

	// Trust policy.
	b.WriteString(activeItemStyle.Render("  Trust Policy:") + "\n")
	trustDoc := prettyJSON(role.TrustPolicy)
	for _, line := range strings.Split(trustDoc, "\n") {
		b.WriteString(helpStyle.Render("    "+line) + "\n")
	}

	b.WriteString("\n")

	// Policies list.
	b.WriteString(activeItemStyle.Render("  Policies:") + "\n")
	if len(c.detailPolicies) == 0 {
		b.WriteString(helpStyle.Render("    (none)") + "\n")
	} else {
		for i, p := range c.detailPolicies {
			tag := policyTag(p)
			prefix := "    "
			if i == c.detailCursor {
				prefix = activeItemStyle.Render("  ▸ ")
			}
			label := fmt.Sprintf("%s %s", tag, p.Name)
			if i == c.detailCursor {
				b.WriteString(prefix + selectedStyle.Render(label) + "\n")
			} else {
				b.WriteString(prefix + helpStyle.Render(label) + "\n")
			}
		}
	}

	return b.String()
}

func (c *IAMController) viewRoleDetail() string {
	var b strings.Builder

	roleName := ""
	if c.selectedRole != nil {
		roleName = c.selectedRole.RoleName
	}

	b.WriteString(titleStyle.Render(" IAM Role: "+roleName))
	b.WriteString("\n")

	sepLen := c.width - 4
	if sepLen < 20 {
		sepLen = 20
	}
	sepStyle := lipgloss.NewStyle().Foreground(catSurface2)
	b.WriteString(sepStyle.Render("  " + strings.Repeat("\u2500", sepLen)))
	b.WriteString("\n")

	if c.roleDetailReady {
		b.WriteString(c.roleDetailVP.View())
	}

	return b.String()
}

// renderPolicyDetail builds the content string for a policy document view.
func (c *IAMController) renderPolicyDetail(name, document string) string {
	var b strings.Builder

	doc := prettyJSON(document)
	for _, line := range strings.Split(doc, "\n") {
		b.WriteString("  " + line + "\n")
	}

	return b.String()
}

func (c *IAMController) viewPolicyDetail() string {
	var b strings.Builder

	b.WriteString(titleStyle.Render(" Policy: " + c.selectedPolicyName))
	b.WriteString("\n")
	b.WriteString(warningStyle.Render("  \u26a0 Policy document visible in terminal scrollback"))
	b.WriteString("\n\n")

	if c.policyDetailReady {
		b.WriteString(c.policyDetailVP.View())
	}

	return b.String()
}

// prettyJSON attempts to pretty-print a JSON string. If it fails, returns the input as-is.
func prettyJSON(s string) string {
	var raw any
	if err := json.Unmarshal([]byte(s), &raw); err != nil {
		return s
	}
	pretty, err := json.MarshalIndent(raw, "", "  ")
	if err != nil {
		return s
	}
	return string(pretty)
}

// ── AWS fetch commands ───────────────────────────────────────────────────────

func (c *IAMController) fetchRoles() tea.Cmd {
	pool := c.pool
	return func() tea.Msg {
		if pool == nil {
			return IAMRolesLoadedMsg{Err: errors.New("AWS client not initialized")}
		}
		ctx := context.Background()
		roles, err := awsClient.FetchRoles(ctx, pool)
		if err != nil {
			return IAMRolesLoadedMsg{Roles: roles, Err: err}
		}
		return IAMRolesLoadedMsg{Roles: roles}
	}
}

func (c *IAMController) fetchRoleDetail(roleName string) tea.Cmd {
	pool := c.pool
	return func() tea.Msg {
		ctx := context.Background()
		detail, err := awsClient.FetchRoleDetail(ctx, pool, roleName)
		if err != nil {
			return IAMRoleDetailLoadedMsg{Detail: detail, Err: err}
		}
		return IAMRoleDetailLoadedMsg{Detail: detail}
	}
}

func (c *IAMController) fetchPolicyDoc(policyArn string) tea.Cmd {
	pool := c.pool
	return func() tea.Msg {
		ctx := context.Background()
		pv, err := awsClient.FetchManagedPolicyDocument(ctx, pool, policyArn)
		if err != nil {
			return IAMPolicyDocLoadedMsg{Err: err}
		}
		return IAMPolicyDocLoadedMsg{Policy: pv}
	}
}
