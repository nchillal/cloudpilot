# PRD: AWS Terminal User Interface (cloudpilot)

## 1. Problem Statement

Today, engineers use multiple disconnected CLI tools (`list_ec2`, `run_cmd_on_ec2`, `aws_subnets`) to interact with AWS EC2 instances and network infrastructure. Common workflows require:

- Manually selecting an AWS profile and region in each tool separately
- No ability to select multiple EC2 instances for batch SSH sessions
- No integrated iTerm2 support for split-pane/tab-based multi-host sessions
- No input broadcast capability across sessions
- Switching between tools to correlate subnet and EC2 information

This fragmentation slows down incident response, deployment verification, and routine maintenance across fleets.

## 2. Vision

A single, modern terminal UI application that unifies EC2 instance discovery, multi-host SSH sessions via iTerm2, and subnet inspection into one cohesive experience — optimized for engineers who manage fleets of EC2 instances daily.

## 3. Target Users

- Infrastructure / DevOps engineers managing EC2 fleets
- SREs performing incident response across multiple hosts
- Engineers who routinely SSH into EC2 instances for debugging or deployment verification

## 4. Core Features

### 4.1 AWS Profile & Region Selection

| Attribute       | Detail |
|-----------------|--------|
| **Description** | Interactive selection of AWS profile and region with search/filter capability |
| **Behavior**    | On launch, present a searchable list of configured AWS profiles. After profile selection, present a searchable list of available regions. Support multi-region selection for cross-region fleet views. |
| **Data Source**  | `~/.aws/config` and `~/.aws/credentials` for profiles; `ec2:DescribeRegions` API for regions |
| **Priority**    | P0 — Required for all other features |

### 4.2 EC2 Instance Discovery & Search

| Attribute       | Detail |
|-----------------|--------|
| **Description** | List and search EC2 instances across selected region(s) with live filtering |
| **Behavior**    | Fetch running EC2 instances concurrently across selected regions (reuse existing worker pool pattern). Display in a scrollable table with columns: Name, Instance ID, IP Address, Region/AZ, Instance Type, State, ASG Name. Support real-time fuzzy search/filter by any column value. |
| **Concurrency** | Worker pool sized to `runtime.NumCPU()`, capped at region count (existing pattern from `list_ec2`) |
| **Priority**    | P0 |

### 4.3 Multi-Select EC2 Instances

| Attribute       | Detail |
|-----------------|--------|
| **Description** | Select one or more EC2 instances from the search results |
| **Behavior**    | Toggle individual instances with spacebar. Select all visible (filtered) with a keyboard shortcut. Show selected count in the status bar. Confirm selection with Enter. |
| **Priority**    | P0 |

### 4.4 iTerm2 Integration — SSH Tabs with Broadcast

| Attribute       | Detail |
|-----------------|--------|
| **Description** | Open SSH sessions to selected EC2 instances in iTerm2 with input broadcast |
| **Behavior**    | For selected instances, use iTerm2's AppleScript/Python API to: (1) Create a new iTerm2 tab, (2) Split the tab into panes — one per selected instance, (3) SSH into each instance in its respective pane, (4) Enable input broadcast across all panes in that tab so keystrokes are sent to all sessions simultaneously. |
| **SSH Method**  | Prefer AWS SSM Session Manager (`aws ssm start-session`) for instances without public IPs. Fall back to direct SSH (`ssh ec2-user@<private-ip>`) when SSM agent is unavailable. Allow user to configure preferred method. |
| **Constraints** | macOS only (iTerm2 dependency). iTerm2 must be installed. Python runtime required for iTerm2 Python API (or use AppleScript as alternative). |
| **Priority**    | P0 |

### 4.5 AWS Subnet Viewer

| Attribute       | Detail |
|-----------------|--------|
| **Description** | View VPCs and subnets across regions with filtering |
| **Behavior**    | Accessible from main menu as a separate mode. Scans selected region(s) for VPCs, then fetches subnet details concurrently. Display hierarchically: Region → VPC → Subnets. Show: Subnet Name, Subnet ID, CIDR Block, AZ, Available IP Count, Default for AZ. Support regex-based region filtering. |
| **Priority**    | P1 |

### 4.6 Parameter Store & Secrets Manager Viewer

| Attribute       | Detail |
|-----------------|--------|
| **Description** | Read-only browser for AWS Systems Manager Parameter Store parameters and AWS Secrets Manager secrets. Enables SREs to verify configuration values during incident response without leaving the terminal or switching to the AWS Console. |
| **Behavior**    | Accessible from the main menu as a separate mode ("Config Viewer"). After profile and region selection, fetches parameters and secrets concurrently. Displays in a unified, searchable table: Source (SSM / SM), Name, Type, Last Modified. Selecting an entry shows its value in a detail pane. Supports path-based filtering for Parameter Store (e.g., `/production/api/`). |
| **Data Source** | `ssm:DescribeParameters` + `ssm:GetParameter` for Parameter Store; `secretsmanager:ListSecrets` + `secretsmanager:GetSecretValue` for Secrets Manager |
| **Security**    | **Read-only by design — no write/update/delete operations.** SecureString parameters display decrypted values only on explicit user action (press Enter on selected row). Secrets Manager values require the same explicit reveal. Values are never logged, cached to disk, or included in debug output. A visual indicator (lock icon) distinguishes encrypted/secret entries from plaintext. |
| **Pagination**  | Both APIs paginate (SSM at 50, SM at 100). Full pagination required — reuse existing paginator patterns from EC2 discovery. |
| **Concurrency** | Fetch parameters and secrets in parallel per region. Metadata listing (`DescribeParameters`, `ListSecrets`) runs first; value retrieval (`GetParameter`, `GetSecretValue`) is lazy — only on user selection. This minimizes API calls and avoids bulk-decrypting secrets. |
| **Configuration** | Optional path prefix filter in `~/.cloudpilot/config.yaml` to scope Parameter Store results (e.g., only show `/production/*`). Optional toggle to disable Secrets Manager entirely for environments where IAM policies would cause noisy access-denied errors. |
| **Priority**    | P2 |

**Config additions** (`~/.cloudpilot/config.yaml`):

```yaml
# Parameter Store / Secrets Manager Viewer settings
paramstore:
  # Only show parameters under these path prefixes (empty = show all)
  path_prefixes:
    - /production/
    - /staging/
  # Disable Secrets Manager integration (default: false)
  disable_secrets_manager: false
```

### 4.7 EBS Storage Manager

| Attribute       | Detail |
|-----------------|--------|
| **Description** | Interactive EBS volume provisioning and storage configuration on EC2 instances. Supports three operational modes: Multi-RAID arrays, LVM-only, and Simple Mount. Consolidates the functionality of the standalone `mountebs` CLI tool into the cloudpilot experience. |
| **Behavior**    | Accessible from the main menu as a separate mode ("EBS Storage"). After profile and region selection, the user is presented with two workflows: (1) **Setup**: guided wizard to configure and provision EBS storage, or (2) **Discover**: inspect existing storage configuration on an instance. For Setup, the user selects a target EC2 instance from the instance table (reuse existing EC2 discovery), chooses a storage mode (Multi-RAID / LVM-Only / Simple Mount), configures parameters via a TUI form, reviews a dry-run summary, then confirms execution. For Discover, the user selects an instance and the tool introspects its current storage layout (RAID arrays, LVM volumes, simple mounts) via SSM. |
| **Data Source** | `ec2:CreateVolume`, `ec2:AttachVolume`, `ec2:DetachVolume`, `ec2:DeleteVolume`, `ec2:DescribeVolumes`, `ec2:CreateTags` for volume lifecycle. `ssm:SendCommand`, `ssm:GetCommandInvocation` for remote script execution on the target instance. |
| **Operational Modes** | |

#### 4.7.1 Simple Mount Mode

