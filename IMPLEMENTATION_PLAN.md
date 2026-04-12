# Implementation Plan: EBS Storage Manager (Phase 6)

## Scope

Phase 6 delivers: **Simple Mount + Storage Discovery + Storage Cleanup** with an **AppState refactor** as prerequisite.

Multi-RAID and LVM-Only modes are deferred to Phase 7 (config-file-driven).

---

## Step 1: FeatureController Interface Refactor

**Goal:** Replace the monolithic `AppState` switch in `app.go` with a `FeatureController` interface so each feature owns its own state machine.

### 1.1 Define the interface

**File:** `internal/tui/feature.go` (new)

```go
// FeatureController is implemented by each top-level feature (EC2, Subnets, 
// ConfigViewer, EBSStorage). It owns its own internal state machine so that 
// app.go only dispatches to the active feature, not to individual substates.
type FeatureController interface {
    tea.Model  // Init, Update, View
    
    // SetSize propagates terminal dimensions.
    SetSize(width, height int)
    
    // Done returns true when the feature has completed (user navigated back).
    Done() bool
    
    // Result returns any output needed by the parent (e.g., SSH instances).
    Result() interface{}
}
```

### 1.2 Controller constructors — shared state injection

Each controller constructor receives shared state from the parent:

```go
func NewEC2Controller(pool *ClientPool, regions []string, cfg *config.Config) *EC2Controller
func NewSubnetsController(pool *ClientPool, regions []string) *SubnetsController
func NewConfigViewerController(pool *ClientPool, regions []string, cfg *config.Config) *ConfigViewerController
func NewEBSController(pool *ClientPool, regions []string, cfg *config.Config) *EBSController
```

The EBS controller specifically resolves to a **single region** based on the selected instance's AZ (from `DescribeInstances` response). This differs from other controllers that fan-out across all selected regions.

### 1.3 GoBackMsg handling — critical design decision

**Problem:** Current child models emit `GoBackMsg` as a `tea.Cmd`, which the parent handles in `app.go:302`. If FeatureControllers also emit `GoBackMsg`, it will escape to the parent and trigger `goBack()` with `m.state == StateFeature`.

**Solution:** The parent's `Update()` intercepts `GoBackMsg` **before** dispatching to the active controller:

```go
case StateFeature:
    // Intercept GoBackMsg — the feature is signaling it wants to exit.
    if _, ok := msg.(GoBackMsg); ok {
        m.activeFeature = nil
        m.state = StateRegions
        m.regionSel = NewRegionsModel(m.allRegions, m.config.PreferredRegions)
        return m, nil
    }
    
    fm, cmd := m.activeFeature.Update(msg)
    m.activeFeature = fm.(FeatureController)
    return m, cmd
```

Internal navigation within a controller (e.g., EBS menu → instance select → form) uses the controller's own state enum. Only the final "exit feature" action emits `GoBackMsg` to the parent.

### 1.4 Simplify `app.go` state

After refactor, `AppState` reduces to:

```go
const (
    StateMainMenu AppState = iota
    StateProfiles
    StateLoadingRegions
    StateRegions
    StateFeature  // Active feature controller handles everything from here
)
```

### 1.4 Files modified

| File | Change |
|------|--------|
| `internal/tui/feature.go` | **New** — FeatureController interface |
| `internal/tui/app.go` | Refactor: replace per-feature state dispatch with `activeFeature FeatureController` field |
| `internal/tui/ec2_controller.go` | **New** — wraps instances.go with loading state |
| `internal/tui/subnets_controller.go` | **New** — wraps subnets.go with loading state |
| `internal/tui/configviewer_controller.go` | **New** — wraps configviewer.go with loading state |
| `internal/tui/instances.go` | Minor — remove state management pushed up to controller |
| `internal/tui/subnets.go` | Minor — same |
| `internal/tui/configviewer.go` | Minor — same |

---

## Step 2: Config Changes

**File:** `internal/config/config.go`

Add `EBSStorageConfig` struct:

```go
type EBSStorageConfig struct {
    DefaultVolumeType string `yaml:"default_volume_type"`  // default "gp3"
    DefaultFilesystem string `yaml:"default_filesystem"`   // default "xfs"
    DefaultEncryption *bool  `yaml:"default_encryption"`   // default true
    DefaultKMSKeyID   string `yaml:"default_kms_key_id"`   // default ""
    SSMTimeoutMinutes int    `yaml:"ssm_timeout_minutes"`  // default 10
    VerifyAfterSetup  *bool  `yaml:"verify_after_setup"`   // default true
}
```

