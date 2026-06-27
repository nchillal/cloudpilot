# Plan 2 — Action Pad Framework Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use `superpowers:subagent-driven-development` (recommended) or `superpowers:executing-plans` to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Ship the universal mutation UX shared by every Plan 4 inspector that exposes write actions — dry-run by default, mode toggle, action menu with IAM-cap gating, typed-confirmation modal, blast-radius preview, audit-on-every-attempt, bulk-action result modal with retry-failed-only, panic-safety wrapper around AppModel.Update. No concrete inspector actions ship in Plan 2; instead Plan 2 establishes the framework and the spec §9.4 "DRY-RUN safety contract" test pattern using a `noopAction` fixture, so Plan 4 inherits a known-good template.

**Architecture:** Add `internal/tui/actionpad/` package with the `Action` interface, ActionMenu/TypedConfirm/BulkResult modals, and execute orchestration. Wire a global `ctrl+a` mode toggle in AppModel. Wrap `AppModel.Update` with `recover()` for panic safety (spec §8.7). Reuse Plan 0's `modal.Stack` substrate — Action Pad modals push onto the same stack the AuthExpired modal lives on. The `Action.RequiredIAM()` method becomes the per-action gating source of truth, displacing Plan 0's static `SREActions` for runtime gating (the static list stays as the startup-time read-only-banner heuristic).

**Tech Stack:** Go 1.26, Bubble Tea, lipgloss. No new AWS SDK dependencies.

**Related spec:** `docs/superpowers/specs/2026-05-25-cloudpilot-sre-features-design.md` sections 5.3, 5.4 (IAM gating), 8.4 (action execution failures), 8.6 (audit fail-open), 8.7 (panic safety), 8.11 (Ctrl+C mid-action), 9.4 (critical tests).

**Depends on:** Plan 0 (foundation) merged. Plan 1 (Triage Console) optional but recommended — its `setStatus` precedent is reused for action result toasts.

---

## Preconditions

1. Plan 0 merged. `session.State.Mode`, `audit.Writer`, `modal.Stack`, `RenderModeIndicator`, `awserr.Classify` all exist.
2. `go build ./...` and `go test ./...` pass.
3. *Not required:* Plan 1. If Plan 1 isn't merged, Task 11 (refresh-on-success-only message) uses a generic name and Plan 4 inspectors can still adopt; otherwise the message integrates with TriageController's existing `SetStatus` precedent.

---

## File Structure

```
internal/
└── tui/
    ├── actionpad/
    │   ├── action.go               # NEW — Action interface, ActionResult, helper types
    │   ├── menu.go                 # NEW — ActionMenu modal
    │   ├── menu_test.go            # NEW — IAM gating, navigation
    │   ├── confirm.go              # NEW — TypedConfirmModal
    │   ├── confirm_test.go         # NEW — typing flow, last-6-chars match
    │   ├── result.go               # NEW — BulkResultModal
    │   ├── result_test.go          # NEW — aggregation, retry-failed-only
    │   ├── execute.go              # NEW — orchestration: blast-radius → confirm → execute → audit → refresh
    │   ├── execute_test.go         # NEW — DRY-RUN safety contract (CRITICAL — spec §9.4)
    │   ├── cancel.go               # NEW — cancellation flag for bulk actions
    │   └── recover.go              # NEW — panic safety wrapper
    ├── app.go                       # MODIFIED — ctrl+a global toggle, ActionMenu push helper, panic wrapper
    ├── feature.go                   # MODIFIED — doc comment: optional ActionProvider extension
    └── statusbar.go                 # MODIFIED — render bulk-action progress when active

docs/
└── superpowers/
    └── conventions/
        └── testing.md               # MODIFIED — append "DRY-RUN safety contract" section
```

---

## Task Breakdown

### Task 1: Action interface and result types

**Files:**
- Create: `internal/tui/actionpad/action.go`

- [ ] **Step 1: Write the package**

```go
// Package actionpad provides the universal mutation UX shared by every
// CloudPilot inspector that exposes write actions. Actions are dry-run
// by default; the user toggles APPLY mode with ctrl+a (visible in the
// status bar). Each action declares its required IAM permissions, a
// human-readable blast-radius preview, and an Execute method that honors
// the current Mode. Concrete Action implementations live in their
// respective inspector packages (Plan 4).
package actionpad

import (
	"context"

	"github.com/nchillal/cloudpilot/internal/audit"
	"github.com/nchillal/cloudpilot/internal/session"
)

// Action represents one mutation a user can apply to one or more selected
// resources. Implementations live in inspector packages. Bulk actions are
// modeled as one Action whose Execute iterates internally OR as multiple
// Actions executed serially by the framework — see execute.go.
type Action interface {
	// Label is the menu item text, e.g. "Reboot instance".
	Label() string

	// Resource is the resource identifier the action targets, e.g.
	// "i-0abc". Used by audit entries and the typed-confirm modal.
	Resource() string

	// Service is the AWS service short name, e.g. "ec2". Used by audit
	// entries and inspector routing.
	Service() string

	// RequiredIAM returns the IAM action names this Action needs. Used to
	// gate the menu against session.IAMCaps. Multiple entries are AND-ed;
	// all must be allowed for the action to be enabled.
	RequiredIAM() []string

	// NeedsConfirmation returns true if the action should prompt the user
	// to type the resource ID (or last 6 chars) before executing. All
	// destructive actions (terminate, delete, drain, rotate, purge) return
	// true; non-destructive ones (reboot, refresh) may return false.
	NeedsConfirmation() bool

	// BlastRadius returns a human-readable preview of what Execute will
	// affect. Examples: "Will affect: 1 instance, 0 dependent ASGs",
	// "12 healthy targets, 0 unhealthy will be drained". Called once
	// after the user selects the action and before the typed-confirm
	// modal. May make read-only API calls. If err is non-nil the user
	// sees the classified error and the menu returns.
	BlastRadius(ctx context.Context) (string, error)

	// Execute performs the action. In DryRun mode it MUST NOT make any
	// mutating AWS call — it may make read-only calls to assemble a
	// preview message. In Apply mode it makes the real call. The returned
	// ActionResult is recorded in the audit log regardless of mode.
	//
	// CRITICAL: every concrete Action MUST have a test asserting DryRun
	// makes no mutating call. See execute_test.go for the contract.
	Execute(ctx context.Context, mode session.Mode) ActionResult
}

// ActionResult is the outcome of a single Action.Execute call.
type ActionResult struct {
	OK         bool         // true iff the operation succeeded (Apply) or dry-ran cleanly
	Msg        string       // user-facing summary, e.g. "Rebooted i-0abc"
	Err        error        // populated on failure; Classify() for category
	AuditEntry audit.Entry  // pre-populated entry (TS/IAMArn/Mode set by framework)
}

// BulkResult aggregates per-resource ActionResults for a bulk action.
type BulkResult struct {
	Succeeded []ActionResult
	Failed    []ActionResult
	Skipped   []string // resource IDs skipped via cancellation
}

// MenuEntry is one row in the ActionMenu modal. Disabled entries are
// shown grayed out with the tooltip in NeedsIAM.
type MenuEntry struct {
	Action   Action
	Enabled  bool
	NeedsIAM string // populated when Enabled is false, e.g. "ec2:RebootInstances"
}

// BuildMenu inspects the action's RequiredIAM against the session caps and
// returns a MenuEntry. If session or IAMCaps is nil the action is enabled
// permissively (spec §8.2 row 3: failures surface at execute time).
func BuildMenu(a Action, sess *session.State) MenuEntry {
	if sess == nil || sess.IAMCaps == nil {
		return MenuEntry{Action: a, Enabled: true}
	}
	for _, need := range a.RequiredIAM() {
		if !sess.IAMCaps[need] {
			return MenuEntry{Action: a, Enabled: false, NeedsIAM: need}
		}
	}
	return MenuEntry{Action: a, Enabled: true}
}
```

