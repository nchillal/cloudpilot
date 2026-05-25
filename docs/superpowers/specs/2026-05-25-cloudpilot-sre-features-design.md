# CloudPilot — SRE Feature Set Design

**Status:** Draft, pending user review
**Date:** 2026-05-25
**Author:** Nagendra (with Claude as design partner)
**Related profile context:** `isds-aws-account-dev-5784` (services in use: 30 — see motivation below)

---

## 1. Summary

CloudPilot evolves from a service-by-service AWS browser into an **incident-first SRE
console**. A new **Triage Console** becomes the default landing view, aggregating
incident-relevant signals from CloudWatch, GuardDuty, CloudFormation, AWS Config, and
CloudTrail into a single scannable pane. Underneath, **nine net-new service
inspectors** extend the existing inspector pattern, and a universal **Action Pad**
brings read-write capability with strong confirmation gates (dry-run by default,
typed-confirmation modals, blast-radius preview, local audit log).

Scope is **single profile / single region per session** — matching CloudPilot's
existing model. CloudPilot is an **interaction tool for already-created resources**;
resource creation lives in IaC and CI and is explicitly out of scope.

---

## 2. Motivation

A scan of the active AWS account showed 30 services in use spanning compute,
databases, networking, security, observability, DevOps, and data orchestration. The
existing CloudPilot TUI surfaces only ~9 of these (EC2, S3, IAM, KMS, EBS,
SecretsManager, SSM/ParamStore, Subnets) — covering daily resource browsing well, but
leaving large gaps for an SRE on call.

The four canonical SRE workflows are:

- **A. Incident response / firefighting** — *"I just got paged. What's broken?"*
- **B. Daily operations & triage** — *"It's 9am. What does my fleet look like?"*
- **C. Capacity, cost & cleanup** — *"What's overprovisioned or orphaned?"*
- **D. Change management & access** — *"I need to grant / push / verify."*

This design optimizes for **A > B > D > C** (incident-first), with B
well-supported, D lightly covered, and C deferred.

---

## 3. Constraints & Decisions

The following design decisions were locked in during brainstorming and govern the
rest of the document.

| Decision | Choice | Rationale |
|---|---|---|
| Pillar ranking | **A > B > D > C** | Incident response is the highest-value moment for an SRE tool. |
| Action boundary | **Read-write with confirmation gates** | Direct value during incidents. Gates (dry-run, typed-confirm, blast-radius) keep blast radius bounded. |
| Account scope | **Single profile / single region per session** | Matches existing CloudPilot model. Multi-account is real value but a major lift; defer. |
| Architectural framing | **Hybrid γ — Triage Console as headline, service inspectors as depth** | Resolves tension between incident-first (favors aggregation) and architectural continuity (favors per-service). |
| Resource creation | **Out of scope** | CloudPilot is an interaction tool; creation belongs in IaC and CI. |

---

## 4. Out of Scope

Explicitly excluded from this design (and from any feature decisions made
under it):

- **CodePipeline integration** — explicitly removed during brainstorming. Deploy
  visibility for AWS-native deploys comes via CloudFormation stack events; non-AWS
  deploy tools (Spinnaker, ArgoCD, internal platforms) are a known blind spot to
  revisit later.
- **Multi-account / multi-region** — single profile + single region per session.
- **Resource creation** — no `Create*` actions in the Action Pad; no provisioning UI.
  (The pre-existing EBS "Provision" capability sits in tension with this boundary
  and is flagged as a future-conversation item, not part of this design.)
- **Tier 2 service inspectors** — DynamoDB, ElastiCache, Neptune, SNS, SQS, Glue,
  Step Functions, Macie, Directory Service, Config rules editor, CodeBuild. These
  may be added in a later phase; design here does not block them.
- **Snapshot-testing of `View()` output** — fragile and low-value; covered in §9.7.
- **Background polling on inspectors** — only the Triage Console auto-refreshes;
  inspectors refresh on `r`.

---

## 5. Feature List

### 5.1 Triage Console — *the headline feature*

A dashboard that opens automatically after profile/region selection. Five panels,
scrollable, refreshable. Each row drills into the relevant service inspector
pre-filtered to that resource.