Add to `Config`:
```go
EBSStorage EBSStorageConfig `yaml:"ebs_storage"`
```

Default: `DefaultVolumeType: "gp3"`, `DefaultFilesystem: "xfs"`, `DefaultEncryption: true`, `SSMTimeoutMinutes: 10`, `VerifyAfterSetup: true`.

---

## Step 3: AWS Client Layer — EBS Operations

**File:** `internal/aws/ebs.go` (new)

### 3.1 Types

```go
type EBSVolume struct {
    VolumeID         string
    Size             int32
    VolumeType       string
    State            string
    AvailabilityZone string
    Encrypted        bool
    Tags             map[string]string
}

type CreateVolumeInput struct {
    Name             string
    Size             int32    // GB
    VolumeType       string   // gp3, gp2, io1, io2, st1, sc1
    IOPS             *int32   // for io1/io2/gp3
    Throughput       *int32   // for gp3
    AvailabilityZone string
    Encrypted        bool
    KMSKeyID         string
    SnapshotID       string
    Tags             map[string]string  // Standard tags auto-added:
    // Name=<volume-name>, ManagedBy=cloudpilot, AttachedTo=<instance-id>,
    // Mode=simple-mount|multi-raid|lvm-only, CreatedAt=<ISO8601>
}

type AttachVolumeInput struct {
    VolumeID   string
    InstanceID string
    Device     string  // e.g., "/dev/xvdf"
}
```

### 3.2 Functions

```go
// CreateVolume creates an EBS volume and waits for "available" state.
func CreateVolume(ctx context.Context, pool *ClientPool, region string, input CreateVolumeInput) (*EBSVolume, error)

// AttachVolume attaches a volume and waits for "in-use" state.
func AttachVolume(ctx context.Context, pool *ClientPool, region string, input AttachVolumeInput) error

// DetachVolume detaches a volume and waits for "available" state.
func DetachVolume(ctx context.Context, pool *ClientPool, region string, volumeID, instanceID string) error

// DeleteVolume deletes an EBS volume.
func DeleteVolume(ctx context.Context, pool *ClientPool, region string, volumeID string) error

// FindManagedVolumes finds volumes tagged with ManagedBy=cloudpilot for a given instance.
func FindManagedVolumes(ctx context.Context, pool *ClientPool, region string, instanceID string) ([]EBSVolume, error)

// GetInstanceAZ returns the availability zone for an instance.
func GetInstanceAZ(ctx context.Context, pool *ClientPool, region string, instanceID string) (string, error)

// GetInstanceBlockDevices returns existing block device mappings for an instance.
func GetInstanceBlockDevices(ctx context.Context, pool *ClientPool, region string, instanceID string) ([]string, error)

// NextAvailableDevice returns the next unused device name (e.g., /dev/xvdf).
func NextAvailableDevice(usedDevices []string) string
```

Each function uses the ClientPool's `GetEC2Client(region)`.

### 3.3 Volume state waiters

Use polling with exponential backoff (1s, 2s, 4s... capped at 10s) with 2-minute timeout for state transitions.

---

## Step 4: SSM Command Execution

**File:** `internal/aws/ssm_exec.go` (new)

```go
type SSMCommandResult struct {
    Status       string  // Success, Failed, TimedOut, InProgress
    Stdout       string
    Stderr       string
    ResponseCode int
}

// StartSSMCommand sends a bash script via SSM SendCommand and returns the 
// command ID immediately. Does NOT poll — polling is handled by the TUI layer.
func StartSSMCommand(ctx context.Context, pool *ClientPool, region string, instanceID string, script string, timeoutSeconds int) (commandID string, err error)

// PollSSMCommand checks the status of a running SSM command. Returns the 
// current result (may be InProgress with partial stdout). Called repeatedly 
// by the TUI's tick-based polling loop.
func PollSSMCommand(ctx context.Context, pool *ClientPool, region string, commandID string, instanceID string) (*SSMCommandResult, error)

// ProbeSSM runs "echo ok" via SSM to verify connectivity. Returns error if 
// SSM agent is not responding within 30 seconds. Translates common AWS error 
// codes into user-friendly messages:
// - AccessDeniedException → "IAM role lacks ssm:SendCommand permission"
// - InvalidInstanceId.NotFound → "Instance not found or SSM agent not running"
func ProbeSSM(ctx context.Context, pool *ClientPool, region string, instanceID string) error
```

