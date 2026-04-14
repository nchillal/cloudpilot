package aws

import (
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/ec2/types"
)

func TestParseInstance_LaunchTemplateTags(t *testing.T) {
	tests := []struct {
		name      string
		tags      []types.Tag
		wantLTID  string
		wantLTVer string
		wantName  string
		wantASG   string
	}{
		{
			name: "no launch template tags",
			tags: []types.Tag{
				{Key: aws.String("Name"), Value: aws.String("web-1")},
			},
			wantName:  "web-1",
			wantLTID:  "",
			wantLTVer: "",
		},
		{
			name: "with launch template tags",
			tags: []types.Tag{
				{Key: aws.String("Name"), Value: aws.String("web-1")},
				{Key: aws.String("aws:ec2launchtemplate:id"), Value: aws.String("lt-0123456789abcdef0")},
				{Key: aws.String("aws:ec2launchtemplate:version"), Value: aws.String("3")},
			},
			wantName:  "web-1",
			wantLTID:  "lt-0123456789abcdef0",
			wantLTVer: "3",
		},
		{
			name: "all four tags with early exit",
			tags: []types.Tag{
				{Key: aws.String("Name"), Value: aws.String("web-1")},
				{Key: aws.String("aws:autoscaling:groupName"), Value: aws.String("my-asg")},
				{Key: aws.String("aws:ec2launchtemplate:id"), Value: aws.String("lt-abc")},
				{Key: aws.String("aws:ec2launchtemplate:version"), Value: aws.String("7")},
				{Key: aws.String("ExtraTag"), Value: aws.String("should-not-reach")},
			},
			wantName:  "web-1",
			wantASG:   "my-asg",
			wantLTID:  "lt-abc",
			wantLTVer: "7",
		},
		{
			name: "only launch template tags, no Name or ASG",
			tags: []types.Tag{
				{Key: aws.String("aws:ec2launchtemplate:id"), Value: aws.String("lt-xyz")},
				{Key: aws.String("aws:ec2launchtemplate:version"), Value: aws.String("1")},
			},
			wantLTID:  "lt-xyz",
			wantLTVer: "1",
		},
		{
			name:      "nil tags",
			tags:      nil,
			wantLTID:  "",
			wantLTVer: "",
		},
		{
			name: "tags with nil key or value",
			tags: []types.Tag{
				{Key: nil, Value: aws.String("value")},
				{Key: aws.String("aws:ec2launchtemplate:id"), Value: nil},
				{Key: aws.String("aws:ec2launchtemplate:version"), Value: aws.String("2")},
			},
			wantLTID:  "",
			wantLTVer: "2",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			inst := types.Instance{
				InstanceId:   aws.String("i-test"),
				InstanceType: types.InstanceTypeT3Micro,
				Tags:         tt.tags,
			}
			got := parseInstance(inst, "us-east-1")

			if got.LaunchTemplateID != tt.wantLTID {
				t.Errorf("LaunchTemplateID = %q, want %q", got.LaunchTemplateID, tt.wantLTID)
			}
			if got.LaunchTemplateVersion != tt.wantLTVer {
				t.Errorf("LaunchTemplateVersion = %q, want %q", got.LaunchTemplateVersion, tt.wantLTVer)
			}
			if got.Name != tt.wantName {
				t.Errorf("Name = %q, want %q", got.Name, tt.wantName)
			}
			if got.ASGName != tt.wantASG {
				t.Errorf("ASGName = %q, want %q", got.ASGName, tt.wantASG)
			}
		})
	}
}