- [ ] **Step 2: Verify build**

```bash
go build ./internal/tui/actionpad
```

Expected: PASS.

- [ ] **Step 3: Commit**

```bash
git add internal/tui/actionpad/action.go
git commit -m "feat(actionpad): Action interface, ActionResult, BuildMenu gating"
```

---

### Task 2: BuildMenu IAM gating tests

**Files:**
- Create: `internal/tui/actionpad/menu_test.go`

- [ ] **Step 1: Write the failing tests**

```go
package actionpad

import (
	"context"
	"testing"

	"github.com/nchillal/cloudpilot/internal/session"
)

// noopAction is the universal test fixture. It satisfies Action without
// touching AWS. Other tests reuse this — single source of truth.
type noopAction struct {
	label       string
	resource    string
	service     string
	iam         []string
	confirm     bool
	blastReturn string
	blastErr    error
	execCalls   int
}

func (a *noopAction) Label() string                                 { return a.label }
func (a *noopAction) Resource() string                              { return a.resource }
func (a *noopAction) Service() string                               { return a.service }
func (a *noopAction) RequiredIAM() []string                         { return a.iam }
func (a *noopAction) NeedsConfirmation() bool                       { return a.confirm }
func (a *noopAction) BlastRadius(_ context.Context) (string, error) { return a.blastReturn, a.blastErr }
func (a *noopAction) Execute(_ context.Context, mode session.Mode) ActionResult {
	a.execCalls++
	return ActionResult{OK: true, Msg: "ok"}
}

func TestBuildMenu_NilSessionPermissive(t *testing.T) {
	a := &noopAction{label: "Reboot", iam: []string{"ec2:RebootInstances"}}
	got := BuildMenu(a, nil)
	if !got.Enabled {
		t.Errorf("expected enabled when session is nil")
	}
}

func TestBuildMenu_NilCapsPermissive(t *testing.T) {
	a := &noopAction{label: "Reboot", iam: []string{"ec2:RebootInstances"}}
	got := BuildMenu(a, &session.State{Profile: "p"})
	if !got.Enabled {
		t.Errorf("expected enabled when IAMCaps is nil (Simulate failed → permissive)")
	}
}

func TestBuildMenu_AllAllowed(t *testing.T) {
	a := &noopAction{label: "Reboot", iam: []string{"ec2:RebootInstances"}}
	caps := map[string]bool{"ec2:RebootInstances": true}
	got := BuildMenu(a, &session.State{IAMCaps: caps})
	if !got.Enabled {
		t.Errorf("expected enabled")
	}
}

func TestBuildMenu_OneDeniedDisables(t *testing.T) {
	a := &noopAction{label: "Force failover", iam: []string{"rds:RebootDBInstance", "rds:FailoverDBCluster"}}
	caps := map[string]bool{"rds:RebootDBInstance": true, "rds:FailoverDBCluster": false}
	got := BuildMenu(a, &session.State{IAMCaps: caps})
	if got.Enabled {
		t.Errorf("expected disabled when any required IAM is denied")
	}
	if got.NeedsIAM != "rds:FailoverDBCluster" {
		t.Errorf("expected NeedsIAM to name the missing action, got %q", got.NeedsIAM)
	}
}

func TestBuildMenu_AllDenied(t *testing.T) {
	a := &noopAction{label: "Terminate", iam: []string{"ec2:TerminateInstances"}}
	caps := map[string]bool{"ec2:TerminateInstances": false}
	got := BuildMenu(a, &session.State{IAMCaps: caps})
	if got.Enabled {
		t.Errorf("expected disabled")
	}
}
```

- [ ] **Step 2: Run tests**

```bash
go test ./internal/tui/actionpad -v -run TestBuildMenu
```

Expected: all 5 PASS.

- [ ] **Step 3: Commit**

```bash
git add internal/tui/actionpad/menu_test.go
git commit -m "test(actionpad): BuildMenu IAM gating with noopAction fixture"
```

---

### Task 3: ActionMenu modal

**Files:**
- Create: `internal/tui/actionpad/menu.go`

- [ ] **Step 1: Write the menu modal**

```go
package actionpad

import (
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/nchillal/cloudpilot/internal/tui/modal"
)

// MenuSelectedMsg is emitted when the user picks an enabled action.
// AppModel routes it back to actionpad.Execute (Task 8).
type MenuSelectedMsg struct {
	Action Action
}

// MenuDismissedMsg is emitted when the user presses esc with no selection.
type MenuDismissedMsg struct{}

var (
	menuItemStyle    = lipgloss.NewStyle().Padding(0, 1)
	menuItemActive   = menuItemStyle.Background(lipgloss.Color("#313244")).Bold(true)
	menuItemDisabled = menuItemStyle.Foreground(lipgloss.Color("#6c7086"))
	menuTooltipStyle = lipgloss.NewStyle().Foreground(lipgloss.Color("#fab387")).Italic(true)
	menuBorderStyle  = lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).Padding(1, 2)
)

// ActionMenu is a Modal that lists MenuEntry rows. Pressing j/k navigates;
// enter selects an enabled action; esc dismisses.
type ActionMenu struct {
	entries []MenuEntry
	cursor  int
	done    bool
}

// NewMenu constructs an ActionMenu from a slice of entries. Disabled
// entries are kept in the list so the user sees what they're missing.
func NewMenu(entries []MenuEntry) *ActionMenu {
	return &ActionMenu{entries: entries}
}

// Update implements modal.Modal.
func (m *ActionMenu) Update(msg tea.Msg) (modal.Modal, tea.Cmd, bool) {
	k, ok := msg.(tea.KeyMsg)
	if !ok {
		return m, nil, false
	}
	switch k.String() {
	case "esc":
		m.done = true
		return m, func() tea.Msg { return MenuDismissedMsg{} }, false
	case "j", "down":
		if m.cursor < len(m.entries)-1 {
			m.cursor++
		}
	case "k", "up":
		if m.cursor > 0 {
			m.cursor--
		}
	case "enter":
		if m.cursor < len(m.entries) {
			e := m.entries[m.cursor]
			if e.Enabled {
				m.done = true
				return m, func() tea.Msg { return MenuSelectedMsg{Action: e.Action} }, false
			}
		}
	}
	return m, nil, false
}

// View implements modal.Modal.
func (m *ActionMenu) View() string {
	var b strings.Builder
	b.WriteString("Actions\n\n")
	for i, e := range m.entries {
		var line string
		if e.Enabled {
			style := menuItemStyle
			if i == m.cursor {
				style = menuItemActive
			}
			line = style.Render(e.Action.Label())
		} else {
			line = menuItemDisabled.Render(e.Action.Label()) +
				"  " + menuTooltipStyle.Render("needs "+e.NeedsIAM)
		}
		b.WriteString(line + "\n")
	}
	b.WriteString("\n[enter] select   [esc] cancel")
	return menuBorderStyle.Render(b.String())
}

// Done implements modal.Modal.
func (m *ActionMenu) Done() bool { return m.done }
```

- [ ] **Step 2: Verify build**

```bash
go build ./internal/tui/actionpad
```

Expected: PASS.

- [ ] **Step 3: Commit**

```bash
git add internal/tui/actionpad/menu.go
git commit -m "feat(actionpad): ActionMenu modal with j/k navigation and gray-disabled"
```

---

### Task 4: TypedConfirmModal

**Files:**
- Create: `internal/tui/actionpad/confirm.go`

- [ ] **Step 1: Write the confirm modal**

