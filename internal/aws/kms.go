package aws

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	awssdk "github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/kms"
	kmstypes "github.com/aws/aws-sdk-go-v2/service/kms/types"
)

// KMSKeyEntry holds a simplified view of a single KMS key for list display.
type KMSKeyEntry struct {
	KeyID        string
	ARN          string
	Alias        string
	KeyState     string
	KeySpec      string
	KeyUsage     string
	Origin       string
	CreationDate time.Time
	Description  string
	Region       string
	KeyManager   string
}

// KMSKeyDetail holds the full detail of a single KMS key.
type KMSKeyDetail struct {
	KeyID            string
	ARN              string
	KeyState         string
	KeySpec          string
	KeyUsage         string
	Origin           string
	CreationDate     time.Time
	Description      string
	KeyManager       string
	Region           string
	RotationEnabled  bool
	NextRotationDate *time.Time
	Policy           string
	Aliases          []string
	Grants           []KMSGrantSummary
	Tags             map[string]string
}

// KMSGrantSummary holds a simplified view of a single KMS grant.
type KMSGrantSummary struct {
	GrantID          string
	GranteePrincipal string
	Operations       []string
}

// FetchKMSKeys concurrently fetches KMS keys across the provided regions.
// When showAWSManaged is false, keys whose KeyManager is "AWS" are excluded.
// Results are sorted by Alias (empty aliases last), then KeyID, then Region.
func FetchKMSKeys(ctx context.Context, pool *ClientPool, regions []string, showAWSManaged bool) ([]KMSKeyEntry, []error) {
	type regionResult struct {
		entries []KMSKeyEntry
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

			client := pool.GetKMSClient(region)

			entries, err := fetchKMSKeysForRegion(regionCtx, client, region, showAWSManaged)
			resultCh <- regionResult{entries: entries, err: err}
		}(region)
	}

	go func() {
		wg.Wait()
		close(resultCh)
	}()

	var allEntries []KMSKeyEntry
	var errs []error

	for res := range resultCh {
		if res.err != nil {
			errs = append(errs, res.err)
			continue
		}
		allEntries = append(allEntries, res.entries...)
	}

	// Sort by Alias (empty last), then KeyID, then Region.
	sort.Slice(allEntries, func(i, j int) bool {
		ai, aj := allEntries[i].Alias, allEntries[j].Alias
		if ai != aj {
			if ai == "" {
				return false
			}
			if aj == "" {
				return true
			}
			return ai < aj
		}
		if allEntries[i].KeyID != allEntries[j].KeyID {
			return allEntries[i].KeyID < allEntries[j].KeyID
		}
		return allEntries[i].Region < allEntries[j].Region
	})

	return allEntries, errs
}

