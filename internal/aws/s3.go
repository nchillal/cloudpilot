package aws

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	awssdk "github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	s3types "github.com/aws/aws-sdk-go-v2/service/s3/types"
)

// S3Bucket holds a simplified view of an S3 bucket.
type S3Bucket struct {
	Name         string
	Region       string
	CreationDate time.Time
	IsPublic     bool
}

// S3BucketDetails holds detailed metadata for a single S3 bucket.
// Non-fatal errors encountered while fetching individual properties are
// collected in the Errors slice rather than aborting the entire operation.
type S3BucketDetails struct {
	Name              string
	Region            string
	CreationDate      time.Time
	VersioningStatus  string
	EncryptionConfig  string
	PolicyExists      bool
	PublicAccessBlock string
	LifecycleRules    []string
	Tags              map[string]string
	Errors            []string
}

// S3Object represents a single object or common prefix inside a bucket.
type S3Object struct {
	Key          string
	DisplayName  string
	Size         int64
	LastModified time.Time
	StorageClass string
	IsPrefix     bool
}

// S3ListResult is the paginated result of listing objects in a bucket.
type S3ListResult struct {
	Objects           []S3Object
	ContinuationToken *string
	Prefix            string
	Err               error
}

// maxConcurrentS3Fetches limits concurrent goroutines when resolving bucket
// locations and public-access status to avoid API throttling.
const maxConcurrentS3Fetches = 20

// FetchBuckets lists all S3 buckets using the global S3 client and then
// concurrently resolves the region and public-access status for each bucket.
// Results are sorted by Name.
func FetchBuckets(ctx context.Context, pool *ClientPool) ([]S3Bucket, []error) {
	globalClient := pool.GetGlobalS3Client()

	listCtx, listCancel := context.WithTimeout(ctx, 60*time.Second)
	defer listCancel()

	out, err := globalClient.ListBuckets(listCtx, &s3.ListBucketsInput{})
	if err != nil {
		return nil, []error{fmt.Errorf("list buckets: %w", err)}
	}

	type bucketResult struct {
		bucket S3Bucket
		err    error
	}

	sem := make(chan struct{}, maxConcurrentS3Fetches)
	resultCh := make(chan bucketResult, len(out.Buckets))

	var wg sync.WaitGroup

	for _, b := range out.Buckets {
		wg.Add(1)
		go func(b s3types.Bucket) {
			defer wg.Done()

			sem <- struct{}{}
			defer func() { <-sem }()

			bucketName := awssdk.ToString(b.Name)

			bucket := S3Bucket{
				Name: bucketName,
			}
			if b.CreationDate != nil {
				bucket.CreationDate = *b.CreationDate
			}

			// Resolve bucket region.
			locCtx, locCancel := context.WithTimeout(ctx, 15*time.Second)
			defer locCancel()

			locOut, locErr := globalClient.GetBucketLocation(locCtx, &s3.GetBucketLocationInput{
				Bucket: awssdk.String(bucketName),
			})
			if locErr != nil {
				resultCh <- bucketResult{err: fmt.Errorf("get location for %s: %w", bucketName, locErr)}
				return
			}

			region := string(locOut.LocationConstraint)
			if region == "" {
				region = "us-east-1"
			}
			bucket.Region = region

			// Check public access block to determine IsPublic.
			pabCtx, pabCancel := context.WithTimeout(ctx, 15*time.Second)
			defer pabCancel()

			regionClient := pool.GetS3Client(region)
			pabOut, pabErr := regionClient.GetPublicAccessBlock(pabCtx, &s3.GetPublicAccessBlockInput{
				Bucket: awssdk.String(bucketName),
			})
			if pabErr != nil {
				// Access denied or no configuration — default to not public.
				bucket.IsPublic = false
			} else if pabOut.PublicAccessBlockConfiguration != nil {
				cfg := pabOut.PublicAccessBlockConfiguration
				allBlocked := awssdk.ToBool(cfg.BlockPublicAcls) &&
					awssdk.ToBool(cfg.IgnorePublicAcls) &&
					awssdk.ToBool(cfg.BlockPublicPolicy) &&
					awssdk.ToBool(cfg.RestrictPublicBuckets)
				bucket.IsPublic = !allBlocked
			}

			resultCh <- bucketResult{bucket: bucket}
		}(b)
	}

	go func() {
		wg.Wait()
		close(resultCh)
	}()

	var buckets []S3Bucket
	var errs []error

	for res := range resultCh {
		if res.err != nil {
			errs = append(errs, res.err)
			continue
		}
		buckets = append(buckets, res.bucket)
	}

	sort.Slice(buckets, func(i, j int) bool {
		return buckets[i].Name < buckets[j].Name
	})

	return buckets, errs
}