| Attribute       | Detail |
|-----------------|--------|
| **Description** | Single EBS volume creation, attachment, formatting, and mounting |
| **Parameters**  | Volume name, size (GB), volume type (gp3/gp2/io1/io2/st1/sc1), IOPS (for io1/io2/gp3), throughput (for gp3), mount point, filesystem (xfs/ext4), encryption (on/off), KMS key ID (optional), snapshot ID (optional) |
| **Behavior**    | Creates one EBS volume in the instance's AZ, attaches it, then runs a bash script via SSM to format and mount the volume. Adds fstab entry for persistence across reboots. |

#### 4.7.2 Multi-RAID Mode

| Attribute       | Detail |
|-----------------|--------|
| **Description** | Create one or more independent RAID arrays on a single instance |
| **Parameters per array** | RAID name, RAID level (0/1/5/6/10), number of devices (auto-calculated minimum based on RAID level), volume size per device, volume type, IOPS, throughput, mount point, filesystem, RAID device path (/dev/md0, /dev/md1, ...) |
| **Behavior**    | Creates N EBS volumes per array, attaches all, then executes an SSM script that: installs mdadm if needed, creates the RAID array, formats it, mounts it, and configures fstab + mdadm.conf. Multiple arrays are set up sequentially to avoid device naming conflicts. |
| **Validation**  | Minimum devices: RAID 0/1 = 2, RAID 5 = 3, RAID 6 = 4, RAID 10 = 4 (even). No duplicate mount points or RAID device paths. |

#### 4.7.3 LVM-Only Mode

| Attribute       | Detail |
|-----------------|--------|
| **Description** | Logical Volume Manager setup without RAID — flexible storage partitioning |
| **Parameters**  | Volume Group name, number of physical devices, volume size per device, volume type, IOPS, throughput. Per logical volume: LV name, size (absolute like "100G", or percentage like "50%VG", "100%FREE"), mount point, filesystem. |
| **Behavior**    | Creates N EBS volumes, attaches, then runs SSM script that: installs lvm2 if needed, creates Physical Volumes (PVs), creates Volume Group (VG), creates Logical Volumes (LVs) with specified sizes, formats and mounts each LV, configures fstab. |

#### 4.7.4 Storage Discovery

| Attribute       | Detail |
|-----------------|--------|
| **Description** | Inspect existing storage configuration on an EC2 instance |
| **Behavior**    | Runs a discovery script via SSM that detects: mounted filesystems, RAID arrays (mdadm), LVM configuration (VGs, LVs, PVs), EBS volume IDs (from NVMe serial numbers on Nitro instances). Displays results in a structured view within the TUI. |
| **Output**      | Hierarchical display: Instance → Storage Type (Simple/RAID/LVM) → Details (mount point, filesystem, size, usage, devices, RAID level, VG/LV names). |

#### 4.7.5 Storage Cleanup

| Attribute       | Detail |
|-----------------|--------|
| **Description** | Tear down storage configuration and optionally delete EBS volumes |
| **Behavior**    | Runs cleanup script via SSM to: unmount filesystems, remove fstab entries, stop RAID arrays, deactivate LVM. Then detaches and optionally deletes EBS volumes. Requires explicit confirmation with instance ID and volume count displayed. |
| **Safety**      | Dry-run preview required before execution. Confirmation prompt shows exact volumes to be deleted. No force-delete without user acknowledgment. |

#### 4.7.6 EBS Storage Manager — User Experience

| Attribute       | Detail |
|-----------------|--------|
| **TUI Form**    | Multi-step wizard using Bubble Tea form components. Each mode presents relevant fields with sensible defaults. Volume type defaults to gp3. Filesystem defaults to xfs. Encryption defaults to on. **Simple Mount uses the TUI wizard. Multi-RAID and LVM-Only require a JSON/YAML config file** (loaded via `--config` flag or file picker in TUI) — the TUI displays a summary and confirmation, not a multi-field form. |
| **Dry-Run**     | Before any AWS mutation, display a summary panel showing: volumes to create (count, size, type, cost estimate), target instance, mount points, RAID/LVM configuration. User must confirm by **typing the instance ID** (not just pressing Enter) to differentiate from navigation. Esc aborts. For cleanup, the same type-to-confirm pattern is required. |
| **SSM Pre-flight** | Before creating any volumes, run a lightweight SSM probe (`echo ok`) on the target instance to verify SSM connectivity. Fail fast with actionable error ("SSM Agent not responding — verify IAM role and agent status") before any billable resources are created. |
| **NVMe Device Mapping** | All generated scripts must handle Nitro instances by mapping EBS volume IDs to NVMe device names using `nvme id-ctrl` serial number parsing. Scripts must never assume `/dev/xvd*` naming. Before any formatting operation, scripts must verify the target device is not the root volume and is not already mounted. |
| **fstab Entries** | All fstab entries must use UUID (via `blkid -s UUID -o value`), never device paths. Device paths are non-deterministic across reboots on Nitro instances. |
| **Script Idempotency** | All generated scripts must be idempotent: check if RAID arrays are already assembled before creating, check if filesystems exist before mkfs, check if mounts exist before mounting. Safe to re-run without data loss. |
| **Script Size** | Scripts must stay under 64 KB (SSM SendCommand inline limit). For complex Multi-RAID configs approaching the limit, split into multiple sequential SSM commands. |
| **Volume Attachment Limits** | Before creating volumes, query `DescribeInstances` for existing block device mappings. Validate that requested volumes + existing attachments do not exceed the instance type's attachment limit. |
| **Instance Filtering** | When in EBS Storage mode, filter the instance table to Linux instances only (detect via platform field from DescribeInstances). Display platform column to avoid confusion. |
| **Partial Failure Rollback** | Implement a state machine for the provisioning pipeline: (1) Create volumes → on failure, delete created volumes. (2) Attach volumes → on failure, detach + delete. (3) Run SSM script → on failure, offer to clean up (detach + delete) or keep volumes for manual investigation. Each stage records what was created/attached so rollback knows exactly what to undo. |
| **Progress**    | Multi-phase progress display: (1) Creating volumes — spinner per volume, (2) Attaching volumes — progress, (3) Executing setup script — SSM command polling with stdout streaming, (4) Verification — discovery run to confirm. |
| **Error Handling** | Per-volume error reporting. If volume creation partially fails, offer to clean up already-created volumes. SSM script failures display the script's stderr. Timeout after 10 minutes for SSM commands. |
| **Idempotency** | Check for existing volumes by tags (`ManagedBy=cloudpilot`, `StorageConfig=<name>`, `Instance=<id>`) before creating. If volumes already exist, offer to reuse or abort. |
| **Tagging**     | All created volumes tagged with: `ManagedBy=cloudpilot`, `Instance=<instance-id>`, `StorageConfig=<config-name>`, `Mode=<simple-mount|multi-raid|lvm-only>`, `Name=<descriptive-name>`. |

| **Security**    | |
|-----------------|--------|
| **IAM Permissions** | Requires: `ec2:CreateVolume`, `ec2:AttachVolume`, `ec2:DetachVolume`, `ec2:DeleteVolume`, `ec2:DescribeVolumes`, `ec2:DescribeInstances`, `ec2:CreateTags`, `ssm:SendCommand`, `ssm:GetCommandInvocation`. Optional: `kms:CreateGrant`, `kms:Decrypt`, `kms:GenerateDataKey` for encrypted volumes. |
| **Instance Requirements** | SSM Agent installed and running on target instance. IAM instance role with `AmazonSSMManagedInstanceCore` policy. Linux only (bash scripts). Packages `mdadm` and `lvm2` auto-installed by setup scripts if missing. |

| **Configuration** | |
|-----------------|--------|
| **Config additions** | `~/.cloudpilot/config.yaml` additions below |
| **Priority**    | P1 — Core infrastructure management capability |

**Config additions** (`~/.cloudpilot/config.yaml`):

