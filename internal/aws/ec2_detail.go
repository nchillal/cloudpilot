package aws

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/service/ec2"
	"github.com/aws/aws-sdk-go-v2/service/ec2/types"
)

// InstanceVolume represents an EBS volume attached to an instance.
type InstanceVolume struct {
	VolumeID            string
	DeviceName          string
	Size                int32
	VolumeType          string
	IOPS                int32
	Throughput          int32
	Encrypted           bool
	State               string
	AttachState         string
	DeleteOnTermination bool
	MountPoint          string
	FsUsage             string
}

// MountInfo represents a single mounted filesystem reported by lsblk.
type MountInfo struct {
	DeviceName string
	MountPoint string
	FsType     string
	Size       string
	UsedPct    string
	Serial     string // NVMe volume ID (e.g., "vol0abc123") — empty on non-NVMe
}

type lsblkOutput struct {
	BlockDevices []lsblkDevice `json:"blockdevices"`
}

type lsblkDevice struct {
	Name       string        `json:"name"`
	MountPoint *string       `json:"mountpoint"`
	FsType     *string       `json:"fstype"`
	Size       string        `json:"size"`
	UsedPct    *string       `json:"fsuse%"`
	Serial     *string       `json:"serial"`
	Children   []lsblkDevice `json:"children"`
}

// InstanceNetworkInterface represents a network interface attached to an instance.
type InstanceNetworkInterface struct {
	InterfaceID    string
	Description    string
	SubnetID       string
	VPCID          string
	PrivateIP      string
	PublicIP       string
	MACAddress     string
	Status         string
	SecurityGroups []string
}

// InstanceDetailInfo holds the complete detail info for an EC2 instance.
type InstanceDetailInfo struct {
	Volumes           []InstanceVolume
	NetworkInterfaces []InstanceNetworkInterface
	MountInfoError    string
}

// FetchInstanceDetail retrieves EBS volumes and network interfaces attached
// to the given EC2 instance by calling DescribeInstances to get attachment
// info, then DescribeVolumes for volume details.
func FetchInstanceDetail(ctx context.Context, ec2Client *ec2.Client, instanceID string) (*InstanceDetailInfo, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()

	instOut, err := ec2Client.DescribeInstances(ctx, &ec2.DescribeInstancesInput{
		InstanceIds: []string{instanceID},
	})
	if err != nil {
		return nil, fmt.Errorf("describe instance %s: %w", instanceID, err)
	}

	var inst *types.Instance
	for i, reservation := range instOut.Reservations {
		for j := range reservation.Instances {
			if reservation.Instances[j].InstanceId != nil && *reservation.Instances[j].InstanceId == instanceID {
				inst = &instOut.Reservations[i].Instances[j]
				break
			}
		}
		if inst != nil {
			break
		}
	}

	if inst == nil {
		return nil, fmt.Errorf("instance %s not found", instanceID)
	}

	detail := &InstanceDetailInfo{
		Volumes:           []InstanceVolume{},
		NetworkInterfaces: []InstanceNetworkInterface{},
	}

	// Build device-name lookup keyed by volume ID, plus DeleteOnTermination.
	type attachInfo struct {
		deviceName          string
		deleteOnTermination bool
	}
	attachByVolume := make(map[string]attachInfo)
	volumeIDs := make([]string, 0, len(inst.BlockDeviceMappings))
	for _, bdm := range inst.BlockDeviceMappings {
		if bdm.Ebs == nil || bdm.Ebs.VolumeId == nil {
			continue
		}
		info := attachInfo{}
		if bdm.DeviceName != nil {
			info.deviceName = *bdm.DeviceName
		}
		if bdm.Ebs.DeleteOnTermination != nil {
			info.deleteOnTermination = *bdm.Ebs.DeleteOnTermination
		}
		attachByVolume[*bdm.Ebs.VolumeId] = info
		volumeIDs = append(volumeIDs, *bdm.Ebs.VolumeId)
	}

	if len(volumeIDs) > 0 {
		volOut, err := ec2Client.DescribeVolumes(ctx, &ec2.DescribeVolumesInput{
			VolumeIds: volumeIDs,
		})
		if err != nil {
			return nil, fmt.Errorf("describe volumes for %s: %w", instanceID, err)
		}

		for _, v := range volOut.Volumes {
			iv := InstanceVolume{
				VolumeType: string(v.VolumeType),
				State:      string(v.State),
			}
			if v.VolumeId != nil {
				iv.VolumeID = *v.VolumeId
				if info, ok := attachByVolume[*v.VolumeId]; ok {
					iv.DeviceName = info.deviceName
					iv.DeleteOnTermination = info.deleteOnTermination
				}
			}
			if v.Size != nil {
				iv.Size = *v.Size
			}
			if v.Iops != nil {
				iv.IOPS = *v.Iops
			}
			if v.Throughput != nil {
				iv.Throughput = *v.Throughput
			}
			if v.Encrypted != nil {
				iv.Encrypted = *v.Encrypted
			}
			// Match the attachment for this instance to derive AttachState.
			for _, att := range v.Attachments {
				if att.InstanceId != nil && *att.InstanceId == instanceID {
					iv.AttachState = string(att.State)
					break
				}
			}
			detail.Volumes = append(detail.Volumes, iv)
		}
	}

	for _, ni := range inst.NetworkInterfaces {
		ifc := InstanceNetworkInterface{
			SecurityGroups: []string{},
		}
		if ni.NetworkInterfaceId != nil {
			ifc.InterfaceID = *ni.NetworkInterfaceId
		}
		if ni.Description != nil {
			ifc.Description = *ni.Description
		}
		if ni.SubnetId != nil {
			ifc.SubnetID = *ni.SubnetId
		}
		if ni.VpcId != nil {
			ifc.VPCID = *ni.VpcId
		}
		if ni.PrivateIpAddress != nil {
			ifc.PrivateIP = *ni.PrivateIpAddress
		}
		if ni.Association != nil && ni.Association.PublicIp != nil {
			ifc.PublicIP = *ni.Association.PublicIp
		}
		if ni.MacAddress != nil {
			ifc.MACAddress = *ni.MacAddress
		}
		ifc.Status = string(ni.Status)
		for _, g := range ni.Groups {
			id := ""
			name := ""
			if g.GroupId != nil {
				id = *g.GroupId
			}
			if g.GroupName != nil {
				name = *g.GroupName
			}
			ifc.SecurityGroups = append(ifc.SecurityGroups, fmt.Sprintf("%s (%s)", id, name))
		}
		detail.NetworkInterfaces = append(detail.NetworkInterfaces, ifc)
	}

	return detail, nil
}

