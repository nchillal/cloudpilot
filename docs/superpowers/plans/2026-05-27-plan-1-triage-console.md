# Plan 1 — Triage Console Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use `superpowers:subagent-driven-development` (recommended) or `superpowers:executing-plans` to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Ship the headline SRE feature — the Triage Console — as the default landing view after profile/region selection. Five panels (CloudWatch alarms, GuardDuty findings, CloudFormation failures, Config non-compliance, CloudTrail error spikes) fan out as parallel `tea.Cmd`s, each rendering incrementally as its data arrives. Drill-through routing is wired but inspectors are stubbed until Plans 3-4 ship them.

**Architecture:** Add `internal/aws/triage/` package with five typed panel fetchers (one file per panel) and one `Snapshot` aggregator. Add `internal/tui/triage_controller.go` + `triage_view.go` following the existing controller/view convention. Extend `MainMenuModel` to make "Triage Console" the first item. Add `DrillToInspectorMsg` routing in AppModel. Fix Plan 0's known issue #1 (session not invalidated on profile/region change) — Triage is the first consumer of `session.IAMCaps`.

**Tech Stack:** Go 1.26, `aws-sdk-go-v2` (CloudWatch, GuardDuty, CloudFormation, ConfigService, CloudTrail), Bubble Tea, lipgloss.

**Related spec:** `docs/superpowers/specs/2026-05-25-cloudpilot-sre-features-design.md` sections 5.1, 6.3, 6.4, 7.2, 7.6, 8.1, 8.8, 8.10, 9.4.

**Depends on:** Plan 0 (foundation) merged and on `main`.

---

## Preconditions

1. Plan 0 is fully merged. `internal/session`, `internal/audit`, `internal/aws/awserr`, `internal/tui/modal` packages exist; ClientPool has `GetCloudWatchClient`, `GetGuardDutyClient`, `GetCFNClient`, `GetConfigServiceClient`, `GetCloudTrailClient`.
2. `go build ./...` passes.
3. The user has at least one AWS profile with read permissions for: `cloudwatch:DescribeAlarms`, `guardduty:ListFindings`, `guardduty:GetFindings`, `cloudformation:ListStacks`, `config:DescribeComplianceByResource`, `cloudtrail:LookupEvents`.

---

## File Structure

```
internal/
├── aws/
│   └── triage/
│       ├── types.go                     # NEW — Alarm, Finding, StackFail, NonCompliant, Spike, Snapshot
│       ├── cloudwatch_alarms.go         # NEW — FetchActiveAlarms
│       ├── cloudwatch_alarms_test.go    # NEW
│       ├── guardduty_findings.go        # NEW — FetchRecentFindings
│       ├── guardduty_findings_test.go   # NEW
│       ├── cfn_failures.go              # NEW — FetchRecentStackFailures
│       ├── cfn_failures_test.go         # NEW
│       ├── config_noncompliant.go       # NEW — FetchNonCompliant
│       ├── config_noncompliant_test.go  # NEW
│       ├── cloudtrail_errors.go         # NEW — FetchCloudTrailErrorSpikes
│       ├── cloudtrail_errors_test.go    # NEW
│       └── snapshot_test.go             # NEW — partial-success merge test
└── tui/
    ├── app.go                            # MODIFIED — handle DrillToInspectorMsg, session re-init on goBack, register triage controller
    ├── mainmenu.go                       # MODIFIED — add "triage" as first item
    ├── triage_controller.go              # NEW — state, Update, panel dispatch, 60s tick
    ├── triage_view.go                    # NEW — five-panel render, skeleton, empty-state
    ├── triage_msgs.go                    # NEW — panelLoadedMsg, triageRefreshTickMsg, DrillToInspectorMsg
    └── triage_controller_test.go         # NEW — Update transitions, drill dispatch
```

---

## Task Breakdown

### Task 1: triage types — shared data shapes

**Files:**
- Create: `internal/aws/triage/types.go`

- [ ] **Step 1: Write the type definitions**

```go
// Package triage holds the per-panel data fetchers and shared types for
// the CloudPilot Triage Console. Each panel is one read-only AWS API call
// that returns a typed slice. The TUI dispatches them as parallel tea.Cmds
// and merges them into a Snapshot as each completes.
package triage

import "time"

// PanelID identifies one of the five Triage Console panels.
type PanelID string

const (
	PanelAlarms       PanelID = "alarms"
	PanelFindings     PanelID = "findings"
	PanelStackFails   PanelID = "stackfails"
	PanelNonCompliant PanelID = "noncompliant"
	PanelErrorSpikes  PanelID = "errorspikes"
)

// Alarm is one CloudWatch alarm in ALARM state.
type Alarm struct {
	Name        string
	Namespace   string
	Dimension   string // first dimension, formatted "Key=Value"
	StateSince  time.Time
	SeverityTag string // CloudWatch inspector (Plan 3) populates via DescribeAlarmTags; nil in Plan 1
}

// Finding is one recent GuardDuty finding (severity >= Medium).
type Finding struct {
	ID         string
	Type       string
	Resource   string
	Severity   float64
	UpdatedAt  time.Time
}

// StackFail is one CloudFormation stack with *_FAILED status in the window.
type StackFail struct {
	StackName    string
	Status       string
	LastUpdated  time.Time
	FailedCount  int // number of failed resources within the stack
}

// NonCompliant is one resource flagged by AWS Config as non-compliant.
type NonCompliant struct {
	ResourceType string
	ResourceID   string
	FailingRule  string
}

// Spike is one (errorCode, eventSource) group from CloudTrail in the window.
type Spike struct {
	ErrorCode   string
	EventSource string
	Count       int
}

// Snapshot is the post-merge state of all five panels. PanelErrors records
// per-panel failures so the UI can show classified messages without losing
// successful panels.
type Snapshot struct {
	Alarms       []Alarm
	Findings     []Finding
	StackFails   []StackFail
	NonCompliant []NonCompliant
	ErrorSpikes  []Spike

	FetchedAt   time.Time
	PanelErrors map[PanelID]error
}

// NewSnapshot returns an empty Snapshot with FetchedAt set to now.
func NewSnapshot() *Snapshot {
	return &Snapshot{
		FetchedAt:   time.Now().UTC(),
		PanelErrors: make(map[PanelID]error),
	}
}

// SetError records a per-panel failure. Calling SetError clears any
// previously-merged items for that panel.
func (s *Snapshot) SetError(p PanelID, err error) {
	if err == nil {
		delete(s.PanelErrors, p)
		return
	}
	s.PanelErrors[p] = err
	switch p {
	case PanelAlarms:
		s.Alarms = nil
	case PanelFindings:
		s.Findings = nil
	case PanelStackFails:
		s.StackFails = nil
	case PanelNonCompliant:
		s.NonCompliant = nil
	case PanelErrorSpikes:
		s.ErrorSpikes = nil
	}
}
```

- [ ] **Step 2: Verify build**

```bash
go build ./internal/aws/triage
```

Expected: PASS.

- [ ] **Step 3: Commit**

```bash
git add internal/aws/triage/types.go
git commit -m "feat(triage): types and Snapshot for five-panel dashboard"
```

---

### Task 2: triage — snapshot merge test

**Files:**
- Create: `internal/aws/triage/snapshot_test.go`

- [ ] **Step 1: Write the partial-success test**

```go
package triage

import (
	"errors"
	"testing"
)

func TestSnapshot_PartialSuccess(t *testing.T) {
	snap := NewSnapshot()

	// Three panels succeed; one fails; one not yet merged.
	snap.Alarms = []Alarm{{Name: "HighCPU"}}
	snap.Findings = []Finding{{ID: "f1"}, {ID: "f2"}}
	snap.SetError(PanelStackFails, errors.New("AccessDenied"))
	snap.NonCompliant = []NonCompliant{{ResourceID: "r1"}}
	// ErrorSpikes deliberately left empty (not yet merged).

	if len(snap.Alarms) != 1 {
		t.Errorf("alarms wrong: %d", len(snap.Alarms))
	}
	if len(snap.PanelErrors) != 1 {
		t.Errorf("expected 1 panel error, got %d", len(snap.PanelErrors))
	}
	if _, ok := snap.PanelErrors[PanelStackFails]; !ok {
		t.Errorf("expected StackFails error, got %+v", snap.PanelErrors)
	}
	if len(snap.StackFails) != 0 {
		t.Errorf("SetError should clear panel items, got %d", len(snap.StackFails))
	}
}

func TestSnapshot_SetErrorNilClears(t *testing.T) {
	snap := NewSnapshot()
	snap.SetError(PanelAlarms, errors.New("transient"))
	if _, ok := snap.PanelErrors[PanelAlarms]; !ok {
		t.Fatalf("expected error set")
	}
	snap.SetError(PanelAlarms, nil)
	if _, ok := snap.PanelErrors[PanelAlarms]; ok {
		t.Errorf("expected error cleared")
	}
}

func TestSnapshot_FetchedAtNonZero(t *testing.T) {
	snap := NewSnapshot()
	if snap.FetchedAt.IsZero() {
		t.Errorf("expected FetchedAt to be set")
	}
}
```

- [ ] **Step 2: Run tests**

```bash
go test ./internal/aws/triage -v
```

