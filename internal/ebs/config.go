// Package ebs provides EBS storage configuration types, validation, and
// script generation for the EBS Storage Manager feature.
package ebs

import (
	"fmt"
	"regexp"
	"strings"
)

// safeNameRegex matches only safe characters for use in bash scripts.
var safeNameRegex = regexp.MustCompile(`^[a-zA-Z0-9_.-]+$`)

// safePathRegex matches only safe absolute paths for use in bash scripts.
var safePathRegex = regexp.MustCompile(`^/[a-zA-Z0-9/_.-]+$`)

// protectedPaths are system paths that must not be used as mount points.
var protectedPaths = map[string]bool{
	"/":     true,
	"/boot": true,
	"/etc":  true,
	"/usr":  true,
	"/var":  true,
	"/home": true,
	"/root": true,
	"/proc": true,
	"/sys":  true,
	"/dev":  true,
	"/tmp":  true,
	"/bin":  true,
	"/sbin": true,
	"/lib":  true,
}

// validVolumeTypes lists supported EBS volume types.
var validVolumeTypes = map[string]bool{
	"gp3": true, "gp2": true,
	"io1": true, "io2": true,
	"st1": true, "sc1": true,
}

// SimpleMountConfig defines parameters for simple single-volume mount.
type SimpleMountConfig struct {
	VolumeName string
	VolumeSize int32
	VolumeType string
	IOPS       *int32
	Throughput *int32
	MountPoint string
	Filesystem string
	Encrypted  bool
	KMSKeyID   string
	SnapshotID string
}

// Validate checks all fields for correctness and shell safety.
func (c *SimpleMountConfig) Validate() error {
	if c.VolumeName == "" {
		return fmt.Errorf("volume name is required")
	}
	if !safeNameRegex.MatchString(c.VolumeName) {
		return fmt.Errorf("volume name contains invalid characters (allowed: letters, digits, _ . -)")
	}
	if len(c.VolumeName) > 64 {
		return fmt.Errorf("volume name must be 64 characters or less")
	}

	if c.VolumeSize < 1 || c.VolumeSize > 16384 {
		return fmt.Errorf("volume size must be between 1 and 16384 GB")
	}

	if !validVolumeTypes[c.VolumeType] {
		return fmt.Errorf("invalid volume type %q (valid: gp3, gp2, io1, io2, st1, sc1)", c.VolumeType)
	}

	if err := validateIOPS(c.VolumeType, c.IOPS); err != nil {
		return err
	}
	if err := validateThroughput(c.VolumeType, c.Throughput); err != nil {
		return err
	}

	if c.MountPoint == "" {
		return fmt.Errorf("mount point is required")
	}
	if !safePathRegex.MatchString(c.MountPoint) {
		return fmt.Errorf("mount point contains invalid characters (allowed: letters, digits, / _ . -)")
	}
	if protectedPaths[c.MountPoint] {
		return fmt.Errorf("mount point %q is a protected system path", c.MountPoint)
	}

	if c.Filesystem != "xfs" && c.Filesystem != "ext4" {
		return fmt.Errorf("filesystem must be 'xfs' or 'ext4'")
	}

	return nil
}

func validateIOPS(volumeType string, iops *int32) error {
	switch volumeType {
	case "io1":
		if iops == nil {
			return fmt.Errorf("IOPS is required for io1 volumes")
		}
		if *iops < 100 || *iops > 64000 {
			return fmt.Errorf("io1 IOPS must be between 100 and 64000")
		}
	case "io2":
		if iops == nil {
			return fmt.Errorf("IOPS is required for io2 volumes")
		}
		if *iops < 100 || *iops > 256000 {
			return fmt.Errorf("io2 IOPS must be between 100 and 256000")
		}
	case "gp3":
		if iops != nil && (*iops < 3000 || *iops > 16000) {
			return fmt.Errorf("gp3 IOPS must be between 3000 and 16000")
		}
	default:
		if iops != nil {
			return fmt.Errorf("IOPS is not supported for %s volumes", volumeType)
		}
	}
	return nil
}

func validateThroughput(volumeType string, throughput *int32) error {
	if throughput == nil {
		return nil
	}
	if volumeType != "gp3" {
		return fmt.Errorf("throughput is only supported for gp3 volumes")
	}
	if *throughput < 125 || *throughput > 1000 {
		return fmt.Errorf("gp3 throughput must be between 125 and 1000 MB/s")
	}
	return nil
}

// EstimateMonthlyCost returns an approximate monthly cost for the volume.
func EstimateMonthlyCost(volumeType string, sizeGB int32, iops *int32, throughput *int32) float64 {
	// Approximate per-GB-month costs (us-east-1 pricing).
	perGB := map[string]float64{
		"gp3": 0.08,
		"gp2": 0.10,
		"io1": 0.125,
		"io2": 0.125,
		"st1": 0.045,
		"sc1": 0.015,
	}

	cost := perGB[volumeType] * float64(sizeGB)

	// IOPS charges.
	if iops != nil {
		switch volumeType {
		case "io1":
			cost += float64(*iops) * 0.065
		case "io2":
			if *iops <= 32000 {
				cost += float64(*iops) * 0.065
			} else {
				cost += 32000*0.065 + float64(*iops-32000)*0.046
			}
		case "gp3":
			// gp3 includes 3000 IOPS free.
			if *iops > 3000 {
				cost += float64(*iops-3000) * 0.005
			}
		}
	}

	// Throughput charges (gp3 includes 125 MB/s free).
	if throughput != nil && volumeType == "gp3" && *throughput > 125 {
		cost += float64(*throughput-125) * 0.04
	}

	return cost
}

// FormatCost formats a monthly cost estimate as a human-readable string.
func FormatCost(cost float64) string {
	if cost < 1.0 {
		return fmt.Sprintf("~$%.2f/month", cost)
	}
	return fmt.Sprintf("~$%.0f/month", cost)
}

// DiscoveryResult holds parsed storage discovery data from an instance.
type DiscoveryResult struct {
	Filesystems []FilesystemInfo `json:"filesystems"`
	RAIDArrays  []RAIDInfo       `json:"raid_arrays"`
	LVMGroups   []LVMGroupInfo   `json:"lvm_groups"`
}

// FilesystemInfo describes a mounted filesystem.
type FilesystemInfo struct {
	Device     string `json:"device"`
	MountPoint string `json:"mount_point"`
	Filesystem string `json:"filesystem"`
	Size       string `json:"size"`
	Used       string `json:"used"`
	Available  string `json:"available"`
	UsePercent string `json:"use_percent"`
	VolumeID   string `json:"volume_id,omitempty"`
}

// RAIDInfo describes a RAID array.
type RAIDInfo struct {
	Device  string   `json:"device"`
	Level   string   `json:"level"`
	State   string   `json:"state"`
	Devices []string `json:"devices"`
}

// LVMGroupInfo describes an LVM volume group.
type LVMGroupInfo struct {
	VGName         string          `json:"vg_name"`
	VGSize         string          `json:"vg_size"`
	LogicalVolumes []LVMVolumeInfo `json:"logical_volumes"`
}

// LVMVolumeInfo describes an LVM logical volume.
type LVMVolumeInfo struct {
	LVName     string `json:"lv_name"`
	LVSize     string `json:"lv_size"`
	MountPoint string `json:"mount_point"`
}

// singleQuote wraps a string in single quotes for safe bash interpolation.
// Embedded single quotes are handled via the standard shell pattern: end quote,
// add escaped single quote, reopen quote.
func singleQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", "'\\''") + "'"
}
