package aws

import (
	"context"
	"encoding/base64"
	"fmt"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
	"github.com/aws/aws-sdk-go-v2/service/ec2/types"
)

// EC2Instance holds a simplified view of an EC2 instance suitable for
// display in the TUI.
type EC2Instance struct {
	Name                  string
	InstanceID            string
	Region                string
	AvailabilityZone      string
	IPAddress             string
	State                 string
	InstanceType          string
	ASGName               string
	LaunchTemplateID      string // from tag aws:ec2launchtemplate:id
	LaunchTemplateVersion string // from tag aws:ec2launchtemplate:version (e.g., "3")
}

// LaunchTemplateInfo holds resolved metadata for a launch template,
// used to detect version drift on EC2 instances.
type LaunchTemplateInfo struct {
	Name          string
	LatestVersion int64
	Deleted       bool // true if template ID was not found (deleted)
}

// LaunchTemplateDetail holds the full configuration of a specific launch
// template version, used for the detail overlay.
type LaunchTemplateDetail struct {
	VersionNumber         int64
	VersionDescription    string
	IsDefault             bool
	CreatedBy             string
	CreateTime            string
	ImageID               string
	InstanceType          string
	KeyName               string
	SecurityGroupIDs      []string
	IAMInstanceProfile    string
	EBSOptimized          bool
	UserDataPresent       bool
	UserData              string // base64-decoded user data content
	SubnetID              string
	NetworkInterfaces     []string // summary lines
	BlockDevices          []string // summary lines
	Monitoring            bool
	MetadataV2Required    bool
	TerminationProtection bool
}

// fetchInstancesForRegion retrieves all running EC2 instances in the given
// region using full pagination. It extracts the Name and
// aws:autoscaling:groupName tags with an early-exit optimisation once both
// are found.
func fetchInstancesForRegion(ctx context.Context, ec2Client *ec2.Client, region string) ([]EC2Instance, error) {
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()

	input := &ec2.DescribeInstancesInput{
		Filters: []types.Filter{
			{
				Name:   aws.String("instance-state-name"),
				Values: []string{"running"},
			},
		},
	}

	var instances []EC2Instance

	for {
		out, err := ec2Client.DescribeInstances(ctx, input)
		if err != nil {
			return nil, fmt.Errorf("describe instances in %s: %w", region, err)
		}

		for _, reservation := range out.Reservations {
			for _, inst := range reservation.Instances {
				instances = append(instances, parseInstance(inst, region))
			}
		}

		if out.NextToken == nil {
			break
		}
		input.NextToken = out.NextToken
	}

	return instances, nil
}

// parseInstance converts an SDK instance into the local EC2Instance type,
// extracting relevant tags with an early exit once Name, ASG, and launch
// template tags are all found.
func parseInstance(inst types.Instance, region string) EC2Instance {
	e := EC2Instance{
		Region: region,
	}

	if inst.InstanceId != nil {
		e.InstanceID = *inst.InstanceId
	}
	if inst.Placement != nil && inst.Placement.AvailabilityZone != nil {
		e.AvailabilityZone = *inst.Placement.AvailabilityZone
	}
	if inst.PrivateIpAddress != nil {
		e.IPAddress = *inst.PrivateIpAddress
	}
	if inst.State != nil {
		e.State = string(inst.State.Name)
	}
	e.InstanceType = string(inst.InstanceType)

	// Extract relevant tags with early exit once all 4 are found.
	found := 0
	for _, tag := range inst.Tags {
		if tag.Key == nil || tag.Value == nil {
			continue
		}
		switch *tag.Key {
		case "Name":
			e.Name = *tag.Value
			found++
		case "aws:autoscaling:groupName":
			e.ASGName = *tag.Value
			found++
		case "aws:ec2launchtemplate:id":
			e.LaunchTemplateID = *tag.Value
			found++
		case "aws:ec2launchtemplate:version":
			e.LaunchTemplateVersion = *tag.Value
			found++
		default:
			continue
		}
		if found >= 4 {
			break
		}
	}

	return e
}