Expected: all 3 PASS.

- [ ] **Step 3: Commit**

```bash
git add internal/aws/triage/snapshot_test.go
git commit -m "test(triage): Snapshot partial-success and SetError clears"
```

---

### Task 3: CloudWatch alarms fetcher

**Files:**
- Create: `internal/aws/triage/cloudwatch_alarms.go`
- Create: `internal/aws/triage/cloudwatch_alarms_test.go`

- [ ] **Step 1: Write the fetcher**

```go
package triage

import (
	"context"
	"fmt"
	"sort"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/cloudwatch"
	cwtypes "github.com/aws/aws-sdk-go-v2/service/cloudwatch/types"
)

// alarmsClient is the narrow interface used by FetchActiveAlarms. The full
// *cloudwatch.Client satisfies it; tests substitute a fake.
type alarmsClient interface {
	DescribeAlarms(ctx context.Context,
		in *cloudwatch.DescribeAlarmsInput,
		opts ...func(*cloudwatch.Options),
	) (*cloudwatch.DescribeAlarmsOutput, error)
}

// FetchActiveAlarms returns CloudWatch metric alarms currently in ALARM
// state. Result is capped at 100 (the panel only renders the top 10 but
// we fetch more so sorting by StateSince is meaningful). Composite alarms
// are intentionally excluded — they're aggregates whose components already
// show up in the list.
func FetchActiveAlarms(ctx context.Context, c alarmsClient) ([]Alarm, error) {
	out := make([]Alarm, 0, 100)
	var nextToken *string
	for {
		resp, err := c.DescribeAlarms(ctx, &cloudwatch.DescribeAlarmsInput{
			StateValue:    cwtypes.StateValueAlarm,
			AlarmTypes:    []cwtypes.AlarmType{cwtypes.AlarmTypeMetricAlarm},
			MaxRecords:    aws.Int32(100),
			NextToken:     nextToken,
		})
		if err != nil {
			return out, fmt.Errorf("describe alarms: %w", err)
		}
		for _, a := range resp.MetricAlarms {
			alarm := Alarm{
				Name:      aws.ToString(a.AlarmName),
				Namespace: aws.ToString(a.Namespace),
			}
			if len(a.Dimensions) > 0 {
				d := a.Dimensions[0]
				alarm.Dimension = fmt.Sprintf("%s=%s",
					aws.ToString(d.Name), aws.ToString(d.Value))
			}
			if a.StateUpdatedTimestamp != nil {
				alarm.StateSince = *a.StateUpdatedTimestamp
			}
			out = append(out, alarm)
		}
		if resp.NextToken == nil || len(out) >= 100 {
			break
		}
		nextToken = resp.NextToken
	}
	// Most-recent first; severity tag enrichment requires DescribeAlarmTags
	// (one call per alarm) and is deferred — too expensive for a 60s tick.
	sort.Slice(out, func(i, j int) bool {
		return out[i].StateSince.After(out[j].StateSince)
	})
	if len(out) > 100 {
		out = out[:100]
	}
	return out, nil
}
```

- [ ] **Step 2: Write the failing test**

```go
package triage

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/cloudwatch"
	cwtypes "github.com/aws/aws-sdk-go-v2/service/cloudwatch/types"
)

type fakeAlarmsClient struct {
	pages [][]cwtypes.MetricAlarm
	calls int
	err   error
}

func (f *fakeAlarmsClient) DescribeAlarms(
	_ context.Context,
	in *cloudwatch.DescribeAlarmsInput,
	_ ...func(*cloudwatch.Options),
) (*cloudwatch.DescribeAlarmsOutput, error) {
	if f.err != nil {
		return nil, f.err
	}
	if f.calls >= len(f.pages) {
		return &cloudwatch.DescribeAlarmsOutput{}, nil
	}
	out := &cloudwatch.DescribeAlarmsOutput{MetricAlarms: f.pages[f.calls]}
	if f.calls < len(f.pages)-1 {
		next := "page" + string(rune('0'+f.calls+1))
		out.NextToken = &next
	}
	f.calls++
	return out, nil
}

func TestFetchActiveAlarms_ParsesAndSorts(t *testing.T) {
	older := time.Now().Add(-1 * time.Hour).UTC()
	newer := time.Now().Add(-5 * time.Minute).UTC()
	f := &fakeAlarmsClient{pages: [][]cwtypes.MetricAlarm{{
		{
			AlarmName:             aws.String("OldAlarm"),
			Namespace:             aws.String("AWS/EC2"),
			StateUpdatedTimestamp: &older,
			Dimensions: []cwtypes.Dimension{
				{Name: aws.String("InstanceId"), Value: aws.String("i-abc")},
			},
		},
		{
			AlarmName:             aws.String("NewAlarm"),
			Namespace:             aws.String("AWS/RDS"),
			StateUpdatedTimestamp: &newer,
		},
	}}}
	got, err := FetchActiveAlarms(context.Background(), f)
	if err != nil {
		t.Fatalf("FetchActiveAlarms: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("want 2 alarms, got %d", len(got))
	}
	if got[0].Name != "NewAlarm" {
		t.Errorf("expected NewAlarm first (most recent), got %q", got[0].Name)
	}
	if got[1].Dimension != "InstanceId=i-abc" {
		t.Errorf("dimension format wrong: %q", got[1].Dimension)
	}
}

func TestFetchActiveAlarms_ErrorPropagates(t *testing.T) {
	f := &fakeAlarmsClient{err: errors.New("AccessDenied")}
	_, err := FetchActiveAlarms(context.Background(), f)
	if err == nil {
		t.Fatalf("expected error, got nil")
	}
}

func TestFetchActiveAlarms_PaginationStopsAt100(t *testing.T) {
	// Build 3 pages of 50 = 150 alarms. Should cap at 100.
	mkPage := func(n int) []cwtypes.MetricAlarm {
		page := make([]cwtypes.MetricAlarm, n)
		for i := range page {
			ts := time.Now()
			page[i] = cwtypes.MetricAlarm{
				AlarmName:             aws.String("a"),
				StateUpdatedTimestamp: &ts,
			}
		}
		return page
	}
	f := &fakeAlarmsClient{pages: [][]cwtypes.MetricAlarm{mkPage(50), mkPage(50), mkPage(50)}}
	got, _ := FetchActiveAlarms(context.Background(), f)
	if len(got) > 100 {
		t.Errorf("expected at most 100, got %d", len(got))
	}
}
```

- [ ] **Step 3: Run tests**

```bash
go test ./internal/aws/triage -v -run TestFetchActiveAlarms
```

Expected: all 3 PASS.

- [ ] **Step 4: Commit**

```bash
git add internal/aws/triage/cloudwatch_alarms.go internal/aws/triage/cloudwatch_alarms_test.go
git commit -m "feat(triage): FetchActiveAlarms with narrow-interface tests"
```

---

### Task 4: GuardDuty findings fetcher

**Files:**
- Create: `internal/aws/triage/guardduty_findings.go`
- Create: `internal/aws/triage/guardduty_findings_test.go`

- [ ] **Step 1: Write the fetcher**

GuardDuty requires a detector ID. Plan 1's fetcher accepts the detector ID as a parameter; the caller (triage controller) resolves it via `ListDetectors` once per session and caches on `session.State`. For simplicity here we'll do the ListDetectors call inline; cache wiring deferred.

```go
package triage

import (
	"context"
	"fmt"
	"sort"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/guardduty"
	gdtypes "github.com/aws/aws-sdk-go-v2/service/guardduty/types"
)

// guarddutyClient is the narrow interface used by FetchRecentFindings.
type guarddutyClient interface {
	ListDetectors(ctx context.Context,
		in *guardduty.ListDetectorsInput,
		opts ...func(*guardduty.Options),
	) (*guardduty.ListDetectorsOutput, error)
	ListFindings(ctx context.Context,
		in *guardduty.ListFindingsInput,
		opts ...func(*guardduty.Options),
	) (*guardduty.ListFindingsOutput, error)
	GetFindings(ctx context.Context,
		in *guardduty.GetFindingsInput,
		opts ...func(*guardduty.Options),
	) (*guardduty.GetFindingsOutput, error)
}

// FetchRecentFindings returns GuardDuty findings updated in the last 24h
// with severity >= 4.0 (Medium per GD scale: Low<4, Medium=4-6, High>=7).
// Returns empty slice (no error) if no detector is enabled in the region.
func FetchRecentFindings(ctx context.Context, c guarddutyClient) ([]Finding, error) {
	dets, err := c.ListDetectors(ctx, &guardduty.ListDetectorsInput{MaxResults: aws.Int32(1)})
	if err != nil {
		return nil, fmt.Errorf("list detectors: %w", err)
	}
	if len(dets.DetectorIds) == 0 {
		return nil, nil // GuardDuty not enabled in this region — empty, not error
	}
	detector := dets.DetectorIds[0]

	since := time.Now().Add(-24 * time.Hour).Unix()
	listResp, err := c.ListFindings(ctx, &guardduty.ListFindingsInput{
		DetectorId: aws.String(detector),
		FindingCriteria: &gdtypes.FindingCriteria{
			Criterion: map[string]gdtypes.Condition{
				// Note: GuardDuty's older Gte field is *int32 (deprecated).
				// Use GreaterThanOrEqual (*int64) on modern SDK versions.
				// updatedAt expects EPOCH SECONDS (not milliseconds — common gotcha).
				"severity":  {GreaterThanOrEqual: aws.Int64(4)},
				"updatedAt": {GreaterThanOrEqual: aws.Int64(since)},
			},
		},
		MaxResults: aws.Int32(50),
	})
	if err != nil {
		return nil, fmt.Errorf("list findings: %w", err)
	}
	if len(listResp.FindingIds) == 0 {
		return nil, nil
	}
	getResp, err := c.GetFindings(ctx, &guardduty.GetFindingsInput{
		DetectorId: aws.String(detector),
		FindingIds: listResp.FindingIds,
	})
	if err != nil {
		return nil, fmt.Errorf("get findings: %w", err)
	}
	out := make([]Finding, 0, len(getResp.Findings))
	for _, f := range getResp.Findings {
		fin := Finding{
			ID:        aws.ToString(f.Id),
			Type:      aws.ToString(f.Type),
			Severity:  aws.ToFloat64(f.Severity),
		}
		if f.Resource != nil && f.Resource.ResourceType != nil {
			fin.Resource = *f.Resource.ResourceType
		}
		if f.UpdatedAt != nil {
			// UpdatedAt is RFC3339 string in GD API
			if t, err := time.Parse(time.RFC3339, *f.UpdatedAt); err == nil {
				fin.UpdatedAt = t
			}
		}
		out = append(out, fin)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Severity != out[j].Severity {
			return out[i].Severity > out[j].Severity
		}
		return out[i].UpdatedAt.After(out[j].UpdatedAt)
	})
	return out, nil
}
```

