package aws

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/ssm"
)

// SSMCommandResult holds the output from an SSM command execution.
type SSMCommandResult struct {
	Status       string // InProgress, Success, Failed, TimedOut, Cancelled
	Stdout       string
	Stderr       string
	ResponseCode int
}

// StartSSMCommand sends a bash script via SSM SendCommand and returns the
// command ID. Does NOT poll — the caller handles polling via PollSSMCommand.
func StartSSMCommand(ctx context.Context, pool *ClientPool, region string, instanceID string, script string, timeoutSeconds int) (string, error) {
	client := pool.GetSSMClient(region)

	input := &ssm.SendCommandInput{
		InstanceIds:  []string{instanceID},
		DocumentName: aws.String("AWS-RunShellScript"),
		Parameters: map[string][]string{
			"commands":         {script},
			"executionTimeout": {fmt.Sprintf("%d", timeoutSeconds)},
		},
		TimeoutSeconds: aws.Int32(int32(timeoutSeconds)),
	}

	result, err := client.SendCommand(ctx, input)
	if err != nil {
		return "", translateSSMError(err, instanceID)
	}

	return aws.ToString(result.Command.CommandId), nil
}

// PollSSMCommand checks the current status of a running SSM command.
// Returns partial output if the command is still in progress.
func PollSSMCommand(ctx context.Context, pool *ClientPool, region string, commandID string, instanceID string) (*SSMCommandResult, error) {
	client := pool.GetSSMClient(region)

	result, err := client.GetCommandInvocation(ctx, &ssm.GetCommandInvocationInput{
		CommandId:  aws.String(commandID),
		InstanceId: aws.String(instanceID),
	})
	if err != nil {
		// InvocationDoesNotExist can happen if polling too soon after SendCommand.
		if strings.Contains(err.Error(), "InvocationDoesNotExist") {
			return &SSMCommandResult{Status: "InProgress"}, nil
		}
		return nil, fmt.Errorf("poll SSM command %s: %w", commandID, err)
	}

	responseCode := 0
	if result.ResponseCode != -1 {
		responseCode = int(result.ResponseCode)
	}

	return &SSMCommandResult{
		Status:       string(result.Status),
		Stdout:       aws.ToString(result.StandardOutputContent),
		Stderr:       aws.ToString(result.StandardErrorContent),
		ResponseCode: responseCode,
	}, nil
}

// ProbeSSM verifies SSM connectivity to an instance by running "echo ok".
// Returns user-friendly error messages for common failure modes.
func ProbeSSM(ctx context.Context, pool *ClientPool, region string, instanceID string) error {
	commandID, err := StartSSMCommand(ctx, pool, region, instanceID, "echo ok", 30)
	if err != nil {
		return err
	}

	// Poll for up to 30 seconds.
	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		result, err := PollSSMCommand(ctx, pool, region, commandID, instanceID)
		if err != nil {
			return err
		}

		switch result.Status {
		case "Success":
			return nil
		case "Failed", "TimedOut", "Cancelled":
			return fmt.Errorf("SSM probe failed (status: %s): %s", result.Status, result.Stderr)
		}

		time.Sleep(2 * time.Second)
	}

	return fmt.Errorf("SSM probe timed out — verify SSM Agent is running on %s", instanceID)
}

// translateSSMError converts common AWS SSM errors into user-friendly messages.
func translateSSMError(err error, instanceID string) error {
	msg := err.Error()

	if strings.Contains(msg, "AccessDeniedException") {
		return fmt.Errorf("access denied: IAM role lacks ssm:SendCommand permission")
	}
	if strings.Contains(msg, "InvalidInstanceId") {
		return fmt.Errorf("instance %s not found or SSM Agent is not running — verify IAM role and agent status", instanceID)
	}

	return fmt.Errorf("SSM error for %s: %w", instanceID, err)
}
