package awserr

import (
	"errors"
	"fmt"
	"testing"

	"github.com/aws/smithy-go"
)

// apiErr is a minimal smithy.APIError implementation for tests.
type apiErr struct {
	code    string
	message string
}

func (e *apiErr) Error() string                 { return e.message }
func (e *apiErr) ErrorCode() string             { return e.code }
func (e *apiErr) ErrorMessage() string          { return e.message }
func (e *apiErr) ErrorFault() smithy.ErrorFault { return smithy.FaultClient }

// Static assertion that apiErr satisfies smithy.APIError.
var _ smithy.APIError = (*apiErr)(nil)

func TestClassify(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want Category
	}{
		// Throttling
		{"throttling_request_limit", &apiErr{code: "RequestLimitExceeded"}, Throttling},
		{"throttling_generic", &apiErr{code: "Throttling"}, Throttling},
		{"throttling_too_many", &apiErr{code: "TooManyRequestsException"}, Throttling},
		{"throttling_throttled_exception", &apiErr{code: "ThrottledException"}, Throttling},
		{"throttling_provisioned_exceeded", &apiErr{code: "ProvisionedThroughputExceededException"}, Throttling},

		// AuthExpired
		{"auth_expired_token", &apiErr{code: "ExpiredToken"}, AuthExpired},
		{"auth_expired_token_exception", &apiErr{code: "ExpiredTokenException"}, AuthExpired},
		{"auth_invalid_client_token", &apiErr{code: "InvalidClientTokenId"}, AuthExpired},
		{"auth_unrecognized_client", &apiErr{code: "UnrecognizedClientException"}, AuthExpired},
		{"auth_signature_doesnt_match", &apiErr{code: "SignatureDoesNotMatch"}, AuthExpired},
		{"auth_string_sso_refresh", errors.New("failed to refresh cached SSO token"), AuthExpired},
		{"auth_string_sso_session", errors.New("SSO session has expired"), AuthExpired},
		{"auth_string_token_expired", errors.New("token has expired"), AuthExpired},
		{"auth_string_refresh_creds", errors.New("failed to refresh cached credentials"), AuthExpired},

		// IAMDenial
		{"iam_unauthorized", &apiErr{code: "UnauthorizedOperation"}, IAMDenial},
		{"iam_access_denied", &apiErr{code: "AccessDenied"}, IAMDenial},
		{"iam_access_denied_exception", &apiErr{code: "AccessDeniedException"}, IAMDenial},
		{"iam_forbidden", &apiErr{code: "Forbidden"}, IAMDenial},

		// ServiceDisabled
		{"service_opt_in_required", &apiErr{code: "OptInRequired"}, ServiceDisabled},
		{"service_subscription_required", &apiErr{code: "SubscriptionRequiredException"}, ServiceDisabled},
		{"service_not_enabled", &apiErr{code: "BadRequestException", message: "service not enabled"}, ServiceDisabled},

		// NotFound
		{"notfound_generic", &apiErr{code: "NotFound"}, NotFound},
		{"notfound_no_such_entity", &apiErr{code: "NoSuchEntity"}, NotFound},
		{"notfound_resource", &apiErr{code: "ResourceNotFoundException"}, NotFound},
		{"notfound_no_such_bucket", &apiErr{code: "NoSuchBucket"}, NotFound},
		{"notfound_no_such_key", &apiErr{code: "NoSuchKey"}, NotFound},

		// NetworkTransient
		{"network_timeout_string", errors.New("context deadline exceeded"), NetworkTransient},
		{"network_conn_reset", errors.New("connection reset by peer"), NetworkTransient},
		{"network_dns", errors.New("no such host"), NetworkTransient},
		{"network_io_timeout", errors.New("i/o timeout"), NetworkTransient},

		// Unknown / passthrough
		{"unknown_arbitrary", errors.New("something weird happened"), Unknown},
		{"unknown_api_code", &apiErr{code: "SomeNovelException"}, Unknown},
		{"nil_returns_unknown", nil, Unknown},

		// Wrapped error chains
		{"wrapped_throttling", fmt.Errorf("operation failed: %w", &apiErr{code: "Throttling"}), Throttling},
		{"wrapped_auth", fmt.Errorf("call x: %w", errors.New("token has expired")), AuthExpired},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := Classify(tc.err)
			if got != tc.want {
				t.Errorf("Classify(%v) = %v, want %v", tc.err, got, tc.want)
			}
		})
	}
}