// FetchInstances concurrently retrieves running EC2 instances across the
// provided regions using a bounded worker pool sized to runtime.NumCPU().
// Results are sorted by Name then Region. Per-region errors are collected
// and returned alongside any successfully fetched instances.
func FetchInstances(ctx context.Context, clientPool *ClientPool, regions []string) ([]EC2Instance, []error) {
	type result struct {
		instances []EC2Instance
		err       error
	}

	numWorkers := runtime.NumCPU()
	regionCh := make(chan string, len(regions))
	resultCh := make(chan result, len(regions))

	var wg sync.WaitGroup

	// Start workers.
	for range numWorkers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for region := range regionCh {
				client := clientPool.GetEC2Client(region)
				instances, err := fetchInstancesForRegion(ctx, client, region)
				resultCh <- result{instances: instances, err: err}
			}
		}()
	}

	// Enqueue regions.
	for _, r := range regions {
		regionCh <- r
	}
	close(regionCh)

	// Close results channel once all workers are done.
	go func() {
		wg.Wait()
		close(resultCh)
	}()

	// Collect results.
	var allInstances []EC2Instance
	var errs []error

	for res := range resultCh {
		if res.err != nil {
			errs = append(errs, res.err)
			continue
		}
		allInstances = append(allInstances, res.instances...)
	}

	// Sort by Name, then Region.
	sort.Slice(allInstances, func(i, j int) bool {
		if allInstances[i].Name != allInstances[j].Name {
			return allInstances[i].Name < allInstances[j].Name
		}
		return allInstances[i].Region < allInstances[j].Region
	})

	return allInstances, errs
}

// FetchLaunchTemplateVersions resolves the latest version number and name
// for the given launch template IDs in a single region.
// Template IDs not found in the response are marked as Deleted.
//
// Note: DescribeLaunchTemplates returns all matching templates in a single
// response when queried by LaunchTemplateIds — pagination (NextToken) is
// not supported with ID-based queries. Batches in chunks of 200 (API limit).
// If a batch fails with InvalidLaunchTemplateId.NotFound, falls back to
// individual lookups to identify which IDs are deleted.
func FetchLaunchTemplateVersions(
	ctx context.Context,
	ec2Client *ec2.Client,
	templateIDs []string,
) (map[string]LaunchTemplateInfo, error) {
	if len(templateIDs) == 0 {
		return nil, nil
	}

	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()

	result := make(map[string]LaunchTemplateInfo, len(templateIDs))

	// Mark all as deleted initially; found ones get overwritten.
	for _, id := range templateIDs {
		result[id] = LaunchTemplateInfo{Deleted: true}
	}

	// Batch in chunks of 200 (API limit for LaunchTemplateIds).
	const batchSize = 200
	for i := 0; i < len(templateIDs); i += batchSize {
		end := i + batchSize
		if end > len(templateIDs) {
			end = len(templateIDs)
		}
		batch := templateIDs[i:end]

		out, err := ec2Client.DescribeLaunchTemplates(ctx, &ec2.DescribeLaunchTemplatesInput{
			LaunchTemplateIds: batch,
		})
		if err != nil {
			// If a deleted template ID causes InvalidLaunchTemplateId.NotFound,
			// fall back to individual lookups for this batch.
			if isNotFoundError(err) {
				fetchIndividual(ctx, ec2Client, batch, result)
				continue
			}
			return result, fmt.Errorf("describe launch templates: %w", err)
		}

		for _, lt := range out.LaunchTemplates {
			if lt.LaunchTemplateId == nil {
				continue
			}
			info := LaunchTemplateInfo{}
			if lt.LaunchTemplateName != nil {
				info.Name = *lt.LaunchTemplateName
			}
			if lt.LatestVersionNumber != nil {
				info.LatestVersion = *lt.LatestVersionNumber
			}
			result[*lt.LaunchTemplateId] = info
		}
	}

	return result, nil
}