- [ ] **Step 2: Write the failing test**

```go
package triage

import (
	"context"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/guardduty"
	gdtypes "github.com/aws/aws-sdk-go-v2/service/guardduty/types"
)

type fakeGuardDutyClient struct {
	detectors []string
	findings  []gdtypes.Finding
}

func (f *fakeGuardDutyClient) ListDetectors(_ context.Context,
	_ *guardduty.ListDetectorsInput, _ ...func(*guardduty.Options),
) (*guardduty.ListDetectorsOutput, error) {
	return &guardduty.ListDetectorsOutput{DetectorIds: f.detectors}, nil
}
func (f *fakeGuardDutyClient) ListFindings(_ context.Context,
	_ *guardduty.ListFindingsInput, _ ...func(*guardduty.Options),
) (*guardduty.ListFindingsOutput, error) {
	ids := make([]string, len(f.findings))
	for i, ff := range f.findings {
		ids[i] = aws.ToString(ff.Id)
	}
	return &guardduty.ListFindingsOutput{FindingIds: ids}, nil
}
func (f *fakeGuardDutyClient) GetFindings(_ context.Context,
	_ *guardduty.GetFindingsInput, _ ...func(*guardduty.Options),
) (*guardduty.GetFindingsOutput, error) {
	return &guardduty.GetFindingsOutput{Findings: f.findings}, nil
}

func TestFetchRecentFindings_NoDetectorReturnsEmpty(t *testing.T) {
	f := &fakeGuardDutyClient{}
	got, err := FetchRecentFindings(context.Background(), f)
	if err != nil {
		t.Fatalf("expected nil err for no detector, got %v", err)
	}
	if got != nil {
		t.Errorf("expected nil findings, got %+v", got)
	}
}

func TestFetchRecentFindings_SortsBySeverity(t *testing.T) {
	f := &fakeGuardDutyClient{
		detectors: []string{"det-abc"},
		findings: []gdtypes.Finding{
			{Id: aws.String("f1"), Type: aws.String("Recon"), Severity: aws.Float64(4.5)},
			{Id: aws.String("f2"), Type: aws.String("UnauthorizedAccess"), Severity: aws.Float64(8.0)},
			{Id: aws.String("f3"), Type: aws.String("Backdoor"), Severity: aws.Float64(7.0)},
		},
	}
	got, err := FetchRecentFindings(context.Background(), f)
	if err != nil {
		t.Fatalf("FetchRecentFindings: %v", err)
	}
	if len(got) != 3 {
		t.Fatalf("want 3, got %d", len(got))
	}
	if got[0].Severity != 8.0 || got[1].Severity != 7.0 || got[2].Severity != 4.5 {
		t.Errorf("severity order wrong: %+v", got)
	}
}
```

- [ ] **Step 3: Run tests**

```bash
go test ./internal/aws/triage -v -run TestFetchRecentFindings
```

Expected: both PASS.

- [ ] **Step 4: Commit**

```bash
git add internal/aws/triage/guardduty_findings.go internal/aws/triage/guardduty_findings_test.go
git commit -m "feat(triage): FetchRecentFindings with detector auto-discovery"
```

---

### Task 5: CloudFormation stack failures fetcher

**Files:**
- Create: `internal/aws/triage/cfn_failures.go`
- Create: `internal/aws/triage/cfn_failures_test.go`

- [ ] **Step 1: Write the fetcher**

```go
package triage

import (
	"context"
	"fmt"
	"sort"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/cloudformation"
	cfntypes "github.com/aws/aws-sdk-go-v2/service/cloudformation/types"
)

// cfnClient is the narrow interface used by FetchRecentStackFailures.
type cfnClient interface {
	ListStacks(ctx context.Context,
		in *cloudformation.ListStacksInput,
		opts ...func(*cloudformation.Options),
	) (*cloudformation.ListStacksOutput, error)
}

// failedStatuses are the CloudFormation StackStatus values that indicate
// recent failure or rollback. Stacks in these states within the last 24h
// are flagged in the Triage panel.
var failedStatuses = []cfntypes.StackStatus{
	cfntypes.StackStatusCreateFailed,
	cfntypes.StackStatusRollbackFailed,
	cfntypes.StackStatusRollbackComplete,
	cfntypes.StackStatusDeleteFailed,
	cfntypes.StackStatusUpdateFailed,
	cfntypes.StackStatusUpdateRollbackFailed,
	cfntypes.StackStatusUpdateRollbackComplete,
	cfntypes.StackStatusImportRollbackFailed,
}

// FetchRecentStackFailures returns CloudFormation stacks whose status is
// any *_FAILED or *_ROLLBACK_COMPLETE value and whose LastUpdatedTime is
// within the past 24h. FailedCount is left as 0 (resource-level event
// fetch is expensive and is deferred to the CFN inspector in Plan 4).
func FetchRecentStackFailures(ctx context.Context, c cfnClient) ([]StackFail, error) {
	cutoff := time.Now().Add(-24 * time.Hour)
	resp, err := c.ListStacks(ctx, &cloudformation.ListStacksInput{
		StackStatusFilter: failedStatuses,
	})
	if err != nil {
		return nil, fmt.Errorf("list stacks: %w", err)
	}
	out := make([]StackFail, 0, len(resp.StackSummaries))
	for _, s := range resp.StackSummaries {
		var updated time.Time
		switch {
		case s.LastUpdatedTime != nil:
			updated = *s.LastUpdatedTime
		case s.CreationTime != nil:
			updated = *s.CreationTime
		}
		if updated.Before(cutoff) {
			continue
		}
		out = append(out, StackFail{
			StackName:   aws.ToString(s.StackName),
			Status:      string(s.StackStatus),
			LastUpdated: updated,
		})
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].LastUpdated.After(out[j].LastUpdated)
	})
	return out, nil
}
```

- [ ] **Step 2: Write the failing test**

```go
package triage

import (
	"context"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/cloudformation"
	cfntypes "github.com/aws/aws-sdk-go-v2/service/cloudformation/types"
)

type fakeCFNClient struct {
	stacks []cfntypes.StackSummary
}

func (f *fakeCFNClient) ListStacks(_ context.Context,
	_ *cloudformation.ListStacksInput, _ ...func(*cloudformation.Options),
) (*cloudformation.ListStacksOutput, error) {
	return &cloudformation.ListStacksOutput{StackSummaries: f.stacks}, nil
}

func TestFetchRecentStackFailures_FiltersOlderThan24h(t *testing.T) {
	old := time.Now().Add(-48 * time.Hour)
	recent := time.Now().Add(-1 * time.Hour)
	f := &fakeCFNClient{stacks: []cfntypes.StackSummary{
		{StackName: aws.String("OldFailed"), StackStatus: cfntypes.StackStatusCreateFailed, LastUpdatedTime: &old},
		{StackName: aws.String("RecentFailed"), StackStatus: cfntypes.StackStatusUpdateFailed, LastUpdatedTime: &recent},
	}}
	got, err := FetchRecentStackFailures(context.Background(), f)
	if err != nil {
		t.Fatalf("FetchRecentStackFailures: %v", err)
	}
	if len(got) != 1 || got[0].StackName != "RecentFailed" {
		t.Errorf("expected only RecentFailed, got %+v", got)
	}
}

func TestFetchRecentStackFailures_FallsBackToCreationTime(t *testing.T) {
	recent := time.Now().Add(-1 * time.Hour)
	f := &fakeCFNClient{stacks: []cfntypes.StackSummary{
		{StackName: aws.String("NewFailedNoUpdate"), StackStatus: cfntypes.StackStatusCreateFailed, CreationTime: &recent},
	}}
	got, err := FetchRecentStackFailures(context.Background(), f)
	if err != nil {
		t.Fatalf("FetchRecentStackFailures: %v", err)
	}
	if len(got) != 1 {
		t.Errorf("expected 1 stack (CreationTime fallback), got %d", len(got))
	}
}
```