// FetchBucketDetails retrieves detailed metadata for a single bucket.
// Each API call is independently error-handled — failures are recorded in
// the Errors slice so that one failing call does not prevent others from
// completing.
func FetchBucketDetails(ctx context.Context, pool *ClientPool, bucketName, region string) S3BucketDetails {
	client := pool.GetS3Client(region)

	details := S3BucketDetails{
		Name:   bucketName,
		Region: region,
		Tags:   make(map[string]string),
	}

	// --- Versioning ---
	{
		vCtx, vCancel := context.WithTimeout(ctx, 15*time.Second)
		defer vCancel()

		out, err := client.GetBucketVersioning(vCtx, &s3.GetBucketVersioningInput{
			Bucket: awssdk.String(bucketName),
		})
		if err != nil {
			details.Errors = append(details.Errors, fmt.Sprintf("versioning: %v", err))
		} else {
			status := string(out.Status)
			if status == "" {
				status = "Disabled"
			}
			details.VersioningStatus = status
		}
	}

	// --- Encryption ---
	{
		eCtx, eCancel := context.WithTimeout(ctx, 15*time.Second)
		defer eCancel()

		out, err := client.GetBucketEncryption(eCtx, &s3.GetBucketEncryptionInput{
			Bucket: awssdk.String(bucketName),
		})
		if err != nil {
			if isS3ErrorCode(err, "ServerSideEncryptionConfigurationNotFoundError") {
				details.EncryptionConfig = "None"
			} else {
				details.EncryptionConfig = "Unknown"
				details.Errors = append(details.Errors, fmt.Sprintf("encryption: %v", err))
			}
		} else {
			details.EncryptionConfig = formatEncryptionConfig(out)
		}
	}

	// --- Bucket Policy ---
	{
		pCtx, pCancel := context.WithTimeout(ctx, 15*time.Second)
		defer pCancel()

		_, err := client.GetBucketPolicy(pCtx, &s3.GetBucketPolicyInput{
			Bucket: awssdk.String(bucketName),
		})
		if err != nil {
			if isS3ErrorCode(err, "NoSuchBucketPolicy") {
				details.PolicyExists = false
			} else {
				details.PolicyExists = false
				details.Errors = append(details.Errors, fmt.Sprintf("policy: %v", err))
			}
		} else {
			details.PolicyExists = true
		}
	}

	// --- Public Access Block ---
	{
		pabCtx, pabCancel := context.WithTimeout(ctx, 15*time.Second)
		defer pabCancel()

		out, err := client.GetPublicAccessBlock(pabCtx, &s3.GetPublicAccessBlockInput{
			Bucket: awssdk.String(bucketName),
		})
		if err != nil {
			details.PublicAccessBlock = "Not configured"
			if !isS3ErrorCode(err, "NoSuchPublicAccessBlockConfiguration") {
				details.Errors = append(details.Errors, fmt.Sprintf("public access block: %v", err))
			}
		} else if out.PublicAccessBlockConfiguration != nil {
			details.PublicAccessBlock = formatPublicAccessBlock(out.PublicAccessBlockConfiguration)
		}
	}

	// --- Lifecycle Configuration ---
	{
		lcCtx, lcCancel := context.WithTimeout(ctx, 15*time.Second)
		defer lcCancel()

		out, err := client.GetBucketLifecycleConfiguration(lcCtx, &s3.GetBucketLifecycleConfigurationInput{
			Bucket: awssdk.String(bucketName),
		})
		if err != nil {
			if !isS3ErrorCode(err, "NoSuchLifecycleConfiguration") {
				details.Errors = append(details.Errors, fmt.Sprintf("lifecycle: %v", err))
			}
		} else {
			details.LifecycleRules = formatLifecycleRules(out.Rules)
		}
	}

	// --- Tags ---
	{
		tCtx, tCancel := context.WithTimeout(ctx, 15*time.Second)
		defer tCancel()

		out, err := client.GetBucketTagging(tCtx, &s3.GetBucketTaggingInput{
			Bucket: awssdk.String(bucketName),
		})
		if err != nil {
			if !isS3ErrorCode(err, "NoSuchTagSet") {
				details.Errors = append(details.Errors, fmt.Sprintf("tags: %v", err))
			}
		} else {
			for _, tag := range out.TagSet {
				details.Tags[awssdk.ToString(tag.Key)] = awssdk.ToString(tag.Value)
			}
		}
	}

	return details
}

