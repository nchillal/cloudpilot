package aws

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"sort"
	"sync"
	"time"

	awssdk "github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/iam"
)

// IAMRole holds a simplified view of a single IAM role.
type IAMRole struct {
	RoleName           string
	Arn                string
	CreateDate         time.Time
	LastUsedDate       time.Time
	LastUsedRegion     string
	Description        string
	Path               string
	MaxSessionDuration int32
	TrustPolicy        string
}

// IAMAttachedPolicy represents a managed policy attached to a role.
type IAMAttachedPolicy struct {
	PolicyName string
	PolicyArn  string
}

// IAMInlinePolicy represents an inline policy embedded in a role.
type IAMInlinePolicy struct {
	PolicyName     string
	PolicyDocument string
}

// IAMRoleDetail holds the full detail of an IAM role including its
// attached managed policies and inline policies.
type IAMRoleDetail struct {
	Role             IAMRole
	AttachedPolicies []IAMAttachedPolicy
	InlinePolicies   []IAMInlinePolicy
}

// IAMPolicyVersion holds the document content of a specific policy version.
type IAMPolicyVersion struct {
	PolicyArn  string
	PolicyName string
	VersionId  string
	Document   string
	IsDefault  bool
}

// FetchRoles retrieves all IAM roles using paginated ListRoles calls.
// IAM is a global service so no per-region fan-out is needed. Results
// are sorted by RoleName.
func FetchRoles(ctx context.Context, pool *ClientPool) ([]IAMRole, error) {
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()

	client := pool.GetIAMClient()

	var roles []IAMRole
	var marker *string

	for {
		out, err := client.ListRoles(ctx, &iam.ListRolesInput{
			MaxItems: awssdk.Int32(100),
			Marker:   marker,
		})
		if err != nil {
			return roles, fmt.Errorf("list IAM roles: %w", err)
		}

		for _, r := range out.Roles {
			role := IAMRole{}

			if r.RoleName != nil {
				role.RoleName = *r.RoleName
			}
			if r.Arn != nil {
				role.Arn = *r.Arn
			}
			if r.CreateDate != nil {
				role.CreateDate = *r.CreateDate
			}
			if r.Description != nil {
				role.Description = *r.Description
			}
			if r.Path != nil {
				role.Path = *r.Path
			}
			if r.MaxSessionDuration != nil {
				role.MaxSessionDuration = *r.MaxSessionDuration
			}

			if r.AssumeRolePolicyDocument != nil {
				decoded, decErr := url.QueryUnescape(*r.AssumeRolePolicyDocument)
				if decErr != nil {
					role.TrustPolicy = *r.AssumeRolePolicyDocument
				} else {
					role.TrustPolicy = decoded
				}
			}

			if r.RoleLastUsed != nil {
				if r.RoleLastUsed.LastUsedDate != nil {
					role.LastUsedDate = *r.RoleLastUsed.LastUsedDate
				}
				if r.RoleLastUsed.Region != nil {
					role.LastUsedRegion = *r.RoleLastUsed.Region
				}
			}

			roles = append(roles, role)
		}

		if !out.IsTruncated {
			break
		}
		marker = out.Marker
	}

	sort.Slice(roles, func(i, j int) bool {
		return roles[i].RoleName < roles[j].RoleName
	})

	return roles, nil
}