- [ ] **Step 3: Run tests**

```bash
go test ./internal/aws/triage -v -run TestFetchRecentStackFailures
```

Expected: both PASS.

- [ ] **Step 4: Commit**

```bash
git add internal/aws/triage/cfn_failures.go internal/aws/triage/cfn_failures_test.go
git commit -m "feat(triage): FetchRecentStackFailures with 24h cutoff"
```

---

### Task 6: AWS Config non-compliant resources fetcher

**Files:**
- Create: `internal/aws/triage/config_noncompliant.go`
- Create: `internal/aws/triage/config_noncompliant_test.go`

- [ ] **Step 1: Write the fetcher**

```go
package triage

import (
	"context"
	"fmt"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/configservice"
	cfgtypes "github.com/aws/aws-sdk-go-v2/service/configservice/types"
)

// configClient is the narrow interface used by FetchNonCompliant.
type configClient interface {
	DescribeComplianceByResource(ctx context.Context,
		in *configservice.DescribeComplianceByResourceInput,
		opts ...func(*configservice.Options),
	) (*configservice.DescribeComplianceByResourceOutput, error)
}

// FetchNonCompliant returns up to 10 non-compliant resources across all
// resource types in the region. The failing rule name is left empty here;
// resolving it requires per-resource GetComplianceDetailsByResource calls
// which would 4x the API count for a panel that's already top-N truncated.
// The Config inspector in Plan 6 fills in failing rules on detail view.
func FetchNonCompliant(ctx context.Context, c configClient) ([]NonCompliant, error) {
	resp, err := c.DescribeComplianceByResource(ctx, &configservice.DescribeComplianceByResourceInput{
		ComplianceTypes: []cfgtypes.ComplianceType{cfgtypes.ComplianceTypeNonCompliant},
		Limit:           10,
	})
	if err != nil {
		return nil, fmt.Errorf("describe compliance: %w", err)
	}
	out := make([]NonCompliant, 0, len(resp.ComplianceByResources))
	for _, r := range resp.ComplianceByResources {
		out = append(out, NonCompliant{
			ResourceType: aws.ToString(r.ResourceType),
			ResourceID:   aws.ToString(r.ResourceId),
			// FailingRule: resolved on demand in the Config inspector (Plan 6).
		})
	}
	return out, nil
}
```

- [ ] **Step 2: Write the failing test**

```go
package triage

import (
	"context"
	"fmt"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/configservice"
	cfgtypes "github.com/aws/aws-sdk-go-v2/service/configservice/types"
)

type fakeConfigClient struct {
	items []cfgtypes.Compliance
}

func (f *fakeConfigClient) DescribeComplianceByResource(_ context.Context,
	_ *configservice.DescribeComplianceByResourceInput,
	_ ...func(*configservice.Options),
) (*configservice.DescribeComplianceByResourceOutput, error) {
	arr := make([]cfgtypes.ComplianceByResource, len(f.items))
	for i, c := range f.items {
		arr[i] = cfgtypes.ComplianceByResource{
			ResourceType: aws.String("AWS::EC2::Instance"),
			ResourceId:   aws.String(fmt.Sprintf("i-%d", i)),
			Compliance:   &c,
		}
	}
	return &configservice.DescribeComplianceByResourceOutput{ComplianceByResources: arr}, nil
}

func TestFetchNonCompliant_Basic(t *testing.T) {
	f := &fakeConfigClient{items: []cfgtypes.Compliance{
		{ComplianceType: cfgtypes.ComplianceTypeNonCompliant},
		{ComplianceType: cfgtypes.ComplianceTypeNonCompliant},
	}}
	got, err := FetchNonCompliant(context.Background(), f)
	if err != nil {
		t.Fatalf("FetchNonCompliant: %v", err)
	}
	if len(got) != 2 {
		t.Errorf("want 2, got %d", len(got))
	}
	if got[0].ResourceID != "i-0" {
		t.Errorf("unexpected resource id: %s", got[0].ResourceID)
	}
}
```

Note: `cfgtypes.Compliance{...}` items in the test loop are zero-copied into `ComplianceByResource{Compliance: &c}`. Go's pre-1.22 loop-variable capture bug doesn't apply (project is on 1.26.2). The `fmt` import is required for the format string.

- [ ] **Step 3: Run tests**

```bash
go test ./internal/aws/triage -v -run TestFetchNonCompliant
```

Expected: PASS.

- [ ] **Step 4: Commit**

```bash
git add internal/aws/triage/config_noncompliant.go internal/aws/triage/config_noncompliant_test.go
git commit -m "feat(triage): FetchNonCompliant top-10 from AWS Config"
```

---

### Task 7: CloudTrail error-spike fetcher

**Files:**
- Create: `internal/aws/triage/cloudtrail_errors.go`
- Create: `internal/aws/triage/cloudtrail_errors_test.go`

- [ ] **Step 1: Write the fetcher**

```go
package triage

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/cloudtrail"
)

// cloudtrailClient is the narrow interface used by FetchCloudTrailErrorSpikes.
type cloudtrailClient interface {
	LookupEvents(ctx context.Context,
		in *cloudtrail.LookupEventsInput,
		opts ...func(*cloudtrail.Options),
	) (*cloudtrail.LookupEventsOutput, error)
}

// ctEventPayload is the minimal subset of CloudTrailEvent JSON we need.
// Decoding into a typed struct (rather than ad-hoc string parsing) is
// robust against escaped quotes and field-order shuffling.
type ctEventPayload struct {
	ErrorCode string `json:"errorCode"`
}

// FetchCloudTrailErrorSpikes returns the top error codes seen in CloudTrail
// management events within the last 1 hour. Events with no errorCode are
// excluded. Result is the unique (errorCode, eventSource) tuples sorted by
// count descending, top 10. The lookup is bounded to MaxResults=50 per call
// to respect CloudTrail's ~2 req/s throttle (spec §7.7 §8.9).
func FetchCloudTrailErrorSpikes(ctx context.Context, c cloudtrailClient) ([]Spike, error) {
	now := time.Now().UTC()
	start := now.Add(-1 * time.Hour)
	resp, err := c.LookupEvents(ctx, &cloudtrail.LookupEventsInput{
		StartTime:  aws.Time(start),
		EndTime:    aws.Time(now),
		MaxResults: aws.Int32(50),
	})
	if err != nil {
		return nil, fmt.Errorf("lookup events: %w", err)
	}
	type key struct{ Code, Source string }
	counts := make(map[key]int)
	for _, e := range resp.Events {
		// EventSource is a top-level field on the Event summary — no JSON parse needed.
		source := aws.ToString(e.EventSource)

		// errorCode is buried inside CloudTrailEvent JSON.
		var payload ctEventPayload
		if err := json.Unmarshal([]byte(aws.ToString(e.CloudTrailEvent)), &payload); err != nil {
			continue
		}
		if payload.ErrorCode == "" {
			continue
		}
		counts[key{Code: payload.ErrorCode, Source: source}]++
	}
	out := make([]Spike, 0, len(counts))
	for k, n := range counts {
		out = append(out, Spike{ErrorCode: k.Code, EventSource: k.Source, Count: n})
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].Count > out[j].Count
	})
	if len(out) > 10 {
		out = out[:10]
	}
	return out, nil
}
```

- [ ] **Step 2: Write the failing test**

```go
package triage

import (
	"context"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/cloudtrail"
	cttypes "github.com/aws/aws-sdk-go-v2/service/cloudtrail/types"
)

type fakeCloudTrailClient struct {
	events []cttypes.Event
}

func (f *fakeCloudTrailClient) LookupEvents(_ context.Context,
	_ *cloudtrail.LookupEventsInput, _ ...func(*cloudtrail.Options),
) (*cloudtrail.LookupEventsOutput, error) {
	return &cloudtrail.LookupEventsOutput{Events: f.events}, nil
}

func TestFetchCloudTrailErrorSpikes_GroupsAndSortsByCount(t *testing.T) {
	// 3 events with AccessDenied on s3, 1 throttle on ec2, 2 events with no errorCode.
	// EventSource is set on the top-level Event field; errorCode lives in the
	// CloudTrailEvent JSON body. This matches what the real CloudTrail API returns.
	mk := func(code, source string) cttypes.Event {
		body := `{}`
		if code != "" {
			body = `{"errorCode":"` + code + `"}`
		}
		return cttypes.Event{
			EventSource:     aws.String(source),
			CloudTrailEvent: aws.String(body),
		}
	}
	f := &fakeCloudTrailClient{events: []cttypes.Event{
		mk("AccessDenied", "s3.amazonaws.com"),
		mk("AccessDenied", "s3.amazonaws.com"),
		mk("AccessDenied", "s3.amazonaws.com"),
		mk("Throttling", "ec2.amazonaws.com"),
		mk("", "s3.amazonaws.com"),
		mk("", "ec2.amazonaws.com"),
	}}
	got, err := FetchCloudTrailErrorSpikes(context.Background(), f)
	if err != nil {
		t.Fatalf("FetchCloudTrailErrorSpikes: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("want 2 spikes, got %d: %+v", len(got), got)
	}
	if got[0].ErrorCode != "AccessDenied" || got[0].Count != 3 {
		t.Errorf("top spike wrong: %+v", got[0])
	}
	if got[1].ErrorCode != "Throttling" || got[1].Count != 1 {
		t.Errorf("second spike wrong: %+v", got[1])
	}
	if got[0].EventSource != "s3.amazonaws.com" {
		t.Errorf("expected EventSource preserved, got %q", got[0].EventSource)
	}
}

func TestFetchCloudTrailErrorSpikes_NoErrorsReturnsEmpty(t *testing.T) {
	f := &fakeCloudTrailClient{events: []cttypes.Event{
		{EventSource: aws.String("s3.amazonaws.com"), CloudTrailEvent: aws.String(`{}`)},
	}}
	got, err := FetchCloudTrailErrorSpikes(context.Background(), f)
	if err != nil {
		t.Fatalf("FetchCloudTrailErrorSpikes: %v", err)
	}
	if len(got) != 0 {
		t.Errorf("expected 0 spikes, got %+v", got)
	}
}
```