```go
package actionpad

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/nchillal/cloudpilot/internal/tui/modal"
)

// ConfirmedMsg is emitted when the user types a matching string and presses enter.
type ConfirmedMsg struct {
	Action Action
}

// ConfirmCancelledMsg is emitted on esc.
type ConfirmCancelledMsg struct{}

var confirmInputStyle = lipgloss.NewStyle().Foreground(lipgloss.Color("#f9e2af"))
var confirmErrStyle = lipgloss.NewStyle().Foreground(lipgloss.Color("#f38ba8"))

// TypedConfirmModal prompts the user to type a resource ID (or its last
// 6 characters) before allowing a destructive action. Matching is
// case-insensitive: the user typing "i-0abc1234" matches a resource ID
// of "I-0ABC1234"; typing "abc123" matches the suffix.
type TypedConfirmModal struct {
	action  Action
	preview string
	input   textinput.Model
	errMsg  string
	done    bool
}

// NewConfirm builds a TypedConfirmModal for an action with an optional
// blast-radius preview string to display.
func NewConfirm(a Action, preview string) *TypedConfirmModal {
	ti := textinput.New()
	ti.Placeholder = a.Resource()
	ti.Focus()
	ti.CharLimit = 128
	return &TypedConfirmModal{action: a, preview: preview, input: ti}
}

// Update implements modal.Modal.
func (m *TypedConfirmModal) Update(msg tea.Msg) (modal.Modal, tea.Cmd, bool) {
	k, ok := msg.(tea.KeyMsg)
	if !ok {
		return m, nil, false
	}
	switch k.String() {
	case "esc":
		m.done = true
		return m, func() tea.Msg { return ConfirmCancelledMsg{} }, false
	case "enter":
		typed := strings.TrimSpace(m.input.Value())
		if typed == "" {
			m.errMsg = "type the resource ID to confirm"
			return m, nil, false
		}
		if !matchesResource(typed, m.action.Resource()) {
			m.errMsg = "input does not match resource"
			return m, nil, false
		}
		m.done = true
		return m, func() tea.Msg { return ConfirmedMsg{Action: m.action} }, false
	default:
		var cmd tea.Cmd
		m.input, cmd = m.input.Update(msg)
		m.errMsg = ""
		return m, cmd, false
	}
}

// matchesResource is case-insensitive. Accepts either the full resource ID
// or the last 6 characters (per spec §5.3 "type the resource ID or last 6
// characters"). A 6-character resource ID matches as both forms.
func matchesResource(typed, resource string) bool {
	t := strings.ToLower(strings.TrimSpace(typed))
	r := strings.ToLower(resource)
	if t == r {
		return true
	}
	if len(r) >= 6 && len(t) == 6 && r[len(r)-6:] == t {
		return true
	}
	return false
}

// View implements modal.Modal.
func (m *TypedConfirmModal) View() string {
	var b strings.Builder
	b.WriteString(fmt.Sprintf("Confirm: %s\n\n", m.action.Label()))
	if m.preview != "" {
		b.WriteString(m.preview + "\n\n")
	}
	b.WriteString(fmt.Sprintf("Type %s (or last 6 chars) to confirm:\n\n",
		confirmInputStyle.Render(m.action.Resource())))
	b.WriteString("  " + m.input.View())
	if m.errMsg != "" {
		b.WriteString("\n\n" + confirmErrStyle.Render("✗ "+m.errMsg))
	}
	b.WriteString("\n\n[enter] confirm   [esc] cancel")
	return menuBorderStyle.Render(b.String())
}

// Done implements modal.Modal.
func (m *TypedConfirmModal) Done() bool { return m.done }
```

- [ ] **Step 2: Verify build**

```bash
go build ./internal/tui/actionpad
```

Expected: PASS.

- [ ] **Step 3: Commit**

```bash
git add internal/tui/actionpad/confirm.go
git commit -m "feat(actionpad): TypedConfirmModal with case-insensitive last-6-chars match"
```

---

### Task 5: TypedConfirmModal tests

**Files:**
- Create: `internal/tui/actionpad/confirm_test.go`

- [ ] **Step 1: Write the failing tests**

```go
package actionpad

import (
	"testing"
)

func TestMatchesResource_FullCaseInsensitive(t *testing.T) {
	if !matchesResource("I-0ABC1234", "i-0abc1234") {
		t.Errorf("case-insensitive full match should succeed")
	}
}

func TestMatchesResource_LastSixChars(t *testing.T) {
	if !matchesResource("abc123", "i-09xyz-abc123") {
		t.Errorf("last 6 char match should succeed")
	}
}

func TestMatchesResource_LastSixCaseInsensitive(t *testing.T) {
	if !matchesResource("ABC123", "i-09xyz-abc123") {
		t.Errorf("case-insensitive last 6 char match should succeed")
	}
}

func TestMatchesResource_WrongInputRejected(t *testing.T) {
	if matchesResource("wrong", "i-0abc1234") {
		t.Errorf("wrong input should not match")
	}
}

func TestMatchesResource_PartialPrefixRejected(t *testing.T) {
	if matchesResource("i-0abc", "i-0abc1234") {
		t.Errorf("partial prefix (not last 6) should not match")
	}
}

func TestMatchesResource_WhitespaceTrimmed(t *testing.T) {
	if !matchesResource("  i-0abc1234  ", "i-0abc1234") {
		t.Errorf("surrounding whitespace should be trimmed")
	}
}

func TestMatchesResource_EmptyInputRejected(t *testing.T) {
	if matchesResource("", "i-0abc1234") {
		t.Errorf("empty input should not match")
	}
}

func TestMatchesResource_ShortResourceFullMatchOnly(t *testing.T) {
	// A 6-char resource matches as both full and last-6 (same string).
	if !matchesResource("abc123", "abc123") {
		t.Errorf("6-char resource should match itself")
	}
}
```

- [ ] **Step 2: Run tests**

```bash
go test ./internal/tui/actionpad -v -run TestMatchesResource
```

Expected: all 8 PASS.

- [ ] **Step 3: Commit**

```bash
git add internal/tui/actionpad/confirm_test.go
git commit -m "test(actionpad): TypedConfirmModal match rules"
```

---

### Task 6: Bulk result modal

**Files:**
- Create: `internal/tui/actionpad/result.go`

- [ ] **Step 1: Write the bulk result modal**