// ListBucketObjects lists objects and common prefixes in a bucket using the
// delimiter-based hierarchy. Prefixes are returned before objects. Each
// object's DisplayName is set to the last path component of its Key.
func ListBucketObjects(ctx context.Context, pool *ClientPool, bucketName, region, prefix string, continuationToken *string) S3ListResult {
	client := pool.GetS3Client(region)

	listCtx, listCancel := context.WithTimeout(ctx, 30*time.Second)
	defer listCancel()

	input := &s3.ListObjectsV2Input{
		Bucket:    awssdk.String(bucketName),
		Delimiter: awssdk.String("/"),
		MaxKeys:   awssdk.Int32(1000),
	}
	if prefix != "" {
		input.Prefix = awssdk.String(prefix)
	}
	if continuationToken != nil {
		input.ContinuationToken = continuationToken
	}

	out, err := client.ListObjectsV2(listCtx, input)
	if err != nil {
		return S3ListResult{Prefix: prefix, Err: fmt.Errorf("list objects in %s: %w", bucketName, err)}
	}

	var objects []S3Object

	// Common prefixes (folders) first.
	for _, cp := range out.CommonPrefixes {
		p := awssdk.ToString(cp.Prefix)
		objects = append(objects, S3Object{
			Key:         p,
			DisplayName: displayNameFromKey(p),
			IsPrefix:    true,
		})
	}

	// Then actual objects.
	for _, obj := range out.Contents {
		key := awssdk.ToString(obj.Key)
		o := S3Object{
			Key:          key,
			DisplayName:  displayNameFromKey(key),
			Size:         awssdk.ToInt64(obj.Size),
			StorageClass: string(obj.StorageClass),
		}
		if obj.LastModified != nil {
			o.LastModified = *obj.LastModified
		}
		objects = append(objects, o)
	}

	result := S3ListResult{
		Objects: objects,
		Prefix:  prefix,
	}
	if out.IsTruncated != nil && *out.IsTruncated && out.NextContinuationToken != nil {
		result.ContinuationToken = out.NextContinuationToken
	}

	return result
}

// displayNameFromKey extracts the last path component of an S3 key.
// For prefixes ending in "/", the trailing slash is stripped first.
func displayNameFromKey(key string) string {
	k := strings.TrimSuffix(key, "/")
	if idx := strings.LastIndex(k, "/"); idx >= 0 {
		return k[idx+1:]
	}
	return k
}