- [ ] **Step 3: Run tests**

```bash
go test ./internal/aws/triage -v -run TestFetchCloudTrailErrorSpikes
```

Expected: both PASS.

- [ ] **Step 4: Commit**

```bash
git add internal/aws/triage/cloudtrail_errors.go internal/aws/triage/cloudtrail_errors_test.go
git commit -m "feat(triage): FetchCloudTrailErrorSpikes 1h window with grouping"
```

---

### Task 8: Triage TUI messages

**Files:**
- Create: `internal/tui/triage_msgs.go`

- [ ] **Step 1: Write the message types**

```go
package tui

import (
	"time"

	"github.com/nchillal/cloudpilot/internal/aws/triage"
)

// panelLoadedMsg is emitted when one Triage panel's fetch completes.
// The TUI merges items into the Snapshot and re-renders just that panel.
type panelLoadedMsg struct {
	Panel triage.PanelID
	Items any   // []triage.Alarm | []triage.Finding | ... (type-switched in handler)
	Err   error
}

// triageRefreshTickMsg is emitted by the 60s refresh tick.
type triageRefreshTickMsg struct{ At time.Time }

// DrillToInspectorMsg is emitted when the user presses enter on a triage
// row. AppModel routes it to the appropriate FeatureController. Per spec
// §7.6 the receiving inspector should consume ResourceID via a
// WithPreselect(id) constructor option — Plans 3-4 add that. Plan 1 stubs
// the handler with a "not yet implemented" status message.
type DrillToInspectorMsg struct {
	Service    string // "cloudwatch", "guardduty", "cloudformation", "config", "cloudtrail"
	ResourceID string // alarm name | finding ID | stack name | resource ID | error code
}
```

- [ ] **Step 2: Verify build**

```bash
go build ./internal/tui
```

Expected: PASS.

- [ ] **Step 3: Commit**

```bash
git add internal/tui/triage_msgs.go
git commit -m "feat(tui): triage message types panelLoaded, refresh tick, drill"
```

---

### Task 9: Triage controller — state and dispatch

**Files:**
- Create: `internal/tui/triage_controller.go`

- [ ] **Step 1: Write the controller**

```go
package tui

import (
	"context"
	"time"

	"github.com/charmbracelet/bubbles/spinner"
	tea "github.com/charmbracelet/bubbletea"

	awsClient "github.com/nchillal/cloudpilot/internal/aws"
	"github.com/nchillal/cloudpilot/internal/aws/triage"
	"github.com/nchillal/cloudpilot/internal/session"
)

const triageRefreshInterval = 60 * time.Second

// TriageController owns the Triage Console state machine. It dispatches one
// tea.Cmd per panel on Init and on each 60s tick, merging results into a
// Snapshot as panelLoadedMsg arrives. Per-panel loading flags drive the
// skeleton-spinner UX.
type TriageController struct {
	pool    *awsClient.ClientPool
	region  string // empty if multiple regions selected
	regions []string
	sess    *session.State

	snap         *triage.Snapshot  // currently displayed (may be stale during refresh)
	pending      *triage.Snapshot  // mid-refresh accumulator; swapped in atomically
	loading      map[triage.PanelID]bool

	statusMsg     string
	statusUntil   time.Time

	cursor       int            // row within active panel
	activePanel  triage.PanelID
	spinner      spinner.Model
	done         bool
	width, height int
}

func NewTriageController(pool *awsClient.ClientPool, regions []string, sess *session.State) *TriageController {
	region := ""
	if len(regions) == 1 {
		region = regions[0]
	}
	sp := spinner.New()
	sp.Spinner = spinner.Dot
	return &TriageController{
		pool:        pool,
		region:      region,
		regions:     regions,
		sess:        sess,
		snap:        triage.NewSnapshot(),
		loading:     make(map[triage.PanelID]bool),
		activePanel: triage.PanelAlarms,
		spinner:     sp,
	}
}

func (c *TriageController) Init() tea.Cmd {
	return tea.Batch(
		c.spinner.Tick,
		c.refreshTick(),
		c.dispatchAll()...,
	)
}

// refreshTick returns a Cmd that emits triageRefreshTickMsg every interval.
func (c *TriageController) refreshTick() tea.Cmd {
	return tea.Tick(triageRefreshInterval, func(t time.Time) tea.Msg {
		return triageRefreshTickMsg{At: t}
	})
}

// dispatchAll returns one Cmd per panel; each marks the panel loading and
// runs the corresponding Fetch* function against the pool's regional client.
// If the user has multiple regions selected, the first region is used; the
// inspector layer fans out across regions, not the triage layer (a
// region-wise Triage Console is deferred).
func (c *TriageController) dispatchAll() []tea.Cmd {
	region := c.region
	if region == "" && len(c.regions) > 0 {
		region = c.regions[0]
	}
	for _, p := range []triage.PanelID{
		triage.PanelAlarms,
		triage.PanelFindings,
		triage.PanelStackFails,
		triage.PanelNonCompliant,
		triage.PanelErrorSpikes,
	} {
		c.loading[p] = true
	}
	pool := c.pool
	return []tea.Cmd{
		func() tea.Msg {
			items, err := triage.FetchActiveAlarms(context.Background(), pool.GetCloudWatchClient(region))
			return panelLoadedMsg{Panel: triage.PanelAlarms, Items: items, Err: err}
		},
		func() tea.Msg {
			items, err := triage.FetchRecentFindings(context.Background(), pool.GetGuardDutyClient(region))
			return panelLoadedMsg{Panel: triage.PanelFindings, Items: items, Err: err}
		},
		func() tea.Msg {
			items, err := triage.FetchRecentStackFailures(context.Background(), pool.GetCFNClient(region))
			return panelLoadedMsg{Panel: triage.PanelStackFails, Items: items, Err: err}
		},
		func() tea.Msg {
			items, err := triage.FetchNonCompliant(context.Background(), pool.GetConfigServiceClient(region))
			return panelLoadedMsg{Panel: triage.PanelNonCompliant, Items: items, Err: err}
		},
		func() tea.Msg {
			items, err := triage.FetchCloudTrailErrorSpikes(context.Background(), pool.GetCloudTrailClient(region))
			return panelLoadedMsg{Panel: triage.PanelErrorSpikes, Items: items, Err: err}
		},
	}
}

func (c *TriageController) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		c.width = msg.Width
		c.height = msg.Height
		return c, nil

	case spinner.TickMsg:
		var cmd tea.Cmd
		c.spinner, cmd = c.spinner.Update(msg)
		return c, cmd

	case triageRefreshTickMsg:
		// Spec §7.1: do NOT blank the screen on refresh — keep the previous
		// snapshot visible (marked stale) while new fetches are in flight.
		// The pending snapshot accumulates panelLoadedMsg results until all
		// five panels report, then atomically swaps in.
		c.pending = triage.NewSnapshot()
		return c, tea.Batch(append(c.dispatchAll(), c.refreshTick())...)

	case panelLoadedMsg:
		c.loading[msg.Panel] = false
		// Choose target snapshot: pending if mid-refresh, else current.
		target := c.snap
		if c.pending != nil {
			target = c.pending
		}
		if msg.Err != nil {
			target.SetError(msg.Panel, msg.Err)
		} else {
			switch msg.Panel {
			case triage.PanelAlarms:
				if items, ok := msg.Items.([]triage.Alarm); ok {
					target.Alarms = items
				}
			case triage.PanelFindings:
				if items, ok := msg.Items.([]triage.Finding); ok {
					target.Findings = items
				}
			case triage.PanelStackFails:
				if items, ok := msg.Items.([]triage.StackFail); ok {
					target.StackFails = items
				}
			case triage.PanelNonCompliant:
				if items, ok := msg.Items.([]triage.NonCompliant); ok {
					target.NonCompliant = items
				}
			case triage.PanelErrorSpikes:
				if items, ok := msg.Items.([]triage.Spike); ok {
					target.ErrorSpikes = items
				}
			}
		}
		// If all 5 panels have reported in the pending refresh, swap.
		if c.pending != nil && c.allPanelsReported() {
			c.snap = c.pending
			c.pending = nil
		}
		return c, nil

	case tea.KeyMsg:
		return c.handleKey(msg)
	}
	return c, nil
}

func (c *TriageController) handleKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "q":
		return c, tea.Quit
	case "esc":
		c.done = true
		return c, func() tea.Msg { return GoBackMsg{} }
	case "r":
		c.pending = triage.NewSnapshot()
		return c, tea.Batch(c.dispatchAll()...)
	case "tab":
		c.activePanel = c.nextPanel()
		c.cursor = 0
	case "shift+tab":
		c.activePanel = c.prevPanel()
		c.cursor = 0
	case "j", "down":
		if c.cursor < c.activePanelLen()-1 {
			c.cursor++
		}
	case "k", "up":
		if c.cursor > 0 {
			c.cursor--
		}
	case "enter":
		return c.drill()
	}
	return c, nil
}

// SetStatus displays a transient status message for ~3s. Called by AppModel
// when a DrillToInspectorMsg is intercepted (Plan 1 stub) so the user sees
// feedback that the row was activated.
func (c *TriageController) SetStatus(msg string) {
	c.statusMsg = msg
	c.statusUntil = time.Now().Add(3 * time.Second)
}

// allPanelsReported returns true when every panel ID is no longer marked loading.
func (c *TriageController) allPanelsReported() bool {
	for _, p := range []triage.PanelID{
		triage.PanelAlarms, triage.PanelFindings, triage.PanelStackFails,
		triage.PanelNonCompliant, triage.PanelErrorSpikes,
	} {
		if c.loading[p] {
			return false
		}
	}
	return true
}

func (c *TriageController) nextPanel() triage.PanelID {
	order := []triage.PanelID{
		triage.PanelAlarms, triage.PanelFindings, triage.PanelStackFails,
		triage.PanelNonCompliant, triage.PanelErrorSpikes,
	}
	for i, p := range order {
		if p == c.activePanel {
			return order[(i+1)%len(order)]
		}
	}
	return order[0]
}

func (c *TriageController) prevPanel() triage.PanelID {
	order := []triage.PanelID{
		triage.PanelAlarms, triage.PanelFindings, triage.PanelStackFails,
		triage.PanelNonCompliant, triage.PanelErrorSpikes,
	}
	for i, p := range order {
		if p == c.activePanel {
			return order[(i-1+len(order))%len(order)]
		}
	}
	return order[0]
}

func (c *TriageController) activePanelLen() int {
	switch c.activePanel {
	case triage.PanelAlarms:
		return len(c.snap.Alarms)
	case triage.PanelFindings:
		return len(c.snap.Findings)
	case triage.PanelStackFails:
		return len(c.snap.StackFails)
	case triage.PanelNonCompliant:
		return len(c.snap.NonCompliant)
	case triage.PanelErrorSpikes:
		return len(c.snap.ErrorSpikes)
	}
	return 0
}

// drill emits DrillToInspectorMsg for the selected row. The Service field
// is derived from the active panel; ResourceID is the row's primary key.
func (c *TriageController) drill() (tea.Model, tea.Cmd) {
	if c.activePanelLen() == 0 {
		return c, nil
	}
	switch c.activePanel {
	case triage.PanelAlarms:
		if c.cursor < len(c.snap.Alarms) {
			id := c.snap.Alarms[c.cursor].Name
			return c, func() tea.Msg { return DrillToInspectorMsg{Service: "cloudwatch", ResourceID: id} }
		}
	case triage.PanelFindings:
		if c.cursor < len(c.snap.Findings) {
			id := c.snap.Findings[c.cursor].ID
			return c, func() tea.Msg { return DrillToInspectorMsg{Service: "guardduty", ResourceID: id} }
		}
	case triage.PanelStackFails:
		if c.cursor < len(c.snap.StackFails) {
			id := c.snap.StackFails[c.cursor].StackName
			return c, func() tea.Msg { return DrillToInspectorMsg{Service: "cloudformation", ResourceID: id} }
		}
	case triage.PanelNonCompliant:
		if c.cursor < len(c.snap.NonCompliant) {
			id := c.snap.NonCompliant[c.cursor].ResourceID
			return c, func() tea.Msg { return DrillToInspectorMsg{Service: "config", ResourceID: id} }
		}
	case triage.PanelErrorSpikes:
		if c.cursor < len(c.snap.ErrorSpikes) {
			id := c.snap.ErrorSpikes[c.cursor].ErrorCode
			return c, func() tea.Msg { return DrillToInspectorMsg{Service: "cloudtrail", ResourceID: id} }
		}
	}
	return c, nil
}

// FeatureController interface methods.

func (c *TriageController) SetSize(w, h int)        { c.width, c.height = w, h }
func (c *TriageController) Done() bool              { return c.done }
func (c *TriageController) Result() any             { return nil }
func (c *TriageController) HelpKeys() string {
	return "tab/⇧tab panel | j/k navigate | enter drill | r refresh | esc back | q quit"
}
```