// isNotFoundError checks if the error is an InvalidLaunchTemplateId error
// from a deleted/nonexistent template ID.
func isNotFoundError(err error) bool {
	return strings.Contains(err.Error(), "InvalidLaunchTemplateId")
}

// fetchIndividual looks up each template ID individually, filling results
// for valid templates and leaving Deleted=true for invalid ones.
func fetchIndividual(ctx context.Context, ec2Client *ec2.Client, ids []string, result map[string]LaunchTemplateInfo) {
	for _, id := range ids {
		out, err := ec2Client.DescribeLaunchTemplates(ctx, &ec2.DescribeLaunchTemplatesInput{
			LaunchTemplateIds: []string{id},
		})
		if err != nil {
			// This specific ID is invalid/deleted — it stays Deleted=true.
			continue
		}
		for _, lt := range out.LaunchTemplates {
			if lt.LaunchTemplateId == nil {
				continue
			}
			info := LaunchTemplateInfo{}
			if lt.LaunchTemplateName != nil {
				info.Name = *lt.LaunchTemplateName
			}
			if lt.LatestVersionNumber != nil {
				info.LatestVersion = *lt.LatestVersionNumber
			}
			result[*lt.LaunchTemplateId] = info
		}
	}
}

// FetchLaunchTemplateVersionsMultiRegion fetches launch template info
// across multiple regions concurrently. Groups unique template IDs by
// region from the instance list. Returns a combined map keyed by template ID
// and any errors encountered. Per-region errors are non-fatal: affected
// templates show "?" in the UI.
func FetchLaunchTemplateVersionsMultiRegion(
	ctx context.Context,
	clientPool *ClientPool,
	instances []EC2Instance,
) (map[string]LaunchTemplateInfo, []error) {
	// Group unique template IDs by region.
	regionTemplates := make(map[string]map[string]bool)
	for _, inst := range instances {
		if inst.LaunchTemplateID == "" {
			continue
		}
		if regionTemplates[inst.Region] == nil {
			regionTemplates[inst.Region] = make(map[string]bool)
		}
		regionTemplates[inst.Region][inst.LaunchTemplateID] = true
	}

	if len(regionTemplates) == 0 {
		return nil, nil
	}

	type fetchResult struct {
		info map[string]LaunchTemplateInfo
		err  error
	}

	resultCh := make(chan fetchResult, len(regionTemplates))
	var wg sync.WaitGroup

	for region, idSet := range regionTemplates {
		ids := make([]string, 0, len(idSet))
		for id := range idSet {
			ids = append(ids, id)
		}
		wg.Add(1)
		go func(region string, ids []string) {
			defer wg.Done()
			client := clientPool.GetEC2Client(region)
			info, err := FetchLaunchTemplateVersions(ctx, client, ids)
			resultCh <- fetchResult{info: info, err: err}
		}(region, ids)
	}

	go func() {
		wg.Wait()
		close(resultCh)
	}()

	combined := make(map[string]LaunchTemplateInfo)
	var errs []error
	for res := range resultCh {
		if res.err != nil {
			errs = append(errs, res.err)
			continue // Non-fatal: UI shows "?" for unresolved
		}
		for k, v := range res.info {
			combined[k] = v
		}
	}

	return combined, errs
}