// FetchMountInfo runs lsblk via SSM on the instance and returns the parsed
// list of mounted filesystems. Returns an empty list when no mounts are found.
func FetchMountInfo(ctx context.Context, pool *ClientPool, region, instanceID string) ([]MountInfo, error) {
	const script = "lsblk -o NAME,MOUNTPOINT,FSTYPE,SIZE,FSUSE%,SERIAL --json"

	commandID, err := StartSSMCommand(ctx, pool, region, instanceID, script, 15)
	if err != nil {
		return nil, err
	}

	deadline := time.Now().Add(15 * time.Second)
	var result *SSMCommandResult
	for time.Now().Before(deadline) {
		result, err = PollSSMCommand(ctx, pool, region, commandID, instanceID)
		if err != nil {
			return nil, err
		}

		switch result.Status {
		case "Success":
			return parseLsblkOutput(result.Stdout)
		case "Failed", "TimedOut", "Cancelled":
			return nil, fmt.Errorf("SSM lsblk failed (status: %s): %s", result.Status, result.Stderr)
		}

		time.Sleep(1 * time.Second)
	}

	return nil, fmt.Errorf("SSM lsblk timed out for %s", instanceID)
}

func parseLsblkOutput(stdout string) ([]MountInfo, error) {
	var parsed lsblkOutput
	if err := json.Unmarshal([]byte(stdout), &parsed); err != nil {
		return nil, fmt.Errorf("parse lsblk JSON: %w", err)
	}

	mounts := []MountInfo{}
	for _, dev := range parsed.BlockDevices {
		flattenLsblk(dev, "", &mounts)
	}
	return mounts, nil
}

func flattenLsblk(dev lsblkDevice, serial string, out *[]MountInfo) {
	// NVMe serial propagates from parent device to child partitions.
	if dev.Serial != nil && *dev.Serial != "" {
		serial = *dev.Serial
	}
	if dev.MountPoint != nil && *dev.MountPoint != "" {
		device := dev.Name
		if !strings.HasPrefix(device, "/dev/") {
			device = "/dev/" + device
		}
		mi := MountInfo{
			DeviceName: device,
			MountPoint: *dev.MountPoint,
			Size:       dev.Size,
			Serial:     serial,
		}
		if dev.FsType != nil {
			mi.FsType = *dev.FsType
		}
		if dev.UsedPct != nil {
			mi.UsedPct = *dev.UsedPct
		}
		*out = append(*out, mi)
	}
	for _, child := range dev.Children {
		flattenLsblk(child, serial, out)
	}
}