```yaml
# EBS Storage Manager settings
ebs_storage:
  # Default volume type for new volumes
  default_volume_type: gp3
  # Default filesystem
  default_filesystem: xfs
  # Default encryption setting
  default_encryption: true
  # Default KMS key ID (empty = AWS-managed key)
  default_kms_key_id: ""
  # SSM command timeout in minutes
  ssm_timeout_minutes: 10
  # Automatically run discovery after setup to verify
  verify_after_setup: true
```

### 4.8 Launch Template Version Viewer

| Attribute       | Detail |
|-----------------|--------|
| **Description** | Display launch template drift information for each EC2 instance in the instance table. Shows whether the instance was launched with the latest version of its launch template or is running an outdated version. Enables fleet managers to identify instances requiring rotation or relaunch at a glance. |
| **Behavior**    | Adds a single **LT Version** column (14 characters wide) to the EC2 instance table. The column renders a compact drift indicator: `v3` (current), `v3/v5 !` (stale — launched version / latest version with `!` drift marker), `-` (instance not launched from a template), or `...` (template metadata still loading). The column is visible by default but can be toggled off with the `t` key to reclaim horizontal space on narrow terminals. When hidden, a `[LT hidden]` label appears in the status bar. Sort by this column (`s` → select LT) groups drifted instances together. Search matches against launch template name and version. A drift summary counter appears in the status bar when drift is detected (e.g., `3 drifted`). |
| **Data Source**  | **Phase 1 (zero extra API calls):** Launch template ID and launched version are extracted from AWS-managed instance tags returned by `ec2:DescribeInstances`: `aws:ec2launchtemplate:id` and `aws:ec2launchtemplate:version`. These tags are present on instances launched via RunInstances/CreateFleet with a template reference or via Auto Scaling Groups. Instances launched by Terraform or other tools that expand template parameters inline will NOT carry these tags — they display `-`. **Phase 2 (background, per-region):** After the instance table renders, unique launch template IDs are grouped by region. One `ec2:DescribeLaunchTemplates` call per region resolves template names and `LatestVersionNumber`. Results are cached in memory with a 5-minute TTL; the `r` (refresh) key clears the cache and re-fetches both instances and template metadata. |
| **IAM Permissions** | Requires `ec2:DescribeLaunchTemplates` in addition to the existing `ec2:DescribeInstances`. If the IAM policy lacks this permission, Phase 2 degrades gracefully: the LT Version column shows the launched version (from tags) but `?` instead of the latest version. A one-time warning appears in the status bar: `"LT latest version unavailable — check ec2:DescribeLaunchTemplates permission"`. |
| **Edge Cases** | **Deleted templates:** If a template ID from an instance tag is not found in the `DescribeLaunchTemplates` response (template was deleted), the column shows `v3 [DEL]`. **No template:** Shows `-`. **Phase 2 in progress:** Shows `v3 ...`. **Cross-region:** Template lookups are per-region using the correct regional EC2 client. |
| **Concurrency** | Template IDs are deduplicated per region. One `DescribeLaunchTemplates` call per region (supports up to 200 IDs; batched if more). Calls run concurrently across regions using the existing worker pool pattern. Typical fleet: 500 instances sharing 5 templates = 1 API call per region, resolving in < 500ms. Results cached in a side map (`map[string]LaunchTemplateInfo`) on the `InstancesModel`, not embedded in each `EC2Instance` struct — this avoids mutation of value-type slices during async updates. |
| **Priority**    | P1 |

## 5. User Flows

### 5.1 Primary Flow — Multi-Host SSH

```
Launch cloudpilot
    → Select AWS Profile (searchable list)
    → Select Region(s) (searchable, multi-select)
    → View EC2 instances (scrollable table with live search)
    → Multi-select instances (spacebar toggle)
    → Press Enter → Opens iTerm2 tab with split panes + broadcast
```

### 5.2 EBS Storage Setup Flow

```
Launch cloudpilot
    → Main Menu → "EBS Storage"
    → Select AWS Profile
    → Select Region (single region only — volumes are AZ-bound)
    → Sub-menu: "Setup" | "Discover" | "Cleanup"
    → [Setup path]:
        → View EC2 instances → Select ONE target instance
        → Select mode: Simple Mount | Multi-RAID | LVM-Only
        → Fill TUI form with parameters (defaults pre-populated)
        → Dry-run summary panel (volumes, cost estimate, configuration)
        → Confirm with Enter → Execution begins
        → Progress: Creating volumes → Attaching → Running SSM script → Verifying
        → Success: Discovery results displayed for verification
    → [Discover path]:
        → View EC2 instances → Select ONE target instance
        → Loading: SSM discovery script executing
        → View storage configuration (mounts, RAID, LVM details)
    → [Cleanup path]:
        → View EC2 instances → Select ONE target instance
        → Loading: Discovery to find managed volumes
        → Dry-run: Show volumes to detach/delete
        → Confirm with Enter → Cleanup executes
```

### 5.3 Subnet Viewer Flow

```
Launch cloudpilot
    → Main Menu → "Subnet Viewer"
    → Select AWS Profile
    → Select/filter Region(s)
    → View VPC → Subnet hierarchy
```

### 5.3 Config Viewer Flow — Parameter Store & Secrets Manager

```
Launch cloudpilot
    → Main Menu → "Config Viewer"
    → Select AWS Profile
    → Select Region(s)
    → Loading: Fetches parameter metadata + secret metadata concurrently
    → View unified table (searchable): Source | Name | Type | Last Modified
    → Select a row → Press Enter to reveal value
    → SecureString/Secret values shown in a detail pane with visual warning
    → Esc dismisses detail pane → back to table
    → Esc from table → back to Region selection
```

## 6. Technical Architecture

### 6.1 Language & Framework