// FetchLaunchTemplateDetail fetches the full configuration of a specific
// launch template version using DescribeLaunchTemplateVersions.
func FetchLaunchTemplateDetail(
	ctx context.Context,
	ec2Client *ec2.Client,
	templateID string,
	version string,
) (*LaunchTemplateDetail, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()

	out, err := ec2Client.DescribeLaunchTemplateVersions(ctx, &ec2.DescribeLaunchTemplateVersionsInput{
		LaunchTemplateId: &templateID,
		Versions:         []string{version},
	})
	if err != nil {
		return nil, fmt.Errorf("describe launch template versions: %w", err)
	}

	if len(out.LaunchTemplateVersions) == 0 {
		return nil, fmt.Errorf("launch template version %s not found for %s", version, templateID)
	}

	ltv := out.LaunchTemplateVersions[0]
	detail := &LaunchTemplateDetail{}

	if ltv.VersionNumber != nil {
		detail.VersionNumber = *ltv.VersionNumber
	}
	if ltv.VersionDescription != nil {
		detail.VersionDescription = *ltv.VersionDescription
	}
	if ltv.DefaultVersion != nil {
		detail.IsDefault = *ltv.DefaultVersion
	}
	if ltv.CreatedBy != nil {
		detail.CreatedBy = *ltv.CreatedBy
	}
	if ltv.CreateTime != nil {
		detail.CreateTime = ltv.CreateTime.Format("2006-01-02 15:04:05 UTC")
	}

	data := ltv.LaunchTemplateData
	if data == nil {
		return detail, nil
	}

	// Core config.
	if data.ImageId != nil {
		detail.ImageID = *data.ImageId
	}
	detail.InstanceType = string(data.InstanceType)
	if data.KeyName != nil {
		detail.KeyName = *data.KeyName
	}
	detail.SecurityGroupIDs = data.SecurityGroupIds
	if data.IamInstanceProfile != nil && data.IamInstanceProfile.Arn != nil {
		detail.IAMInstanceProfile = *data.IamInstanceProfile.Arn
	} else if data.IamInstanceProfile != nil && data.IamInstanceProfile.Name != nil {
		detail.IAMInstanceProfile = *data.IamInstanceProfile.Name
	}
	if data.EbsOptimized != nil {
		detail.EBSOptimized = *data.EbsOptimized
	}
	if data.UserData != nil && *data.UserData != "" {
		detail.UserDataPresent = true
		if decoded, err := base64.StdEncoding.DecodeString(*data.UserData); err == nil {
			detail.UserData = string(decoded)
		} else {
			detail.UserData = *data.UserData // store raw if decode fails
		}
	}

	// Networking.
	for i, ni := range data.NetworkInterfaces {
		summary := fmt.Sprintf("eth%d:", i)
		if ni.SubnetId != nil {
			summary += " subnet=" + *ni.SubnetId
			if i == 0 {
				detail.SubnetID = *ni.SubnetId
			}
		}
		if ni.AssociatePublicIpAddress != nil {
			if *ni.AssociatePublicIpAddress {
				summary += " public-ip=true"
			} else {
				summary += " public-ip=false"
			}
		}
		if len(ni.Groups) > 0 {
			summary += " sg=" + strings.Join(ni.Groups, ",")
			// Also collect SGs from network interfaces if top-level is empty.
			if len(detail.SecurityGroupIDs) == 0 {
				detail.SecurityGroupIDs = ni.Groups
			}
		}
		detail.NetworkInterfaces = append(detail.NetworkInterfaces, summary)
	}

	// Storage.
	for _, bd := range data.BlockDeviceMappings {
		summary := ""
		if bd.DeviceName != nil {
			summary = *bd.DeviceName + ":"
		}
		if bd.Ebs != nil {
			summary += " " + string(bd.Ebs.VolumeType)
			if bd.Ebs.VolumeSize != nil {
				summary += fmt.Sprintf(" %dGiB", *bd.Ebs.VolumeSize)
			}
			if bd.Ebs.Iops != nil {
				summary += fmt.Sprintf(" %d IOPS", *bd.Ebs.Iops)
			}
			if bd.Ebs.Encrypted != nil && *bd.Ebs.Encrypted {
				summary += " encrypted"
			}
		}
		if bd.VirtualName != nil {
			summary += " " + *bd.VirtualName
		}
		detail.BlockDevices = append(detail.BlockDevices, summary)
	}

	// Operational.
	if data.Monitoring != nil && data.Monitoring.Enabled != nil {
		detail.Monitoring = *data.Monitoring.Enabled
	}
	if data.MetadataOptions != nil && data.MetadataOptions.HttpTokens == types.LaunchTemplateHttpTokensStateRequired {
		detail.MetadataV2Required = true
	}
	if data.DisableApiTermination != nil {
		detail.TerminationProtection = *data.DisableApiTermination
	}

	return detail, nil
}