- [ ] **Step 2: Verify build**

```bash
go build ./internal/tui
```

Expected: PASS.

- [ ] **Step 3: Commit**

```bash
git add internal/tui/triage_controller.go
git commit -m "feat(tui): TriageController with parallel dispatch and 60s tick"
```

---

### Task 10: Triage view — five-panel render

**Files:**
- Create: `internal/tui/triage_view.go`

- [ ] **Step 1: Write the view**

```go
package tui

import (
	"fmt"
	"strings"
	"time"

	"github.com/charmbracelet/lipgloss"

	"github.com/nchillal/cloudpilot/internal/aws/awserr"
	"github.com/nchillal/cloudpilot/internal/aws/triage"
)

var (
	panelHeaderStyle = lipgloss.NewStyle().
				Bold(true).
				Foreground(lipgloss.Color("#89b4fa"))
	panelHeaderActive = panelHeaderStyle.
				Background(lipgloss.Color("#313244")).
				Padding(0, 1)
	panelRowActive = lipgloss.NewStyle().
				Foreground(lipgloss.Color("#1e1e2e")).
				Background(lipgloss.Color("#89b4fa"))
	panelEmptyOK = lipgloss.NewStyle().
				Foreground(lipgloss.Color("#a6e3a1"))
	panelEmptyErr = lipgloss.NewStyle().
				Foreground(lipgloss.Color("#f38ba8"))
	panelEmptyInfo = lipgloss.NewStyle().
				Foreground(lipgloss.Color("#89dceb"))
	panelStaleTag = lipgloss.NewStyle().
				Foreground(lipgloss.Color("#a6adc8")).
				Italic(true)
)

// View renders the five-panel Triage Console body.
func (c *TriageController) View() string {
	var b strings.Builder

	b.WriteString(c.renderRefreshHeader())
	b.WriteString("\n\n")

	b.WriteString(c.renderPanel(triage.PanelAlarms, "🔥 Active Alarms (CloudWatch)", "No alarms in ALARM state"))
	b.WriteString("\n")
	b.WriteString(c.renderPanel(triage.PanelFindings, "🛡️  GuardDuty Findings (24h, sev ≥ Medium)", "No findings in the last 24h"))
	b.WriteString("\n")
	b.WriteString(c.renderPanel(triage.PanelStackFails, "🪨 Stack Failures (CloudFormation, 24h)", "No failed stacks in the last 24h"))
	b.WriteString("\n")
	b.WriteString(c.renderPanel(triage.PanelNonCompliant, "⚖️  Config Non-Compliant (top 10)", "No non-compliant resources"))
	b.WriteString("\n")
	b.WriteString(c.renderPanel(triage.PanelErrorSpikes, "📜 CloudTrail Error Spikes (1h)", "No error spikes in the last 1h"))

	// Transient status message (from drill stub). Renders below panels for 3s.
	if c.statusMsg != "" && time.Now().Before(c.statusUntil) {
		b.WriteString("\n")
		b.WriteString(panelEmptyInfo.Render("  ⓘ " + c.statusMsg))
	}

	return b.String()
}

func (c *TriageController) renderRefreshHeader() string {
	// Note: spec §5.1 calls for the timestamp in the status bar. Plan 1
	// puts it in the body header as an interim solution. Promoting to the
	// status bar requires extending FeatureController with a StatusLine()
	// method — deferred to Plan 2's broader status-bar work.
	age := time.Since(c.snap.FetchedAt).Truncate(time.Second)
	suffix := ""
	if c.pending != nil {
		suffix = " (refreshing…)"
	} else if age > 90*time.Second {
		suffix = fmt.Sprintf(" (stale %s)", age)
	}
	return panelStaleTag.Render(fmt.Sprintf("Last refresh: %s ago%s — press r to refresh now", age, suffix))
}

func (c *TriageController) renderPanel(p triage.PanelID, title, emptyText string) string {
	var b strings.Builder

	headerStyle := panelHeaderStyle
	if c.activePanel == p {
		headerStyle = panelHeaderActive
	}
	b.WriteString(headerStyle.Render(title))
	b.WriteString("\n")

	// Loading skeleton.
	if c.loading[p] {
		b.WriteString("  " + c.spinner.View() + " loading...\n")
		return b.String()
	}

	// Per-panel error.
	if err := c.snap.PanelErrors[p]; err != nil {
		cat := awserr.Classify(err)
		var errStyle lipgloss.Style
		switch cat {
		case awserr.ServiceDisabled:
			errStyle = panelEmptyInfo
			b.WriteString(errStyle.Render("  ⓘ " + awserr.UserMessage(cat)))
		case awserr.IAMDenial:
			errStyle = panelEmptyErr
			b.WriteString(errStyle.Render("  ⚠ Read permission denied"))
		default:
			errStyle = panelEmptyErr
			b.WriteString(errStyle.Render("  ✗ " + awserr.UserMessage(cat) + " — press r to retry"))
		}
		b.WriteString("\n")
		return b.String()
	}

	rows := c.panelRows(p)
	if len(rows) == 0 {
		b.WriteString(panelEmptyOK.Render("  ✓ " + emptyText))
		b.WriteString("\n")
		return b.String()
	}

	// Top 10 rows per panel.
	limit := len(rows)
	if limit > 10 {
		limit = 10
	}
	for i := 0; i < limit; i++ {
		marker := "  "
		row := rows[i]
		if c.activePanel == p && i == c.cursor {
			marker = "❯ "
			row = panelRowActive.Render(row)
		}
		b.WriteString(marker + row + "\n")
	}
	if len(rows) > 10 {
		b.WriteString(panelStaleTag.Render(fmt.Sprintf("  … and %d more", len(rows)-10)))
		b.WriteString("\n")
	}
	return b.String()
}

// panelRows returns formatted strings for each row in the active panel.
func (c *TriageController) panelRows(p triage.PanelID) []string {
	switch p {
	case triage.PanelAlarms:
		out := make([]string, len(c.snap.Alarms))
		for i, a := range c.snap.Alarms {
			out[i] = fmt.Sprintf("%-40s  %-15s  %s", trunc(a.Name, 40), a.Namespace, humanizeAgo(a.StateSince))
		}
		return out
	case triage.PanelFindings:
		out := make([]string, len(c.snap.Findings))
		for i, f := range c.snap.Findings {
			out[i] = fmt.Sprintf("sev=%.1f  %-50s  %s", f.Severity, trunc(f.Type, 50), humanizeAgo(f.UpdatedAt))
		}
		return out
	case triage.PanelStackFails:
		out := make([]string, len(c.snap.StackFails))
		for i, s := range c.snap.StackFails {
			out[i] = fmt.Sprintf("%-40s  %-30s  %s", trunc(s.StackName, 40), s.Status, humanizeAgo(s.LastUpdated))
		}
		return out
	case triage.PanelNonCompliant:
		out := make([]string, len(c.snap.NonCompliant))
		for i, r := range c.snap.NonCompliant {
			out[i] = fmt.Sprintf("%-30s  %s", r.ResourceType, r.ResourceID)
		}
		return out
	case triage.PanelErrorSpikes:
		out := make([]string, len(c.snap.ErrorSpikes))
		for i, s := range c.snap.ErrorSpikes {
			out[i] = fmt.Sprintf("%-25s  %-30s  count=%d", s.ErrorCode, s.EventSource, s.Count)
		}
		return out
	}
	return nil
}

func trunc(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n-1] + "…"
}

func humanizeAgo(t time.Time) string {
	if t.IsZero() {
		return "—"
	}
	d := time.Since(t).Truncate(time.Second)
	switch {
	case d < time.Minute:
		return fmt.Sprintf("%ds ago", int(d.Seconds()))
	case d < time.Hour:
		return fmt.Sprintf("%dm ago", int(d.Minutes()))
	case d < 24*time.Hour:
		return fmt.Sprintf("%dh ago", int(d.Hours()))
	default:
		return fmt.Sprintf("%dd ago", int(d.Hours()/24))
	}
}
```

