package awserr

import (
	"errors"
	"strings"

	"github.com/aws/smithy-go"
)

// Category is a coarse classification of AWS API errors for UI presentation.
type Category int

const (
	Unknown Category = iota
	Throttling
	AuthExpired
	IAMDenial
	ServiceDisabled
	NotFound
	NetworkTransient
)

// String returns the lower-case category name.
func (c Category) String() string {
	switch c {
	case Throttling:
		return "throttling"
	case AuthExpired:
		return "auth_expired"
	case IAMDenial:
		return "iam_denial"
	case ServiceDisabled:
		return "service_disabled"
	case NotFound:
		return "not_found"
	case NetworkTransient:
		return "network_transient"
	default:
		return "unknown"
	}
}

// codeToCategory maps known smithy.APIError codes to Categories.
// Source: AWS SDK common error codes documentation + spec §8.1.
var codeToCategory = map[string]Category{
	// Throttling
	"RequestLimitExceeded":                   Throttling,
	"Throttling":                             Throttling,
	"ThrottlingException":                    Throttling,
	"TooManyRequestsException":               Throttling,
	"ThrottledException":                     Throttling,
	"ProvisionedThroughputExceededException": Throttling,
	// Auth expired / invalid
	"ExpiredToken":                AuthExpired,
	"ExpiredTokenException":       AuthExpired,
	"InvalidClientTokenId":        AuthExpired,
	"UnrecognizedClientException": AuthExpired,
	"SignatureDoesNotMatch":       AuthExpired,
	// IAM denial
	"UnauthorizedOperation": IAMDenial,
	"AccessDenied":          IAMDenial,
	"AccessDeniedException": IAMDenial,
	"Forbidden":             IAMDenial,
	// Service disabled / opt-in required
	"OptInRequired":                 ServiceDisabled,
	"SubscriptionRequiredException": ServiceDisabled,
	// Not found
	"NotFound":                  NotFound,
	"NoSuchEntity":              NotFound,
	"ResourceNotFoundException": NotFound,
	"NoSuchBucket":              NotFound,
	"NoSuchKey":                 NotFound,
}

// authExpiredSubstrings are fallbacks for errors that come from the SDK
// config layer (SSO refresh) before any typed APIError is constructed.
var authExpiredSubstrings = []string{
	"refresh cached SSO token",
	"SSO session",
	"sso token",
	"token has expired",
	"failed to refresh cached credentials",
}

// networkTransientSubstrings catches transport-level errors. These rarely
// surface as typed APIErrors; the SDK wraps them as smithy operation errors
// whose underlying cause is *net.OpError, context.DeadlineExceeded, etc.
var networkTransientSubstrings = []string{
	"context deadline exceeded",
	"connection reset",
	"no such host",
	"i/o timeout",
}

// serviceDisabledHints are messages that come back as BadRequestException
// when a region-optional service (GuardDuty, Macie, Config) isn't enabled.
var serviceDisabledHints = []string{
	"service not enabled",
	"is not enabled",
	"is not subscribed",
}

// Classify returns the Category for err. Order of precedence:
//  1. Typed smithy.APIError via errors.As.
//  2. String-match for known SDK config-layer errors.
//  3. Unknown.
func Classify(err error) Category {
	if err == nil {
		return Unknown
	}

	var api smithy.APIError
	if errors.As(err, &api) {
		if c, ok := codeToCategory[api.ErrorCode()]; ok {
			return c
		}
		// BadRequestException with service-disabled hints in the message.
		if api.ErrorCode() == "BadRequestException" {
			msg := strings.ToLower(api.ErrorMessage())
			for _, hint := range serviceDisabledHints {
				if strings.Contains(msg, hint) {
					return ServiceDisabled
				}
			}
		}
	}

	msg := err.Error()
	msgLower := strings.ToLower(msg)
	for _, sub := range authExpiredSubstrings {
		if strings.Contains(msg, sub) {
			return AuthExpired
		}
	}
	for _, sub := range networkTransientSubstrings {
		if strings.Contains(msgLower, sub) {
			return NetworkTransient
		}
	}
	return Unknown
}

// UserMessage returns a stable human-readable message for the category.
// Inspectors should prefer this over raw err.Error() for end-user display.
func UserMessage(c Category) string {
	switch c {
	case Throttling:
		return "AWS throttling — retry in a moment"
	case AuthExpired:
		return "Credentials expired. Run aws sso login --profile <profile> and press R."
	case IAMDenial:
		return "Action denied by IAM"
	case ServiceDisabled:
		return "Service not enabled in this region"
	case NotFound:
		return "Resource no longer exists"
	case NetworkTransient:
		return "Network error — check connection"
	default:
		return "Unexpected error"
	}
}
