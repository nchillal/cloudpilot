# CloudPilot

A terminal UI for browsing and managing AWS services. Navigate EC2 instances, S3 buckets, IAM roles, KMS keys, Parameter Store, Secrets Manager, EBS volumes, and subnets -- all from one tool.

![Go](https://img.shields.io/badge/Go-1.26+-00ADD8?logo=go&logoColor=white)
![macOS](https://img.shields.io/badge/macOS-supported-000000?logo=apple&logoColor=white)
![Linux](https://img.shields.io/badge/Linux-supported-FCC624?logo=linux&logoColor=black)

## Features

- **EC2 Instances** -- Search, filter, multi-select, and open SSH sessions with broadcast input
- **S3 Buckets** -- Browse buckets and drill into object listings
- **IAM Roles** -- View roles and their attached policies
- **KMS Keys** -- Browse customer-managed (and optionally AWS-managed) encryption keys
- **Parameter Store** -- Browse SSM parameters with optional path prefix filtering
- **Secrets Manager** -- View and reveal secret values
- **EBS Storage** -- Provision, discover, and manage EBS volumes via SSM
- **Subnet Viewer** -- Browse VPCs and subnets across regions
- **AWS SSO** -- Automatic SSO login when your session expires
- **iTerm2 Integration** -- Opens SSH sessions in split panes with broadcast input (macOS)

## Prerequisites

- **Go 1.26+**
- **AWS CLI v2** configured with named profiles (`~/.aws/config`)
- **AWS credentials** -- SSO, IAM user, or instance profile
- **iTerm2** (optional, macOS only) -- for multi-pane SSH sessions

## Installation

```bash
go install github.com/nchillal/cloudpilot@latest
```

Or build from source:

```bash
git clone https://github.com/nchillal/cloudpilot.git
cd cloudpilot
go build -o cloudpilot .
```

## Quick Start

```bash
cloudpilot
```

1. Select a feature from the main menu
2. Pick an AWS profile
3. Choose one or more regions
4. Browse and interact with the selected service

## Keyboard Shortcuts

| Key | Action |
|-----|--------|
| `Enter` | Confirm / select |
| `Space` | Toggle selection |
| `Ctrl+A` | Select all |
| `/` | Search / filter |
| `s` | Sort by column |
| `v` | Reveal secret value |
| `r` | Refresh data |
| `j` / `k` | Navigate up / down |
| `Esc` | Go back |
| `?` | Toggle help overlay |
| `q` | Quit |

## Configuration

CloudPilot reads an optional config file at `~/.cloudpilot/config.yaml`. Missing fields fall back to sensible defaults.

```yaml
# SSH connection method: "ssm" (default) or "ssh"
ssh_method: ssm

# Default SSH user for direct SSH connections
ssh_user: ec2-user

# Pre-select this AWS profile on startup
default_profile: my-profile

# Pre-select this region on startup
default_region: us-west-2

# Show these regions first in the region picker
preferred_regions:
  - us-west-2
  - us-east-1

# Warn when selecting more than N instances for SSH
max_panes_warning: 10

# Hard cap on simultaneous SSH panes
max_panes: 12

# Parameter Store settings
paramstore:
  # Only show parameters under these path prefixes
  path_prefixes:
    - /myapp/production
    - /shared

# KMS settings
kms:
  # Show AWS-managed keys alongside customer-managed keys
  show_aws_managed_keys: false

# EBS Storage Manager settings
ebs_storage:
  default_volume_type: gp3
  default_filesystem: xfs
  default_encryption: true
  default_kms_key_id: ""
  ssm_timeout_minutes: 10
  verify_after_setup: true
```

## SSH Methods

### SSM (default)

Uses AWS Systems Manager Session Manager. No open inbound ports or SSH keys required.

```
aws ssm start-session --target <instance-id> --profile <profile> --region <region>
```

Requires the SSM Agent running on target instances and appropriate IAM permissions.

### Direct SSH

Connects via standard SSH using the instance's IP address.

```
ssh <user>@<ip-address>
```

Set `ssh_method: ssh` and configure `ssh_user` in your config file.

## iTerm2 Integration (macOS)

When you select EC2 instances for SSH, CloudPilot opens them in iTerm2 split panes with broadcast input enabled -- type once, execute everywhere.

Requirements:
- iTerm2 installed at `/Applications/iTerm.app`
- iTerm2 must be running before launching CloudPilot

If iTerm2 is unavailable, CloudPilot prints the SSH commands for manual use.

## Required AWS Permissions

CloudPilot uses read-only API calls for browsing. The exact permissions depend on which features you use:

| Feature | Key Permissions |
|---------|----------------|
| EC2 | `ec2:DescribeInstances`, `ec2:DescribeRegions` |
| S3 | `s3:ListBuckets`, `s3:ListObjectsV2`, `s3:GetBucketLocation` |
| IAM | `iam:ListRoles`, `iam:ListAttachedRolePolicies` |
| KMS | `kms:ListKeys`, `kms:DescribeKey`, `kms:ListAliases` |
| Parameter Store | `ssm:GetParametersByPath`, `ssm:DescribeParameters` |
| Secrets Manager | `secretsmanager:ListSecrets`, `secretsmanager:GetSecretValue` |
| EBS | `ec2:DescribeVolumes`, `ssm:SendCommand` |
| Subnets | `ec2:DescribeSubnets`, `ec2:DescribeVpcs` |
| SSH (SSM) | `ssm:StartSession` |

## License

MIT