| Component        | Choice | Rationale |
|------------------|--------|-----------|
| Language         | Go     | Consistent with existing tools; single binary distribution; strong concurrency |
| TUI Framework    | [Bubble Tea](https://github.com/charmbracelet/bubbletea) | Modern, composable TUI framework for Go with Elm-architecture; active community |
| TUI Components   | [Bubbles](https://github.com/charmbracelet/bubbles) | Table, text input, list, viewport components |
| Styling          | [Lip Gloss](https://github.com/charmbracelet/lipgloss) | Declarative terminal styling, pairs with Bubble Tea |
| AWS SDK          | AWS SDK for Go v2 | Already used in existing tools |
| iTerm2 Control   | AppleScript via `osascript` | No external runtime dependency; reliable iTerm2 automation |

### 6.2 Project Structure

```
cloudpilot/
├── main.go                  # Entry point, Bubble Tea program initialization
├── internal/
│   ├── tui/
│   │   ├── app.go           # Root model, message routing
│   │   ├── profiles.go      # Profile selection view
│   │   ├── regions.go       # Region selection view (multi-select)
│   │   ├── instances.go     # EC2 instance table with search & multi-select
│   │   ├── subnets.go       # Subnet viewer
│   │   ├── configviewer.go  # Parameter Store & Secrets Manager viewer
│   │   ├── ebsstorage.go    # EBS Storage Manager — mode selection, form wizard, progress
│   │   ├── ebsdiscover.go   # EBS Storage Discovery — display storage introspection results
│   │   └── styles.go        # Lip Gloss style definitions
│   ├── aws/
│   │   ├── client.go        # Client pool (ported from list_ec2)
│   │   ├── ec2.go           # EC2 instance discovery
│   │   ├── regions.go       # Region listing
│   │   ├── subnets.go       # VPC/Subnet fetching (ported from aws_subnets)
│   │   ├── paramstore.go    # SSM Parameter Store fetching
│   │   ├── secrets.go       # Secrets Manager fetching
│   │   └── ebs.go           # EBS volume lifecycle (create, attach, detach, delete, tag, discover)
│   ├── ebs/
│   │   ├── config.go        # EBS storage config types (SimpleMountConfig, MultiRaidConfig, LvmConfig)
│   │   ├── validation.go    # Configuration validation (RAID levels, device counts, duplicates)
│   │   ├── scripts.go       # Bash script templates for setup, discovery, cleanup
│   │   └── executor.go      # SSM-based script execution with polling and progress
│   └── iterm/
│       └── iterm.go         # iTerm2 AppleScript integration
├── go.mod
├── go.sum
├── PRD.md
└── README.md
```

### 6.3 iTerm2 Integration Detail

The iTerm2 integration will use AppleScript executed via `osascript` to:

1. **Create a new tab** in the current iTerm2 window
2. **Split panes** — split the tab horizontally/vertically based on instance count (grid layout for 4+)
3. **Run SSH command** in each pane:
   - Default: `aws ssm start-session --target <instance-id> --profile <profile> --region <region>`
   - Fallback: `ssh ec2-user@<private-ip>`
4. **Enable broadcast** — toggle "Broadcast Input" for all panes in the tab

Pane layout strategy:
- 1 instance: single pane
- 2 instances: horizontal split
- 3-4 instances: 2x2 grid
- 5-6 instances: 3x2 grid
- 7-9 instances: 3x3 grid
- 10+ instances: warn user, proceed with grid layout

### 6.4 Key Dependencies

| Dependency | Version | Purpose |
|------------|---------|---------|
| `github.com/charmbracelet/bubbletea` | latest | TUI framework |
| `github.com/charmbracelet/bubbles` | latest | TUI components (table, textinput, list) |
| `github.com/charmbracelet/lipgloss` | latest | Terminal styling |
| `github.com/aws/aws-sdk-go-v2` | latest | AWS API access |
| `github.com/aws/aws-sdk-go-v2/service/ssm` | latest | SSM SendCommand / GetCommandInvocation for remote scripts |
| `github.com/aws/aws-sdk-go-v2/service/secretsmanager` | latest | Secrets Manager API |
| `github.com/nchillal/aws_profiles` | existing | AWS profile listing |

## 7. Configuration

Support a YAML configuration file at `~/.cloudpilot/config.yaml`:

```yaml
# Default SSH method: "ssm" or "ssh"
ssh_method: ssm

# Default SSH user for direct SSH
ssh_user: ec2-user

# Preferred regions (shown first in region selection)
preferred_regions:
  - us-east-1
  - us-west-2

# Max concurrent panes warning threshold
max_panes_warning: 10

# Custom SSM start-session parameters
ssm_params:
  document_name: AWS-StartInteractiveCommand

# Parameter Store / Secrets Manager Viewer
paramstore:
  path_prefixes:
    - /production/
  disable_secrets_manager: false
```

## 8. Non-Functional Requirements

| Requirement        | Target |
|--------------------|--------|
| Startup time       | < 1s to interactive profile selection |
| Instance fetch     | < 5s for single region; < 15s for all regions |
| Binary size        | Single binary, < 30MB |
| Platform           | macOS (iTerm2 integration); core TUI works on Linux/macOS |
| Go version         | 1.22+ |
| Terminal           | iTerm2 (for SSH/broadcast); any terminal (for TUI) |

## 9. Out of Scope (v1)

- Windows support
- EC2 instance start/stop/terminate actions
- Run Command on EC2 via SSM (deferred to v2)
- Cost information display
- Security group management
- Key pair management
- tmux support (evaluated; scrollback modal-feel and copy-paste setup not acceptable — iTerm2 only)
- Direct integration with other terminal emulators (Alacritty, Kitty, WezTerm)
- Web-based UI
- EC2 instance connect (browser-based SSH)

## 10. Success Metrics

- Single binary replaces 2 separate tools (`list_ec2`, `aws_subnets`) and adds iTerm2 multi-host SSH
- Single binary also replaces `mountebs` / `ec2_raid_setup` for EBS storage provisioning
- Time to multi-host SSH session: < 30 seconds from launch
- Time to provision a simple EBS volume: < 2 minutes from launch to mounted volume
- Zero manual AppleScript/iTerm2 configuration required by user

## 11. Milestones

| Phase | Scope | 
|-------|-------|
| **Phase 1** | Profile selection + Region selection + EC2 instance table with search |
| **Phase 2** | Multi-select + iTerm2 SSH with broadcast |
| **Phase 3** | Subnet viewer integration |
| **Phase 4** | Configuration file support + polish |
| **Phase 5** | Parameter Store & Secrets Manager Viewer |
| **Phase 6** | EBS Storage Manager — AppState refactor to FeatureController + Simple Mount + Discovery + Cleanup |
| **Phase 7** | EBS Storage Manager — Multi-RAID + LVM-Only modes (config file driven) |
| **Phase 8** | Launch Template Version Viewer — drift detection in EC2 instance table |

## 12. Open Questions

1. ~~Should the tool support tmux as an alternative to iTerm2?~~ **Decided: No.** tmux scrollback uses a modal copy-mode (different feel from native scroll) and copy-paste requires non-trivial configuration. Sticking with iTerm2-only for the best macOS UX.
2. Should instance data be cached locally for faster subsequent lookups within a session?
3. Should we support EC2 Instance Connect as an alternative to SSM/SSH?
4. What is the maximum practical number of simultaneous SSH panes before UX degrades?
5. ~~Should the EBS Storage Manager support loading configuration from JSON/YAML files (like `mountebs --config`) in addition to the TUI form wizard?~~ **Decided: Yes.** Simple Mount uses TUI wizard. Multi-RAID and LVM-Only require config files — too many cross-validated fields for a terminal form.
6. ~~Should volume cleanup require typing the instance ID as a safety confirmation (similar to `terraform destroy`)?~~ **Decided: Yes.** All mutating operations (setup and cleanup) require typing the instance ID to confirm, differentiating from normal Enter-key navigation.
7. Should the tool detect existing non-managed EBS volumes on an instance and warn before creating new ones?

---

## Appendix A: Devil's Advocate Review

> The following review was conducted by a devil's advocate reviewer to stress-test assumptions, identify gaps, and surface risks.

### A.1 Assumptions That May Be Wrong

**A1: "Engineers manage fleets daily" and need a TUI for it.**
The PRD assumes the target users are frequently SSH-ing into EC2 instances. The industry trend is away from interactive SSH and toward immutable infrastructure, containerized workloads (ECS/EKS), and observability platforms. If the target org is moving in that direction, this tool solves a shrinking problem. **Recommendation:** Add a brief justification of why interactive SSH remains a core workflow for this team, or acknowledge the tool's shelf life.

**A2: iTerm2 is the dominant terminal.**
The entire P0 multi-host SSH feature is locked to iTerm2 on macOS. If even 20% of the target users use Alacritty, Kitty, WezTerm, or the built-in Terminal.app, the headline feature is useless to them. The PRD lists tmux as out of scope, which is the one approach that would work everywhere. **Recommendation:** Reconsider making tmux a P0 or P1 alternative rather than an open question. Without it, the "single binary replaces 3 tools" claim is only true on a specific terminal on a specific OS.

**A3: SSM agent availability is reliable.**
The fallback logic says "Fall back to direct SSH when SSM agent is unavailable." Detecting SSM agent availability is not straightforward — you would need to call `ssm:DescribeInstanceInformation` and check the ping status, which adds latency and another API call per instance. An instance might appear SSM-capable but have a stale agent, resulting in sessions that hang. **Recommendation:** Define the detection mechanism explicitly, including timeout behavior and how a user knows which method was chosen.

**A4: AppleScript-based iTerm2 automation is reliable.**
AppleScript iTerm2 automation is notoriously brittle. iTerm2 updates can break AppleScript interfaces, timing-dependent operations (split then send command) can race, and error handling in AppleScript is terrible. **Recommendation:** Build in a graceful degradation path. If iTerm2 automation fails, at minimum print the SSH commands to stdout so the user can proceed manually.

**A5: Users have AWS profiles configured locally.**
The tool reads `~/.aws/config`. Engineers using AWS SSO, federated identity, or assume-role chains may not have static profiles. AWS SSO profiles require a `sso-session` flow that needs `aws sso login` first. **Recommendation:** Address SSO login flow explicitly — should the tool detect an expired SSO session and prompt the user to re-authenticate?

### A.2 Missing Requirements / Gaps

**G1: No error handling specification.**
The PRD describes the happy path thoroughly but says nothing about what happens when: AWS credentials are expired/invalid, an API call is throttled, a region is unreachable, iTerm2 is not running, or the user has no running instances. Each needs a defined UX response.

**G2: No instance refresh / staleness handling.**
Once instances are fetched, there is no mention of refreshing the list. During incident response (a stated use case), instances can be launched or terminated in minutes. **Recommendation:** Add a refresh keybinding and show data age in the status bar.

**G3: No mention of AWS API pagination.**
`DescribeInstances` paginates at 1000 results. The existing `list_ec2` code handles pagination properly, but the PRD does not explicitly require it. **Recommendation:** Explicitly require full pagination in the AWS client layer.

**G4: No accessibility or terminal compatibility notes.**
What minimum terminal size is required? What happens if the terminal is 80x24 and the table has 7 columns? **Recommendation:** Specify minimum dimensions and responsive behavior.

**G5: No logging or debugging specification.**
When something goes wrong (especially with iTerm2 automation), how does the user diagnose it? **Recommendation:** Support a `--debug` flag that writes to `~/.cloudpilot/debug.log`.

**G6: No mention of credential caching or session reuse.**
If a user switches between profiles, does the SDK client get re-initialized? Are there connection leaks? The PRD does not address lifecycle management of AWS SDK clients.

**G7: The Run Command feature (4.5) lacks critical detail.**
Missing: max output size displayed, execution timeout, how to cancel a running command, output buffering strategy (polling `GetCommandInvocation`), which SSM document name is used.

### A.3 Technical Risks

**T1: AppleScript execution performance and reliability.**
For 9 instances (3x3 grid), you are making ~18-20 sequential AppleScript calls. One slow execution and the SSH command lands in the wrong pane. **Recommendation:** Batch operations into a single AppleScript script per invocation rather than multiple `osascript` calls.

**T2: Bubble Tea complexity for multi-screen apps.**
The Elm architecture can become unwieldy for multi-screen applications with shared state across 7+ screens with back-navigation, error states, and loading states. **Recommendation:** Define the state machine explicitly. Prototype the navigation flow early.

**T3: Concurrent API calls hitting rate limits.**
Using `runtime.NumCPU()` workers to hit `DescribeInstances` across many regions simultaneously could trigger AWS throttling. **Recommendation:** Add exponential backoff with jitter. Consider a configurable concurrency limit.

**T4: SSH method detection introduces latency.**
Checking SSM status for N instances adds API calls. **Recommendation:** Let the user configure a default SSH method and skip detection unless explicitly requested.

### A.4 Scope Concerns

**S1: Phase 2 (iTerm2 integration) carries 80% of the risk.**
The iTerm2 broadcast feature is the differentiator but also the most fragile, platform-specific, and hardest-to-test component. **Recommendation:** Conduct a spike/prototype before committing to full build.

**S2: The subnet viewer feels bolted on.**
It shares almost no workflow with EC2/SSH features. Engineers typically check subnets in the console or via Terraform state. **Recommendation:** Defer to v2 unless there is a concrete workflow tying it to EC2 instance selection.

**S3: Missing micro-interactions.**
Users will want to copy instance IDs, IPs, or open instances in the AWS console. These are cheap to build. **Recommendation:** Add clipboard copy support and an "Open in Console" action.

### A.5 UX / Usability Concerns

**U1: Multi-select at scale needs filter-then-select-all.**
Scrolling through 500 instances to select 8 scattered ones is painful. **Recommendation:** Let users filter (e.g., by ASG name), then select all visible, then clear filter and continue.

**U2: Hard cap on panes.** 
15 panes in iTerm2 is genuinely unusable. **Recommendation:** Set a hard cap (~12) and suggest Run Command as the alternative for larger selections.

**U3: No SSM status in the instance table.**
The user selects 5 instances, chooses SSH, and 2 fail because they lack SSM. **Recommendation:** Add SSM status column fetched in parallel.

**U4: No keyboard shortcut help.**
Users need a help bar or `?` shortcut showing available keybindings.

**U5: Launch friction for single-region users.**
Forcing profile-then-region every time is tedious for users who always use one region. **Recommendation:** Support default profile/region in config. Persist last-used selections.

### A.6 Security & Operational Risks

**O1: Run Command is a foot-gun.**
No confirmation prompts, no command history auditing, no guardrails. **Recommendation:** Add a confirmation step showing exact command and target instances. Consider an allowlist config option.

**O2: Broadcast input is powerful and dangerous.**
A `sudo reboot` reboots all hosts simultaneously. **Recommendation:** Document how to disable broadcast. Add visual indicator when broadcast is active.

**O3: Credential security.**
Ensure credentials are never printed to logs or UI, even in crash dumps or debug mode.

**O4: Auditability.**
SSM `SendCommand` creates CloudTrail entries. Users should be aware of this. (This is a positive.)

### A.7 Top Recommendations (Prioritized)

| # | Recommendation | Severity |
|---|----------------|----------|
| 1 | Prototype iTerm2 AppleScript integration first — if unreliable, the primary differentiator collapses | **Critical** |
| 2 | Add tmux support as P1, not an open question — without it the tool is locked to one terminal on one OS | **High** |
| 3 | Specify error handling for every AWS API interaction | **High** |
| 4 | Add SSM status to the instance table | **High** |
| 5 | Add confirmation prompt and guardrails for Run Command | **High** |
| 6 | Address AWS SSO login flow | **Medium** |
| 7 | Define the Bubble Tea state machine explicitly before coding | **Medium** |
| 8 | Ensure API pagination handling is required | **Medium** |
| 9 | Add default profile/region to reduce launch friction | **Medium** |
| 10 | Defer subnet viewer to v2 | **Low** |

### A.8 Verdict

The PRD is a solid starting point with clear vision, but it underestimates the integration complexity of iTerm2 automation, underspecifies error handling, and has a platform portability gap that could limit adoption. **Prototype the iTerm2 integration spike before committing to the full build** — that single decision will de-risk the entire project.

---

## Appendix B: Devil's Advocate Review — Section 4.6 Parameter Store & Secrets Manager Viewer

> Adversarial review of the Config Viewer feature. Purpose: stress-test assumptions before implementation.

### B.1 Assumptions That May Be Wrong

**A1: IAM permissions are the most dangerous assumption in the spec.**
The PRD states this is "read-only by design" as though that settles security. It does not. `ssm:GetParameter` with `WithDecryption: true` against a KMS-encrypted SecureString requires `kms:Decrypt` on the specific KMS key used. SREs rarely have blanket decrypt across all keys in production. Per-parameter KMS keys are common; the result will be `AccessDeniedException` surfacing as cryptic per-row errors. The tool will appear broken for a subset of parameters with no actionable guidance.

**A2: Path prefix filter assumes consistent naming conventions exist.**
`ssm:DescribeParameters` with a `Path` filter only works for hierarchical parameters created with `PutParameter --name /production/api/key`. Parameters with flat names like `production-db-password` or `PROD_DB_PASSWORD` are invisible to path filtering. Many AWS accounts — especially older ones — use flat naming. The tool will show zero results for those accounts.

**A3: Concurrent multi-region fetch assumes multi-region secrets are the norm.**
Secrets Manager is expensive and most teams pin secrets to a single region, replicating only for DR. Fetching across 15 regions will return 14 empty result sets, producing a confusing table with a "Source" column full of repeated region names.

**A4: The "lazy value retrieval" model assumes metadata listing is cheap.**
`ssm:DescribeParameters` without a path filter returns all parameters, paginated at 50. An account with 2,000 parameters across 3 regions requires 120 API calls just to build the metadata table. That is 30-90 seconds of spinner with no progress indication.

**A5: The unified table assumes "Type" means the same thing across services.**
For SSM, Type is `String | StringList | SecureString`. For Secrets Manager, the description field is free-text and can be a 200-character JSON blob. Displaying both in a single column is misleading.

### B.2 Missing Requirements / Gaps

**G1: No timeout for value retrieval.**
`GetSecretValue` on a secret with a mid-execution rotation Lambda can hang for the Lambda's timeout duration. No timeout is specified.

**G2: Cross-account secrets not addressed.**
`ListSecrets` only returns secrets owned by the current account. SREs debugging ECS tasks that read cross-account secrets will not see them. Should be explicitly called out of scope.

**G3: GoBack navigation underspecified for the reveal state.**
The detail pane introduces an inner state (pane open/closed). The PRD's Esc flow ("Esc to dismiss pane → Esc to go back to table") requires an inner state machine that is not documented.

**G4: No handling for Secrets Manager replication status.**
`GetSecretValue` in a replica region may return stale values or fail with `ResourceNotFoundException` during replication lag. Not addressed.

**G5: `disable_secrets_manager` is a double-negative config field.**
The existing config uses affirmative fields (`preferred_regions`, `default_profile`). This field forces users to reason about a negated boolean. Should be `enable_secrets_manager: true`.

**G6: Empty results when path prefix exists in some regions but not others.**
No indication to the user whether the region is genuinely empty or the path simply does not exist there.

**G7: Detail pane layout completely unspecified.**
Secrets can be arbitrary JSON up to 65,536 bytes. The pane must handle multi-line, multi-kilobyte content — that requires a `viewport.Model`, not a string append. The spec should commit to this.

### B.3 Security Risks

**S1: CRITICAL — Terminal scrollback persists revealed values to disk.**
When a secret is rendered via `View()`, it remains in the terminal's scrollback buffer indefinitely. With iTerm2 on macOS, that scrollback can be written to `~/Library/Application Support/iTerm2/` session restoration cache. The spec says "values are never cached to disk" — but the terminal itself caches them. Must add: (a) a visible warning above revealed values, (b) documentation of the scrollback risk.

**S2: HIGH — Accidental reveal on Enter key.**
In the existing codebase, Enter means "Confirm" (see help overlay). A user navigating quickly can inadvertently reveal a secret. The reveal binding should use a dedicated key (e.g., `v` for "view") rather than the overloaded Enter key.

**S3: HIGH — Revealed values survive in AppModel memory after navigation.**
Bubble Tea stores child models in `AppModel`. A revealed secret persists in process memory until GC collects it — potentially minutes after the user "dismissed" the value. Must explicitly zero the string field when exiting the detail pane.

**S4: MEDIUM — `DescribeParameters` leaks context via description field.**
Operators often put connection strings, hostnames, or account context in parameter descriptions (e.g., "RDS password for prod at db.internal:5432"). These are visible in the metadata table without any reveal action.

**S5: MEDIUM — ClientPool only caches EC2 clients today.**
SSM and Secrets Manager clients must be added. If an SSO token expires mid-pagination, the current `IsSSORenewError` detection in `sso.go` only handles this at the `fetchRegions` stage, not during mid-session API calls.

### B.4 Technical Risks

**T1: `DescribeParameters` without path filter is 300+ API calls for large accounts.**
This is the single largest performance risk. Spinner gives no progress indication.

**T2: SSM throttling at 10 TPS per account (not per region).**
Concurrent multi-region pagination can fire 50+ requests in the first second. Must use a shared semaphore capped at 3-5 TPS across all regions.

**T3: Secrets Manager `SecretVersionsToStages` map can be large.**
Eagerly unmarshalled by the SDK across hundreds of secrets, causing high memory allocation before any value is revealed.

**T4: Unified table sort order unspecified.**
SSM hierarchical paths and flat Secrets Manager names interleave unpredictably when sorted by Name. Should sort by Source first, then Name.

**T5: `AppState` iota enum is becoming a maintenance burden.**
Adding 3-4 new states for Config Viewer extends the monolithic switch in `Update()` past 150+ lines. This feature may be the right time to refactor to a `FeatureController` interface.

### B.5 UX / Usability Concerns

**U1: Lock icon emoji breaks column alignment on many terminals.**
U+1F512 is double-width in most terminal fonts. Use `[ENC]`/`[SEC]` column prefixes or single-character Unicode symbols to match the `[x]`/`[ ]` checkbox pattern.

**U2: Search/filter scope undefined.**
Should search match only Name, or also Type, Source, and description? An SRE searching for "SecureString" to find all encrypted parameters needs Type-column matching.

**U3: Profile/region selection friction during incidents.**
The existing flow forces profile→region→feature navigation every time. For incident response, the Config Viewer should reuse the profile and regions already selected in the current session if available.

**U4: Double-Esc dismissal conflicts with existing convention.**
Using Esc for two different navigation levels (dismiss pane, then exit screen) requires inner state tracking. Must be documented.

### B.6 Scope Concerns

**SC1: P2 label understates engineering investment.**
This feature requires 8+ files modified or created, new AWS SDK dependencies, security-sensitive rendering logic, and a new inner state machine. It is larger than the previous two P1 features combined.

**SC2: Missing rotation metadata available at zero cost.**
`ListSecrets` already returns `LastRotatedDate` and `RotationEnabled`. Omitting these from the metadata table is a missed opportunity — they are the first thing SREs check during incidents.

**SC3: Multi-region default is wrong for incident response.**
Presenting 2,000+ entries across 5 regions is worse than the AWS Console. Default to single-region for this feature; make multi-region an explicit opt-in.

### B.7 Top Recommendations (Severity-Ranked)

| # | Severity | Finding | Recommendation |
|---|----------|---------|----------------|
| 1 | **Critical** | Terminal scrollback persists revealed values to disk (S1) | Render warning above every revealed value. Document iTerm2 session cache risk. Consider `tea.ClearScreen` before reveal. |
| 2 | **High** | `DescribeParameters` without path filter makes 300+ calls silently (T1) | Require at least one path prefix, or make empty-prefix explicitly opt-in with a warning. Add progress: "Fetching page N..." |
| 3 | **High** | SSM throttling causes concurrent pagination to fail (T2) | Shared semaphore across all SSM operations capped at 3 TPS. Account-global, not per-region. |
| 4 | **High** | KMS decrypt permission assumed but rarely granted uniformly (A1) | Per-row error handling. Show `[Access Denied — check KMS key policy]` in detail pane, not a generic error. |
| 5 | **High** | Accidental reveal on Enter key (S2) | Use `v` (view) for reveal instead of Enter. Add cooldown timer to prevent re-trigger. |
| 6 | **Medium** | Revealed value survives in AppModel memory (S3) | Explicit `ClearRevealedValue()` called from `goBack()`. Zero the string field. |
| 7 | **Medium** | `disable_secrets_manager` negated boolean (G5) | Rename to `enable_secrets_manager: true` to match config pattern. |
| 8 | **Medium** | Lock icon breaks terminal alignment (U1) | Use `[ENC]`/`[SEC]` column prefixes. Follow existing `[x]`/`[ ]` pattern. |
| 9 | **Medium** | `AppState` switch becoming unwieldy (T5) | Consider `FeatureController` interface refactor as part of this feature. |
| 10 | **Low** | Missing rotation metadata available at no cost (SC2) | Add `RotationEnabled` and `LastRotatedDate` to metadata table. |
| 11 | **Low** | Multi-region default wrong for incident response (SC3) | Default to single-region. Skip region selection if `default_region` is set. |
| 12 | **Low** | Flat-name parameters invisible to path filtering (A2) | Use `ParameterFilters` with `Contains` option as fallback for substring search. |

### B.8 Verdict

The feature is conceptually sound and the use case is legitimate. Two decisions must be made before writing code: (1) whether to require a path prefix or accept the full-scan performance penalty with user acknowledgment, and (2) whether to refactor the state dispatch now or accept more debt in `app.go`. The scrollback risk (S1) is the only item that could cause a security incident if shipped as-specified — it costs nothing to address with a rendered warning and documentation note. Everything else is addressable during implementation.

---

## Appendix C: Devil's Advocate Review — Section 4.7 EBS Storage Manager

> Adversarial review of the EBS Storage Manager feature. Purpose: stress-test assumptions, identify gaps, and surface risks before implementation of cloudpilot's first write/mutate capability.

### C.1 Assumptions That May Be Wrong

**A1: The fundamental assumption that a TUI wizard is the right interface for infrastructure mutation is unexamined.**
Every existing feature in cloudpilot is read-only: list instances, view subnets, browse parameters. Section 4.7 introduces volume creation, attachment, formatting, and deletion — operations with real cost and data-loss consequences. The tool's entire UX paradigm (quick keyboard navigation, Esc to go back, Enter to confirm) was designed for browsing, not for "are you sure you want to create 8 io2 volumes at $0.125/GB-month each?" A single accidental Enter in the wrong place creates billable resources. **Resolution: The PRD now requires typing the instance ID to confirm all mutating operations. Multi-RAID/LVM modes use config files, not TUI forms.**

**A2: SSM Agent is assumed to be reliably available on target instances.**
The entire remote execution model depends on SSM `SendCommand`. The PRD lists "SSM Agent installed and running" as an instance requirement but provided no detection mechanism. An engineer selecting an instance from the EC2 table had no visibility into whether SSM will work until after volumes have been created. **Resolution: The PRD now requires an SSM pre-flight probe before creating any volumes.**

**A3: Device naming is assumed to be straightforward. It is not.**
When you call `ec2:AttachVolume` with device name `/dev/xvdf`, Nitro instances expose the volume as `/dev/nvme1n1`. The mapping is non-deterministic and depends on attachment order, instance type, and instance store volumes. Getting this wrong means formatting the wrong device — potentially the root volume. **Resolution: The PRD now mandates NVMe serial number parsing via `nvme id-ctrl` and explicit root-volume protection in all scripts.**

**A4: "Auto-install mdadm and lvm2 if missing" assumes package manager availability and internet access.**
Many production EC2 instances run in private subnets without NAT gateways. `yum install mdadm` will hang or fail silently. The PRD does not specify which package manager to use or set timeouts. A 10-minute SSM timeout means the user waits 10 minutes before learning that yum could not reach the repository.

**A5: Single-region selection is assumed sufficient, but AZ selection is the real constraint.**
EBS volumes are AZ-bound, not region-bound. The AZ must be derived from the selected instance's placement data.

**A6: Cost estimates in the dry-run panel assume the user understands EBS pricing.**
EBS pricing varies by volume type, region, IOPS provisioning, and throughput provisioning. A naive estimate is misleading for io2 volumes where IOPS cost dominates.

### C.2 Missing Requirements / Gaps

**G1: No rollback strategy for partial failures.**
Consider: 5 of 8 volumes created, 5 attached, SSM script starts, creates RAID from 5 devices, then mkfs fails. Now you have attached volumes with a partially-initialized RAID array. **Resolution: The PRD now defines a stage-aware rollback state machine.**

**G2: SSM `SendCommand` has a hard limit of 64 KB for inline commands.**
A Multi-RAID setup with 3 arrays, NVMe mapping logic, and error handling could approach this limit. **Resolution: The PRD now requires script size monitoring and multi-command splitting for large configs.**

**G3: EC2 instances have a maximum number of EBS volumes that can be attached (varies by instance type).**
A user requesting 10 new volumes on an instance with 20 existing attachments will hit the limit partway through. **Resolution: The PRD now requires pre-creation validation of attachment limits.**

**G4: Script idempotency not required.**
If SSM script runs but the tool loses connectivity before receiving success, a retry re-runs destructive commands like `mkfs`. **Resolution: The PRD now mandates idempotent scripts.**

**G5: NVMe-to-EBS device mapping mechanism unspecified for Discovery.**
Nitro instances require `nvme id-ctrl` serial parsing. Non-Nitro use `/dev/xvd*` names. **Resolution: Addressed in NVMe Device Mapping requirement.**

**G6: Encrypted volumes with custom KMS keys may fail with opaque errors.**
Cross-account KMS scenarios and restricted key policies cause hard-to-diagnose failures.

**G7: fstab entries must use UUID, not device paths.**
NVMe device ordering changes across reboots. **Resolution: The PRD now mandates UUID-based fstab entries.**

**G8: Windows instances shown but unsupported.**
Linux-only scripts will fail on Windows. **Resolution: The PRD now requires filtering to Linux instances in EBS mode.**

### C.3 Security Risks

**S1: CRITICAL — This feature turns a read-only tool into a tool that creates and deletes cloud resources.**
This is the most significant architectural shift in the project. Every previous feature could not cause financial harm or data loss. **Resolution: Type-to-confirm for all mutations.**

**S2: HIGH — SSM scripts execute as root with no sandboxing.**
Generated bash scripts include `mkfs`, `mount`, `mdadm --create` — all of which can destroy data if pointed at wrong devices. **Resolution: Scripts must verify target devices are not root volume and not already mounted.**

**S3: HIGH — Tag-based idempotency is not a security boundary.**
Tags can be modified by any IAM principal. An adversary could remove `ManagedBy` tags, causing duplicate creation, or add tags to unmanaged volumes, causing cleanup to delete them.

**S4: HIGH — Cleanup deletes volumes with no verification of data backup.**
The cleanup flow does not verify whether snapshots exist, does not offer snapshot creation, and volume IDs are meaningless to most users.

**S5: MEDIUM — SSM command output may contain sensitive infrastructure details.**
Script stderr may contain device paths, volume IDs, and kernel messages that reveal topology.

### C.4 Technical Risks

**T1: AppState enum explosion.**
11 new states doubles the existing count. The monolithic switch in `Update()` becomes unmanageable. **Resolution: Phase 6 now explicitly includes FeatureController refactor as a prerequisite.**

**T2: Bubble Tea has no native form/wizard component.**
`charmbracelet/bubbles` provides textinput, textarea, list, table — not a form widget or multi-step wizard. Building validated forms with conditional field visibility requires a custom framework. **Resolution: Multi-RAID/LVM use config files. TUI wizard only for Simple Mount (5-6 fields).**

**T3: SSM SendCommand polling model adds complexity.**
`GetCommandInvocation` returns output as a single string, not a stream. Polling interval vs. throttling trade-off is unspecified.

**T4: Volume creation and attachment are separate API calls with a gap.**
Create → wait for available → attach → wait for in-use. For 8 volumes, this is 32+ API calls with polling loops.

**T5: Race condition between volume attachment and device name availability.**
After `AttachVolume` reports `in-use`, the kernel may not have recognized the device. Scripts need `udevadm settle` or polling.

**T6: `internal/ebs/` introduces a third architectural layer.**
Consider whether `executor.go` belongs in `internal/aws/` rather than creating a new layer.

### C.5 UX / Usability Concerns

**U1: Multi-RAID TUI form is unreasonably complex.**
14-20 input fields with cross-field validation per array. **Resolution: Config files for RAID/LVM.**

**U2: Progress display for multi-phase operations is underspecified.**
2-5 minute operations need per-volume status alongside SSM output in a single Bubble Tea View().

**U3: Error recovery is "go back and try again" which is inadequate.**
Partial failures need explicit next-step guidance and automatic rollback offers.

**U4: Dry-run summary should optionally show the exact script.**
For a tool executing root-level bash on production instances, script review should be possible.

**U5: Single instance selection reuses multi-select instance table.**
EBS flow needs single-select mode or validation rejecting multi-select.

### C.6 Scope Concerns

**SC1: Phase 6+7 together represent more engineering effort than Phases 1-5 combined.**
Volume lifecycle orchestration, script templating, SSM polling, NVMe mapping, rollback logic, and form wizards are each non-trivial.

**SC2: Ship Simple Mount + Discovery first, defer RAID/LVM.**
Simple Mount covers 70-80% of use cases. **Resolution: Milestones now reflect this phasing.**

**SC3: Storage Cleanup is high-risk and deserves careful implementation.**
Each step (unmount, stop RAID, deactivate LVM, detach, delete) can fail independently.

**SC4: Config file support should exist from day one for RAID/LVM.**
**Resolution: Decided yes — see Open Question 5.**

### C.7 Top Recommendations (Prioritized)

| # | Severity | Finding | Recommendation | Status |
|---|----------|---------|----------------|--------|
| 1 | **Critical** | NVMe device naming unaddressed (A3) | Use `nvme id-ctrl` serial parsing, verify target is not root | **Resolved in PRD** |
| 2 | **Critical** | No rollback for partial failures (G1) | Stage-aware rollback state machine | **Resolved in PRD** |
| 3 | **Critical** | Mutating tool with same Enter-key confirmation (S1) | Type instance ID to confirm | **Resolved in PRD** |
| 4 | **High** | SSM not checked before volume creation (A2) | SSM pre-flight probe | **Resolved in PRD** |
| 5 | **High** | AppState explosion (T1) | FeatureController refactor as prerequisite | **Resolved in milestones** |
| 6 | **High** | No TUI form component (T2) | Config files for RAID/LVM, wizard for Simple Mount only | **Resolved in PRD** |
| 7 | **High** | Volume attachment limits not checked (G3) | Pre-creation validation | **Resolved in PRD** |
| 8 | **High** | Script idempotency not required (G4) | All scripts must be idempotent | **Resolved in PRD** |
| 9 | **Medium** | SSM 64 KB limit (G2) | Script size monitoring + splitting | **Resolved in PRD** |
| 10 | **Medium** | fstab uses device paths (G7) | UUID-based fstab entries | **Resolved in PRD** |
| 11 | **Medium** | Cost estimate accuracy (A6) | Show estimate with disclaimer or omit for io1/io2 | **Open** |
| 12 | **Medium** | Multi-RAID TUI form too complex (U1) | Config file support | **Resolved in PRD** |
| 13 | **Medium** | Windows instances shown but unsupported (G8) | Filter to Linux in EBS mode | **Resolved in PRD** |
| 14 | **Low** | Defer RAID/LVM (SC2) | Simple Mount first, RAID/LVM in Phase 7 | **Resolved in milestones** |
| 15 | **Low** | No snapshot before cleanup (S4) | Add snapshot option | **Open — deferred** |

### C.8 Verdict

Section 4.7 is the most ambitious feature in the PRD. It transforms cloudpilot from a read-only browser into an infrastructure mutation tool. After incorporating the review findings, the critical risks (NVMe mapping, partial failure rollback, confirmation UX, SSM pre-flight) are addressed in the specification. The remaining open items (cost estimation accuracy, snapshot-before-cleanup) are low-severity and can be resolved during implementation.

The phasing decision — Simple Mount + Discovery + Cleanup in Phase 6, RAID/LVM with config files in Phase 7 — correctly manages scope and risk. The FeatureController refactor as a Phase 6 prerequisite prevents the AppState explosion that would otherwise make the codebase unmaintainable.

**Consensus: The PRD is ready for implementation planning, contingent on the FeatureController refactor being completed first.**

---

## Appendix D: Devil's Advocate Review — Section 4.8 Launch Template Version Viewer

> Adversarial review of the Launch Template Version Viewer feature. Two rounds conducted. Consensus reached after Round 2.

### D.1 Assumptions That May Be Wrong

**A1: Tags `aws:ec2launchtemplate:id` and `aws:ec2launchtemplate:version` are reliably present.**
These are AWS-managed system tags, present only on instances launched via RunInstances/CreateFleet with a template reference or Auto Scaling. Terraform/Pulumi expanding template parameters inline will NOT carry these tags. **Resolution: PRD explicitly documents this limitation; affected instances show `-`.**

**A2: `DescribeLaunchTemplates` batch limit is 200 IDs.**
The `LaunchTemplateIds` filter parameter does not have a hard-documented limit, but `MaxResults` caps response pagination at 200. Testing with >200 IDs should be done empirically. **Resolution: Plan handles pagination via NextToken.**

**A3: Session-duration caching is sufficient.**
Long-running sessions could serve stale drift data. **Resolution: 5-minute TTL cache with refresh key clearing both instances and template metadata.**

### D.2 Critical Issues Found and Resolved

| # | Issue | Severity | Resolution |
|---|-------|----------|------------|
| 1 | **Terminal width overflow:** Adding columns broke table on terminals < 140 cols | Critical | Column width reduced to 14 chars. `fixedTotal()` is a method adapting to toggle state. `'t'` key hides column. |
| 2 | **Dual-slice mutation race:** Patching both `instances[]` and `filtered[]` by index caused data corruption when user had active search | Critical | Side map approach. Template info in `map[string]LaunchTemplateInfo` on InstancesModel. formatLTVersion() reads map at render time. Zero mutation of instance slices. |
| 3 | **Filtered slice staleness:** Patching `filtered` independently lost patches when user changed search query | High | SetTemplateInfo() only sets the map and flag. No re-filter or re-sort triggered. View reads from map. |
| 4 | **Value-receiver dispatch ordering:** LaunchTemplateVersionsMsg consumed by InstancesModel.Update() before EC2Controller could handle it | High | Handled in EC2Controller.Update switch BEFORE generic dispatch. |
| 5 | **Per-region API calls:** PRD said "single API call" but instances span multiple regions | High | Corrected to one DescribeLaunchTemplates call per region, concurrent. |
| 6 | **IAM permissions undocumented:** ec2:DescribeLaunchTemplates required but not stated | High | Dedicated IAM Permissions row in PRD. Graceful degradation with status bar warning. |
| 7 | **Goroutine leak on GoBack:** Phase 2 fetch continued running with no cancellation | High | cancelLT context.CancelFunc on EC2Controller, cancelled on GoBack. |
| 8 | **Deleted templates unhandled:** Template deleted after instance launch caused undefined behavior | Medium | Template IDs pre-populated as Deleted=true. Found ones overwrite. UI shows "v3 [DEL]". |

### D.3 Remaining Concerns (Post-Consensus)

| # | Severity | Finding | Note |
|---|----------|---------|------|
| 1 | Medium | On 120-col terminal with LT visible, total row width is 128 — still overflows. Toggle is manual workaround. | Consider auto-hiding LT column when terminal width < 130. Addressable during implementation. |
| 2 | Medium | cancelLT only called on GoBack, not on full app quit (Ctrl+C/q). | Process exit cleans up. Not a resource leak risk. |
| 3 | Low | Sort by LT before Phase 2 completes produces no-op sort (all items non-stale). Rows may re-order when data arrives. | Acceptable trade-off vs. cursor jank from forced re-sort. |
| 4 | Low | `$Default`/`$Latest` version strings in tags are resolved to numeric at launch time by AWS. No special handling needed. | Documented in plan for implementer awareness. |

### D.4 Verdict

**Consensus reached after 2 rounds.** All critical and high issues from Round 1 are resolved in the revised PRD and implementation plan. The side-map design eliminates the entire class of value-type mutation bugs. The remaining medium-severity concerns (auto-hide threshold, cancellation on quit) are quality-of-life items addressable during implementation without architectural changes.
