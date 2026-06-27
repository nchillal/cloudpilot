package aws

import "github.pie.apple.com/nchillalemohan/cloudpilot/internal/aws/awserr"

// IsSSORenewError reports whether the error indicates an expired or missing
// SSO/credential token that can be fixed by running "aws sso login".
//
// Deprecated: new code should call awserr.Classify(err) == awserr.AuthExpired.
// This wrapper exists for backward compatibility with existing call sites.
func IsSSORenewError(err error) bool {
	return awserr.Classify(err) == awserr.AuthExpired
}
