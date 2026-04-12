package aws

import (
	"context"
	"fmt"
	"sort"
	"sync"
	"time"

	awssdk "github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/ssm"
)

// ParamEntry holds a simplified view of a single SSM parameter.
type ParamEntry struct {
	Name         string
	Type         string // "String", "StringList", or "SecureString"
	LastModified time.Time
	Description  string
	Region       string
}

// ParamValue holds the result of fetching a single parameter's value.
type ParamValue struct {
	Value string
	Err   error
}

// maxConcurrentConfigFetches limits the number of concurrent goroutines
// used when fetching SSM parameters or secrets across regions to avoid
// API throttling (SSM account-level limit is 10 TPS).
const maxConcurrentConfigFetches = 5

// FetchParameters concurrently fetches SSM parameters across the provided
// regions. If pathPrefixes is non-empty, only parameters under those paths
// are returned (using GetParametersByPath with Recursive: true). Otherwise
// all parameters are discovered via DescribeParameters. Results are sorted
// by Name then Region.
func FetchParameters(ctx context.Context, clientPool *ClientPool, regions []string, pathPrefixes []string) ([]ParamEntry, []error) {
	type regionResult struct {
		entries []ParamEntry
		err     error
	}

	sem := make(chan struct{}, maxConcurrentConfigFetches)
	resultCh := make(chan regionResult, len(regions))

	var wg sync.WaitGroup

	for _, region := range regions {
		wg.Add(1)
		go func(region string) {
			defer wg.Done()

			sem <- struct{}{}
			defer func() { <-sem }()

			regionCtx, cancel := context.WithTimeout(ctx, 60*time.Second)
			defer cancel()

			client := clientPool.GetSSMClient(region)

			var entries []ParamEntry
			var err error

			if len(pathPrefixes) > 0 {
				entries, err = fetchParametersByPath(regionCtx, client, region, pathPrefixes)
			} else {
				entries, err = describeAllParameters(regionCtx, client, region)
			}

			resultCh <- regionResult{entries: entries, err: err}
		}(region)
	}

	go func() {
		wg.Wait()
		close(resultCh)
	}()

	var allEntries []ParamEntry
	var errs []error

	for res := range resultCh {
		if res.err != nil {
			errs = append(errs, res.err)
		}
		allEntries = append(allEntries, res.entries...)
	}

	sort.Slice(allEntries, func(i, j int) bool {
		if allEntries[i].Name != allEntries[j].Name {
			return allEntries[i].Name < allEntries[j].Name
		}
		return allEntries[i].Region < allEntries[j].Region
	})

	return allEntries, errs
}

// fetchParametersByPath retrieves parameters under the given path prefixes
// using GetParametersByPath with pagination.
func fetchParametersByPath(ctx context.Context, client *ssm.Client, region string, pathPrefixes []string) ([]ParamEntry, error) {
	var entries []ParamEntry

	for _, prefix := range pathPrefixes {
		var nextToken *string

		for {
			out, err := client.GetParametersByPath(ctx, &ssm.GetParametersByPathInput{
				Path:      awssdk.String(prefix),
				Recursive: awssdk.Bool(true),
				NextToken: nextToken,
			})
			if err != nil {
				return entries, fmt.Errorf("get parameters by path %s in %s: %w", prefix, region, err)
			}

			for _, p := range out.Parameters {
				entry := ParamEntry{
					Region: region,
				}
				if p.Name != nil {
					entry.Name = *p.Name
				}
				entry.Type = string(p.Type)
				if p.LastModifiedDate != nil {
					entry.LastModified = *p.LastModifiedDate
				}
				entries = append(entries, entry)
			}

			if out.NextToken == nil {
				break
			}
			nextToken = out.NextToken
		}
	}

	return entries, nil
}

// describeAllParameters retrieves all parameters in a region using
// DescribeParameters with pagination.
func describeAllParameters(ctx context.Context, client *ssm.Client, region string) ([]ParamEntry, error) {
	var entries []ParamEntry
	var nextToken *string

	for {
		out, err := client.DescribeParameters(ctx, &ssm.DescribeParametersInput{
			NextToken: nextToken,
		})
		if err != nil {
			return entries, fmt.Errorf("describe parameters in %s: %w", region, err)
		}

		for _, p := range out.Parameters {
			entry := ParamEntry{
				Region: region,
			}
			if p.Name != nil {
				entry.Name = *p.Name
			}
			entry.Type = string(p.Type)
			if p.LastModifiedDate != nil {
				entry.LastModified = *p.LastModifiedDate
			}
			if p.Description != nil {
				entry.Description = *p.Description
			}
			entries = append(entries, entry)
		}

		if out.NextToken == nil {
			break
		}
		nextToken = out.NextToken
	}

	return entries, nil
}

// GetParameterValue fetches the value of a single SSM parameter. When
// decrypt is true, SecureString parameters are returned in plaintext.
func GetParameterValue(ctx context.Context, clientPool *ClientPool, region, name string, decrypt bool) ParamValue {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()

	client := clientPool.GetSSMClient(region)

	out, err := client.GetParameter(ctx, &ssm.GetParameterInput{
		Name:           awssdk.String(name),
		WithDecryption: awssdk.Bool(decrypt),
	})
	if err != nil {
		return ParamValue{Err: fmt.Errorf("get parameter %s in %s: %w", name, region, err)}
	}

	var value string
	if out.Parameter != nil && out.Parameter.Value != nil {
		value = *out.Parameter.Value
	}

	return ParamValue{Value: value}
}
