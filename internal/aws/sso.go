package aws

import "strings"

// IsSSORenewError reports whether the error indicates an expired or missing
// SSO token that can be fixed by running "aws sso login".
func IsSSORenewError(err error) bool {
	if err == nil {
		return false
	}
	msg := err.Error()
	return strings.Contains(msg, "refresh cached SSO token") ||
		strings.Contains(msg, "SSO session") ||
		strings.Contains(msg, "sso token") ||
		strings.Contains(msg, "token has expired") ||
		strings.Contains(msg, "failed to refresh cached credentials")
}
