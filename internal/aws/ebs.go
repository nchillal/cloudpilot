package aws

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
	ec2types "github.com/aws/aws-sdk-go-v2/service/ec2/types"
)

// EBSVolume represents a discovered or created EBS volume.
type EBSVolume struct {
	VolumeID         string
	Size             int32
	VolumeType       string
	State            string
	AvailabilityZone string
	Encrypted        bool
	Tags             map[string]string
}

// CreateVolumeInput defines parameters for creating an EBS volume.
type CreateVolumeInput struct {
	Name             string
	Size             int32
	VolumeType       string
	IOPS             *int32
	Throughput       *int32
	AvailabilityZone string
	Encrypted        bool
	KMSKeyID         string
	SnapshotID       string
	InstanceID       string // for tagging
	Mode             string // "simple-mount", "multi-raid", "lvm-only"
	MountPoint       string // for tagging, used by cleanup
}

// CreateVolume creates an EBS volume with tags and waits for it to become available.
func CreateVolume(ctx context.Context, pool *ClientPool, region string, input CreateVolumeInput) (*EBSVolume, error) {
	client := pool.GetEC2Client(region)

	volType := ec2types.VolumeType(input.VolumeType)
	createInput := &ec2.CreateVolumeInput{
		AvailabilityZone: aws.String(input.AvailabilityZone),
		Size:             aws.Int32(input.Size),
		VolumeType:       volType,
		Encrypted:        aws.Bool(input.Encrypted),
		TagSpecifications: []ec2types.TagSpecification{
			{
				ResourceType: ec2types.ResourceTypeVolume,
				Tags:         buildVolumeTags(input),
			},
		},
	}

	if input.IOPS != nil {
		createInput.Iops = input.IOPS
	}
	if input.Throughput != nil {
		createInput.Throughput = input.Throughput
	}
	if input.KMSKeyID != "" {
		createInput.KmsKeyId = aws.String(input.KMSKeyID)
	}
	if input.SnapshotID != "" {
		createInput.SnapshotId = aws.String(input.SnapshotID)
	}

	result, err := client.CreateVolume(ctx, createInput)
	if err != nil {
		return nil, fmt.Errorf("create volume %q: %w", input.Name, err)
	}

	volumeID := aws.ToString(result.VolumeId)

	// Wait for volume to become available.
	if err := waitForVolumeState(ctx, client, volumeID, "available", 2*time.Minute); err != nil {
		return nil, fmt.Errorf("wait for volume %s: %w", volumeID, err)
	}

	return &EBSVolume{
		VolumeID:         volumeID,
		Size:             input.Size,
		VolumeType:       input.VolumeType,
		State:            "available",
		AvailabilityZone: input.AvailabilityZone,
		Encrypted:        input.Encrypted,
	}, nil
}

// AttachVolume attaches a volume to an instance and waits for in-use state.
func AttachVolume(ctx context.Context, pool *ClientPool, region string, volumeID, instanceID, device string) error {
	client := pool.GetEC2Client(region)

	_, err := client.AttachVolume(ctx, &ec2.AttachVolumeInput{
		VolumeId:   aws.String(volumeID),
		InstanceId: aws.String(instanceID),
		Device:     aws.String(device),
	})
	if err != nil {
		return fmt.Errorf("attach volume %s to %s: %w", volumeID, instanceID, err)
	}

	return waitForVolumeState(ctx, client, volumeID, "in-use", 2*time.Minute)
}

// DetachVolume detaches a volume from an instance and waits for available state.
func DetachVolume(ctx context.Context, pool *ClientPool, region string, volumeID, instanceID string) error {
	client := pool.GetEC2Client(region)

	_, err := client.DetachVolume(ctx, &ec2.DetachVolumeInput{
		VolumeId:   aws.String(volumeID),
		InstanceId: aws.String(instanceID),
	})
	if err != nil {
		return fmt.Errorf("detach volume %s: %w", volumeID, err)
	}

	return waitForVolumeState(ctx, client, volumeID, "available", 2*time.Minute)
}

// DeleteVolume deletes an EBS volume.
func DeleteVolume(ctx context.Context, pool *ClientPool, region string, volumeID string) error {
	client := pool.GetEC2Client(region)

	_, err := client.DeleteVolume(ctx, &ec2.DeleteVolumeInput{
		VolumeId: aws.String(volumeID),
	})
	if err != nil {
		return fmt.Errorf("delete volume %s: %w", volumeID, err)
	}

	return nil
}