| Panel | Source | Contents |
|---|---|---|
| 🔥 **Active Alarms** | CloudWatch | Alarms in `ALARM` state — name, namespace, dimension, state-since, severity tag |
| 🛡️ **GuardDuty Findings** | GuardDuty | Last 24h, severity ≥ Medium — finding type, resource, severity, age |
| 🪨 **Stack Failures** | CloudFormation | Last 24h `*_FAILED` events — stack, status, last-updated, failed resource count |
| ⚖️ **Config Non-Compliance** | AWS Config | Top 10 non-compliant resources — type, ID, failing rule |
| 📜 **CloudTrail Error Spikes** | CloudTrail | Last 1h `errorCode != null` events grouped by errorCode + eventSource |

**Behaviors**: auto-refresh every 60s, manual refresh on `r`, last-refresh
timestamp shown in status bar, `tab` to switch panels, `j/k` to scroll, `enter`
to drill, "All clear" empty-state per panel.

The deliberately-heterogeneous time windows (60s alarms vs 24h failures vs 1h
CloudTrail spikes) reflect the underlying signal semantics: alarms are
point-in-time state, failures are events, error spikes need a window to detect
"spike-ness."

### 5.2 Tier 1 service inspectors — *9 net-new*

In ship priority order:

1. **CloudWatch** — alarms list/detail, log group search via Logs Insights query builder, metric quick-look (last 1h sparkline)
2. **EKS** — clusters → node groups → pods, node cordon/drain action
3. **RDS** — instances, replica lag, recent events, reboot/failover actions
4. **Lambda** — functions, recent invocation errors, alias rollback action
5. **ELB / Target Groups** — target health, drain/deregister actions
6. **CloudFormation** — stacks, events, drift detection, cancel-update / continue-rollback actions
7. **Route 53** — hosted zones, record sets, traffic policy / failover record toggle
8. **CloudTrail** — event search by user/resource/error code with time-window picker
9. **GuardDuty** — findings list, archive/suppress actions

### 5.3 Action Pad — universal mutation pattern

Every inspector that exposes mutations follows the same UX:

- **Dry-run by default.** Every action shows what *would* happen — no API call
  made — until apply mode is toggled.
- **`a` opens the action menu** for the selected resource(s).
- **Typed-confirmation modal** for destructive actions: type the resource ID
  (or last 6 characters) to confirm.
- **Blast-radius preview** for fan-out actions: e.g., draining a target group
  shows "12 healthy targets, 0 unhealthy will be affected" before confirm.
- **Status-bar mode indicator**: `DRY-RUN` (green) vs `APPLY` (red); toggled
  with `ctrl+a`. Global, not per-action.
- **Local audit log** at `~/.cloudpilot/audit.jsonl`: timestamp, profile, region,
  resource, action, mode, caller IAM ARN, result. CloudTrail catches the
  underlying API call; the local log captures user intent (including dry-runs
  and denied attempts) for fast in-tool review.

**Initial action set:**

| Service | Actions |
|---|---|
| EC2 | reboot, stop, start, terminate |
| ELB | drain target, deregister target |
| Lambda | rollback alias to previous version, disable event-source mapping |
| RDS | reboot, force failover (Multi-AZ only) |
| EKS | cordon node, drain node |
| CloudFormation | cancel update, continue rollback, delete stack |
| Secrets Manager | rotate-now (extends existing inspector) |
| SNS / SQS | purge queue (extra-loud warning) |

The mode toggle is global and visible in the status bar at all times — per-action
toggles cause "did I really apply that?" confusion mid-incident.

### 5.4 Cross-cutting capabilities

- **IAM permission detection** — `iam:SimulatePrincipalPolicy` called once at
  session start; results cached in `session.State.IAMCaps`. Action menus gray
  out denied actions with tooltip `"needs ec2:RebootInstances"`.
- **Read-only profile banner** — if no write perms detected, banner suggests
  an `aws sts assume-role` command for an elevated role (copy-paste).
- **Global resource search (`/`)** — type a resource ID anywhere; CloudPilot
  routes to the right inspector with the row pre-selected.
- **Recent-changes panel** — on any resource detail screen, side panel shows
  the last 5 CloudTrail events on that resource, with "events may lag by up
  to 15 minutes" footer.
- **Pinned resources (`p`)** — pin to a persistent "Pinned" view across
  sessions (saved to `~/.cloudpilot/pinned.json`). Useful during long
  incidents to track multiple suspects.

### 5.5 Existing-inspector enhancements

