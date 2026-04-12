// Package config provides YAML configuration loading for cloudpilot.
// Configuration is optional; missing files or fields gracefully fall back to defaults.
package config

import (
	"os"
	"path/filepath"

	"gopkg.in/yaml.v3"
)

// ParamStoreConfig holds settings for the Parameter Store viewer.
type ParamStoreConfig struct {
	PathPrefixes         []string `yaml:"path_prefixes"`          // only show params under these paths
	EnableSecretsManager *bool    `yaml:"enable_secrets_manager"` // backward compat: hides Secrets Manager menu if false
}

// SecretsManagerEnabled returns whether Secrets Manager menu item is visible.
// Kept for backward compatibility — users with enable_secrets_manager: false
// will not see the Secrets Manager menu item.
func (p ParamStoreConfig) SecretsManagerEnabled() bool {
	if p.EnableSecretsManager == nil {
		return true
	}
	return *p.EnableSecretsManager
}

// SecretsManagerConfig holds settings for the Secrets Manager viewer.
type SecretsManagerConfig struct{}


// EBSStorageConfig holds settings for the EBS Storage Manager.
type EBSStorageConfig struct {
	DefaultVolumeType string `yaml:"default_volume_type"` // default "gp3"
	DefaultFilesystem string `yaml:"default_filesystem"`  // default "xfs"
	DefaultEncryption *bool  `yaml:"default_encryption"`  // default true
	DefaultKMSKeyID   string `yaml:"default_kms_key_id"`  // default ""
	SSMTimeoutMinutes int    `yaml:"ssm_timeout_minutes"` // default 10
	VerifyAfterSetup  *bool  `yaml:"verify_after_setup"`  // default true
}

// KMSConfig holds settings for the KMS Key Viewer.
type KMSConfig struct {
	ShowAWSManagedKeys *bool `yaml:"show_aws_managed_keys"` // default false
}

// ShowAWSManaged returns whether AWS-managed keys are shown in the key list.
func (k KMSConfig) ShowAWSManaged() bool {
	if k.ShowAWSManagedKeys == nil {
		return false
	}
	return *k.ShowAWSManagedKeys
}

// EncryptionEnabled returns whether EBS encryption is enabled by default.
func (e EBSStorageConfig) EncryptionEnabled() bool {
	if e.DefaultEncryption == nil {
		return true
	}
	return *e.DefaultEncryption
}

// VerifyEnabled returns whether post-setup verification is enabled.
func (e EBSStorageConfig) VerifyEnabled() bool {
	if e.VerifyAfterSetup == nil {
		return true
	}
	return *e.VerifyAfterSetup
}

// Config holds the user-level configuration for cloudpilot.
type Config struct {
	SSHMethod        string           `yaml:"ssh_method"`        // "ssm" or "ssh", default "ssm"
	SSHUser          string           `yaml:"ssh_user"`          // default "ec2-user"
	PreferredRegions []string         `yaml:"preferred_regions"` // shown first in region list
	MaxPanesWarning  int              `yaml:"max_panes_warning"` // default 10
	MaxPanes         int              `yaml:"max_panes"`         // hard cap, default 12
	DefaultProfile   string           `yaml:"default_profile"`   // pre-select this profile
	DefaultRegion    string           `yaml:"default_region"`    // pre-select this region
	ParamStore       ParamStoreConfig       `yaml:"paramstore"`        // parameter store settings
	SecretsManager   SecretsManagerConfig   `yaml:"secretsmanager"`    // secrets manager settings
	EBSStorage       EBSStorageConfig       `yaml:"ebs_storage"`       // EBS storage manager settings
	KMS              KMSConfig              `yaml:"kms"`               // KMS key viewer settings
}

// DefaultConfig returns a Config populated with all default values.
func DefaultConfig() *Config {
	return &Config{
		SSHMethod:       "ssm",
		SSHUser:         "ec2-user",
		MaxPanesWarning: 10,
		MaxPanes:        12,
		EBSStorage: EBSStorageConfig{
			DefaultVolumeType: "gp3",
			DefaultFilesystem: "xfs",
			SSMTimeoutMinutes: 10,
		},
	}
}

// Load reads ~/.cloudpilot/config.yaml and returns the merged configuration.
// If the file does not exist or cannot be read, defaults are returned silently.
func Load() *Config {
	cfg := DefaultConfig()

	home, err := os.UserHomeDir()
	if err != nil {
		return cfg
	}

	data, err := os.ReadFile(filepath.Join(home, ".cloudpilot", "config.yaml"))
	if err != nil {
		return cfg
	}

	// Unmarshal into a separate struct so we can detect which fields were
	// explicitly set in the file vs which should keep their defaults.
	var fileCfg Config
	if err := yaml.Unmarshal(data, &fileCfg); err != nil {
		return cfg
	}

	// Overlay file values onto defaults only when they carry a non-zero value.
	if fileCfg.SSHMethod != "" {
		cfg.SSHMethod = fileCfg.SSHMethod
	}
	if fileCfg.SSHUser != "" {
		cfg.SSHUser = fileCfg.SSHUser
	}
	if len(fileCfg.PreferredRegions) > 0 {
		cfg.PreferredRegions = fileCfg.PreferredRegions
	}
	if fileCfg.MaxPanesWarning > 0 {
		cfg.MaxPanesWarning = fileCfg.MaxPanesWarning
	}
	if fileCfg.MaxPanes > 0 {
		cfg.MaxPanes = fileCfg.MaxPanes
	}
	if fileCfg.DefaultProfile != "" {
		cfg.DefaultProfile = fileCfg.DefaultProfile
	}
	if fileCfg.DefaultRegion != "" {
		cfg.DefaultRegion = fileCfg.DefaultRegion
	}
	if len(fileCfg.ParamStore.PathPrefixes) > 0 {
		cfg.ParamStore.PathPrefixes = fileCfg.ParamStore.PathPrefixes
	}
	if fileCfg.ParamStore.EnableSecretsManager != nil {
		cfg.ParamStore.EnableSecretsManager = fileCfg.ParamStore.EnableSecretsManager
	}

	// EBS Storage overlay.
	if fileCfg.EBSStorage.DefaultVolumeType != "" {
		cfg.EBSStorage.DefaultVolumeType = fileCfg.EBSStorage.DefaultVolumeType
	}
	if fileCfg.EBSStorage.DefaultFilesystem != "" {
		cfg.EBSStorage.DefaultFilesystem = fileCfg.EBSStorage.DefaultFilesystem
	}
	if fileCfg.EBSStorage.DefaultEncryption != nil {
		cfg.EBSStorage.DefaultEncryption = fileCfg.EBSStorage.DefaultEncryption
	}
	if fileCfg.EBSStorage.DefaultKMSKeyID != "" {
		cfg.EBSStorage.DefaultKMSKeyID = fileCfg.EBSStorage.DefaultKMSKeyID
	}
	if fileCfg.EBSStorage.SSMTimeoutMinutes > 0 {
		cfg.EBSStorage.SSMTimeoutMinutes = fileCfg.EBSStorage.SSMTimeoutMinutes
	}
	if fileCfg.EBSStorage.VerifyAfterSetup != nil {
		cfg.EBSStorage.VerifyAfterSetup = fileCfg.EBSStorage.VerifyAfterSetup
	}

	// KMS overlay.
	if fileCfg.KMS.ShowAWSManagedKeys != nil {
		cfg.KMS.ShowAWSManagedKeys = fileCfg.KMS.ShowAWSManagedKeys
	}

	return cfg
}