### 4.1 Tick-based polling pattern (critical for Bubble Tea responsiveness)

**Problem:** A `tea.Cmd` that polls SSM for 10 minutes blocks the Bubble Tea event loop. The UI freezes — no spinner, no cancel, no resize.

**Solution:** Each poll is a **separate `tea.Cmd`** triggered by a tick message:

```go
// In the EBS controller:
type ssmPollTickMsg struct{}  // tick trigger
type ssmPollResultMsg struct { 
    Result *SSMCommandResult
    Err    error
}

// When SSM command starts, schedule the first poll:
func (m *EBSController) startSSMPoll() tea.Cmd {
    return tea.Tick(5*time.Second, func(time.Time) tea.Msg {
        return ssmPollTickMsg{}
    })
}

// On each tick, poll once and return result:
func (m *EBSController) pollSSM() tea.Cmd {
    commandID := m.ssmCommandID
    instanceID := m.selectedInstance.InstanceID
    region := m.instanceRegion
    pool := m.clientPool
    return func() tea.Msg {
        result, err := awsClient.PollSSMCommand(context.Background(), pool, region, commandID, instanceID)
        return ssmPollResultMsg{Result: result, Err: err}
    }
}

// In Update(), handle poll results:
case ssmPollResultMsg:
    if msg.Err != nil || msg.Result.Status == "Failed" || msg.Result.Status == "TimedOut" {
        // Show error, offer rollback
        return m, nil
    }
    if msg.Result.Status == "InProgress" {
        m.ssmOutput = msg.Result.Stdout  // update progress display
        return m, m.startSSMPoll()        // schedule next poll
    }
    // Success — advance to next phase
    return m, nil

case ssmPollTickMsg:
    return m, m.pollSSM()  // execute the actual poll
```

This keeps the event loop responsive between polls. The spinner updates, terminal resizes work, and Ctrl+C / Esc can cancel.

**Same pattern for volume waiters:** `CreateVolume` returns immediately with volume ID. A tick-based poller checks `DescribeVolumes` for `available` state. Same for `AttachVolume` waiting for `in-use`.

---

## Step 5: Script Templates

**File:** `internal/ebs/scripts.go` (new)

### 5.1 Simple Mount Script

Template generates bash that:
1. Waits for device to appear (`udevadm settle` + polling loop)
2. Detects if Nitro instance (check if `/dev/nvme*` exists)
3. Maps EBS volume ID to NVMe device via `nvme id-ctrl` serial parsing
4. Verifies target device is NOT root and NOT already mounted
5. Creates filesystem (xfs or ext4) — idempotent: checks `blkid` first
6. Creates mount point directory
7. Mounts the volume
8. Gets UUID via `blkid -s UUID -o value`
9. Adds UUID-based fstab entry — idempotent: checks if entry exists

### 5.2 Discovery Script

Template generates bash that:
1. Lists all mounted filesystems (`df -h`, `mount`)
2. Detects RAID arrays (`cat /proc/mdstat`, `mdadm --detail`)
3. Detects LVM (`pvs`, `vgs`, `lvs`)
4. Maps NVMe devices to EBS volume IDs
5. Outputs structured JSON for TUI parsing

### 5.3 Cleanup Script

Template generates bash that:
1. Unmounts filesystems at specified mount points
2. Removes fstab entries
3. (For RAID) Stops arrays: `mdadm --stop`
4. (For LVM) Deactivates: `lvchange -an`, `vgchange -an`
5. Outputs list of device paths that were freed

### 5.4 Script generation

Use Go `text/template` with the following data structures:

```go
type SimpleMountScriptData struct {
    VolumeID   string
    DeviceName string  // as requested in AttachVolume
    MountPoint string
    Filesystem string  // "xfs" or "ext4"
}

type DiscoveryScriptData struct {
    InstanceID string
}

type CleanupScriptData struct {
    MountPoints []string
    StopRAID    bool
    RAIDDevices []string
    StopLVM     bool
    VGNames     []string
}
```

---

## Step 6: EBS Storage Configuration Types

**File:** `internal/ebs/config.go` (new)