// fetchKMSKeysForRegion lists all keys in a region, fetches aliases, and
// describes each key concurrently to build the full KMSKeyEntry slice.
func fetchKMSKeysForRegion(ctx context.Context, client *kms.Client, region string, showAWSManaged bool) ([]KMSKeyEntry, error) {
	// Step 1: List all key IDs with pagination (Truncated + NextMarker).
	var keyIDs []string
	var marker *string

	for {
		out, err := client.ListKeys(ctx, &kms.ListKeysInput{
			Marker: marker,
		})
		if err != nil {
			return nil, fmt.Errorf("region %s: list keys: %w", region, err)
		}

		for _, k := range out.Keys {
			if k.KeyId != nil {
				keyIDs = append(keyIDs, *k.KeyId)
			}
		}

		if !out.Truncated {
			break
		}
		marker = out.NextMarker
	}

	// Step 2: Build alias map (keyID -> first alias display name).
	aliasMap := make(map[string]string)
	var aliasMarker *string

	for {
		out, err := client.ListAliases(ctx, &kms.ListAliasesInput{
			Marker: aliasMarker,
		})
		if err != nil {
			return nil, fmt.Errorf("region %s: list aliases: %w", region, err)
		}

		for _, a := range out.Aliases {
			if a.TargetKeyId == nil || a.AliasName == nil {
				continue
			}
			keyID := *a.TargetKeyId
			aliasName := *a.AliasName

			// Keep the first alias found per key.
			if _, exists := aliasMap[keyID]; !exists {
				aliasMap[keyID] = strings.TrimPrefix(aliasName, "alias/")
			}
		}

		if !out.Truncated {
			break
		}
		aliasMarker = out.NextMarker
	}

	// Step 3: DescribeKey for each key concurrently (inner semaphore of 20).
	type describeResult struct {
		entry KMSKeyEntry
		err   error
	}

	innerSem := make(chan struct{}, 20)
	describeCh := make(chan describeResult, len(keyIDs))

	var descWg sync.WaitGroup

	for _, keyID := range keyIDs {
		descWg.Add(1)
		go func(keyID string) {
			defer descWg.Done()

			innerSem <- struct{}{}
			defer func() { <-innerSem }()

			out, err := client.DescribeKey(ctx, &kms.DescribeKeyInput{
				KeyId: awssdk.String(keyID),
			})
			if err != nil {
				describeCh <- describeResult{err: fmt.Errorf("region %s: describe key %s: %w", region, keyID, err)}
				return
			}

			if out.KeyMetadata == nil {
				return
			}

			meta := out.KeyMetadata
			entry := KMSKeyEntry{
				Region:     region,
				KeyState:   string(meta.KeyState),
				KeySpec:    string(meta.KeySpec),
				KeyUsage:   string(meta.KeyUsage),
				Origin:     string(meta.Origin),
				KeyManager: string(meta.KeyManager),
			}

			if meta.KeyId != nil {
				entry.KeyID = *meta.KeyId
			}
			if meta.Arn != nil {
				entry.ARN = *meta.Arn
			}
			if meta.Description != nil {
				entry.Description = *meta.Description
			}
			if meta.CreationDate != nil {
				entry.CreationDate = *meta.CreationDate
			}

			entry.Alias = aliasMap[entry.KeyID]

			describeCh <- describeResult{entry: entry}
		}(keyID)
	}

	descWg.Wait()
	close(describeCh)

	var entries []KMSKeyEntry
	for res := range describeCh {
		if res.err != nil {
			// Log per-key errors but continue collecting results.
			continue
		}
		if !showAWSManaged && res.entry.KeyManager == string(kmstypes.KeyManagerTypeAws) {
			continue
		}
		entries = append(entries, res.entry)
	}

	return entries, nil
}