- [ ] **Step 2: Verify build**

```bash
go build ./internal/tui
```

Expected: PASS.

- [ ] **Step 3: Commit**

```bash
git add internal/tui/triage_view.go
git commit -m "feat(tui): TriageController.View — five panels with empty-state grammar"
```

---

### Task 11: Triage controller — Update transition tests

**Files:**
- Create: `internal/tui/triage_controller_test.go`

- [ ] **Step 1: Write Update tests**

```go
package tui

import (
	"errors"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/nchillal/cloudpilot/internal/aws/triage"
)

func newTestTriage() *TriageController {
	return &TriageController{
		snap:        triage.NewSnapshot(),
		loading:     map[triage.PanelID]bool{},
		activePanel: triage.PanelAlarms,
	}
}

func TestTriage_PanelLoadedMergesItems(t *testing.T) {
	c := newTestTriage()
	c.loading[triage.PanelAlarms] = true
	model, _ := c.Update(panelLoadedMsg{
		Panel: triage.PanelAlarms,
		Items: []triage.Alarm{{Name: "HighCPU"}},
	})
	c2 := model.(*TriageController)
	if len(c2.snap.Alarms) != 1 {
		t.Errorf("expected 1 alarm merged, got %d", len(c2.snap.Alarms))
	}
	if c2.loading[triage.PanelAlarms] {
		t.Errorf("expected loading flag cleared")
	}
}

func TestTriage_PanelLoadedErrorRecorded(t *testing.T) {
	c := newTestTriage()
	c.loading[triage.PanelFindings] = true
	model, _ := c.Update(panelLoadedMsg{
		Panel: triage.PanelFindings,
		Err:   errors.New("ServiceDisabled"),
	})
	c2 := model.(*TriageController)
	if c2.snap.PanelErrors[triage.PanelFindings] == nil {
		t.Errorf("expected error recorded")
	}
	if c2.loading[triage.PanelFindings] {
		t.Errorf("expected loading flag cleared even on error")
	}
}

func TestTriage_TabCyclesPanels(t *testing.T) {
	c := newTestTriage()
	if c.activePanel != triage.PanelAlarms {
		t.Fatalf("expected starting at Alarms")
	}
	c2, _ := c.Update(tea.KeyMsg{Type: tea.KeyTab})
	c3 := c2.(*TriageController)
	if c3.activePanel != triage.PanelFindings {
		t.Errorf("tab should advance to Findings, got %s", c3.activePanel)
	}
}

func TestTriage_DrillEmitsServiceMessage(t *testing.T) {
	c := newTestTriage()
	c.snap.Alarms = []triage.Alarm{{Name: "HighCPU"}}
	_, cmd := c.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if cmd == nil {
		t.Fatalf("expected drill cmd, got nil")
	}
	msg := cmd()
	d, ok := msg.(DrillToInspectorMsg)
	if !ok {
		t.Fatalf("expected DrillToInspectorMsg, got %T", msg)
	}
	if d.Service != "cloudwatch" || d.ResourceID != "HighCPU" {
		t.Errorf("drill message wrong: %+v", d)
	}
}

func TestTriage_EnterOnEmptyPanelNoOp(t *testing.T) {
	c := newTestTriage()
	// Alarms slice is empty.
	_, cmd := c.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if cmd != nil {
		t.Errorf("expected no cmd on empty panel, got %v", cmd)
	}
}

func TestTriage_EscEmitsGoBack(t *testing.T) {
	c := newTestTriage()
	_, cmd := c.Update(tea.KeyMsg{Type: tea.KeyEsc})
	if cmd == nil {
		t.Fatalf("expected GoBackMsg cmd")
	}
	msg := cmd()
	if _, ok := msg.(GoBackMsg); !ok {
		t.Errorf("expected GoBackMsg, got %T", msg)
	}
}
```

- [ ] **Step 2: Run tests**

```bash
go test ./internal/tui -v -run TestTriage
```

Expected: all 6 PASS.

- [ ] **Step 3: Commit**

```bash
git add internal/tui/triage_controller_test.go
git commit -m "test(tui): triage Update transitions and drill dispatch"
```

---

### Task 12: MainMenu — add Triage Console as first item

**Files:**
- Modify: `internal/tui/mainmenu.go`

- [ ] **Step 1: Read mainmenu.go to find the choices slice**

Look at `NewMainMenuModel` — locate the `choices` and `labels` slices initialization.

- [ ] **Step 2: Insert "triage" as the first entry**

In both the `choices` slice (string IDs) and `labels` slice (display names), insert at index 0:

```go
choices: []string{"triage", "ec2", "subnets", "paramstore", "secretsmanager", "ebsstorage", "iamroles", "s3", "kms"},
labels:  []string{"Triage Console", "EC2 Instances", "Subnets / VPC", "Parameter Store", "Secrets Manager", "EBS Storage", "IAM Roles", "S3", "KMS"},
```

(Match the existing slice contents exactly — do not assume the existing strings without reading first.)

- [ ] **Step 3: Verify build and run existing tests**

```bash
go build ./...
go test ./internal/tui
```

Expected: PASS.

- [ ] **Step 4: Commit**

```bash
git add internal/tui/mainmenu.go
git commit -m "feat(tui): add Triage Console as first main menu item"
```

---