- **EC2** — alarm status badge per instance, recent CloudTrail events panel
- **S3** — "is bucket public?" badge (combines `GetBucketPolicyStatus` + ACL + Public Access Block)
- **IAM Roles** — "last used" column (already in IAM API)
- **Subnets/VPC** — "flow logs status" indicator
- **KMS** — "key rotation status" indicator

---

## 6. Architecture

### 6.1 Patterns to honor

CloudPilot uses a `ClientPool` (`internal/aws/client.go`) with per-region cached
clients via `sync.Map` + double-check locking. TUI inspectors follow a
`*_controller.go` (state + Update) + `*_view.go` (rendering) split, with `app.go`
as the central AppModel router. New code matches these patterns.

### 6.2 Package layout — additions only

```
internal/
├── aws/
│   ├── client.go                 # MODIFIED — add new GetXClient methods
│   ├── cloudwatch.go             # NEW
│   ├── eks.go                    # NEW
│   ├── rds.go                    # NEW
│   ├── lambda.go                 # NEW
│   ├── elb.go                    # NEW
│   ├── cloudformation.go         # NEW
│   ├── route53.go                # NEW
│   ├── cloudtrail.go             # NEW
│   ├── guardduty.go              # NEW
│   ├── config_compliance.go      # NEW (avoids name clash with internal/config)
│   ├── iam_simulate.go           # NEW — SimulatePrincipalPolicy wrapper
│   ├── awserr/
│   │   └── classify.go           # NEW — typed error category helper
│   └── triage/
│       └── aggregator.go         # NEW — concurrent fan-out for triage panels
├── tui/
│   ├── app.go                    # MODIFIED — wire new inspectors and triage
│   ├── mainmenu.go               # MODIFIED — Triage Console becomes first item
│   ├── triage_controller.go      # NEW (+ triage_view.go)
│   ├── cloudwatch_controller.go  # NEW (+ cloudwatch_view.go)
│   ├── eks_controller.go         # NEW (+ _view.go)
│   ├── rds_controller.go         # NEW (+ _view.go)
│   ├── lambda_controller.go      # NEW (+ _view.go)
│   ├── elb_controller.go         # NEW (+ _view.go)
│   ├── cfn_controller.go         # NEW (+ _view.go)
│   ├── route53_controller.go     # NEW (+ _view.go)
│   ├── cloudtrail_controller.go  # NEW (+ _view.go)
│   ├── guardduty_controller.go   # NEW (+ _view.go)
│   ├── search_controller.go      # NEW — global `/` resource search
│   ├── pinned_controller.go      # NEW — pinned resources view
│   └── actionpad/
│       ├── action.go             # NEW — Action interface + ActionResult
│       ├── menu.go               # NEW — `a` menu Bubble Tea component
│       ├── confirm.go            # NEW — typed-confirmation modal
│       └── mode.go               # NEW — DRY-RUN / APPLY status bar indicator
├── audit/
│   └── audit.go                  # NEW — JSONL writer
└── session/
    └── state.go                  # NEW — Session struct
```

### 6.3 Key new types

```go
// internal/session/state.go
type Mode int
const (
    DryRun Mode = iota
    Apply
)

type State struct {
    Profile  string
    Region   string
    Mode     Mode
    IAMCaps  map[string]bool       // iam-action -> allowed
    Pinned   []ResourceRef         // persisted to ~/.cloudpilot/pinned.json
    Audit    *audit.Writer
}
```

```go
// internal/tui/actionpad/action.go
type Action interface {
    Label() string                                       // e.g., "Reboot instance"
    RequiredIAM() []string                               // e.g., ["ec2:RebootInstances"]
    BlastRadius(ctx context.Context) (string, error)     // human-readable preview
    Execute(ctx context.Context, mode Mode) ActionResult // honors DryRun vs Apply
}

type ActionResult struct {
    OK    bool
    Msg   string
    Err   error
    AuditEntry audit.Entry
}
```

```go
// internal/aws/triage/aggregator.go
type Snapshot struct {
    Alarms       []Alarm
    Findings     []Finding
    StackFails   []StackFail
    NonCompliant []Resource
    ErrorSpikes  []Spike
    FetchedAt    time.Time
    PanelErrors  map[string]error  // partial-success: per-panel failure
}
```

### 6.4 Concurrency model

Bubble Tea's `tea.Cmd` drives all async work. No goroutines outside Cmd boundaries.