// FetchKMSKeyDetail retrieves the full detail of a single KMS key, including
// rotation status, key policy, aliases, grants, and tags. Each sub-call is
// independently error-handled so partial results are returned when possible.
func FetchKMSKeyDetail(ctx context.Context, pool *ClientPool, region, keyID string) (*KMSKeyDetail, error) {
	client := pool.GetKMSClient(region)

	// DescribeKey — required, fail if this errors.
	descOut, err := client.DescribeKey(ctx, &kms.DescribeKeyInput{
		KeyId: awssdk.String(keyID),
	})
	if err != nil {
		return nil, fmt.Errorf("describe key %s in %s: %w", keyID, region, err)
	}

	if descOut.KeyMetadata == nil {
		return nil, fmt.Errorf("describe key %s in %s: no metadata returned", keyID, region)
	}

	meta := descOut.KeyMetadata
	detail := &KMSKeyDetail{
		Region:   region,
		KeyState: string(meta.KeyState),
		KeySpec:  string(meta.KeySpec),
		KeyUsage: string(meta.KeyUsage),
		Origin:   string(meta.Origin),
	}

	if meta.KeyId != nil {
		detail.KeyID = *meta.KeyId
	}
	if meta.Arn != nil {
		detail.ARN = *meta.Arn
	}
	if meta.Description != nil {
		detail.Description = *meta.Description
	}
	if meta.CreationDate != nil {
		detail.CreationDate = *meta.CreationDate
	}
	detail.KeyManager = string(meta.KeyManager)

	// GetKeyRotationStatus — gracefully handle UnsupportedOperationException
	// for asymmetric or external-origin keys.
	rotOut, err := client.GetKeyRotationStatus(ctx, &kms.GetKeyRotationStatusInput{
		KeyId: awssdk.String(keyID),
	})
	if err != nil {
		// Asymmetric and external keys do not support rotation queries.
		detail.RotationEnabled = false
	} else {
		detail.RotationEnabled = rotOut.KeyRotationEnabled
		if rotOut.NextRotationDate != nil {
			t := *rotOut.NextRotationDate
			detail.NextRotationDate = &t
		}
	}

	// GetKeyPolicy — PolicyName "default" is required.
	policyOut, err := client.GetKeyPolicy(ctx, &kms.GetKeyPolicyInput{
		KeyId:      awssdk.String(keyID),
		PolicyName: awssdk.String("default"),
	})
	if err == nil && policyOut.Policy != nil {
		detail.Policy = prettyPrintJSON(*policyOut.Policy)
	}

	// ListAliases — filtered by KeyId.
	var aliasMarker *string
	for {
		aliasOut, err := client.ListAliases(ctx, &kms.ListAliasesInput{
			KeyId:  awssdk.String(keyID),
			Marker: aliasMarker,
		})
		if err != nil {
			break
		}

		for _, a := range aliasOut.Aliases {
			if a.AliasName != nil {
				detail.Aliases = append(detail.Aliases, strings.TrimPrefix(*a.AliasName, "alias/"))
			}
		}

		if !aliasOut.Truncated {
			break
		}
		aliasMarker = aliasOut.NextMarker
	}

	// ListGrants — paginated, first 100 only.
	var grantMarker *string
	grantsCollected := 0
	for {
		grantOut, err := client.ListGrants(ctx, &kms.ListGrantsInput{
			KeyId:  awssdk.String(keyID),
			Marker: grantMarker,
		})
		if err != nil {
			break
		}

		for _, g := range grantOut.Grants {
			if grantsCollected >= 100 {
				break
			}

			grant := KMSGrantSummary{}
			if g.GrantId != nil {
				grant.GrantID = *g.GrantId
			}
			if g.GranteePrincipal != nil {
				grant.GranteePrincipal = *g.GranteePrincipal
			}
			for _, op := range g.Operations {
				grant.Operations = append(grant.Operations, string(op))
			}
			detail.Grants = append(detail.Grants, grant)
			grantsCollected++
		}

		if grantsCollected >= 100 || !grantOut.Truncated {
			break
		}
		grantMarker = grantOut.NextMarker
	}

	// ListResourceTags — paginated.
	detail.Tags = make(map[string]string)
	var tagMarker *string
	for {
		tagOut, err := client.ListResourceTags(ctx, &kms.ListResourceTagsInput{
			KeyId:  awssdk.String(keyID),
			Marker: tagMarker,
		})
		if err != nil {
			break
		}

		for _, t := range tagOut.Tags {
			if t.TagKey != nil {
				val := ""
				if t.TagValue != nil {
					val = *t.TagValue
				}
				detail.Tags[*t.TagKey] = val
			}
		}

		if !tagOut.Truncated {
			break
		}
		tagMarker = tagOut.NextMarker
	}

	return detail, nil
}

// prettyPrintJSON attempts to format a JSON string with indentation. If the
// input is not valid JSON, it is returned as-is.
func prettyPrintJSON(raw string) string {
	var parsed json.RawMessage
	if err := json.Unmarshal([]byte(raw), &parsed); err != nil {
		return raw
	}

	pretty, err := json.MarshalIndent(parsed, "", "  ")
	if err != nil {
		return raw
	}

	return string(pretty)
}