```go
type SimpleMountConfig struct {
    VolumeName  string `validate:"required"`
    VolumeSize  int32  `validate:"required,min=1,max=16384"`
    VolumeType  string `validate:"required,oneof=gp3 gp2 io1 io2 st1 sc1"`
    IOPS        *int32 // required for io1/io2, optional for gp3
    Throughput  *int32 // optional, only for gp3
    MountPoint  string `validate:"required,startswith=/"`
    Filesystem  string `validate:"required,oneof=xfs ext4"`
    Encrypted   bool
    KMSKeyID    string
    SnapshotID  string
}

func (c *SimpleMountConfig) Validate() error
```

Validation rules:
- IOPS required if io1/io2, optional for gp3 (3000-16000)
- Throughput only valid for gp3 (125-1000 MB/s)
- Mount point must be absolute path, not `/`, not common system paths (`/boot`, `/etc`, `/usr`, `/var`, `/home`, `/root`, `/proc`, `/sys`, `/dev`)
- **Shell injection prevention:** Mount point validated with strict regex: `^/[a-zA-Z0-9/_.-]+$` — rejects spaces, semicolons, backticks, `$`, `|`, `&`, `(`, `)`, and all other shell-special characters. Same regex applied to VolumeName, VGName, LVName.
- Volume size limits per type (gp3: 1-16384, io1/io2: 4-16384, etc.)
- All user-provided strings in script templates are additionally single-quoted in the generated bash to provide defense-in-depth

---

## Step 7: EBS Storage TUI — FeatureController

**File:** `internal/tui/ebs_controller.go` (new)

### 7.1 Internal states

```go
type ebsState int

const (
    ebsStateMenu         ebsState = iota  // Setup / Discover / Cleanup
    ebsStateLoadInstances                  // Fetching instances
    ebsStateSelectInstance                 // Single-select instance table
    ebsStateModeSelect                     // Simple Mount / Multi-RAID / LVM (Phase 7)
    ebsStateForm                           // Simple Mount form wizard
    ebsStateDryRun                         // Summary + type-to-confirm
    ebsStateSSMProbe                       // Pre-flight SSM check
    ebsStateExecuting                      // Progress view (tick-based polling)
    ebsStateResult                         // Success/failure display
    ebsStateDiscover                       // Discovery results
    ebsStateCleanupPreview                 // Cleanup dry-run
    ebsStateCleanupExecuting               // Cleanup progress
)
```

### 7.1.1 Rollback state machine

The EBS controller tracks provisioned resources for rollback:

```go
type provisioningTracker struct {
    createdVolumes  []string  // volume IDs successfully created
    attachedVolumes []string  // volume IDs successfully attached
    ssmCommandID    string    // active SSM command (if any)
    region          string
    instanceID      string
}

// rollback reverses operations in reverse order:
// 1. Cancel SSM command if running
// 2. Detach all attached volumes
// 3. Delete all created volumes
func (t *provisioningTracker) rollback(ctx context.Context, pool *ClientPool) []error
```

**Rollback trigger points:**
- User presses Esc/Ctrl+C during execution → prompt "Cancel and clean up? (y/n)"
- Volume creation fails → auto-rollback: delete any volumes created so far
- Volume attachment fails → auto-rollback: detach attached, delete all created
- SSM script fails → prompt: "Setup script failed. Keep volumes for investigation, or clean up?"
- SSM probe fails → no rollback needed (no resources created yet)

### 7.2 EBS Menu

Simple 3-item menu (same pattern as MainMenuModel):
- Setup — Create new EBS storage
- Discover — Inspect existing storage
- Cleanup — Remove storage configuration

### 7.3 Instance Selection (Single-Select)

Reuse `InstancesModel` but with a `singleSelect bool` flag. When `singleSelect = true`:
- Spacebar does nothing
- Ctrl+A does nothing
- Enter confirms the cursor row directly (no toggle needed)
- Status bar says "Select an instance" instead of "N selected"
- **Emits `InstanceChosenMsg{Instance}` instead of `SSHRequestedMsg`** — the EBS controller handles this message type, NOT the parent app.go

```go
type InstanceChosenMsg struct{ Instance awsClient.EC2Instance }
```

### 7.4 Simple Mount Form

**Approach:** Use `charmbracelet/huh` library for form rendering. `huh` provides form groups, text inputs with validation, select fields, and confirm buttons — all compatible with Bubble Tea's model/update/view cycle. This avoids building a custom form framework.

If `huh` proves incompatible with embedded Bubble Tea usage, fall back to a custom form with this spec:

Fields (in order):
1. **Volume Name** — text input, default: "data"
2. **Volume Size (GB)** — text input, default: "100"
3. **Volume Type** — selector: gp3, gp2, io1, io2, st1, sc1 — default: gp3
4. **Mount Point** — text input, default: "/mnt/data"
5. **Filesystem** — selector: xfs, ext4 — default: xfs
6. **Encryption** — selector: on, off — default: on

**Key bindings:**
- Tab / Enter — advance to next field (if current field validates)
- Shift+Tab — go to previous field
- Up/Down — cycle options within a selector field
- Esc — go back to mode selection
- On the last field, Enter submits the form → transitions to dry-run

**Validation on advance:**
- When user presses Tab/Enter, validate current field immediately
- If invalid, show inline error below the field in `errorStyle` (red)
- Do NOT advance to next field until validation passes
- Volume Name: regex `^[a-zA-Z0-9_.-]+$`, 1-64 chars
- Volume Size: integer, 1-16384
- Mount Point: regex `^/[a-zA-Z0-9/_.-]+$`, not protected paths
- IOPS field appears dynamically when volume type is io1/io2/gp3

**Selector widget rendering:**
```
  Volume Type:  « gp3 »     (← → to change)
```
Left/Right arrow keys cycle through options.

### 7.5 Dry-Run Panel

Renders a summary box:
```
┌─ EBS Storage Setup ──────────────────────────┐
│ Instance:  i-0abc123def456 (us-east-1a)      │
│ Mode:      Simple Mount                      │
│                                              │
│ Volume:    data                               │
│ Size:      100 GB                             │
│ Type:      gp3                                │
│ IOPS:      3000 (default)                     │
│ Mount:     /mnt/data                          │
│ FS:        xfs                                │
│ Encrypted: Yes (AWS-managed key)              │
│                                              │
│ Estimated cost: ~$8.00/month (approx.)       │
│ ⚠ Estimate is approximate, actual cost may    │
│   vary by region and provisioned IOPS         │
│                                              │
│ Type instance ID to confirm:                  │
│ > i-0abc123d_                                 │
└──────────────────────────────────────────────┘
```

Type-to-confirm: user must type the full instance ID. The textinput validates against the actual ID. On match, the confirm button activates.

### 7.6 Execution Progress View

Multi-phase display using viewport:
```
EBS Storage Setup — i-0abc123def456

[✓] SSM connectivity verified
[✓] Volume vol-0abc created (100 GB gp3)
[✓] Volume attached as /dev/xvdf
[⟳] Running setup script...
    > Waiting for device...
    > Formatting as xfs...
    > Mounting at /mnt/data...
    > Adding fstab entry...
[✓] Setup complete

Press Enter to view discovery results, Esc to return
```

Implementation: Each phase appends to a `[]progressStep` slice. View renders all steps. Active step shows spinner. Completed steps show checkmark.

### 7.7 Discovery View

Renders storage discovery results parsed from SSM script JSON output:

```
Storage Discovery — i-0abc123def456

Mounted Filesystems:
  /dev/nvme1n1  100G  xfs  /mnt/data  [EBS: vol-0abc123]
  /dev/nvme2n1  200G  ext4 /mnt/logs  [EBS: vol-0def456]

RAID Arrays:
  (none detected)

LVM:
  (none detected)

Press Esc to return
```

Uses a `viewport.Model` for scrolling.

### 7.8 Cleanup Flow

1. Run discovery to find managed volumes (tagged `ManagedBy=cloudpilot`)
2. Display cleanup preview:
   ```
   Cleanup Preview — i-0abc123def456
   
   Volumes to detach and delete:
     vol-0abc123  100 GB  gp3  /mnt/data
     vol-0def456  200 GB  gp3  /mnt/logs
   
   This will unmount, detach, and DELETE 2 volumes.
   
   Type instance ID to confirm: _
   ```
3. Execute cleanup script via SSM
4. Detach volumes
5. Delete volumes
6. Show result

---

## Step 8: Main Menu Update

**File:** `internal/tui/mainmenu.go`

Add fourth menu item:
```go
choices: []string{"ec2", "subnets", "configviewer", "ebsstorage"},
labels: []string{
    "EC2 Instances   --  Search, select, and SSH with broadcast",
    "Subnet Viewer   --  Browse VPCs and subnets across regions",
    "Config Viewer   --  Browse Parameter Store & Secrets Manager",
    "EBS Storage     --  Provision, discover, and manage EBS volumes",
},
```

---

## Step 9: Wire into app.go