- **Triage**: open dispatches 5 parallel `tea.Cmd`s. Each returns
  `panelLoadedMsg{panel, data, err}`. View renders a skeleton spinner per
  panel until its message arrives.
- **Auto-refresh**: `tea.Tick(60s)` triggers a re-dispatch; manual `r` does
  the same.
- **Inspectors**: load on enter via `tea.Cmd`; refresh on `r`. No background
  polling.

### 6.5 New AWS SDK dependencies

11 new modules added to `go.mod`:

```
aws-sdk-go-v2/service/cloudwatch
aws-sdk-go-v2/service/cloudwatchlogs
aws-sdk-go-v2/service/eks
aws-sdk-go-v2/service/rds
aws-sdk-go-v2/service/lambda
aws-sdk-go-v2/service/elasticloadbalancingv2
aws-sdk-go-v2/service/cloudformation
aws-sdk-go-v2/service/route53
aws-sdk-go-v2/service/cloudtrail
aws-sdk-go-v2/service/guardduty
aws-sdk-go-v2/service/configservice
```

### 6.6 Audit log

Path: `~/.cloudpilot/audit.jsonl`. One JSON object per line.

```json
{"ts":"2026-05-25T14:03:21Z","profile":"isds-...","region":"us-west-2","service":"ec2","resource":"i-0abc","action":"reboot","mode":"APPLY","iam_arn":"arn:aws:sts::...:assumed-role/...","result":"OK"}
```

JSONL chosen for: appendable, line-greppable, `tail -f`-able, `jq`-parseable. No
rotation initially; revisit if file grows unmanageable.

---

## 7. Data Flow

### 7.1 Per-inspector load/refresh state machine

```
Initial → Loading → Loaded(data) → Stale(data, age)  ← refresh failure
                              ↓
                          Error(err)                   ← initial load failure
```

- **Refresh-fails** → transition to `Stale(data, age)`; show last-good data with
  `(stale 2m)` indicator. Avoids blanking the screen during transient AWS
  hiccups mid-incident.
- **No background polling** on inspectors; only Triage Console auto-refreshes.

### 7.2 Triage fan-out

```
T+0      open triage
T+10ms   dispatch 5 concurrent tea.Cmds
T+200ms  CW alarms returns      → panel 1 renders
T+340ms  GD findings returns    → panel 2 renders
T+800ms  Config returns         → panel 5 renders (slowest typically)
```

- **Time-to-first-pixel** = fastest of the 5 panels.
- **Partial-success**: a failed panel shows "Service not enabled in this
  region" or classified error; other panels render normally; failed panels
  retry on the next 60s tick.

### 7.3 Caching — minimal by design

Only two things cached:

- **`IAMCaps`** — populated once per session by `SimulatePrincipalPolicy`;
  invalidated only on profile/region change.
- **Pinned resources** — loaded from `~/.cloudpilot/pinned.json` at session
  start, persisted on every change.

**No data cache for AWS resource state.** During an incident, cache hit = wrong
answer. Every fetch is fresh. Pagination is bounded (§7.4) so this stays cheap.
If perf becomes an issue, the cleanest place to add caching is the `ClientPool`
layer with explicit per-service TTLs — but ship without it.

**One narrow exception**: the Recent Changes panel (§7.7) caches a per-resource
CloudTrail lookup for the duration of the session. This is scoped to one
endpoint, motivated by CloudTrail's strict throttle (~2 req/s), and does not
extend to general resource state.

### 7.4 Pagination — bounded eagerness

Strategy: fetch up to **N=200 items** eagerly across pages, then stop and
surface `"Showing 200 of ~N+ — use / to filter."` Fits in 1–2 pages for most
APIs and stays interactive (~1–2s eager fetch). Fuzzy filter (existing
`internal/tui/fuzzy.go`) is the answer for "I have 800 functions, find one."

Triage panels are bounded smaller: top-10 per panel.

### 7.5 Action execution flow

1. User selects resource(s) → presses `a`
2. ActionMenu shows actions; per action, check `IAMCaps[action.RequiredIAM()]`
   and gray out denied actions
3. User picks action → ActionPad calls `action.BlastRadius(ctx)` (separate AWS
   call: e.g., DescribeAutoScalingGroups for "managed by ASG?")
