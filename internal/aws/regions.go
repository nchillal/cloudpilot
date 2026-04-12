package aws

import (
	"context"
	"fmt"
	"sort"
	"time"

	"github.com/aws/aws-sdk-go-v2/service/ec2"
)

// ListRegions queries the EC2 API for all opt-in and opted-in regions
// and returns their names in sorted order.
func ListRegions(ctx context.Context, clientPool *ClientPool) ([]string, error) {
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()

	client := clientPool.GetEC2Client("us-east-1")

	allRegions := false
	out, err := client.DescribeRegions(ctx, &ec2.DescribeRegionsInput{
		AllRegions: &allRegions,
	})
	if err != nil {
		return nil, fmt.Errorf("describe regions: %w", err)
	}

	regions := make([]string, 0, len(out.Regions))
	for _, r := range out.Regions {
		if r.RegionName != nil {
			regions = append(regions, *r.RegionName)
		}
	}

	sort.Strings(regions)
	return regions, nil
}

