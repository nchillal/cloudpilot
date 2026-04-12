package aws

import (
	"context"
	"fmt"
	"sort"
	"sync"
	"time"

	awssdk "github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
	"github.com/aws/aws-sdk-go-v2/service/ec2/types"
)

// RegionVPCInfo pairs a region with the VPC IDs discovered in it.
type RegionVPCInfo struct {
	Region string
	VPCIds []string
}

// SubnetInfo holds a simplified view of a single subnet.
type SubnetInfo struct {
	Name             string
	SubnetID         string
	CIDR             string
	AvailabilityZone string
	AvailableIPs     int32
	DefaultForAZ     bool
}

// VPCSubnetInfo groups subnets under a single VPC. If the subnet fetch
// failed, Error is populated instead.
type VPCSubnetInfo struct {
	VPCId   string
	Subnets []SubnetInfo
	Error   error
}

// RegionSubnetInfo groups VPC subnet information under a region.
// If the VPC discovery itself failed for this region, Error is populated.
type RegionSubnetInfo struct {
	Region   string
	VPCInfos []VPCSubnetInfo
	Error    error
}

// GetVPCsInRegion returns all VPC IDs in the region accessible by the
// given client.
func GetVPCsInRegion(ctx context.Context, client *ec2.Client) ([]string, error) {
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()

	out, err := client.DescribeVpcs(ctx, &ec2.DescribeVpcsInput{})
	if err != nil {
		return nil, fmt.Errorf("describe vpcs: %w", err)
	}

	vpcIDs := make([]string, 0, len(out.Vpcs))
	for _, vpc := range out.Vpcs {
		if vpc.VpcId != nil {
			vpcIDs = append(vpcIDs, *vpc.VpcId)
		}
	}

	sort.Strings(vpcIDs)
	return vpcIDs, nil
}

// GetSubnetsForVPC fetches all subnets belonging to the specified VPC and
// extracts the Name tag from each.
func GetSubnetsForVPC(ctx context.Context, client *ec2.Client, vpcID string) ([]SubnetInfo, error) {
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()

	out, err := client.DescribeSubnets(ctx, &ec2.DescribeSubnetsInput{
		Filters: []types.Filter{
			{
				Name:   awssdk.String("vpc-id"),
				Values: []string{vpcID},
			},
		},
	})
	if err != nil {
		return nil, fmt.Errorf("describe subnets for vpc %s: %w", vpcID, err)
	}

	subnets := make([]SubnetInfo, 0, len(out.Subnets))
	for _, s := range out.Subnets {
		si := SubnetInfo{}

		if s.SubnetId != nil {
			si.SubnetID = *s.SubnetId
		}
		if s.CidrBlock != nil {
			si.CIDR = *s.CidrBlock
		}
		if s.AvailabilityZone != nil {
			si.AvailabilityZone = *s.AvailabilityZone
		}
		if s.AvailableIpAddressCount != nil {
			si.AvailableIPs = *s.AvailableIpAddressCount
		}
		if s.DefaultForAz != nil {
			si.DefaultForAZ = *s.DefaultForAz
		}

		// Extract the Name tag.
		for _, tag := range s.Tags {
			if tag.Key != nil && *tag.Key == "Name" && tag.Value != nil {
				si.Name = *tag.Value
				break
			}
		}

		subnets = append(subnets, si)
	}

	// Sort subnets by Name, then SubnetID.
	sort.Slice(subnets, func(i, j int) bool {
		if subnets[i].Name != subnets[j].Name {
			return subnets[i].Name < subnets[j].Name
		}
		return subnets[i].SubnetID < subnets[j].SubnetID
	})

	return subnets, nil
}

// maxConcurrentSubnetFetches limits the number of concurrent goroutines
// used when fetching subnets across regions and VPCs to avoid API
// throttling.
const maxConcurrentSubnetFetches = 10

// FetchSubnets concurrently discovers VPCs across the provided regions and
// fetches subnets for each VPC. A semaphore limits concurrency to avoid
// AWS API throttling. Results are sorted by region name.
func FetchSubnets(ctx context.Context, clientPool *ClientPool, regions []string) ([]RegionSubnetInfo, error) {
	type regionResult struct {
		info RegionSubnetInfo
	}

	sem := make(chan struct{}, maxConcurrentSubnetFetches)
	resultCh := make(chan regionResult, len(regions))

	var wg sync.WaitGroup

	for _, region := range regions {
		wg.Add(1)
		go func(region string) {
			defer wg.Done()

			// Acquire semaphore slot for VPC discovery.
			sem <- struct{}{}
			client := clientPool.GetEC2Client(region)
			vpcIDs, err := GetVPCsInRegion(ctx, client)
			<-sem

			if err != nil {
				// Include the region with its error so the UI can display it.
				resultCh <- regionResult{
					info: RegionSubnetInfo{
						Region: region,
						Error:  fmt.Errorf("region %s: %w", region, err),
					},
				}
				return
			}

			// Fetch subnets for each VPC concurrently, still
			// respecting the global semaphore.
			vpcInfos := make([]VPCSubnetInfo, len(vpcIDs))
			var vpcWg sync.WaitGroup

			for i, vpcID := range vpcIDs {
				vpcWg.Add(1)
				go func(idx int, vid string) {
					defer vpcWg.Done()

					sem <- struct{}{}
					subnets, subErr := GetSubnetsForVPC(ctx, client, vid)
					<-sem

					vpcInfos[idx] = VPCSubnetInfo{
						VPCId:   vid,
						Subnets: subnets,
						Error:   subErr,
					}
				}(i, vpcID)
			}

			vpcWg.Wait()

			resultCh <- regionResult{
				info: RegionSubnetInfo{
					Region:   region,
					VPCInfos: vpcInfos,
				},
			}
		}(region)
	}

	go func() {
		wg.Wait()
		close(resultCh)
	}()

	var results []RegionSubnetInfo

	for res := range resultCh {
		results = append(results, res.info)
	}

	// Sort by region name.
	sort.Slice(results, func(i, j int) bool {
		return results[i].Region < results[j].Region
	})

	return results, nil
}