```go
package actionpad

import (
	"fmt"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/nchillal/cloudpilot/internal/tui/modal"
)

// RetryFailedMsg is emitted when the user presses R to retry only the
// failed resources from a bulk action. AppModel re-dispatches the actions
// via ExecuteBulk.
type RetryFailedMsg struct {
	Failed []Action
}

// ResultDismissedMsg is emitted on esc.
type ResultDismissedMsg struct{}

var (
	resultOKStyle      = lipgloss.NewStyle().Foreground(lipgloss.Color("#a6e3a1"))
	resultFailStyle    = lipgloss.NewStyle().Foreground(lipgloss.Color("#f38ba8"))
	resultSkipStyle    = lipgloss.NewStyle().Foreground(lipgloss.Color("#fab387"))
	resultDetailStyle  = lipgloss.NewStyle().Foreground(lipgloss.Color("#a6adc8"))
	resultCancelStyle  = lipgloss.NewStyle().Foreground(lipgloss.Color("#fab387")).Bold(true)
)

// BulkResultModal summarizes the outcome of a bulk action. Pairs the
// per-resource ActionResults with the original Action slice so retry-
// failed-only can re-dispatch the actual Action objects (not just resource
// IDs). The orchestrator (execute.go) passes both together via NewBulkResult.
//
// Offers [R] retry-failed-only and [esc] dismiss. The retry path
// reconstructs the failed-Action slice by matching ActionResult.AuditEntry.Resource
// against the original Actions' Resource(); a parallel-slice design avoids
// brittle string matching at the cost of holding more state.
type BulkResultModal struct {
	result    BulkResult
	originals []Action // parallel to result.Failed-or-not for retry lookup
	cancelled bool      // true if Skipped > 0 — triggers "Cancelled." prefix
	done      bool
}

// NewBulkResult builds a result modal. originals must be the full Action
// slice that was passed to ExecuteBulk so retry can rebuild the failed subset.
func NewBulkResult(r BulkResult, originals []Action) *BulkResultModal {
	return &BulkResultModal{
		result:    r,
		originals: originals,
		cancelled: len(r.Skipped) > 0,
	}
}

func (m *BulkResultModal) Update(msg tea.Msg) (modal.Modal, tea.Cmd, bool) {
	k, ok := msg.(tea.KeyMsg)
	if !ok {
		return m, nil, false
	}
	switch strings.ToLower(k.String()) {
	case "esc":
		m.done = true
		return m, func() tea.Msg { return ResultDismissedMsg{} }, false
	case "r":
		if len(m.result.Failed) == 0 {
			return m, nil, false
		}
		// Rebuild the failed Action subset by matching resource IDs.
		failedResources := make(map[string]bool, len(m.result.Failed))
		for _, r := range m.result.Failed {
			failedResources[r.AuditEntry.Resource] = true
		}
		failedActions := make([]Action, 0, len(m.result.Failed))
		for _, a := range m.originals {
			if failedResources[a.Resource()] {
				failedActions = append(failedActions, a)
			}
		}
		m.done = true
		return m, func() tea.Msg { return RetryFailedMsg{Failed: failedActions} }, false
	}
	return m, nil, false
}

func (m *BulkResultModal) View() string {
	var b strings.Builder
	if m.cancelled {
		b.WriteString(resultCancelStyle.Render("Cancelled."))
		b.WriteString("\n")
	}
	if len(m.result.Succeeded) > 0 {
		b.WriteString(resultOKStyle.Render(fmt.Sprintf("✓ %d succeeded", len(m.result.Succeeded))))
		b.WriteString("\n")
	}
	if len(m.result.Failed) > 0 {
		b.WriteString(resultFailStyle.Render(fmt.Sprintf("✗ %d failed:", len(m.result.Failed))))
		b.WriteString("\n")
		for _, r := range m.result.Failed {
			b.WriteString(resultDetailStyle.Render(fmt.Sprintf("    %-12s %s",
				r.AuditEntry.Resource, errStr(r.Err))))
			b.WriteString("\n")
		}
	}
	if len(m.result.Skipped) > 0 {
		b.WriteString(resultSkipStyle.Render(fmt.Sprintf("⊘ %d skipped (cancelled)", len(m.result.Skipped))))
		b.WriteString("\n")
	}
	b.WriteString("\n")
	if len(m.result.Failed) > 0 {
		b.WriteString("[R] retry failed only   ")
	}
	b.WriteString("[esc] dismiss")
	return menuBorderStyle.Render(b.String())
}

func (m *BulkResultModal) Done() bool { return m.done }

func errStr(e error) string {
	if e == nil {
		return ""
	}
	return e.Error()
}
```

- [ ] **Step 2: Verify build**

```bash
go build ./internal/tui/actionpad
```

Expected: PASS.

- [ ] **Step 3: Commit**

```bash
git add internal/tui/actionpad/result.go
git commit -m "feat(actionpad): BulkResultModal with retry-failed-only"
```

---

### Task 7: Cancellation flag

**Files:**
- Create: `internal/tui/actionpad/cancel.go`

- [ ] **Step 1: Write the cancellation primitive**

```go
package actionpad

import "sync/atomic"

// Canceller is shared between the framework (which checks it between bulk
// iterations) and the cancellation source (AppModel's ctrl+c handler when
// a bulk action is in flight). Atomic so the check is lock-free.
type Canceller struct {
	cancelled atomic.Bool
}

// NewCanceller returns a new Canceller in non-cancelled state.
func NewCanceller() *Canceller { return &Canceller{} }

// Cancel sets the flag.
func (c *Canceller) Cancel() { c.cancelled.Store(true) }

// IsCancelled reports the current state.
func (c *Canceller) IsCancelled() bool { return c.cancelled.Load() }
```

- [ ] **Step 2: Verify build**

```bash
go build ./internal/tui/actionpad
```

Expected: PASS.

- [ ] **Step 3: Commit**

```bash
git add internal/tui/actionpad/cancel.go
git commit -m "feat(actionpad): atomic Canceller for bulk action interruption"
```

---

### Task 8: Execute orchestration

**Files:**
- Create: `internal/tui/actionpad/execute.go`

- [ ] **Step 1: Write the orchestration (final state — paste exactly)**

```go
package actionpad

import (
	"context"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/nchillal/cloudpilot/internal/audit"
	"github.com/nchillal/cloudpilot/internal/aws/awserr"
	"github.com/nchillal/cloudpilot/internal/session"
)

// ExecutedMsg is emitted after a single-resource action completes (success
// or failure). AppModel routes it to the active inspector for
// refresh-on-success-only and toast display.
type ExecutedMsg struct {
	Action Action
	Result ActionResult
}

// BulkStartedMsg is emitted at the start of a bulk action, before any
// Action.Execute call. AppModel records the canceller so ctrl+c interrupts
// the bulk instead of quitting (spec §8.11). This eliminates the race
// where ExecuteBulk could finish before a separate RegisterBulkCancelMsg
// is processed.
type BulkStartedMsg struct {
	Canceller *Canceller
}

// BulkExecutedMsg is emitted after a bulk action completes. Carries the
// BulkResult and the original Action slice for BulkResultModal retry support.
type BulkExecutedMsg struct {
	Actions []Action
	Result  BulkResult
}

// BlastRadiusReadyMsg is emitted asynchronously after Action.BlastRadius
// completes. AppModel handles it by either pushing the TypedConfirm modal
// (if the action needs confirmation and the preview succeeded) or surfacing
// the classified error via the active inspector.
type BlastRadiusReadyMsg struct {
	Action  Action
	Preview string
	Err     error
}

// RefreshActiveControllerMsg is dispatched after a successful Apply so the
// active inspector re-fetches its data. Every Plan 4 inspector handles
// this generic message; it replaces the EC2-only RefreshInstancesMsg for
// post-action refresh purposes (RefreshInstancesMsg remains for the
// user-initiated 'r' key in EC2).
type RefreshActiveControllerMsg struct{}

// PrepareAction is a tea.Cmd factory that runs Action.BlastRadius off the
// Update goroutine and emits BlastRadiusReadyMsg. Always use this rather
// than calling BlastRadius synchronously — BlastRadius typically makes an
// AWS describe call which would block the TUI render.
func PrepareAction(a Action) tea.Cmd {
	return func() tea.Msg {
		preview, err := a.BlastRadius(context.Background())
		return BlastRadiusReadyMsg{Action: a, Preview: preview, Err: err}
	}
}

// ExecuteSingle runs one action through the full orchestration:
//   1. Honor the session mode (DryRun or Apply).
//   2. Call action.Execute with the chosen mode.
//   3. Stamp the audit entry with TS, IAMArn, Mode.
//   4. Write to the audit log (fail-open; never blocks).
//   5. Return ExecutedMsg so AppModel can dispatch refresh-on-success.
//
// This is a tea.Cmd factory; the actual work runs off the Update goroutine.
// The session.Mode is captured at the time the Cmd is INVOKED, not at the
// time of dispatch — so a user toggling ctrl+a between menu selection and
// command execution gets the post-toggle mode. This is intentional: the
// status bar shows the current mode, and the user sees the mode that's
// about to be used.
func ExecuteSingle(sess *session.State, a Action) tea.Cmd {
	return func() tea.Msg {
		ctx := context.Background()
		mode := session.DryRun
		if sess != nil {
			mode = sess.Mode
		}
		res := a.Execute(ctx, mode)
		writeAudit(sess, a, mode, res)
		return ExecutedMsg{Action: a, Result: res}
	}
}

// ExecuteBulk runs a slice of actions serially. Emits BulkStartedMsg first
// (so AppModel registers the canceller atomically with the bulk dispatch),
// then iterates. The Canceller is checked between iterations — in-flight
// per-action calls complete, subsequent iterations skip (spec §8.11). Each
// action's audit entry is written individually so the log records partial
// progress under cancellation.
//
// Returns a tea.Batch of two Cmds: BulkStartedMsg (synchronous) and the
// bulk-execution closure.
func ExecuteBulk(sess *session.State, actions []Action, cancel *Canceller) tea.Cmd {
	if cancel == nil {
		cancel = NewCanceller()
	}
	start := func() tea.Msg { return BulkStartedMsg{Canceller: cancel} }
	work := func() tea.Msg {
		ctx := context.Background()
		mode := session.DryRun
		if sess != nil {
			mode = sess.Mode
		}
		out := BulkResult{}
		for _, a := range actions {
			if cancel.IsCancelled() {
				out.Skipped = append(out.Skipped, a.Resource())
				writeAudit(sess, a, mode, ActionResult{
					Msg:        "cancelled",
					AuditEntry: audit.Entry{Result: "CANCELLED"},
				})
				continue
			}
			res := a.Execute(ctx, mode)
			writeAudit(sess, a, mode, res)
			if res.OK {
				out.Succeeded = append(out.Succeeded, res)
			} else {
				out.Failed = append(out.Failed, res)
			}
		}
		return BulkExecutedMsg{Actions: actions, Result: out}
	}
	return tea.Batch(start, work)
}

// writeAudit stamps the framework-owned fields and persists the entry.
// Failures are surfaced to stderr by the audit.Writer (Plan 0); the
// caller is unaffected (spec §8.6 fail-open). If sess or sess.Audit is
// nil (e.g., panic before initSession completes), this is a no-op.
func writeAudit(sess *session.State, a Action, mode session.Mode, res ActionResult) {
	if sess == nil || sess.Audit == nil {
		return
	}
	e := res.AuditEntry
	if e.TS.IsZero() {
		e.TS = time.Now().UTC()
	}
	if e.Profile == "" {
		e.Profile = sess.Profile
	}
	if e.Region == "" {
		e.Region = sess.Region
	}
	if e.Service == "" {
		e.Service = a.Service()
	}
	if e.Resource == "" {
		e.Resource = a.Resource()
	}
	if e.Action == "" {
		e.Action = a.Label()
	}
	if e.Mode == "" {
		e.Mode = mode.String()
	}
	if e.IAMArn == "" {
		e.IAMArn = sess.IAMArn
	}
	if e.Result == "" {
		switch {
		case res.OK:
			e.Result = "OK"
		case res.Err != nil:
			if awserr.Classify(res.Err) == awserr.IAMDenial {
				e.Result = "DENIED"
			} else {
				e.Result = "ERR"
			}
			e.Err = res.Err.Error()
		default:
			e.Result = "ERR"
			if res.Msg != "" {
				e.Err = res.Msg
			}
		}
	}
	_ = sess.Audit.Write(e) // fail-open
}
```