4. Preview shown: "Reboot i-0abc — Will affect: 1 instance, 0 dependent ASGs"
5. Typed-confirmation modal: "Type i-0abc to confirm"
6. On confirm:
   - `mode := session.Mode`
   - `result := action.Execute(ctx, mode)`
   - `audit.Write(entry{...mode, result, error})`
   - If `mode == Apply && result.OK`: dispatch refresh-inspector `tea.Cmd`
7. Status bar flashes "✓ Rebooted i-0abc" or "✗ <error>" for 3s.

### 7.6 Triage → Inspector drill-down

1. AppModel maps row type → inspector
2. Inspector receives a `Preselect` constructor option:
   `cloudwatch.NewModel(session, cloudwatch.WithPreselect("HighCPUAlarm"))`
3. Inspector fetches data fresh, then auto-highlights the preselected row

No data is passed through — only the identifier. Guarantees the view reflects
current AWS state.

### 7.7 Recent-changes panel — lazy, on-demand

- **Lazy**: not fetched on inspector open; fetched only when detail screen opens.
- **Per-resource session cache**: once fetched for resource X, stored in
  `session.State.RecentChanges[resource]` until session ends.
- **Bounded query**: `LookupEvents(LookupAttributes=[{ResourceName: <id>}], MaxResults=5)`.
- **Throttle awareness**: CloudTrail `LookupEvents` is rate-limited
  (~2 req/s). Calls serialize; "Loading recent changes…" with 10s timeout,
  then "No data — CloudTrail may be throttled."

### 7.8 Pinned resources persistence

- Stored as JSON at `~/.cloudpilot/pinned.json`.
- Loaded into `session.State.Pinned` at session start.
- Pin/unpin (`p`) updates the slice and rewrites the whole file.
- Profile/region switch: pinned resources from other (profile, region)
  combinations stay in the file but are filtered out of the current Pinned
  view.

---

## 8. Error Handling & Edge Cases

### 8.1 Error taxonomy

`internal/aws/awserr/classify.go` returns a typed `Category` for every error.
Inspectors pattern-match on Category — no raw error strings shown to users.

| Category | AWS codes | User sees |
|---|---|---|
| **Throttling** | `RequestLimitExceeded`, `Throttling`, `TooManyRequestsException` | "AWS throttling — retry in a moment" |
| **AuthExpired** | `ExpiredToken`, `InvalidClientToken`, `UnrecognizedClientException` | Global modal: `"SSO session expired. Run aws sso login --profile <X> and press R."` |
| **IAMDenial** | `UnauthorizedOperation`, `AccessDenied`, `AccessDeniedException` | Inline: "Action denied: needs `<iam-action>`" |
| **ServiceDisabled** | `BadRequestException` (not enabled), `OptInRequired` | Empty state: "GuardDuty not enabled in this region" |
| **NotFound** | `NotFound`, `NoSuchEntity`, `ResourceNotFoundException` | "Resource no longer exists" + refresh |
| **NetworkTransient** | timeout, connection reset, DNS fail | "Network error — check connection" |
| **Unknown** | anything else | "Unexpected error: `<code>` — press `?` to copy details" |

### 8.2 IAM degradation

| State | Trigger | Behavior |
|---|---|---|
| **Full perms** | All actions allowed | Normal operation |
| **Partial perms** | Some actions denied | Allowed actions enabled, denied grayed out with tooltip |
| **`Simulate*` denied** | Cannot pre-check | Permissive mode: all actions enabled, banner shows "IAM detection unavailable", failures surface at execute time |
| **Read denied** | List API itself denied | Inspector shows "Read permission denied: needs `<action>`" with copy-paste IAM statement |

### 8.3 Credential lifecycle

On `AuthExpired`: AppModel intercepts, freezes the current view (preserves
selection and scroll), shows a modal:

```
┌─ SSO Session Expired ────────────────────────┐
│  Run this in another terminal, then press R: │
│                                              │
│    aws sso login --profile <profile>         │
│                                              │
│  [R] retry    [Q] quit cloudpilot            │
└──────────────────────────────────────────────┘
```

On `R`: re-issue the failed fetch. Pinned resources, audit log, session state
are preserved across the freeze.

### 8.4 Action execution failures

- **Single-resource**: error surfaces inline in inspector. Audit entry records
  `result: "ERR"`.
- **Bulk action**: serial execution with per-resource error capture. Never
  abort on first failure. Result modal:

  ```
  ✓ 8 succeeded
  ✗ 2 failed:
    i-0abc  RequestLimitExceeded
    i-0xyz  ResourceNotFound

  [V] view audit log    [R] retry failed only    [esc] dismiss
  ```

  Retry-failed-only dispatches a new bulk action against just the failed set.
  Retries are themselves audited.