In the `RegionsSelectedMsg` handler:
```go
if m.mainMenu.selected == "ebsstorage" {
    m.activeFeature = NewEBSController(m.clientPool, m.regions, m.config)
    m.activeFeature.SetSize(m.width, m.height)
    m.state = StateFeature
    return m, m.activeFeature.Init()
}
```

---

## Implementation Order

| # | Task | Est. LOC | Dependencies |
|---|------|----------|--------------|
| 1 | FeatureController interface + refactor app.go | ~200 | None |
| 2 | Wrap EC2/Subnets/ConfigViewer as controllers | ~300 | Step 1 |
| 3 | Config changes (EBSStorageConfig) | ~50 | None |
| 4 | AWS EBS operations (ebs.go) | ~300 | None |
| 5 | SSM command execution (ssm_exec.go) | ~150 | None |
| 6 | Script templates (scripts.go) | ~250 | None |
| 7 | EBS config types + validation (config.go) | ~100 | None |
| 8 | EBS Controller TUI (ebs_controller.go) | ~600 | Steps 1-7 |
| 9 | Main menu update + app.go wiring | ~30 | Step 8 |
| 10 | Testing | ~400 | All |
| **Total** | | **~2,380** | |

Steps 3-7 can be done in parallel. Step 8 depends on all prior steps. Step 1-2 should be done first as they touch the core architecture.

---

## Testing Strategy

1. **Unit tests** for ebs/config.go validation (IOPS ranges, filesystem options, mount point validation)
2. **Unit tests** for script template generation (verify idempotency patterns, NVMe mapping, fstab UUID usage)
3. **Unit tests** for AWS EBS operations with mock EC2 client
4. **Integration test** for SSM execution polling logic with mock SSM client
5. **Manual testing** on real EC2 instances (Nitro and non-Nitro) for device mapping and script execution

---

## Risk Mitigations

| Risk | Mitigation |
|------|------------|
| NVMe device mapping | Script includes `nvme id-ctrl` serial parsing with fallback to `ebsnvme-id`. Checks for `nvme-cli` installation. Verify device is not root before any formatting. |
| Partial failure | `provisioningTracker` records created/attached volumes. Rollback deletes in reverse order. User prompted on SSM failure. |
| SSM unavailable | Pre-flight probe before any volume creation. Translates `AccessDeniedException` and `InvalidInstanceId` into actionable messages. |
| UI freeze during long operations | Tick-based polling pattern. Each SSM poll / volume waiter is a separate `tea.Cmd`. Event loop stays responsive. |
| Shell injection | Strict regex validation on all user-provided strings (`^/[a-zA-Z0-9/_.-]+$`). Single-quoting in templates for defense-in-depth. |
| Script too large | Simple Mount scripts are ~2 KB. Phase 7 RAID scripts may need size check. |
| Type-to-confirm UX | Full instance ID required. No shortcut. Visual feedback on match. |
| AppState explosion | FeatureController refactor contains all EBS states within the controller. |
| GoBackMsg escape | Parent intercepts `GoBackMsg` before dispatching to active controller. |
| Single-select message collision | `InstanceChosenMsg` separate from `SSHRequestedMsg`. |

---

## Devil's Advocate Review Findings (Resolved)

| # | Issue | Severity | Resolution |
|---|-------|----------|------------|
| 1 | Controller can't access clientPool/regions | Critical | Constructors accept shared state explicitly |
| 2 | GoBackMsg escapes controller to parent | Critical | Parent intercepts GoBackMsg before dispatch |
| 3 | SSM polling blocks event loop | Critical | Tick-based polling: each poll is a separate tea.Cmd |
| 4 | Shell injection in script templates | High | Strict regex validation + single-quoting in templates |
| 5 | No cancellation/rollback for multi-step ops | High | provisioningTracker with reverse-order rollback |
| 6 | SSM error messages are cryptic | High | ProbeSSM translates AWS error codes to user messages |
| 7 | Single-select emits wrong message type | Medium | InstanceChosenMsg instead of SSHRequestedMsg |
| 8 | Custom form model underspecified | Medium | Use charmbracelet/huh library; fallback spec provided |
| 9 | NVMe mapping fragile without nvme-cli | Medium | Check for nvme-cli, try ebsnvme-id fallback |
| 10 | Cost estimation unspecified | Medium | Approximate lookup table with disclaimer |
| 11 | Type-to-confirm cumbersome | Low | Acceptable safety trade-off; can polish later |
| 12 | Tagging strategy incomplete | Low | Standard tag set defined in CreateVolumeInput |