- [ ] **Step 2: Verify build**

```bash
go build ./internal/tui/actionpad
```

Expected: PASS.

- [ ] **Step 3: Commit**

```bash
git add internal/tui/actionpad/execute.go
git commit -m "feat(actionpad): ExecuteSingle/ExecuteBulk with audit and cancellation"
```

---

### Task 9: DRY-RUN safety contract test (CRITICAL — spec §9.4)

This is the single most important test in the codebase. Every concrete Action in Plan 4 must add a test of this same shape.

**Files:**
- Create: `internal/tui/actionpad/execute_test.go`

- [ ] **Step 1: Write the contract test**

```go
package actionpad

import (
	"context"
	"errors"
	"testing"

	"github.com/nchillal/cloudpilot/internal/session"
)

// mutatingAction is a noopAction variant that records whether it made a
// "mutating" AWS call. Real Plan 4 actions distinguish DryRun and Apply
// by checking the mode parameter; this test verifies the contract.
type mutatingAction struct {
	*noopAction
	mutatingCalls int
}

func (a *mutatingAction) Execute(_ context.Context, mode session.Mode) ActionResult {
	a.execCalls++
	if mode == session.Apply {
		// A real Action would call e.g. ec2:RebootInstances here.
		a.mutatingCalls++
	}
	// In both modes the Action may make read-only describe calls — we
	// don't count those. The contract is specifically about MUTATING calls.
	return ActionResult{OK: true, Msg: "ok"}
}

// TestExecute_DryRunMakesNoMutatingCall is the CRITICAL spec §9.4 #2
// safety contract. Every concrete Plan 4 Action must have a test of this
// same shape — find-replace mutatingAction with the real Action type.
func TestExecute_DryRunMakesNoMutatingCall(t *testing.T) {
	a := &mutatingAction{noopAction: &noopAction{
		label:    "Reboot",
		resource: "i-0abc",
		service:  "ec2",
	}}
	sess := &session.State{Mode: session.DryRun}
	cmd := ExecuteSingle(sess, a)
	if cmd == nil {
		t.Fatalf("ExecuteSingle returned nil cmd")
	}
	msg := cmd()
	if _, ok := msg.(ExecutedMsg); !ok {
		t.Fatalf("expected ExecutedMsg, got %T", msg)
	}
	if a.mutatingCalls != 0 {
		t.Fatalf("CONTRACT VIOLATION: DryRun made %d mutating calls (must be 0)", a.mutatingCalls)
	}
}

func TestExecute_ApplyDoesMakeMutatingCall(t *testing.T) {
	a := &mutatingAction{noopAction: &noopAction{resource: "i-0abc", service: "ec2"}}
	sess := &session.State{Mode: session.Apply}
	cmd := ExecuteSingle(sess, a)
	_ = cmd()
	if a.mutatingCalls != 1 {
		t.Errorf("expected 1 mutating call in Apply, got %d", a.mutatingCalls)
	}
}

func TestExecuteBulk_PartialFailureAggregates(t *testing.T) {
	failing := &failingAction{noopAction: &noopAction{resource: "i-bad", service: "ec2"}}
	ok1 := &noopAction{resource: "i-ok1", service: "ec2"}
	ok2 := &noopAction{resource: "i-ok2", service: "ec2"}
	actions := []Action{ok1, failing, ok2}

	sess := &session.State{Mode: session.Apply}
	cmd := ExecuteBulk(sess, actions, nil)
	msg := cmd()
	be, ok := msg.(BulkExecutedMsg)
	if !ok {
		t.Fatalf("expected BulkExecutedMsg, got %T", msg)
	}
	if len(be.Result.Succeeded) != 2 {
		t.Errorf("expected 2 succeeded, got %d", len(be.Result.Succeeded))
	}
	if len(be.Result.Failed) != 1 {
		t.Errorf("expected 1 failed, got %d", len(be.Result.Failed))
	}
}

func TestExecuteBulk_CancellationSkipsRemaining(t *testing.T) {
	cancel := NewCanceller()

	// Three actions; second one triggers cancellation mid-execution.
	a1 := &noopAction{resource: "i-1", service: "ec2"}
	a2 := &cancellingAction{noopAction: &noopAction{resource: "i-2", service: "ec2"}, cancel: cancel}
	a3 := &noopAction{resource: "i-3", service: "ec2"}

	sess := &session.State{Mode: session.Apply}
	cmd := ExecuteBulk(sess, []Action{a1, a2, a3}, cancel)
	msg := cmd()
	be := msg.(BulkExecutedMsg)
	if len(be.Result.Succeeded) != 2 {
		t.Errorf("expected 2 succeeded (a1+a2), got %d", len(be.Result.Succeeded))
	}
	if len(be.Result.Skipped) != 1 {
		t.Errorf("expected 1 skipped (a3), got %d", len(be.Result.Skipped))
	}
	if be.Result.Skipped[0] != "i-3" {
		t.Errorf("expected a3 skipped, got %q", be.Result.Skipped[0])
	}
}

// failingAction always returns an error.
type failingAction struct{ *noopAction }

func (a *failingAction) Execute(_ context.Context, _ session.Mode) ActionResult {
	return ActionResult{OK: false, Err: errors.New("simulated failure"), Msg: "fail"}
}

// cancellingAction succeeds but flips the canceller before returning, so
// the next iteration sees IsCancelled=true.
type cancellingAction struct {
	*noopAction
	cancel *Canceller
}

func (a *cancellingAction) Execute(_ context.Context, _ session.Mode) ActionResult {
	a.cancel.Cancel()
	return ActionResult{OK: true, Msg: "ok"}
}
```

