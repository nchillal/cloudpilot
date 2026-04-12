package aws

import (
	"context"
	"fmt"
	"runtime"
	"sort"
	"sync"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
	"github.com/aws/aws-sdk-go-v2/service/ec2/types"
)

// EC2Instance holds a simplified view of an EC2 instance suitable for
// display in the TUI.
type EC2Instance struct {
	Name             string
	InstanceID       string
	Region           string
	AvailabilityZone string
	IPAddress        string
	State            string
	InstanceType     string
	ASGName          string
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
// extracting relevant tags with an early exit once both Name and ASG are
// found.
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

	// Extract Name and ASG tags with early exit.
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
		}
		if found >= 2 {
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