### Task 13: AppModel — register TriageController in launchFeature

**Files:**
- Modify: `internal/tui/app.go`

- [ ] **Step 1: Add the "triage" case**

In `launchFeature` (around line 304 — after Plan 0 modifications this is the function that takes `extraCmds ...tea.Cmd`), add a new case at the top of the switch (so it appears first and matches the new menu position):

```go
		case "triage":
			ctrl := NewTriageController(m.clientPool, m.regions, m.session)
			ctrl.SetSize(m.width, m.height-layoutChrome)
			m.activeFeature = ctrl
			m.state = StateFeature
			return m, tea.Batch(append([]tea.Cmd{ctrl.Init()}, extraCmds...)...)
```

- [ ] **Step 2: Verify build**

```bash
go build ./...
```

Expected: PASS.

- [ ] **Step 3: Commit**

```bash
git add internal/tui/app.go
git commit -m "feat(app): wire TriageController in launchFeature"
```

---

### Task 14: AppModel — handle DrillToInspectorMsg

**Files:**
- Modify: `internal/tui/app.go`

- [ ] **Step 1: Add a handler in Update**

In the outer type switch of `Update`, add a new case after the existing message handlers (e.g., after `SubnetsLoadedMsg`):

```go
		case DrillToInspectorMsg:
			// Inspectors for triage drill targets ship in Plans 3-4. Until
			// then, route a transient status message to the active controller
			// so the user sees feedback. The triage controller stays active.
			if tc, ok := m.activeFeature.(*TriageController); ok {
				tc.SetStatus(fmt.Sprintf(
					"Inspector for %s not yet implemented (%s ships in a later plan)",
					msg.Service, inspectorPlanFor(msg.Service)))
			}
			return m, nil
```

Add a small helper at the bottom of `app.go`:

```go
// inspectorPlanFor maps a triage service id to the plan number that ships
// its inspector. Used to make the "not yet implemented" message specific.
func inspectorPlanFor(service string) string {
	switch service {
	case "cloudwatch", "cloudtrail", "guardduty":
		return "Plan 3"
	case "cloudformation":
		return "Plan 4"
	case "config":
		return "Plan 6"
	}
	return "a later plan"
}
```

Add `"fmt"` to imports if not already present.

- [ ] **Step 2: Verify build**

```bash
go build ./...
```

Expected: PASS.

- [ ] **Step 3: Commit**

```bash
git add internal/tui/app.go
git commit -m "feat(app): stub DrillToInspectorMsg handler with plan reference"
```

---

### Task 15: AppModel — invalidate session on goBack to profile/region

**Files:**
- Modify: `internal/tui/app.go`

This fixes Plan 0's known issue #1. Triage is the first consumer of `m.session.IAMCaps`, so the bug must land here.

- [ ] **Step 1: Clear session on profile/region back-nav**

In `goBack()` (around line 443), update the `StateProfiles` and `StateRegions` cases to clear the session:

```go
func (m AppModel) goBack() (AppModel, tea.Cmd) {
	switch m.state {
	case StateProfiles:
		m.state = StateMainMenu
		m.mainMenu = NewMainMenuModel(m.config.ParamStore.SecretsManagerEnabled())
		// Profile change invalidates IAM caps and audit context — close
		// and clear so the next region selection rebuilds.
		if m.session != nil {
			_ = m.session.Close(context.Background())
			m.session = nil
		}
	case StateRegions:
		m.state = StateProfiles
		m.profiles = NewProfilesModel()
		if m.session != nil {
			_ = m.session.Close(context.Background())
			m.session = nil
		}
		return m, m.profiles.Init()
	case StateFeature:
		m.activeFeature = nil
		m.state = StateRegions
		m.regionSel = NewRegionsModel(m.allRegions, m.config.PreferredRegions)
	}
	return m, nil
}
```

Note: `StateFeature → StateRegions` does NOT clear the session — same profile, possibly different region. The next `RegionsSelectedMsg` will re-issue `initSession` via the existing `launchFeature(extraCmds...)` plumbing, populating `m.session` with caps for the new region.

- [ ] **Step 2: Verify build and existing tests**

```bash
go build ./...
go test ./...
```

Expected: PASS.

- [ ] **Step 3: Commit**

```bash
git add internal/tui/app.go
git commit -m "fix(app): invalidate session on profile/region back-navigation"
```

---

### Task 16: Manual smoke test

**Files:** none.

- [ ] **Step 1: Build and run**

```bash
go build -o cloudpilot
./cloudpilot
```

- [ ] **Step 2: Verify the triage flow**

1. Select a profile and a region. The main menu shows "Triage Console" as the first item.
2. Select Triage Console. The five-panel dashboard opens with skeleton spinners.
3. **Panels render incrementally** — alarms typically arrives first (~200ms); Config or CloudTrail last (~1s+). Each panel updates independently.
4. **Empty-state grammar verifies**: if GuardDuty isn't enabled, the Findings panel shows "Service not enabled in this region" in blue. If you lack `cloudtrail:LookupEvents`, the spikes panel shows "Read permission denied" in yellow.
5. **Tab cycles** through the five panel headers (active panel shown highlighted). j/k moves cursor within active panel.
6. **Enter on any row** → status bar shows e.g. "Inspector for cloudwatch not yet implemented (Plan 3 ships in a later plan)". Triage view remains.
7. **r** refreshes immediately; panels re-enter loading state and re-render.
8. **Wait 60s** — the auto-refresh tick fires (verify via clearing some recent error then re-checking).
9. **Esc** returns to region picker. **Pick a different region** — Triage re-opens, fetches against the new region (alarms are region-specific; verify count differs if your regions have different alarm sets).
10. **Esc twice → different profile**. The IAM caps cache for the old profile should be released. Verify by either logs or just confirming `m.session` is rebuilt (audit file timestamp on next action).

- [ ] **Step 3: Document any failures**

If any check fails, file a follow-up issue. The plan is complete only when all 10 checks pass on at least one tested profile.

---

## Self-Review Checklist

- §5.1 Triage Console — 5 panels, scrollable, refreshable, tab/j/k/enter/r ✓
- §6.3 Snapshot struct — exact field names, PanelErrors, FetchedAt ✓
- §6.4 Concurrency model — 5 parallel `tea.Cmd`s on Init; tea.Tick for 60s ✓
- §7.2 Triage fan-out — incremental render via panelLoadedMsg, partial-success ✓
- §7.6 Triage → Inspector drill-down — `DrillToInspectorMsg{Service, ResourceID}` (only the identifier, no data ✓)
- §8.8 Region availability — GuardDuty FetchRecentFindings returns nil/nil if no detector ✓
- §8.10 Empty-state grammar — 4 flavors (loaded/empty in green, API error in red, ServiceDisabled in blue, IAMDenial in yellow) ✓
- §9.4 critical test #4 — `Snapshot` partial-success in Task 2 ✓

Spec items intentionally deferred to later plans:
- Severity-tag enrichment on alarms (deferred from Task 3) — DescribeAlarmTags is per-alarm; out of budget for the 60s tick. Add in CloudWatch inspector (Plan 3).
- FailingRule in NonCompliant — GetComplianceDetailsByResource is per-resource; fill in via Config inspector (Plan 6).
- Severity tag on alarms via tag lookup — see above.
- Drill-through to actual inspectors — Plans 3, 4, 6.

---

## Known Issues to Fix in Plan 2+

1. **CloudTrail event parsing covers errorCode only.** The full CloudTrail event schema has dozens of fields; the CloudTrail inspector (Plan 3) needs richer decoding for user, sourceIPAddress, requestParameters, etc.
2. **Region scoping is single-region for fan-out.** When the user selects multiple regions, Triage fetches against the first only. A region-wise panel breakdown is real value but a major UX change; defer to a follow-up after multi-account work.
3. **GuardDuty detector ID is re-fetched every refresh.** Cache on `session.State` after first successful ListDetectors. Defer; one extra API call per 60s is cheap.
4. **Refresh timestamp is in body header, not status bar.** Spec §5.1 wants it in the status bar. Promoting requires extending `FeatureController` with a `StatusLine() string` method that all 8 existing controllers implement (mostly returning ""). Defer to Plan 2's broader status-bar enhancements (mode indicator + freshness + bulk action progress).
5. **GuardDuty `Resource.ResourceType` is nil for some finding kinds** (Kubernetes, EKSCluster). Rows render with empty Resource column. Fix in GuardDuty inspector (Plan 3) by walking Resource.* sub-types.

---

## Out of Scope (Plan 1)

- Inspector implementations (Plans 3-4, 6)
- Action Pad mutations from triage rows (Plans 2+)
- Per-row severity tag enrichment, failing rule lookup (later inspectors)
- Multi-region Triage Console panels (deferred)

---

## Execution Notes

- 16 tasks ≈ 16 commits. TDD where the test is the spec (Tasks 2, 3, 4, 5, 6, 7, 11).
- Plan 1 introduces the first real consumer of Plan 0's `session.State`. Task 15's fix is load-bearing — without it, profile switching leaves stale IAM caps.
- The triage layer deliberately does NOT cache data (spec §7.3: "During an incident, cache hit = wrong answer"). Every 60s tick re-fetches every panel.