// isS3ErrorCode checks whether err contains an S3 API error with the given code.
func isS3ErrorCode(err error, code string) bool {
	if err == nil {
		return false
	}
	return strings.Contains(err.Error(), code)
}

// formatEncryptionConfig produces a human-readable description of the bucket's
// server-side encryption configuration.
func formatEncryptionConfig(out *s3.GetBucketEncryptionOutput) string {
	if out.ServerSideEncryptionConfiguration == nil || len(out.ServerSideEncryptionConfiguration.Rules) == 0 {
		return "None"
	}

	var parts []string
	for _, rule := range out.ServerSideEncryptionConfiguration.Rules {
		if rule.ApplyServerSideEncryptionByDefault == nil {
			continue
		}
		sse := rule.ApplyServerSideEncryptionByDefault
		switch sse.SSEAlgorithm {
		case s3types.ServerSideEncryptionAes256:
			parts = append(parts, "AES256 (SSE-S3)")
		case s3types.ServerSideEncryptionAwsKms:
			parts = append(parts, "aws:kms (SSE-KMS)")
		case s3types.ServerSideEncryptionAwsKmsDsse:
			parts = append(parts, "aws:kms:dsse (SSE-KMS-DSSE)")
		default:
			parts = append(parts, string(sse.SSEAlgorithm))
		}
	}

	if len(parts) == 0 {
		return "None"
	}
	return strings.Join(parts, ", ")
}

// formatPublicAccessBlock produces a human-readable summary of the bucket's
// public access block settings.
func formatPublicAccessBlock(cfg *s3types.PublicAccessBlockConfiguration) string {
	boolLabel := func(v *bool) string {
		if awssdk.ToBool(v) {
			return "Yes"
		}
		return "No"
	}

	return fmt.Sprintf("BlockPublicAcls: %s, IgnorePublicAcls: %s, BlockPublicPolicy: %s, RestrictPublicBuckets: %s",
		boolLabel(cfg.BlockPublicAcls),
		boolLabel(cfg.IgnorePublicAcls),
		boolLabel(cfg.BlockPublicPolicy),
		boolLabel(cfg.RestrictPublicBuckets),
	)
}

// formatLifecycleRules produces a one-line summary for each lifecycle rule.
func formatLifecycleRules(rules []s3types.LifecycleRule) []string {
	var summaries []string

	for _, rule := range rules {
		var parts []string

		id := awssdk.ToString(rule.ID)
		if id == "" {
			id = "(no id)"
		}
		parts = append(parts, fmt.Sprintf("ID=%s", id))

		parts = append(parts, fmt.Sprintf("Status=%s", string(rule.Status)))

		if rule.Filter != nil && rule.Filter.Prefix != nil && *rule.Filter.Prefix != "" {
			parts = append(parts, fmt.Sprintf("Prefix=%q", *rule.Filter.Prefix))
		}

		if rule.Expiration != nil {
			if rule.Expiration.Days != nil {
				parts = append(parts, fmt.Sprintf("ExpireDays=%d", *rule.Expiration.Days))
			}
			if rule.Expiration.Date != nil {
				parts = append(parts, fmt.Sprintf("ExpireDate=%s", rule.Expiration.Date.Format("2006-01-02")))
			}
		}

		for _, t := range rule.Transitions {
			sc := string(t.StorageClass)
			if t.Days != nil {
				parts = append(parts, fmt.Sprintf("Transition=%s@%dd", sc, *t.Days))
			} else if t.Date != nil {
				parts = append(parts, fmt.Sprintf("Transition=%s@%s", sc, t.Date.Format("2006-01-02")))
			}
		}

		if rule.NoncurrentVersionExpiration != nil && rule.NoncurrentVersionExpiration.NoncurrentDays != nil {
			parts = append(parts, fmt.Sprintf("NoncurrentExpireDays=%d", *rule.NoncurrentVersionExpiration.NoncurrentDays))
		}

		summaries = append(summaries, strings.Join(parts, ", "))
	}

	return summaries
}