// FetchRoleDetail retrieves the attached managed policies and inline
// policies for the specified IAM role.
func FetchRoleDetail(ctx context.Context, pool *ClientPool, roleName string) (*IAMRoleDetail, error) {
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()

	client := pool.GetIAMClient()

	detail := &IAMRoleDetail{}

	// Fetch attached managed policies (paginated).
	var attachedMarker *string
	for {
		out, err := client.ListAttachedRolePolicies(ctx, &iam.ListAttachedRolePoliciesInput{
			RoleName: awssdk.String(roleName),
			MaxItems: awssdk.Int32(100),
			Marker:   attachedMarker,
		})
		if err != nil {
			return nil, fmt.Errorf("list attached policies for role %s: %w", roleName, err)
		}

		for _, p := range out.AttachedPolicies {
			ap := IAMAttachedPolicy{}
			if p.PolicyName != nil {
				ap.PolicyName = *p.PolicyName
			}
			if p.PolicyArn != nil {
				ap.PolicyArn = *p.PolicyArn
			}
			detail.AttachedPolicies = append(detail.AttachedPolicies, ap)
		}

		if !out.IsTruncated {
			break
		}
		attachedMarker = out.Marker
	}

	// Fetch inline policy names (paginated).
	var inlineNames []string
	var inlineMarker *string
	for {
		out, err := client.ListRolePolicies(ctx, &iam.ListRolePoliciesInput{
			RoleName: awssdk.String(roleName),
			MaxItems: awssdk.Int32(100),
			Marker:   inlineMarker,
		})
		if err != nil {
			return nil, fmt.Errorf("list inline policies for role %s: %w", roleName, err)
		}

		inlineNames = append(inlineNames, out.PolicyNames...)

		if !out.IsTruncated {
			break
		}
		inlineMarker = out.Marker
	}

	// Fetch each inline policy document concurrently with a semaphore.
	type inlineResult struct {
		policy IAMInlinePolicy
		err    error
	}

	sem := make(chan struct{}, maxConcurrentConfigFetches)
	resultCh := make(chan inlineResult, len(inlineNames))

	var wg sync.WaitGroup
	for _, policyName := range inlineNames {
		wg.Add(1)
		go func(name string) {
			defer wg.Done()

			sem <- struct{}{}
			defer func() { <-sem }()

			out, err := client.GetRolePolicy(ctx, &iam.GetRolePolicyInput{
				RoleName:   awssdk.String(roleName),
				PolicyName: awssdk.String(name),
			})
			if err != nil {
				resultCh <- inlineResult{err: fmt.Errorf("get inline policy %s for role %s: %w", name, roleName, err)}
				return
			}

			ip := IAMInlinePolicy{PolicyName: name}
			if out.PolicyDocument != nil {
				decoded, decErr := url.QueryUnescape(*out.PolicyDocument)
				if decErr != nil {
					ip.PolicyDocument = *out.PolicyDocument
				} else {
					ip.PolicyDocument = decoded
				}
			}
			resultCh <- inlineResult{policy: ip}
		}(policyName)
	}

	go func() {
		wg.Wait()
		close(resultCh)
	}()

	var errs []error
	for res := range resultCh {
		if res.err != nil {
			errs = append(errs, res.err)
			continue
		}
		detail.InlinePolicies = append(detail.InlinePolicies, res.policy)
	}

	if len(errs) > 0 {
		return detail, fmt.Errorf("errors fetching inline policies: %v", errs)
	}

	return detail, nil
}

// FetchManagedPolicyDocument retrieves the default version document for the
// specified managed policy ARN. The returned document is URL-decoded and
// pretty-printed as indented JSON.
func FetchManagedPolicyDocument(ctx context.Context, pool *ClientPool, policyArn string) (*IAMPolicyVersion, error) {
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()

	client := pool.GetIAMClient()

	// Get the policy metadata to find the default version ID.
	policyOut, err := client.GetPolicy(ctx, &iam.GetPolicyInput{
		PolicyArn: awssdk.String(policyArn),
	})
	if err != nil {
		return nil, fmt.Errorf("get policy %s: %w", policyArn, err)
	}

	if policyOut.Policy == nil {
		return nil, fmt.Errorf("get policy %s: empty response", policyArn)
	}

	defaultVersionId := ""
	if policyOut.Policy.DefaultVersionId != nil {
		defaultVersionId = *policyOut.Policy.DefaultVersionId
	}

	policyName := ""
	if policyOut.Policy.PolicyName != nil {
		policyName = *policyOut.Policy.PolicyName
	}

	// Get the policy version document.
	versionOut, err := client.GetPolicyVersion(ctx, &iam.GetPolicyVersionInput{
		PolicyArn: awssdk.String(policyArn),
		VersionId: awssdk.String(defaultVersionId),
	})
	if err != nil {
		return nil, fmt.Errorf("get policy version %s %s: %w", policyArn, defaultVersionId, err)
	}

	result := &IAMPolicyVersion{
		PolicyArn:  policyArn,
		PolicyName: policyName,
		VersionId:  defaultVersionId,
		IsDefault:  true,
	}

	if versionOut.PolicyVersion != nil && versionOut.PolicyVersion.Document != nil {
		decoded, decErr := url.QueryUnescape(*versionOut.PolicyVersion.Document)
		if decErr != nil {
			decoded = *versionOut.PolicyVersion.Document
		}

		// Pretty-print the JSON document.
		var raw any
		if jsonErr := json.Unmarshal([]byte(decoded), &raw); jsonErr == nil {
			pretty, indentErr := json.MarshalIndent(raw, "", "  ")
			if indentErr == nil {
				decoded = string(pretty)
			}
		}

		result.Document = decoded
	}

	return result, nil
}