- **Refresh-on-success-only**: after a successful Apply, the inspector
  re-fetches and renders new state. After a failure, the inspector does NOT
  refresh — preserves the user's selection so they can iterate (fix IAM, then
  retry) without losing context.

### 8.5 Concurrent state changes

User opens Action Pad on resource X; X is concurrently terminated.
`Action.BlastRadius()` hits `NotFound` → toast `"i-0abc no longer exists.
Refreshed."` → dispatch refresh `tea.Cmd`. User never sees confirmation modal
for a phantom resource.

### 8.6 Audit log fail-open

If `~/.cloudpilot/audit.jsonl` is unwritable: status bar shows
`"⚠ audit log write failed"` for 5s. **Action proceeds anyway**. CloudTrail is
authoritative; local audit is supplementary. Treating audit as critical (block
on write failure) would invert the importance.

### 8.7 Panic safety

Bubble Tea Update functions wrapped with `recover()` at AppModel level.
Panic → log to audit as `result: "PANIC"` + stack trace → display
`"Internal error in <inspector>. Press Esc to return to main menu."` → pop
inspector off nav stack. Main menu and other state survive. A panic in one
inspector cannot crash the whole TUI.

### 8.8 Region availability

Macie, GuardDuty, Config, etc. aren't in all regions. Detection is post-hoc
(API call fails with specific error). Triage panels show
`"Service not available in <region>"` per failed source; inspectors show a
one-line message rather than empty results — distinguishes "no data" from
"service not here."

### 8.9 CloudTrail event lag

CloudTrail management events lag ~15min. Recent Changes panel has a permanent
footer: `"ⓘ Events may lag by up to 15 minutes."` Honest about the
limitation; prevents wrong conclusions.

### 8.10 Empty-state grammar — four flavors

| Cause | Message | Color |
|---|---|---|
| Loaded, no results | `✓ No alarms in ALARM state` | Green |
| API error | `✗ Error: <classified message>. Press R.` | Red |
| Service not enabled | `ⓘ AWS Config not enabled in this region.` | Blue |
| Permission denied (read) | `⚠ Read permission denied: needs <iam-action>` | Yellow |

Same component, four states. Color and icon do most of the work.

### 8.11 Ctrl+C mid-action

In-flight bulk actions check a `cancelled` flag between iterations. Pressing
Ctrl+C during a bulk reboot:

- Sets the flag
- In-flight per-resource calls complete
- Subsequent iterations skip
- Result: `"Cancelled. ✓ 3 succeeded, ✗ 0 failed, ⊘ 7 skipped (cancelled)"`
- Each cancelled resource gets an audit entry with `result: "CANCELLED"`

---

## 9. Testing

### 9.1 Test layers

| Layer | What | How | Coverage target |
|---|---|---|---|
| Pure-logic unit | `awserr.Classify`, fuzzy filter, pagination, JSONL audit | `go test ./...` | 90%+ |
| Bubble Tea model | `Update` state transitions, keybind dispatch, action-menu enable/disable | `go test ./...` | 70%+ |
| AWS interaction unit | Inspector + Action behavior with fake SDK clients | `go test ./...` | Each inspector: happy path + 4 error paths |
| Integration (opt-in) | Read-only smoke tests against a real AWS sandbox | `go test -tags=integration ./...` | Tier 1 inspectors load + paginate |
| Manual checklist | Modal UX, auth-expired flow, Ctrl+C, visual styling | Pre-release human run | All checklist items pass |

### 9.2 Mock strategy — narrow interfaces, hand-rolled fakes

Each inspector defines a tiny interface over the SDK methods it actually
uses; tests pass in a fake. No `gomock` / `testify/mock`. Hand-rolled fakes
against tiny interfaces are stable, produce great failure messages, and avoid
adding a mocking-framework dependency.

```go
// in internal/aws/cloudwatch.go
type alarmsClient interface {
    DescribeAlarms(ctx context.Context,
        in *cloudwatch.DescribeAlarmsInput,
        opts ...func(*cloudwatch.Options),
    ) (*cloudwatch.DescribeAlarmsOutput, error)
}

func ListActiveAlarms(ctx context.Context, c alarmsClient) ([]Alarm, error) { ... }
```

