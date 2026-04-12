package aws

import (
	"context"
	"fmt"
	"sort"
	"sync"
	"time"

	awssdk "github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/secretsmanager"
)

// SecretEntry holds metadata for a single secret stored in AWS Secrets Manager.
type SecretEntry struct {
	Name            string
	Description     string
	LastModified    time.Time
	LastRotatedDate *time.Time
	RotationEnabled bool
	Region          string
}

// SecretValue holds the result of fetching a secret's plaintext value.
type SecretValue struct {
	Value string
	Err   error
}

// FetchSecrets concurrently lists secrets across the provided regions and
// returns a combined, sorted slice of SecretEntry values. Per-region errors
// are collected and returned alongside any successful results. Concurrency
// is bounded by the maxConcurrentConfigFetches semaphore defined in
// paramstore.go.
func FetchSecrets(ctx context.Context, clientPool *ClientPool, regions []string) ([]SecretEntry, []error) {
	type regionResult struct {
		entries []SecretEntry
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

			client := clientPool.GetSecretsManagerClient(region)

			var entries []SecretEntry
			var nextToken *string

			for {
				input := &secretsmanager.ListSecretsInput{}
				if nextToken != nil {
					input.NextToken = nextToken
				}

				out, err := client.ListSecrets(regionCtx, input)
				if err != nil {
					resultCh <- regionResult{
						err: fmt.Errorf("region %s: list secrets: %w", region, err),
					}
					return
				}

				for _, s := range out.SecretList {
					entry := SecretEntry{
						Region:          region,
						RotationEnabled: awssdk.ToBool(s.RotationEnabled),
					}

					if s.Name != nil {
						entry.Name = *s.Name
					}
					if s.Description != nil {
						entry.Description = *s.Description
					}
					if s.LastChangedDate != nil {
						entry.LastModified = *s.LastChangedDate
					}
					if s.LastRotatedDate != nil {
						t := *s.LastRotatedDate
						entry.LastRotatedDate = &t
					}

					entries = append(entries, entry)
				}

				if out.NextToken == nil {
					break
				}
				nextToken = out.NextToken
			}

			resultCh <- regionResult{entries: entries}
		}(region)
	}

	go func() {
		wg.Wait()
		close(resultCh)
	}()

	var allEntries []SecretEntry
	var errs []error

	for res := range resultCh {
		if res.err != nil {
			errs = append(errs, res.err)
			continue
		}
		allEntries = append(allEntries, res.entries...)
	}

	// Sort by Name, then Region.
	sort.Slice(allEntries, func(i, j int) bool {
		if allEntries[i].Name != allEntries[j].Name {
			return allEntries[i].Name < allEntries[j].Name
		}
		return allEntries[i].Region < allEntries[j].Region
	})

	return allEntries, errs
}

// GetSecretValue retrieves the plaintext value of a single secret by name
// in the specified region. Binary secrets are reported as non-displayable.
func GetSecretValue(ctx context.Context, clientPool *ClientPool, region, secretName string) SecretValue {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()

	client := clientPool.GetSecretsManagerClient(region)

	out, err := client.GetSecretValue(ctx, &secretsmanager.GetSecretValueInput{
		SecretId: awssdk.String(secretName),
	})
	if err != nil {
		return SecretValue{
			Err: fmt.Errorf("get secret value for %q in %s: %w", secretName, region, err),
		}
	}

	if out.SecretString != nil {
		return SecretValue{Value: *out.SecretString}
	}

	if out.SecretBinary != nil {
		return SecretValue{Value: "[binary secret — not displayable]"}
	}

	return SecretValue{Value: ""}
}
