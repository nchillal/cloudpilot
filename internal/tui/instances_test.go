package tui

import (
	"testing"

	awsClient "github.pie.apple.com/nchillalemohan/cloudpilot/internal/aws"
)

func TestFormatLTVersion(t *testing.T) {
	tests := []struct {
		name         string
		inst         awsClient.EC2Instance
		templateInfo map[string]awsClient.LaunchTemplateInfo
		ltResolved   bool
		want         string
	}{
		{
			name: "no template",
			inst: awsClient.EC2Instance{},
			want: "-",
		},
		{
			name: "pending resolution",
			inst: awsClient.EC2Instance{
				LaunchTemplateID:      "lt-abc",
				LaunchTemplateVersion: "3",
			},
			ltResolved: false,
			want:       "v3 ...",
		},
		{
			name: "current version",
			inst: awsClient.EC2Instance{
				LaunchTemplateID:      "lt-abc",
				LaunchTemplateVersion: "5",
			},
			templateInfo: map[string]awsClient.LaunchTemplateInfo{
				"lt-abc": {Name: "my-template", LatestVersion: 5},
			},
			ltResolved: true,
			want:       "v5",
		},
		{
			name: "stale version",
			inst: awsClient.EC2Instance{
				LaunchTemplateID:      "lt-abc",
				LaunchTemplateVersion: "3",
			},
			templateInfo: map[string]awsClient.LaunchTemplateInfo{
				"lt-abc": {Name: "my-template", LatestVersion: 5},
			},
			ltResolved: true,
			want:       "v3/v5 !",
		},
		{
			name: "deleted template",
			inst: awsClient.EC2Instance{
				LaunchTemplateID:      "lt-abc",
				LaunchTemplateVersion: "3",
			},
			templateInfo: map[string]awsClient.LaunchTemplateInfo{
				"lt-abc": {Deleted: true},
			},
			ltResolved: true,
			want:       "v3 [DEL]",
		},
		{
			name: "unknown template (not in map)",
			inst: awsClient.EC2Instance{
				LaunchTemplateID:      "lt-abc",
				LaunchTemplateVersion: "3",
			},
			templateInfo: map[string]awsClient.LaunchTemplateInfo{},
			ltResolved:   true,
			want:         "v3 ?",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := &InstancesModel{
				templateInfo: tt.templateInfo,
				ltResolved:   tt.ltResolved,
			}
			got := m.formatLTVersion(tt.inst)
			if got != tt.want {
				t.Errorf("formatLTVersion() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestDriftCount(t *testing.T) {
	tests := []struct {
		name         string
		filtered     []awsClient.EC2Instance
		templateInfo map[string]awsClient.LaunchTemplateInfo
		ltResolved   bool
		want         int
	}{
		{
			name:       "not resolved yet",
			ltResolved: false,
			want:       0,
		},
		{
			name: "no templates",
			filtered: []awsClient.EC2Instance{
				{InstanceID: "i-1"},
			},
			ltResolved: true,
			want:       0,
		},
		{
			name: "all current",
			filtered: []awsClient.EC2Instance{
				{InstanceID: "i-1", LaunchTemplateID: "lt-a", LaunchTemplateVersion: "5"},
				{InstanceID: "i-2", LaunchTemplateID: "lt-a", LaunchTemplateVersion: "5"},
			},
			templateInfo: map[string]awsClient.LaunchTemplateInfo{
				"lt-a": {LatestVersion: 5},
			},
			ltResolved: true,
			want:       0,
		},
		{
			name: "mixed drift",
			filtered: []awsClient.EC2Instance{
				{InstanceID: "i-1", LaunchTemplateID: "lt-a", LaunchTemplateVersion: "3"},
				{InstanceID: "i-2", LaunchTemplateID: "lt-a", LaunchTemplateVersion: "5"},
				{InstanceID: "i-3", LaunchTemplateID: "lt-b", LaunchTemplateVersion: "1"},
			},
			templateInfo: map[string]awsClient.LaunchTemplateInfo{
				"lt-a": {LatestVersion: 5},
				"lt-b": {LatestVersion: 2},
			},
			ltResolved: true,
			want:       2, // i-1 (v3 vs v5) and i-3 (v1 vs v2)
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := &InstancesModel{
				filtered:     tt.filtered,
				templateInfo: tt.templateInfo,
				ltResolved:   tt.ltResolved,
			}
			got := m.driftCount()
			if got != tt.want {
				t.Errorf("driftCount() = %d, want %d", got, tt.want)
			}
		})
	}
}

func TestInstanceMatches_LaunchTemplate(t *testing.T) {
	m := &InstancesModel{
		templateInfo: map[string]awsClient.LaunchTemplateInfo{
			"lt-abc": {Name: "my-web-template"},
		},
		ltResolved: true,
	}

	inst := awsClient.EC2Instance{
		Name:                  "web-server",
		InstanceID:            "i-abc",
		LaunchTemplateID:      "lt-abc",
		LaunchTemplateVersion: "3",
	}

	if !m.instanceMatches(inst, "web-template") {
		t.Error("expected match on LaunchTemplateName from side map")
	}
	if !m.instanceMatches(inst, "web-server") {
		t.Error("expected match on instance Name")
	}
	if m.instanceMatches(inst, "nonexistent") {
		t.Error("expected no match")
	}
}

func TestIsStale(t *testing.T) {
	m := &InstancesModel{
		templateInfo: map[string]awsClient.LaunchTemplateInfo{
			"lt-a": {LatestVersion: 5},
			"lt-b": {Deleted: true},
		},
		ltResolved: true,
	}

	tests := []struct {
		name string
		inst awsClient.EC2Instance
		want bool
	}{
		{"no template", awsClient.EC2Instance{}, false},
		{"current", awsClient.EC2Instance{LaunchTemplateID: "lt-a", LaunchTemplateVersion: "5"}, false},
		{"stale", awsClient.EC2Instance{LaunchTemplateID: "lt-a", LaunchTemplateVersion: "3"}, true},
		{"deleted", awsClient.EC2Instance{LaunchTemplateID: "lt-b", LaunchTemplateVersion: "1"}, false},
		{"unknown", awsClient.EC2Instance{LaunchTemplateID: "lt-unknown", LaunchTemplateVersion: "1"}, false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := m.isStale(tt.inst); got != tt.want {
				t.Errorf("isStale() = %v, want %v", got, tt.want)
			}
		})
	}
}