### 9.3 Bubble Tea model tests — exercise `Update`, not `View`

`Update(model, msg) → (model, cmd)` is pure. Test transitions and keybind
behaviour directly. Don't snapshot-test `View()` — ANSI codes, terminal-width
line breaks, and lipgloss styling make snapshots brittle. Assert on
substrings or structured render output instead.

### 9.4 Critical tests — non-negotiable

These must exist before merging the feature work:

1. **`awserr.Classify`** — table-driven, 30+ cases.
2. **DRY-RUN safety contract** — for every concrete `Action`, verify DryRun does
   NOT call AWS. Single most important test in the codebase.
3. **`audit.Writer`** — concurrent-write (no interleaved JSONL), unwritable-dir
   (fail-open), JSONL parse round-trip.
4. **`triage.Aggregator.Snapshot`** — partial-success (panel 3 fails →
   `PanelErrors["panel3"] != nil`, others populated), concurrent completion in
   arbitrary order.
5. **Bulk action partial failure** — 5 resources, 3 succeed + 2 AccessDenied →
   result reports correct counts and 5 audit entries.

### 9.5 Integration tests — gated by build tag

`//go:build integration` enables tests against a real AWS sandbox profile.
CI default skips them; nightly job and developers can opt in. **Read-only
only** (idempotency + safety). Skip if `CLOUDPILOT_INT_PROFILE` env var is
unset (lets non-AWS contributors run `go test ./...`).

### 9.6 Manual test checklist

Captured as `docs/manual-test-checklist.md`. Pre-release run-through covers:
profile/region pickers, triage incremental render, drill preselect, mode
toggle, typed-confirmation, bulk partial-success, auth-expired modal,
Ctrl+C cancellation, pin round-trip across restart, read-only profile
banner, service-not-enabled vs API-error empty states.

### 9.7 Deliberately not tested at scale

- `View()` rendering snapshots (fragile, low value)
- Lipgloss style codes (manual visual review)
- Network-layer retry/backoff (already tested by `aws-sdk-go-v2`)
- AWS API contract behavior (Amazon's job)

---

## 10. Open Questions / Future Work

These are tracked for follow-up after this design ships, **not blockers** for
implementation:

1. **Multi-account fleets** — value is real for cross-account incidents
   (shared services accounts, peered VPCs). Big architectural lift; defer
   until single-account version proves itself.
2. **Non-AWS deploy tool integration** — CodePipeline removed by user
   request; deploy visibility leans on CloudFormation. If this team's deploy
   tool isn't AWS-native, "is my deploy green?" remains a blind spot.
   Revisit once CloudPilot has steady use and the gap is felt.
3. **Tier 2 inspectors** — DynamoDB, ElastiCache, Neptune, SNS, SQS, Glue,
   Step Functions, Macie, Directory Service, Config rules, CodeBuild. Add
   per-service as user need surfaces.
4. **Existing EBS "Provision" capability** — sits in tension with the
   "interaction-only, no creation" boundary set in this design. Future
   conversation: rename, remove, or formally re-scope.
5. **Inspector-level auto-refresh** — currently only triage auto-refreshes.
   If a user asks for "watch this CloudWatch alarm tick," consider
   per-inspector auto-refresh as an opt-in mode.
6. **Inspector data cache with TTL** — explicitly deferred. Revisit if
   inspector load times become noticeable in practice.
7. **Audit log rotation** — JSONL appended forever. Add rotation when file
   size becomes a concern, or expose a `Truncate()` user-facing command.

---

## 11. Glossary

- **Action Pad** — the universal mutation UX (action menu + confirmation +
  blast-radius preview) shared across inspectors.
- **Apply mode** — global mode where actions actually call AWS APIs. Status
  bar shows red `APPLY`.
- **Dry-run mode** — global default mode where actions print what they would
  do without calling AWS. Status bar shows green `DRY-RUN`.
- **Inspector** — a service-specific TUI view (`*_controller.go` +
  `*_view.go`) that lists and detail-views resources of one AWS service.
- **Pinned resources** — user-curated set of resources persisted across
  sessions, surfaced in a dedicated view.
- **Triage Console** — the new top-level dashboard aggregating five
  incident-relevant panels.
- **Tier 1 inspectors** — the 9 net-new inspectors prioritized for incident
  response (this design).
- **Tier 2 inspectors** — additional service inspectors deferred to future
  phases (out of scope here).