- [ ] **Step 2: Run tests with race detector**

```bash
go test ./internal/tui/actionpad -v -race
```

Expected: all PASS.

- [ ] **Step 3: Commit**

```bash
git add internal/tui/actionpad/execute_test.go
git commit -m "test(actionpad): CRITICAL DRY-RUN safety contract (spec §9.4 #2)"
```

---

### Task 10: Panic-safety wrapper

**Files:**
- Create: `internal/tui/actionpad/recover.go`

- [ ] **Step 1: Write the recover wrapper**

```go
package actionpad

import (
	"fmt"
	"runtime/debug"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/nchillal/cloudpilot/internal/audit"
	"github.com/nchillal/cloudpilot/internal/session"
)

// PanicRecoveredMsg is emitted when a panic was caught in an Update path.
// AppModel handles it by popping the active inspector and displaying a
// "Internal error" message (spec §8.7).
type PanicRecoveredMsg struct {
	Inspector string
	Err       string
	Stack     string
}

// SafeUpdate wraps a tea.Model.Update call in a recover(). On panic it
// writes an audit entry with result="PANIC", captures the stack, and
// returns the original model unchanged plus a PanicRecoveredMsg. The
// caller (AppModel) decides how to handle the recovery — typically by
// popping the inspector off the nav stack.
//
// Note: pointer-receiver inspectors (*EC2Controller, *TriageController)
// may be in an inconsistent state after panic — Update was running
// against the underlying struct and may have partially mutated it before
// panicking. AppModel discards the recovered model via m.activeFeature = nil
// in the PanicRecoveredMsg handler, so partial mutation is not user-visible.
// Value-receiver inspectors are unaffected (Update can't mutate the original).
//
// inspectorName identifies which inspector panicked, used in the audit
// entry and the user-facing message.
func SafeUpdate(model tea.Model, msg tea.Msg, sess *session.State, inspectorName string) (m tea.Model, cmd tea.Cmd) {
	defer func() {
		if r := recover(); r != nil {
			stack := string(debug.Stack())
			errStr := fmt.Sprintf("%v", r)
			if sess != nil && sess.Audit != nil {
				_ = sess.Audit.Write(audit.Entry{
					TS:       time.Now().UTC(),
					Profile:  sess.Profile,
					Region:   sess.Region,
					Service:  inspectorName,
					Action:   "panic",
					Mode:     sess.Mode.String(),
					IAMArn:   sess.IAMArn,
					Result:   "PANIC",
					Err:      errStr + "\n" + stack,
				})
			}
			m = model
			cmd = func() tea.Msg {
				return PanicRecoveredMsg{
					Inspector: inspectorName,
					Err:       errStr,
					Stack:     stack,
				}
			}
		}
	}()
	return model.Update(msg)
}
```

- [ ] **Step 2: Verify build**

```bash
go build ./internal/tui/actionpad
```

Expected: PASS.

- [ ] **Step 3: Commit**

```bash
git add internal/tui/actionpad/recover.go
git commit -m "feat(actionpad): SafeUpdate panic wrapper with audit entry"
```

---

### Task 11: Recover wrapper test

**Files:**
- Append to: `internal/tui/actionpad/execute_test.go` (or create `recover_test.go`)

Use a separate file `recover_test.go` for clarity:

- [ ] **Step 1: Write the test**

```go
package actionpad

import (
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/nchillal/cloudpilot/internal/session"
)

type panickingModel struct{}

func (panickingModel) Init() tea.Cmd                       { return nil }
func (m panickingModel) Update(_ tea.Msg) (tea.Model, tea.Cmd) {
	panic("simulated inspector panic")
}
func (panickingModel) View() string { return "" }

func TestSafeUpdate_CapturesPanic(t *testing.T) {
	sess := &session.State{} // nil Audit — verify no-op path
	model := panickingModel{}
	m, cmd := SafeUpdate(model, nil, sess, "ec2")
	if m == nil {
		t.Fatalf("expected model returned, got nil")
	}
	if cmd == nil {
		t.Fatalf("expected PanicRecoveredMsg cmd")
	}
	msg := cmd()
	pr, ok := msg.(PanicRecoveredMsg)
	if !ok {
		t.Fatalf("expected PanicRecoveredMsg, got %T", msg)
	}
	if pr.Inspector != "ec2" {
		t.Errorf("Inspector mismatch: %q", pr.Inspector)
	}
	if pr.Err == "" {
		t.Errorf("expected non-empty Err")
	}
	if pr.Stack == "" {
		t.Errorf("expected non-empty Stack")
	}
}
```

- [ ] **Step 2: Run tests**

```bash
go test ./internal/tui/actionpad -v -run TestSafeUpdate
```

Expected: PASS.

- [ ] **Step 3: Commit**

```bash
git add internal/tui/actionpad/recover_test.go
git commit -m "test(actionpad): SafeUpdate captures panic with stack"
```

---

### Task 12: AppModel — ctrl+a global mode toggle

**Files:**
- Modify: `internal/tui/app.go`

- [ ] **Step 1: Intercept ctrl+a in Update**

Locate the existing `case tea.KeyMsg:` arm. After the modal short-circuit (added in Plan 0 Task 19) and before the help-overlay handling, add:

```go
			// Ctrl+A toggles DRY-RUN ↔ APPLY mode globally. Requires an
			// active session (post-region-select). The status bar mode
			// indicator reflects the change immediately.
			if msg.String() == "ctrl+a" {
				if m.session != nil {
					if m.session.Mode == session.DryRun {
						m.session.Mode = session.Apply
					} else {
						m.session.Mode = session.DryRun
					}
				}
				return m, nil
			}
```

- [ ] **Step 2: Verify build**

```bash
go build ./...
```

Expected: PASS.

- [ ] **Step 3: Commit**

```bash
git add internal/tui/app.go
git commit -m "feat(app): ctrl+a toggles session mode DRY-RUN ↔ APPLY"
```

---

### Task 13: AppModel — wire actionpad message handlers

**Files:**
- Modify: `internal/tui/app.go`

- [ ] **Step 1: Add actionpad and fmt imports**

In the import block at the top of `internal/tui/app.go`, add (if not already present from Plan 0/1):

```go
	"fmt"

	"github.com/nchillal/cloudpilot/internal/tui/actionpad"
```

The `fmt` import is required for the `PanicRecoveredMsg` user-facing string below. Plan 0 and Plan 1 do not add `fmt` to app.go.

- [ ] **Step 2: Handle actionpad messages**

In the outer type-switch of `Update`, **outside** the feature dispatch block (i.e., as new cases alongside `RegionsSelectedMsg`, `sessionReadyMsg`, etc. — NOT inside the `if m.state == StateFeature` block), add:

```go
		case actionpad.MenuSelectedMsg:
			// User picked an action. If it needs confirmation, run BlastRadius
			// asynchronously (it typically makes an AWS describe call) and
			// push the confirm modal on BlastRadiusReadyMsg. If no confirmation,
			// execute directly.
			a := msg.Action
			if a.NeedsConfirmation() {
				return m, actionpad.PrepareAction(a)
			}
			return m, actionpad.ExecuteSingle(m.session, a)

		case actionpad.BlastRadiusReadyMsg:
			// BlastRadius preview returned. On success push TypedConfirm.
			// On NotFound: refresh active controller + toast (spec §8.5).
			// On any other error: surface via active controller's status if available.
			if msg.Err != nil {
				cat := awserr.Classify(msg.Err)
				if cat == awserr.NotFound {
					if sp, ok := m.activeFeature.(interface{ SetStatus(string) }); ok {
						sp.SetStatus(fmt.Sprintf("%s no longer exists. Refreshed.", msg.Action.Resource()))
					}
					return m, func() tea.Msg { return actionpad.RefreshActiveControllerMsg{} }
				}
				if sp, ok := m.activeFeature.(interface{ SetStatus(string) }); ok {
					sp.SetStatus(fmt.Sprintf("Cannot preview action: %s", awserr.UserMessage(cat)))
				}
				return m, nil
			}
			m.modals.Push(actionpad.NewConfirm(msg.Action, msg.Preview))
			return m, nil

		case actionpad.ConfirmedMsg:
			return m, actionpad.ExecuteSingle(m.session, msg.Action)

		case actionpad.MenuDismissedMsg, actionpad.ConfirmCancelledMsg, actionpad.ResultDismissedMsg:
			// Nothing to do; modal already popped itself.
			return m, nil

		case actionpad.ExecutedMsg:
			// Refresh-on-success-only (spec §8.4). Use the generic
			// RefreshActiveControllerMsg so every Plan 4 inspector can listen
			// for the same symbol.
			if msg.Result.OK && m.activeFeature != nil {
				return m, func() tea.Msg { return actionpad.RefreshActiveControllerMsg{} }
			}
			return m, nil

		case actionpad.BulkStartedMsg:
			m.activeBulkCancel = msg.Canceller
			return m, nil

		case actionpad.BulkExecutedMsg:
			m.activeBulkCancel = nil
			m.modals.Push(actionpad.NewBulkResult(msg.Result, msg.Actions))
			// Spec §8.4 refresh-on-success-only: only refresh if at least
			// one action succeeded; failures preserve cursor for retry.
			if len(msg.Result.Succeeded) > 0 && m.activeFeature != nil {
				return m, func() tea.Msg { return actionpad.RefreshActiveControllerMsg{} }
			}
			return m, nil

		case actionpad.RetryFailedMsg:
			cancel := actionpad.NewCanceller()
			return m, actionpad.ExecuteBulk(m.session, msg.Failed, cancel)

		case actionpad.PanicRecoveredMsg:
			// Pop the panicking inspector off the nav stack and surface the
			// error. Main menu and other state survive (spec §8.7). Use the
			// feature label (not raw ID) for the user-facing string.
			inspectorLabel := featureLabel(m.mainMenu.selected)
			m.activeFeature = nil
			m.state = StateRegions
			m.regionSel = NewRegionsModel(m.allRegions, m.config.PreferredRegions)
			m.err = fmt.Errorf("Internal error in %s: %s. Press Esc to return.", inspectorLabel, msg.Err)
			return m, nil
```

The interface assertion `interface{ SetStatus(string) }` is structural — any controller that implements `SetStatus(string)` (TriageController from Plan 1, plus future Plan 4 inspectors) automatically receives the status message. Controllers that don't implement it silently skip.

- [ ] **Step 3: Verify build**

```bash
go build ./...
```

Expected: PASS.

- [ ] **Step 4: Commit**

```bash
git add internal/tui/app.go
git commit -m "feat(app): wire actionpad messages with async BlastRadius and §8.5 NotFound refresh"
```

---

### Task 14: AppModel — wrap activeFeature.Update with SafeUpdate

**Files:**
- Modify: `internal/tui/app.go`

- [ ] **Step 1: Replace direct Update call**

Locate the feature controller dispatch block (around `app.go:244` after Plan 0 modifications):

```go
		// before
		fm, cmd := m.activeFeature.Update(msg)
		if fc, ok := fm.(FeatureController); ok {
			m.activeFeature = fc
		}
```

Change to:

```go
		// after — panic-safety wrapper around inspector Update
		inspectorName := "unknown"
		if m.mainMenu.selected != "" {
			inspectorName = m.mainMenu.selected
		}
		fm, cmd := actionpad.SafeUpdate(m.activeFeature, msg, m.session, inspectorName)
		if fc, ok := fm.(FeatureController); ok {
			m.activeFeature = fc
		}
```

- [ ] **Step 2: Verify build and run all existing tests**

```bash
go build ./...
go test ./...
```

Expected: PASS. The wrapper is transparent for non-panicking inspectors.

- [ ] **Step 3: Commit**

```bash
git add internal/tui/app.go
git commit -m "feat(app): wrap inspector Update with actionpad.SafeUpdate"
```

---

### Task 15: AppModel — ctrl+c cancellation hook for bulk actions

**Files:**
- Modify: `internal/tui/app.go`