// FindManagedVolumes finds volumes tagged with ManagedBy=cloudpilot for a given instance.
func FindManagedVolumes(ctx context.Context, pool *ClientPool, region string, instanceID string) ([]EBSVolume, error) {
	client := pool.GetEC2Client(region)

	result, err := client.DescribeVolumes(ctx, &ec2.DescribeVolumesInput{
		Filters: []ec2types.Filter{
			{Name: aws.String("tag:ManagedBy"), Values: []string{"cloudpilot"}},
			{Name: aws.String("tag:AttachedTo"), Values: []string{instanceID}},
		},
	})
	if err != nil {
		return nil, fmt.Errorf("find managed volumes for %s: %w", instanceID, err)
	}

	volumes := make([]EBSVolume, 0, len(result.Volumes))
	for _, v := range result.Volumes {
		tags := make(map[string]string)
		for _, t := range v.Tags {
			tags[aws.ToString(t.Key)] = aws.ToString(t.Value)
		}
		volumes = append(volumes, EBSVolume{
			VolumeID:         aws.ToString(v.VolumeId),
			Size:             aws.ToInt32(v.Size),
			VolumeType:       string(v.VolumeType),
			State:            string(v.State),
			AvailabilityZone: aws.ToString(v.AvailabilityZone),
			Encrypted:        aws.ToBool(v.Encrypted),
			Tags:             tags,
		})
	}

	return volumes, nil
}

// GetInstanceAZ returns the availability zone for an EC2 instance.
func GetInstanceAZ(ctx context.Context, pool *ClientPool, region string, instanceID string) (string, error) {
	client := pool.GetEC2Client(region)

	result, err := client.DescribeInstances(ctx, &ec2.DescribeInstancesInput{
		InstanceIds: []string{instanceID},
	})
	if err != nil {
		return "", fmt.Errorf("describe instance %s: %w", instanceID, err)
	}

	for _, res := range result.Reservations {
		for _, inst := range res.Instances {
			if inst.Placement != nil && inst.Placement.AvailabilityZone != nil {
				return aws.ToString(inst.Placement.AvailabilityZone), nil
			}
		}
	}

	return "", fmt.Errorf("instance %s not found or has no AZ", instanceID)
}

// GetInstanceBlockDevices returns the device names currently attached to an instance.
func GetInstanceBlockDevices(ctx context.Context, pool *ClientPool, region string, instanceID string) ([]string, error) {
	client := pool.GetEC2Client(region)

	result, err := client.DescribeInstances(ctx, &ec2.DescribeInstancesInput{
		InstanceIds: []string{instanceID},
	})
	if err != nil {
		return nil, fmt.Errorf("describe instance %s: %w", instanceID, err)
	}

	var devices []string
	for _, res := range result.Reservations {
		for _, inst := range res.Instances {
			for _, bdm := range inst.BlockDeviceMappings {
				devices = append(devices, aws.ToString(bdm.DeviceName))
			}
		}
	}

	return devices, nil
}

// NextAvailableDevice returns the next unused device name starting from /dev/xvdf.
func NextAvailableDevice(usedDevices []string) string {
	used := make(map[string]bool)
	for _, d := range usedDevices {
		used[d] = true
		// Also add the short form (xvdf) and the long form (/dev/xvdf).
		short := d
		if strings.HasPrefix(d, "/dev/") {
			short = d[5:]
		}
		used[short] = true
		used["/dev/"+short] = true
	}

	// Try /dev/xvdf through /dev/xvdz.
	for c := 'f'; c <= 'z'; c++ {
		dev := fmt.Sprintf("/dev/xvd%c", c)
		if !used[dev] {
			return dev
		}
	}

	return "/dev/xvdf" // fallback
}

// buildVolumeTags constructs the standard tag set for EBS volumes.
func buildVolumeTags(input CreateVolumeInput) []ec2types.Tag {
	tags := []ec2types.Tag{
		{Key: aws.String("Name"), Value: aws.String(input.Name)},
		{Key: aws.String("ManagedBy"), Value: aws.String("cloudpilot")},
		{Key: aws.String("AttachedTo"), Value: aws.String(input.InstanceID)},
		{Key: aws.String("Mode"), Value: aws.String(input.Mode)},
		{Key: aws.String("MountPoint"), Value: aws.String(input.MountPoint)},
		{Key: aws.String("CreatedAt"), Value: aws.String(time.Now().UTC().Format(time.RFC3339))},
	}
	return tags
}

// waitForVolumeState polls DescribeVolumes until the volume reaches the target state.
func waitForVolumeState(ctx context.Context, client *ec2.Client, volumeID, targetState string, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	delay := 1 * time.Second

	for {
		if time.Now().After(deadline) {
			return fmt.Errorf("volume %s did not reach state %q within %v", volumeID, targetState, timeout)
		}

		result, err := client.DescribeVolumes(ctx, &ec2.DescribeVolumesInput{
			VolumeIds: []string{volumeID},
		})
		if err != nil {
			return fmt.Errorf("describe volume %s: %w", volumeID, err)
		}

		if len(result.Volumes) > 0 {
			state := string(result.Volumes[0].State)
			if state == targetState {
				return nil
			}
			// For attachment, also check the attachment state.
			if targetState == "in-use" {
				for _, att := range result.Volumes[0].Attachments {
					if string(att.State) == "attached" {
						return nil
					}
				}
			}
		}

		time.Sleep(delay)
		if delay < 10*time.Second {
			delay *= 2
		}
	}
}
