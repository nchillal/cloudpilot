package aws

import (
	"context"
	"fmt"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/iam"
	iamtypes "github.com/aws/aws-sdk-go-v2/service/iam/types"
)

// SimActionsClient is the narrow interface PopulateCaps depends on. Tests
// substitute a fake; production code passes a real *iam.Client.
type SimActionsClient interface {
	SimulatePrincipalPolicy(ctx context.Context,
		in *iam.SimulatePrincipalPolicyInput,
		opts ...func(*iam.Options),
	) (*iam.SimulatePrincipalPolicyOutput, error)
}

// PopulateCaps calls iam:SimulatePrincipalPolicy for the given principal
// (caller ARN) and returns a map of iam-action -> allowed. Actions are
// batched at 50 per call (AWS API limit). Returns the partial result and
// the first error encountered if a batch fails.
//
// callerArn must be the ARN of the principal performing the actions
// (typically the value returned by sts:GetCallerIdentity).
func PopulateCaps(ctx context.Context, c SimActionsClient, callerArn string, actions []string) (map[string]bool, error) {
	const batchSize = 50
	out := make(map[string]bool, len(actions))

	for start := 0; start < len(actions); start += batchSize {
		end := start + batchSize
		if end > len(actions) {
			end = len(actions)
		}
		batch := actions[start:end]
		resp, err := c.SimulatePrincipalPolicy(ctx, &iam.SimulatePrincipalPolicyInput{
			PolicySourceArn: aws.String(callerArn),
			ActionNames:     batch,
		})
		if err != nil {
			return out, fmt.Errorf("simulate principal policy: %w", err)
		}
		for _, r := range resp.EvaluationResults {
			name := aws.ToString(r.EvalActionName)
			out[name] = r.EvalDecision == iamtypes.PolicyEvaluationDecisionTypeAllowed
		}
	}
	return out, nil
}

// SREActions is the union of IAM actions CloudPilot needs to gate-check
// at session start. Update this list when adding mutating actions in a
// new inspector. Keep alphabetized for diff stability.
var SREActions = []string{
	// CloudFormation
	"cloudformation:CancelUpdateStack",
	"cloudformation:ContinueUpdateRollback",
	"cloudformation:DeleteStack",
	// CloudWatch
	"cloudwatch:GetMetricData",
	// EC2
	"ec2:RebootInstances",
	"ec2:StartInstances",
	"ec2:StopInstances",
	"ec2:TerminateInstances",
	// EKS
	"eks:UpdateNodegroupConfig",
	// ELBv2
	"elasticloadbalancing:DeregisterTargets",
	// GuardDuty
	"guardduty:ArchiveFindings",
	"guardduty:UpdateFindingsFeedback",
	// Lambda
	"lambda:UpdateAlias",
	"lambda:UpdateEventSourceMapping",
	// RDS
	"rds:FailoverDBCluster",
	"rds:RebootDBInstance",
	// Route 53
	"route53:ChangeResourceRecordSets",
	// Secrets Manager
	"secretsmanager:RotateSecret",
	// SNS / SQS
	"sns:Publish",
	"sqs:PurgeQueue",
}