The `BulkStartedMsg` handler in Task 13 already registers `m.activeBulkCancel`. Task 15 adds the field, the ctrl+c hook, and clears the field on completion (in Task 13's BulkExecutedMsg handler — already wired). No `RegisterBulkCancelMsg` is needed — the canceller flows from `ExecuteBulk` → `BulkStartedMsg` → `m.activeBulkCancel`, eliminating the race window of inspector-driven registration.

- [ ] **Step 1: Add bulk-canceller field to AppModel**

In the AppModel struct, add:

```go
	// activeBulkCancel is set by the BulkStartedMsg handler (Task 13) when
	// a bulk action begins. ctrl+c interrupts the bulk instead of quitting
	// while it's set (spec §8.11). Cleared by the BulkExecutedMsg handler.
	activeBulkCancel *actionpad.Canceller
```

- [ ] **Step 2: Hook ctrl+c**

In the `tea.KeyMsg` case (after the modal short-circuit, after the ctrl+a toggle, but before the help-overlay check), wrap the existing ctrl+c handler:

```go
			switch msg.String() {
			case "ctrl+c":
				if m.activeBulkCancel != nil {
					// Bulk action in flight — single ctrl+c cancels.
					// Press again (after bulk completes) to actually quit.
					m.activeBulkCancel.Cancel()
					m.activeBulkCancel = nil
					return m, nil
				}
				return m, tea.Quit
```

- [ ] **Step 3: Verify build**

```bash
go build ./...
```

Expected: PASS.

- [ ] **Step 4: Commit**

```bash
git add internal/tui/app.go
git commit -m "feat(app): ctrl+c cancels active bulk action instead of quitting"
```

---

### Task 16: FeatureController — document optional ActionProvider extension

**Files:**
- Modify: `internal/tui/feature.go`

- [ ] **Step 1: Add a doc comment for the optional ActionProvider interface**

Append to `feature.go`:

```go
// ActionProvider is an OPTIONAL extension interface for FeatureControllers
// that expose mutations through the Action Pad framework. Plan 4 inspectors
// implement this; Plan 0/1/3/5/6 inspectors do not. The framework type-asserts
// to ActionProvider before showing the Action Menu — controllers that don't
// implement it simply have no `a` keybinding.
//
// ActionsForSelection returns the available Actions for whatever is
// currently selected in the controller (single resource or a multi-select).
// Empty result means "no actions available right now" — the menu won't open.
type ActionProvider interface {
	ActionsForSelection() []actionpad.Action
}
```

Add the import: `"github.com/nchillal/cloudpilot/internal/tui/actionpad"`.

- [ ] **Step 2: Add `a` keybinding handler in AppModel**

In `internal/tui/app.go`, in the `tea.KeyMsg` arm (after modal/ctrl+a/ctrl+c short-circuits), before falling through to feature dispatch:

```go
			if msg.String() == "a" && m.state == StateFeature && m.activeFeature != nil {
				if ap, ok := m.activeFeature.(ActionProvider); ok {
					actions := ap.ActionsForSelection()
					entries := make([]actionpad.MenuEntry, len(actions))
					for i, a := range actions {
						entries[i] = actionpad.BuildMenu(a, m.session)
					}
					if len(entries) > 0 {
						m.modals.Push(actionpad.NewMenu(entries))
						return m, nil
					}
				}
				// No ActionProvider or empty actions — fall through; the
				// inspector may handle "a" for its own purposes (e.g., a
				// hypothetical "archive" key in GuardDuty).
			}
```

- [ ] **Step 3: Verify build**

```bash
go build ./...
```

Expected: PASS.

- [ ] **Step 4: Commit**

```bash
git add internal/tui/feature.go internal/tui/app.go
git commit -m "feat(feature): ActionProvider extension interface; 'a' opens action menu"
```

---

### Task 17: Update conventions doc with DRY-RUN safety contract

**Files:**
- Modify: `docs/superpowers/conventions/testing.md`

- [ ] **Step 1: Append a new section**

Append to the end of the file:

```markdown

## DRY-RUN safety contract (CRITICAL)

Per spec §9.4 #2, **every concrete `actionpad.Action` implementation must
have a test asserting that DryRun mode makes ZERO mutating AWS calls**.

This is the single most important test in the codebase. A regression here
means a user toggled away from DRY-RUN, didn't notice the status bar
indicator change, and immediately executed real mutations against AWS.

### Test template

```go
type Reboot struct {
    client *fakeMutatingEC2Client
}
// ... implement actionpad.Action ...

func TestReboot_DryRunMakesNoMutatingCall(t *testing.T) {
    fake := &fakeMutatingEC2Client{}
    a := &Reboot{client: fake}
    sess := &session.State{Mode: session.DryRun}
    cmd := actionpad.ExecuteSingle(sess, a)
    _ = cmd()
    if fake.rebootCalls != 0 {
        t.Fatalf("CONTRACT VIOLATION: DryRun made %d RebootInstances calls (must be 0)",
            fake.rebootCalls)
    }
}
```

The fake client must record EVERY mutating method (Reboot, Stop, Start,
Terminate, Drain, Failover, Delete, Cancel, etc.). Read-only calls
(Describe*, List*, Get*) are not counted — Actions are allowed to use
those to build the BlastRadius preview.

See `internal/tui/actionpad/execute_test.go` for the canonical example
using the `mutatingAction` framework fixture.
```

- [ ] **Step 2: Commit**

```bash
git add docs/superpowers/conventions/testing.md
git commit -m "docs(conventions): document DRY-RUN safety contract requirement"
```

---

### Task 18: Status bar — bulk progress indicator

**Files:**
- Modify: `internal/tui/statusbar.go`

- [ ] **Step 1: Extend statusbar.go**

Add to `internal/tui/statusbar.go`:

```go
// RenderBulkProgress returns a short progress indicator for the status bar
// when a bulk action is in flight. Returns empty when no canceller is set.
//
// The display shows the bulk size and a hint that ctrl+c cancels:
//   bulk: 7/12 (ctrl+c cancels)
//
// Inspectors that dispatch a bulk action are responsible for updating
// session state with the count; this helper just formats.
func RenderBulkProgress(completed, total int) string {
	if total == 0 {
		return ""
	}
	return lipgloss.NewStyle().
		Foreground(lipgloss.Color("#fab387")).
		Render(fmt.Sprintf("bulk: %d/%d (ctrl+c cancels)", completed, total))
}
```

Add `"fmt"` to imports if not already present.

- [ ] **Step 2: Verify build**

```bash
go build ./...
```

Expected: PASS. Wiring into `contextFooter` is deferred to Plan 4 (when a real inspector dispatches bulk).

- [ ] **Step 3: Commit**

```bash
git add internal/tui/statusbar.go
git commit -m "feat(statusbar): RenderBulkProgress helper for in-flight bulk actions"
```

---

### Task 19: Manual smoke test

**Files:** none.

- [ ] **Step 1: Build and run**

```bash
go build -o cloudpilot
./cloudpilot
```

- [ ] **Step 2: Verify the framework hooks (no concrete Actions yet — these are observable indirectly)**

1. **Status bar shows `DRY-RUN`** (green) after region selection.
2. **Press `ctrl+a`** → status bar flips to `APPLY` (red). Press again → back to DRY-RUN.
3. **Press `a` in an existing inspector** (EC2 etc.) — nothing happens (none implement ActionProvider yet). Verify the existing keybindings (`enter`, `space`, `/`, `s`, etc.) still work.
4. **Force a panic** — temporarily edit one inspector's Update to add `panic("test")` on some key; verify pressing that key surfaces an "Internal error in <inspector>" message and the nav stack pops back to region selection. Verify `~/.cloudpilot/audit.jsonl` has a new line with `"result":"PANIC"` and the stack trace in `"err"`. Remove the test panic and rebuild.
5. **Press `ctrl+c` from main menu** → app quits cleanly. (Bulk cancel path requires a Plan 4 inspector to test; not blocked.)

- [ ] **Step 3: Document any failures**

If any check fails, file a follow-up issue. The plan is complete only when all 5 checks pass and the panic verification was performed at least once.

---

## Self-Review Checklist

- §5.3 Action Pad — Action interface, BlastRadius, typed-confirm, status-bar mode indicator, audit log ✓
- §5.3 Dry-run by default — `session.Mode` defaults to DryRun (Plan 0); `ExecuteSingle/Bulk` honor mode ✓
- §5.3 `a` opens action menu — added in Task 16 ✓
- §5.3 Typed-confirmation modal — Task 4-5 ✓
- §5.3 Blast-radius preview — `Action.BlastRadius()`, called before confirm in Task 13 handler ✓
- §5.3 Status-bar mode indicator — Plan 0 ✓; toggle ctrl+a Task 12 ✓
- §5.3 Local audit log — `writeAudit` in execute.go always writes (DENIED, OK, ERR, CANCELLED, PANIC) ✓
- §5.4 IAM permission detection — Plan 0 ✓; per-action gating via `BuildMenu` Task 1 ✓
- §8.4 Action execution failures — bulk result modal aggregates; retry-failed-only Task 6 ✓; refresh-on-success-only Task 13 ✓
- §8.6 Audit fail-open — `_ = sess.Audit.Write(...)` in writeAudit ✓
- §8.7 Panic safety — `SafeUpdate` wraps activeFeature.Update Task 14 ✓
- §8.11 Ctrl+C mid-action — `Canceller` Task 7, bulk cancellation Task 15 ✓
- §9.4 #2 DRY-RUN safety contract — `TestExecute_DryRunMakesNoMutatingCall` Task 9 ✓

---

## Known Issues to Fix in Plan 4

1. **`RefreshActiveControllerMsg` requires every Plan 4 inspector to handle it.** Plan 2 introduces the message but no existing inspector listens. Plan 4 inspectors must add a `case actionpad.RefreshActiveControllerMsg:` arm that re-fetches their state.
2. **Status-bar bulk progress** (Task 18) is a helper but not yet wired into `contextFooter`. Plan 4's first bulk-capable inspector wires it.
3. **The `a` keybinding short-circuit** in Task 16 returns early if ActionProvider returned actions. If a controller wants to use `a` for its own purposes AND implement ActionProvider, the current logic prefers ActionProvider. Documented as a convention.
4. **Pre-session-init panics are not audited.** If `SafeUpdate` recovers a panic before `sess` is populated (early region selection), the panic still propagates a PanicRecoveredMsg but no audit entry is written. Acceptable: the only Update paths before session init are profile/region pickers, which don't run inspector code.

---

## Out of Scope (Plan 2)

- Concrete Action implementations (Plan 4 ships EC2, EKS, RDS, Lambda, ELB, CFN, SNS, SQS actions)
- Per-inspector ActionProvider implementations (Plan 4)
- Bulk action UI integration with EC2 multi-select (Plan 4)
- Audit log rotation, flock for multi-process safety (Known Issues #4 in Plan 0)
- Decentralizing `SREActions` startup pre-population (still useful for read-only banner; Plan 5 may revisit)

---

## Execution Notes

- 19 tasks ≈ 19 commits.
- The DRY-RUN safety contract test (Task 9) is non-negotiable per spec §9.4. Do not merge Plan 2 if it's missing or stubbed.
- Plan 2 introduces NO new AWS dependencies and NO new AWS API calls. Everything is internal plumbing.
- Plan 4 inherits the test templates from Task 9 and the convention doc Task 17 — that's the whole reason Plan 2 exists before Plan 4.
