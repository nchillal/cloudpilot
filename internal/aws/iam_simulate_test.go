package aws

import (
	"context"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/iam"
	iamtypes "github.com/aws/aws-sdk-go-v2/service/iam/types"
)

type fakeSimClient struct {
	calls []iam.SimulatePrincipalPolicyInput
	resp  func(in *iam.SimulatePrincipalPolicyInput) (*iam.SimulatePrincipalPolicyOutput, error)
}

func (f *fakeSimClient) SimulatePrincipalPolicy(
	_ context.Context,
	in *iam.SimulatePrincipalPolicyInput,
	_ ...func(*iam.Options),
) (*iam.SimulatePrincipalPolicyOutput, error) {
	f.calls = append(f.calls, *in)
	return f.resp(in)
}

func TestPopulateCaps_MapsActionToAllowed(t *testing.T) {
	f := &fakeSimClient{
		resp: func(in *iam.SimulatePrincipalPolicyInput) (*iam.SimulatePrincipalPolicyOutput, error) {
			out := &iam.SimulatePrincipalPolicyOutput{}
			for _, a := range in.ActionNames {
				dec := iamtypes.PolicyEvaluationDecisionTypeAllowed
				if a == "ec2:TerminateInstances" {
					dec = iamtypes.PolicyEvaluationDecisionTypeExplicitDeny
				}
				action := a
				out.EvaluationResults = append(out.EvaluationResults, iamtypes.EvaluationResult{
					EvalActionName: aws.String(action),
					EvalDecision:   dec,
				})
			}
			return out, nil
		},
	}
	caps, err := PopulateCaps(context.Background(), f, "arn:aws:iam::123:user/me",
		[]string{"ec2:RebootInstances", "ec2:TerminateInstances"})
	if err != nil {
		t.Fatalf("PopulateCaps: %v", err)
	}
	if !caps["ec2:RebootInstances"] {
		t.Errorf("expected RebootInstances allowed")
	}
	if caps["ec2:TerminateInstances"] {
		t.Errorf("expected TerminateInstances denied")
	}
}

func TestPopulateCaps_Batches50AtATime(t *testing.T) {
	f := &fakeSimClient{
		resp: func(in *iam.SimulatePrincipalPolicyInput) (*iam.SimulatePrincipalPolicyOutput, error) {
			out := &iam.SimulatePrincipalPolicyOutput{}
			for _, a := range in.ActionNames {
				a := a
				out.EvaluationResults = append(out.EvaluationResults, iamtypes.EvaluationResult{
					EvalActionName: aws.String(a),
					EvalDecision:   iamtypes.PolicyEvaluationDecisionTypeAllowed,
				})
			}
			return out, nil
		},
	}
	actions := make([]string, 120)
	for i := range actions {
		actions[i] = "svc:Action" + string(rune('A'+i%26))
	}
	caps, err := PopulateCaps(context.Background(), f, "arn:x", actions)
	if err != nil {
		t.Fatalf("PopulateCaps: %v", err)
	}
	if len(f.calls) != 3 {
		t.Errorf("expected 3 batched calls (50+50+20), got %d", len(f.calls))
	}
	if len(f.calls[0].ActionNames) != 50 || len(f.calls[2].ActionNames) != 20 {
		t.Errorf("batch sizes wrong: %d, %d, %d",
			len(f.calls[0].ActionNames), len(f.calls[1].ActionNames), len(f.calls[2].ActionNames))
	}
	// caps has all distinct action names; with mod 26 we have 26 unique keys.
	if len(caps) == 0 {
		t.Errorf("expected non-empty caps map")
	}
}
