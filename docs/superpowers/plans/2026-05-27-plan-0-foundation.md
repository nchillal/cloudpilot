# Plan 0 — Foundation Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use `superpowers:subagent-driven-development` (recommended) or `superpowers:executing-plans` to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Establish the foundation primitives (session state, audit log, error classification, IAM capability detection, modal substrate, ClientPool extensions, status-bar mode indicator, read-only banner) that every Plan 1–6 feature in the SRE design spec will depend on.

**Architecture:** Add four new packages — `internal/session`, `internal/audit`, `internal/aws/awserr`, `internal/tui/modal`. Extend `internal/aws/client.go` with 11 new `GetXClient` methods. Inject `*session.State` into `FeatureController` constructors. Replace the ad-hoc `IsSSORenewError` heuristic with the new typed `awserr.Classify`. No user-visible new feature ships in this plan — but on the next launch the app will populate IAM caps, show the read-only banner if applicable, and display the DRY-RUN/APPLY mode indicator in the status bar.

**Tech Stack:** Go 1.26, `aws-sdk-go-v2`, Bubble Tea (`charmbracelet/bubbletea`), lipgloss, `smithy-go`.

**Related spec:** `docs/superpowers/specs/2026-05-25-cloudpilot-sre-features-design.md` (sections 4, 5.3, 5.4, 6.2, 6.3, 6.6, 8.1, 8.2, 8.3, 9.4)

---

## Preconditions

These must be true before starting Task 1:

1. **In-flight uncommitted EC2 detail work is committed.** As of plan creation, `git status` shows 681 insertions across 8 modified files (`instances.go`, `mainmenu.go`, `tablebrowser.go`, etc.) plus untracked `internal/aws/ec2_detail.go` and `internal/tui/fuzzy.go` — a unified instance-detail UX (volumes + NICs + SSM mount info + LT) that is **unrelated to this plan but overlaps the same files**. Commit it as a coherent feature before starting Plan 0, otherwise mainmenu/tablebrowser merge pain is guaranteed.

2. **`go build ./...` passes** on a clean checkout of whatever commit Plan 0 starts from.

3. **A working AWS profile is configured** for manual smoke tests in Tasks 41–43 (read-only IAM `iam:SimulatePrincipalPolicy` permission required).

If precondition 1 is not met, stop and resolve before running Task 1.

---

## File Structure

```
internal/
├── aws/
│   ├── client.go                # MODIFIED — add 11 new GetXClient methods
│   ├── sso.go                   # MODIFIED — IsSSORenewError calls awserr.Classify
│   ├── awserr/
│   │   ├── classify.go          # NEW — Category enum + Classify(err) → Category
│   │   ├── classify_test.go     # NEW — 30+ table-driven cases
│   │   └── doc.go               # NEW — package doc comment
│   ├── iam_simulate.go          # NEW — PopulateCaps wrapper
│   └── iam_simulate_test.go     # NEW — fake-client test
├── audit/
│   ├── audit.go                 # NEW — JSONL writer
│   └── audit_test.go            # NEW — round-trip, concurrent, fail-open
├── session/
│   ├── state.go                 # NEW — Session struct, Mode, Pinned persistence
│   └── state_test.go            # NEW — pinned round-trip
└── tui/
    ├── app.go                   # MODIFIED — wire Session, ModalStack, statusbar
    ├── feature.go               # MODIFIED — doc comment update only
    ├── ec2_controller.go        # MODIFIED — accept *session.State (param ignored)
    ├── subnets_controller.go    # MODIFIED — accept *session.State (param ignored)
    ├── paramstore_controller.go # MODIFIED — accept *session.State (param ignored)
    ├── secretsmanager_controller.go # MODIFIED — accept *session.State
    ├── ebs_controller.go        # MODIFIED — accept *session.State
    ├── iam_controller.go        # MODIFIED — accept *session.State
    ├── s3_controller.go         # MODIFIED — accept *session.State
    ├── kms_controller.go        # MODIFIED — accept *session.State
    ├── statusbar.go             # NEW — mode indicator (DRY-RUN / APPLY)
    ├── banner.go                # NEW — read-only banner
    └── modal/
        ├── modal.go             # NEW — Modal interface, Stack
        ├── modal_test.go        # NEW — push/pop/active tests
        └── auth_expired.go      # NEW — AuthExpiredModal (replaces ad-hoc flow)

docs/
└── superpowers/
    └── conventions/
        └── testing.md           # NEW — hand-rolled fake convention example

go.mod                            # MODIFIED — 11 new SDK modules
go.sum                            # MODIFIED — by go mod tidy
main.go                           # MODIFIED — defer session.Close()
```

---

## Task Breakdown

### Task 1: Add SDK dependencies

**Files:**
- Modify: `go.mod`
- Modify: `go.sum`

- [ ] **Step 1: Add modules with go get**

Run from repo root:

```bash
go get github.com/aws/aws-sdk-go-v2/service/cloudwatch@latest
go get github.com/aws/aws-sdk-go-v2/service/cloudwatchlogs@latest
go get github.com/aws/aws-sdk-go-v2/service/eks@latest
go get github.com/aws/aws-sdk-go-v2/service/rds@latest
go get github.com/aws/aws-sdk-go-v2/service/lambda@latest
go get github.com/aws/aws-sdk-go-v2/service/elasticloadbalancingv2@latest
go get github.com/aws/aws-sdk-go-v2/service/cloudformation@latest
go get github.com/aws/aws-sdk-go-v2/service/route53@latest
go get github.com/aws/aws-sdk-go-v2/service/cloudtrail@latest
go get github.com/aws/aws-sdk-go-v2/service/guardduty@latest
go get github.com/aws/aws-sdk-go-v2/service/configservice@latest
go get github.com/aws/aws-sdk-go-v2/service/sts@latest
```

Note: `sts` is needed for `GetCallerIdentity` (audit log caller ARN). It is currently an *indirect* dependency in `go.mod` (used internally by SSO config); promoting it to a direct dep makes the intent explicit and pins the version. The `@latest` pins concrete versions in `go.mod` — record them in the commit message for future drift detection.

- [ ] **Step 2: Tidy and verify**

```bash
go mod tidy
go build ./...
go list -m all | grep aws-sdk-go-v2/service | sort > /tmp/aws-sdk-pinned.txt
cat /tmp/aws-sdk-pinned.txt
```

Expected: build succeeds; 12 new service modules are now under `require` (not `// indirect`) in `go.mod`. Capture the pinned versions for the commit message.

- [ ] **Step 3: Commit**

```bash
git add go.mod go.sum
git commit -m "$(cat <<'EOF'
deps: add 11 AWS SDK service modules + sts for Plan 0 foundation

Promotes sts from indirect to direct dependency. Pinned versions:
$(cat /tmp/aws-sdk-pinned.txt)
EOF
)"
```

---

### Task 2: awserr — Category enum and skeleton

**Files:**
- Create: `internal/aws/awserr/doc.go`
- Create: `internal/aws/awserr/classify.go`

- [ ] **Step 1: Create doc.go**

```go
// Package awserr provides typed error classification for AWS SDK errors.
// Inspectors pattern-match on Category to render user-appropriate messages
// without exposing raw error strings.
package awserr
```

- [ ] **Step 2: Create classify.go with the Category enum**

```go
package awserr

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

// Classify returns the Category for err. It walks err with errors.As
// to find a smithy.APIError first, falling back to string-match for
// pre-typed errors (e.g., SSO refresh failures in aws-sdk-go-v2/config).
func Classify(err error) Category {
	// Implemented in Task 3.
	return Unknown
}
```

- [ ] **Step 3: Verify build**

```bash
go build ./internal/aws/awserr
```

Expected: PASS.

- [ ] **Step 4: Commit**

```bash
git add internal/aws/awserr
git commit -m "feat(awserr): scaffold Category enum and Classify signature"
```

---

### Task 3: awserr — failing test for Classify

**Files:**
- Create: `internal/aws/awserr/classify_test.go`

- [ ] **Step 1: Write the failing table-driven test**

```go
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

func (e *apiErr) Error() string                       { return e.message }
func (e *apiErr) ErrorCode() string                   { return e.code }
func (e *apiErr) ErrorMessage() string                { return e.message }
func (e *apiErr) ErrorFault() smithy.ErrorFault       { return smithy.FaultClient }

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
```

- [ ] **Step 2: Run test to verify it fails**

```bash
go test ./internal/aws/awserr -v -run TestClassify
```

Expected: most subtests FAIL (the scaffold returns `Unknown` for everything). The `unknown_*` and `nil_returns_unknown` cases should already pass — that's correct.

- [ ] **Step 3: Commit failing test**

```bash
git add internal/aws/awserr/classify_test.go
git commit -m "test(awserr): add failing table-driven cases for Classify"
```

---

### Task 4: awserr — implement Classify

**Files:**
- Modify: `internal/aws/awserr/classify.go`

- [ ] **Step 1: Replace the stub Classify with the real implementation**

```go
package awserr

import (
	"errors"
	"strings"

	"github.com/aws/smithy-go"
)

// codeToCategory maps known smithy.APIError codes to Categories.
// Source: AWS SDK common error codes documentation + spec §8.1.
var codeToCategory = map[string]Category{
	// Throttling
	"RequestLimitExceeded":                    Throttling,
	"Throttling":                              Throttling,
	"ThrottlingException":                     Throttling,
	"TooManyRequestsException":                Throttling,
	"ThrottledException":                      Throttling,
	"ProvisionedThroughputExceededException":  Throttling,
	// Auth expired / invalid
	"ExpiredToken":                AuthExpired,
	"ExpiredTokenException":       AuthExpired,
	"InvalidClientTokenId":        AuthExpired,
	"UnrecognizedClientException": AuthExpired,
	"SignatureDoesNotMatch":       AuthExpired,
	// IAM denial
	"UnauthorizedOperation":   IAMDenial,
	"AccessDenied":            IAMDenial,
	"AccessDeniedException":   IAMDenial,
	"Forbidden":               IAMDenial,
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
```

- [ ] **Step 2: Run tests to verify all pass**

```bash
go test ./internal/aws/awserr -v
```

Expected: all 33 subtests PASS.

- [ ] **Step 3: Commit**

```bash
git add internal/aws/awserr/classify.go
git commit -m "feat(awserr): implement typed-first Classify with smithy.APIError"
```

---

### Task 5: Replace IsSSORenewError with awserr.Classify

**Files:**
- Modify: `internal/aws/sso.go`
- Modify: `internal/tui/app.go` (around line 184)

- [ ] **Step 1: Update sso.go to delegate to awserr.Classify**

Replace the entire contents of `internal/aws/sso.go` with:

```go
package aws

import "github.com/nchillal/cloudpilot/internal/aws/awserr"

// IsSSORenewError reports whether the error indicates an expired or missing
// SSO/credential token that can be fixed by running "aws sso login".
//
// Deprecated: new code should call awserr.Classify(err) == awserr.AuthExpired.
// This wrapper exists for backward compatibility with existing call sites.
func IsSSORenewError(err error) bool {
	return awserr.Classify(err) == awserr.AuthExpired
}
```

- [ ] **Step 2: Verify the existing call site still compiles**

```bash
go build ./...
```

Expected: PASS. The call site at `internal/tui/app.go:184` continues to work because the function signature is unchanged.

- [ ] **Step 3: Run existing tests**

```bash
go test ./...
```

Expected: all existing tests PASS (no regressions).

- [ ] **Step 4: Commit**

```bash
git add internal/aws/sso.go
git commit -m "refactor(sso): delegate IsSSORenewError to awserr.Classify"
```

---

### Task 6: audit — package skeleton + Entry/Writer types

**Files:**
- Create: `internal/audit/audit.go`

- [ ] **Step 1: Write the scaffold**

```go
// Package audit provides a JSONL writer for CloudPilot user-action audit logs.
//
// One JSON object per line is appended to ~/.cloudpilot/audit.jsonl. The log
// captures user intent (including dry-run attempts and IAM-denied actions),
// complementing CloudTrail's record of API calls actually made.
//
// The writer is fail-open: if the file cannot be opened or written, errors
// are surfaced to the caller but the caller is expected to continue. Local
// audit is supplementary; CloudTrail is authoritative (spec §8.6).
package audit

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// Entry is one row of the audit log.
type Entry struct {
	TS       time.Time `json:"ts"`
	Profile  string    `json:"profile"`
	Region   string    `json:"region"`
	Service  string    `json:"service"`
	Resource string    `json:"resource"`
	Action   string    `json:"action"`
	Mode     string    `json:"mode"`    // "DRY-RUN" | "APPLY"
	IAMArn   string    `json:"iam_arn"` // sts:GetCallerIdentity caller
	Result   string    `json:"result"`  // "OK" | "ERR" | "DENIED" | "CANCELLED" | "PANIC"
	Err      string    `json:"err,omitempty"`
}

// Writer appends Entry rows as JSONL to a single file. Safe for concurrent
// use; each Write is serialized by an internal mutex.
type Writer struct {
	mu   sync.Mutex
	f    *os.File
	path string
}

// Open opens (or creates) the JSONL file at path for append, creating parent
// directories as needed. Returns the Writer or an error.
func Open(path string) (*Writer, error) {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, fmt.Errorf("audit: mkdir %s: %w", dir, err)
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return nil, fmt.Errorf("audit: open %s: %w", path, err)
	}
	return &Writer{f: f, path: path}, nil
}

// Write appends one Entry as a JSON object followed by a newline.
// The mutex ensures lines cannot interleave when called concurrently.
func (w *Writer) Write(e Entry) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if e.TS.IsZero() {
		e.TS = time.Now().UTC()
	}
	b, err := json.Marshal(e)
	if err != nil {
		return fmt.Errorf("audit: marshal: %w", err)
	}
	b = append(b, '\n')
	if _, err := w.f.Write(b); err != nil {
		return fmt.Errorf("audit: write: %w", err)
	}
	return nil
}

// Close flushes and closes the underlying file. Safe to call on a nil Writer.
func (w *Writer) Close() error {
	if w == nil || w.f == nil {
		return nil
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	err := w.f.Close()
	w.f = nil
	return err
}

// Path returns the on-disk path the writer is appending to.
func (w *Writer) Path() string {
	if w == nil {
		return ""
	}
	return w.path
}
```

- [ ] **Step 2: Verify build**

```bash
go build ./internal/audit
```

Expected: PASS.

- [ ] **Step 3: Commit**

```bash
git add internal/audit/audit.go
git commit -m "feat(audit): scaffold JSONL Writer for user-action audit log"
```

---

### Task 7: audit — round-trip test

**Files:**
- Create: `internal/audit/audit_test.go`

- [ ] **Step 1: Write the failing round-trip test**

```go
package audit

import (
	"bufio"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestWriter_RoundTrip(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "audit.jsonl")

	w, err := Open(path)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer w.Close()

	want := Entry{
		TS:       time.Date(2026, 5, 27, 14, 3, 21, 0, time.UTC),
		Profile:  "test-profile",
		Region:   "us-west-2",
		Service:  "ec2",
		Resource: "i-0abc",
		Action:   "reboot",
		Mode:     "APPLY",
		IAMArn:   "arn:aws:sts::123:assumed-role/dev",
		Result:   "OK",
	}
	if err := w.Write(want); err != nil {
		t.Fatalf("Write: %v", err)
	}

	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("ReadFile: %v", err)
	}
	if !strings.HasSuffix(string(data), "\n") {
		t.Errorf("expected trailing newline, got %q", string(data))
	}

	var got Entry
	if err := json.Unmarshal([]byte(strings.TrimSpace(string(data))), &got); err != nil {
		t.Fatalf("Unmarshal: %v", err)
	}
	if !got.TS.Equal(want.TS) || got.Profile != want.Profile || got.Resource != want.Resource {
		t.Errorf("round-trip mismatch: got %+v, want %+v", got, want)
	}
}

func TestWriter_ConcurrentNoInterleave(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "audit.jsonl")
	w, err := Open(path)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer w.Close()

	const N = 200
	var wg sync.WaitGroup
	wg.Add(N)
	for i := 0; i < N; i++ {
		go func(i int) {
			defer wg.Done()
			_ = w.Write(Entry{
				Profile:  "p",
				Region:   "r",
				Service:  "s",
				Resource: "res",
				Action:   "act",
				Mode:     "APPLY",
				Result:   "OK",
			})
		}(i)
	}
	wg.Wait()

	f, err := os.Open(path)
	if err != nil {
		t.Fatalf("Open for read: %v", err)
	}
	defer f.Close()

	sc := bufio.NewScanner(f)
	count := 0
	for sc.Scan() {
		var e Entry
		if err := json.Unmarshal(sc.Bytes(), &e); err != nil {
			t.Fatalf("line %d: unmarshal failed (interleave?): %v\nline=%q",
				count, err, sc.Text())
		}
		count++
	}
	if count != N {
		t.Errorf("expected %d lines, got %d", N, count)
	}
}

func TestOpen_UnwritableDirFailsOpen(t *testing.T) {
	// A path under /dev/null/... is guaranteed unwritable on all unix.
	_, err := Open("/dev/null/cloudpilot/audit.jsonl")
	if err == nil {
		t.Fatalf("expected error opening unwritable path, got nil")
	}
	// Caller is expected to log + continue; we just verify the error type
	// is informative (wraps the underlying os error).
	if !strings.Contains(err.Error(), "audit:") {
		t.Errorf("expected wrapped 'audit:' error, got %v", err)
	}
}
```

- [ ] **Step 2: Run tests — expect all to pass since Task 6 already implemented Writer**

```bash
go test ./internal/audit -v -race
```

Expected: 3 tests PASS. The `-race` flag verifies no concurrent-write data race.

- [ ] **Step 3: Commit**

```bash
git add internal/audit/audit_test.go
git commit -m "test(audit): round-trip, concurrent-write, unwritable-dir cases"
```

---

### Task 8: session — Mode enum and State struct

**Files:**
- Create: `internal/session/state.go`

- [ ] **Step 1: Write the package**

```go
// Package session holds per-invocation state shared across the TUI:
// profile/region context, dry-run vs apply mode, IAM capability cache,
// pinned-resources persistence, and the audit log writer.
//
// State is constructed once after profile/region selection and threaded
// through FeatureController constructors. It is owned by AppModel.
package session

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sync"

	"github.com/nchillal/cloudpilot/internal/audit"
)

// Mode controls whether actions actually call AWS APIs.
type Mode int

const (
	// DryRun is the default; actions print what they would do.
	DryRun Mode = iota
	// Apply executes actions against AWS.
	Apply
)

func (m Mode) String() string {
	if m == Apply {
		return "APPLY"
	}
	return "DRY-RUN"
}

// ResourceRef identifies one AWS resource for pinning. Profile and Region
// are stored so the pin survives profile/region switches and the user can
// see which (account, region) the pin belongs to.
type ResourceRef struct {
	Service  string `json:"service"`
	Resource string `json:"resource"`
	Profile  string `json:"profile"`
	Region   string `json:"region"`
	Label    string `json:"label,omitempty"`
}

// State is the session-wide mutable context. It is NOT safe for concurrent
// mutation; all mutators must be called from the Bubble Tea update loop.
// Reads from background tea.Cmds are fine for the IAMCaps and IAMArn fields
// (set once during Init), but never for Pinned (use snapshot helpers).
type State struct {
	Profile string
	Region  string // empty if user selected multiple

	Mode    Mode
	IAMCaps map[string]bool // iam-action -> allowed; nil if Simulate failed
	IAMArn  string          // arn:aws:sts::... — caller identity

	Pinned []ResourceRef

	Audit *audit.Writer

	pinPath string // ~/.cloudpilot/pinned.json — internal
}

// New constructs an empty State with paths derived from the user's HOME.
// It does not load pinned resources or open the audit log; call Load and
// OpenAudit explicitly after construction.
func New(profile, region string) (*State, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, fmt.Errorf("session: home dir: %w", err)
	}
	dir := filepath.Join(home, ".cloudpilot")
	return &State{
		Profile: profile,
		Region:  region,
		Mode:    DryRun,
		pinPath: filepath.Join(dir, "pinned.json"),
	}, nil
}

// LoadPinned reads ~/.cloudpilot/pinned.json into State.Pinned.
// Returns nil (no error) if the file does not yet exist.
func (s *State) LoadPinned() error {
	data, err := os.ReadFile(s.pinPath)
	if err != nil {
		if os.IsNotExist(err) {
			s.Pinned = nil
			return nil
		}
		return fmt.Errorf("session: read pinned: %w", err)
	}
	if len(data) == 0 {
		s.Pinned = nil
		return nil
	}
	var pins []ResourceRef
	if err := json.Unmarshal(data, &pins); err != nil {
		return fmt.Errorf("session: parse pinned: %w", err)
	}
	s.Pinned = pins
	return nil
}

// SavePinned writes State.Pinned back to disk atomically (write-temp-rename).
func (s *State) SavePinned() error {
	if err := os.MkdirAll(filepath.Dir(s.pinPath), 0o755); err != nil {
		return fmt.Errorf("session: mkdir pinned: %w", err)
	}
	data, err := json.MarshalIndent(s.Pinned, "", "  ")
	if err != nil {
		return fmt.Errorf("session: marshal pinned: %w", err)
	}
	tmp := s.pinPath + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return fmt.Errorf("session: write tmp: %w", err)
	}
	if err := os.Rename(tmp, s.pinPath); err != nil {
		return fmt.Errorf("session: rename: %w", err)
	}
	return nil
}

// PinsFor returns the subset of State.Pinned belonging to the current
// (Profile, Region). When Region is empty (multi-region session) all
// pins for the profile are returned.
func (s *State) PinsFor() []ResourceRef {
	out := make([]ResourceRef, 0, len(s.Pinned))
	for _, p := range s.Pinned {
		if p.Profile != s.Profile {
			continue
		}
		if s.Region != "" && p.Region != s.Region {
			continue
		}
		out = append(out, p)
	}
	return out
}

// Pin appends r to State.Pinned and persists. Idempotent: a duplicate
// (Service+Resource+Profile+Region) is not added a second time.
func (s *State) Pin(r ResourceRef) error {
	for _, existing := range s.Pinned {
		if existing.Service == r.Service && existing.Resource == r.Resource &&
			existing.Profile == r.Profile && existing.Region == r.Region {
			return nil
		}
	}
	s.Pinned = append(s.Pinned, r)
	return s.SavePinned()
}

// Unpin removes any matching pin and persists.
func (s *State) Unpin(service, resource string) error {
	kept := s.Pinned[:0]
	for _, p := range s.Pinned {
		if p.Service == service && p.Resource == resource &&
			p.Profile == s.Profile && (s.Region == "" || p.Region == s.Region) {
			continue
		}
		kept = append(kept, p)
	}
	s.Pinned = kept
	return s.SavePinned()
}

// OpenAudit opens ~/.cloudpilot/audit.jsonl for append. Failures are
// returned but callers should continue; audit is fail-open (spec §8.6).
func (s *State) OpenAudit() error {
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	w, err := audit.Open(filepath.Join(home, ".cloudpilot", "audit.jsonl"))
	if err != nil {
		return err
	}
	s.Audit = w
	return nil
}

// Close releases held resources (audit file). Safe to call on a nil pointer.
func (s *State) Close(_ context.Context) error {
	if s == nil {
		return nil
	}
	if s.Audit != nil {
		err := s.Audit.Close()
		s.Audit = nil
		return err
	}
	return nil
}
```

The final import block must be exactly:

```go
import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"

	"github.com/nchillal/cloudpilot/internal/audit"
)
```

No `sync` import. Concurrent mutation of `State.Pinned` is not supported; all mutation happens on the Bubble Tea update goroutine (single-threaded).

- [ ] **Step 2: Verify build**

```bash
go build ./internal/session
```

Expected: PASS.

- [ ] **Step 3: Commit**

```bash
git add internal/session/state.go
git commit -m "feat(session): State, Mode, ResourceRef, pinned persistence"
```

---

### Task 9: session — failing pinned round-trip test

**Files:**
- Create: `internal/session/state_test.go`

- [ ] **Step 1: Write the failing tests**

```go
package session

import (
	"path/filepath"
	"testing"
)

func newTestState(t *testing.T, profile, region string) *State {
	t.Helper()
	dir := t.TempDir()
	return &State{
		Profile: profile,
		Region:  region,
		Mode:    DryRun,
		pinPath: filepath.Join(dir, "pinned.json"),
	}
}

func TestLoadPinned_MissingFileReturnsNoError(t *testing.T) {
	s := newTestState(t, "p1", "us-west-2")
	if err := s.LoadPinned(); err != nil {
		t.Fatalf("expected nil, got %v", err)
	}
	if len(s.Pinned) != 0 {
		t.Errorf("expected empty pins, got %d", len(s.Pinned))
	}
}

func TestPin_PersistsAndRoundTrips(t *testing.T) {
	s := newTestState(t, "p1", "us-west-2")
	r := ResourceRef{Service: "ec2", Resource: "i-0abc", Profile: "p1", Region: "us-west-2"}
	if err := s.Pin(r); err != nil {
		t.Fatalf("Pin: %v", err)
	}

	// Reopen and load.
	s2 := &State{Profile: "p1", Region: "us-west-2", pinPath: s.pinPath}
	if err := s2.LoadPinned(); err != nil {
		t.Fatalf("LoadPinned: %v", err)
	}
	if len(s2.Pinned) != 1 || s2.Pinned[0] != r {
		t.Errorf("got %+v, want [%+v]", s2.Pinned, r)
	}
}

func TestPin_Idempotent(t *testing.T) {
	s := newTestState(t, "p1", "us-west-2")
	r := ResourceRef{Service: "ec2", Resource: "i-0abc", Profile: "p1", Region: "us-west-2"}
	for i := 0; i < 3; i++ {
		if err := s.Pin(r); err != nil {
			t.Fatalf("Pin %d: %v", i, err)
		}
	}
	if len(s.Pinned) != 1 {
		t.Errorf("expected 1 pin after 3 calls, got %d", len(s.Pinned))
	}
}

func TestUnpin_RemovesOnlyMatching(t *testing.T) {
	s := newTestState(t, "p1", "us-west-2")
	r1 := ResourceRef{Service: "ec2", Resource: "i-0abc", Profile: "p1", Region: "us-west-2"}
	r2 := ResourceRef{Service: "s3", Resource: "my-bucket", Profile: "p1", Region: "us-west-2"}
	_ = s.Pin(r1)
	_ = s.Pin(r2)

	if err := s.Unpin("ec2", "i-0abc"); err != nil {
		t.Fatalf("Unpin: %v", err)
	}
	if len(s.Pinned) != 1 || s.Pinned[0] != r2 {
		t.Errorf("expected only r2 to remain, got %+v", s.Pinned)
	}
}

func TestPinsFor_FiltersByProfileAndRegion(t *testing.T) {
	s := newTestState(t, "p1", "us-west-2")
	s.Pinned = []ResourceRef{
		{Service: "ec2", Resource: "i-aaa", Profile: "p1", Region: "us-west-2"},
		{Service: "ec2", Resource: "i-bbb", Profile: "p1", Region: "us-east-1"},
		{Service: "ec2", Resource: "i-ccc", Profile: "p2", Region: "us-west-2"},
	}
	got := s.PinsFor()
	if len(got) != 1 || got[0].Resource != "i-aaa" {
		t.Errorf("expected only i-aaa, got %+v", got)
	}
}

func TestPinsFor_EmptyRegionReturnsAllProfileMatches(t *testing.T) {
	s := newTestState(t, "p1", "")
	s.Pinned = []ResourceRef{
		{Service: "ec2", Resource: "i-aaa", Profile: "p1", Region: "us-west-2"},
		{Service: "ec2", Resource: "i-bbb", Profile: "p1", Region: "us-east-1"},
		{Service: "ec2", Resource: "i-ccc", Profile: "p2", Region: "us-west-2"},
	}
	got := s.PinsFor()
	if len(got) != 2 {
		t.Errorf("expected 2 (both p1), got %d: %+v", len(got), got)
	}
}

func TestMode_String(t *testing.T) {
	if DryRun.String() != "DRY-RUN" {
		t.Errorf("DryRun.String = %q, want DRY-RUN", DryRun.String())
	}
	if Apply.String() != "APPLY" {
		t.Errorf("Apply.String = %q, want APPLY", Apply.String())
	}
}
```

- [ ] **Step 2: Run tests**

```bash
go test ./internal/session -v
```

Expected: all 7 tests PASS.

- [ ] **Step 3: Commit**

```bash
git add internal/session/state_test.go
git commit -m "test(session): pinned round-trip, idempotency, filtering"
```

---

### Task 10: ClientPool — add 11 new GetXClient methods

**Files:**
- Modify: `internal/aws/client.go`

- [ ] **Step 1: Add the new imports**

In the import block at the top of `internal/aws/client.go`, add (preserving existing imports):

```go
	"github.com/aws/aws-sdk-go-v2/service/cloudformation"
	"github.com/aws/aws-sdk-go-v2/service/cloudtrail"
	"github.com/aws/aws-sdk-go-v2/service/cloudwatch"
	"github.com/aws/aws-sdk-go-v2/service/cloudwatchlogs"
	"github.com/aws/aws-sdk-go-v2/service/configservice"
	"github.com/aws/aws-sdk-go-v2/service/eks"
	"github.com/aws/aws-sdk-go-v2/service/elasticloadbalancingv2"
	"github.com/aws/aws-sdk-go-v2/service/guardduty"
	"github.com/aws/aws-sdk-go-v2/service/lambda"
	"github.com/aws/aws-sdk-go-v2/service/rds"
	"github.com/aws/aws-sdk-go-v2/service/route53"
	"github.com/aws/aws-sdk-go-v2/service/sts"
```

- [ ] **Step 2: Add new sync.Map fields to ClientPool**

Inside the `ClientPool` struct, add these fields after the existing service maps:

```go
	cloudwatchClients     sync.Map
	cloudwatchLogsClients sync.Map
	eksClients            sync.Map
	rdsClients            sync.Map
	lambdaClients         sync.Map
	elbClients            sync.Map
	cfnClients            sync.Map
	route53Clients        sync.Map // global service; key "_global_"
	cloudtrailClients     sync.Map
	guarddutyClients      sync.Map
	configClients         sync.Map
	stsClients            sync.Map // global; key "_global_"
```

- [ ] **Step 3: Append a getter for each service**

Append the following methods to the end of `internal/aws/client.go`. The template mirrors `GetEC2Client` exactly. Use the existing `cp.mu.Lock()` pattern from `client.go:49-70`.

For brevity, here is the canonical template; the engineer must repeat it for each service. The full block is shown for CloudWatch; replicate for CloudWatchLogs (`cloudwatchlogs`), EKS (`eks`), RDS (`rds`), Lambda (`lambda`), ELBv2 (`elasticloadbalancingv2` → suggested method name `GetELBClient`), CloudFormation (`cloudformation` → `GetCFNClient`), CloudTrail (`cloudtrail`), GuardDuty (`guardduty`), ConfigService (`configservice` → `GetConfigServiceClient`):

```go
// GetCloudWatchClient returns a cached CloudWatch client for the given region.
func (cp *ClientPool) GetCloudWatchClient(region string) *cloudwatch.Client {
	if v, ok := cp.cloudwatchClients.Load(region); ok {
		return v.(*cloudwatch.Client)
	}
	cp.mu.Lock()
	defer cp.mu.Unlock()
	if v, ok := cp.cloudwatchClients.Load(region); ok {
		return v.(*cloudwatch.Client)
	}
	regionCfg := cp.baseConfig.Copy()
	regionCfg.Region = region
	client := cloudwatch.NewFromConfig(regionCfg)
	cp.cloudwatchClients.Store(region, client)
	return client
}
```

For Route 53 (global service), use the IAM pattern (`GetIAMClient` at `client.go:118`):

```go
// GetRoute53Client returns a cached Route 53 client (global service).
func (cp *ClientPool) GetRoute53Client() *route53.Client {
	const key = "_global_"
	if v, ok := cp.route53Clients.Load(key); ok {
		return v.(*route53.Client)
	}
	cp.mu.Lock()
	defer cp.mu.Unlock()
	if v, ok := cp.route53Clients.Load(key); ok {
		return v.(*route53.Client)
	}
	client := route53.NewFromConfig(cp.baseConfig)
	cp.route53Clients.Store(key, client)
	return client
}
```

For STS (also global, used for caller identity):

```go
// GetSTSClient returns a cached STS client. STS is regional but
// CloudPilot only needs it for GetCallerIdentity which works against
// the base config region.
func (cp *ClientPool) GetSTSClient() *sts.Client {
	const key = "_global_"
	if v, ok := cp.stsClients.Load(key); ok {
		return v.(*sts.Client)
	}
	cp.mu.Lock()
	defer cp.mu.Unlock()
	if v, ok := cp.stsClients.Load(key); ok {
		return v.(*sts.Client)
	}
	client := sts.NewFromConfig(cp.baseConfig)
	cp.stsClients.Store(key, client)
	return client
}
```

Final method-name list to add: `GetCloudWatchClient(region)`, `GetCloudWatchLogsClient(region)`, `GetEKSClient(region)`, `GetRDSClient(region)`, `GetLambdaClient(region)`, `GetELBClient(region)`, `GetCFNClient(region)`, `GetRoute53Client()`, `GetCloudTrailClient(region)`, `GetGuardDutyClient(region)`, `GetConfigServiceClient(region)`, `GetSTSClient()`.

- [ ] **Step 4: Verify build**

```bash
go build ./...
```

Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add internal/aws/client.go
git commit -m "feat(client): add 12 new GetXClient methods for SRE services"
```

---

### Task 11: IAM simulate — interface, types, failing test

**Files:**
- Create: `internal/aws/iam_simulate.go`
- Create: `internal/aws/iam_simulate_test.go`

- [ ] **Step 1: Write iam_simulate.go**

```go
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
```

- [ ] **Step 2: Write the failing test**

```go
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
```

- [ ] **Step 3: Run tests**

```bash
go test ./internal/aws -run TestPopulateCaps -v
```

Expected: both tests PASS.

- [ ] **Step 4: Commit**

```bash
git add internal/aws/iam_simulate.go internal/aws/iam_simulate_test.go
git commit -m "feat(aws): iam_simulate.PopulateCaps with narrow-interface test"
```

---

### Task 12: modal — Modal interface and Stack

**Files:**
- Create: `internal/tui/modal/modal.go`

- [ ] **Step 1: Write modal.go**

```go
// Package modal provides a small modal-overlay stack for the CloudPilot TUI.
// Modals receive every key/mouse message before any underlying view does,
// and may render themselves over the body. AppModel holds one Stack; modals
// are pushed by feature controllers and popped by user dismissal.
package modal

import tea "github.com/charmbracelet/bubbletea"

// Modal is one overlay. It receives messages, may emit commands, and renders
// its own body. When Done returns true the stack pops it on the next Update.
type Modal interface {
	// Update returns the (possibly mutated) modal, a command, and a flag
	// indicating whether the message should also be forwarded to the
	// underlying view. Most modals return false (modal is exclusive).
	Update(msg tea.Msg) (Modal, tea.Cmd, bool)

	// View renders the modal body. The caller is responsible for centering
	// or positioning the result inside the terminal.
	View() string

	// Done reports whether this modal should be popped.
	Done() bool
}

// Stack is a LIFO of Modals. Only the top modal receives input.
type Stack struct {
	items []Modal
}

// Push adds a modal to the top of the stack.
func (s *Stack) Push(m Modal) {
	s.items = append(s.items, m)
}

// Pop removes and returns the top modal, or nil if empty.
func (s *Stack) Pop() Modal {
	n := len(s.items)
	if n == 0 {
		return nil
	}
	top := s.items[n-1]
	s.items = s.items[:n-1]
	return top
}

// Active returns the top modal or nil.
func (s *Stack) Active() Modal {
	if len(s.items) == 0 {
		return nil
	}
	return s.items[len(s.items)-1]
}

// Len returns the stack depth.
func (s *Stack) Len() int { return len(s.items) }

// Update forwards msg to the active modal and returns whether the message
// should also reach the underlying view. If no modal is active, returns
// (nil, true) so the caller dispatches normally.
func (s *Stack) Update(msg tea.Msg) (tea.Cmd, bool) {
	top := s.Active()
	if top == nil {
		return nil, true
	}
	next, cmd, forward := top.Update(msg)
	s.items[len(s.items)-1] = next
	if next.Done() {
		s.Pop()
	}
	return cmd, forward
}
```

- [ ] **Step 2: Verify build**

```bash
go build ./internal/tui/modal
```

Expected: PASS.

- [ ] **Step 3: Commit**

```bash
git add internal/tui/modal/modal.go
git commit -m "feat(modal): Modal interface and Stack for TUI overlay"
```

---

### Task 13: modal — Stack tests

**Files:**
- Create: `internal/tui/modal/modal_test.go`

- [ ] **Step 1: Write the failing tests**

```go
package modal

import (
	"testing"

	tea "github.com/charmbracelet/bubbletea"
)

// fakeModal is a Modal that finishes after one Update call.
type fakeModal struct {
	id     string
	calls  int
	done   bool
	pass   bool // whether to forward msg to underlying
}

func (m *fakeModal) Update(_ tea.Msg) (Modal, tea.Cmd, bool) {
	m.calls++
	m.done = true
	return m, nil, m.pass
}
func (m *fakeModal) View() string { return m.id }
func (m *fakeModal) Done() bool   { return m.done }

func TestStack_PushPop(t *testing.T) {
	s := &Stack{}
	if s.Active() != nil {
		t.Fatalf("empty stack should have nil Active")
	}
	a := &fakeModal{id: "a"}
	b := &fakeModal{id: "b"}
	s.Push(a)
	s.Push(b)
	if s.Len() != 2 {
		t.Errorf("Len=%d, want 2", s.Len())
	}
	if got := s.Active().View(); got != "b" {
		t.Errorf("Active=%q, want b", got)
	}
	popped := s.Pop()
	if popped != b {
		t.Errorf("Pop returned wrong modal")
	}
	if s.Active() != a {
		t.Errorf("Active should be a")
	}
}

func TestStack_UpdateForwardsToTopAndAutoPops(t *testing.T) {
	s := &Stack{}
	a := &fakeModal{id: "a"}
	s.Push(a)
	_, forward := s.Update(tea.KeyMsg{})
	if forward {
		t.Errorf("expected non-forwarding modal to suppress msg")
	}
	if a.calls != 1 {
		t.Errorf("expected 1 call to active modal, got %d", a.calls)
	}
	if s.Len() != 0 {
		t.Errorf("expected stack empty after done modal, len=%d", s.Len())
	}
}

func TestStack_UpdateEmptyForwardsTrue(t *testing.T) {
	s := &Stack{}
	_, forward := s.Update(tea.KeyMsg{})
	if !forward {
		t.Errorf("empty stack should forward msg to underlying view")
	}
}
```

- [ ] **Step 2: Run tests**

```bash
go test ./internal/tui/modal -v
```

Expected: all 3 PASS.

- [ ] **Step 3: Commit**

```bash
git add internal/tui/modal/modal_test.go
git commit -m "test(modal): push/pop, forwarding, auto-pop on Done"
```

---

### Task 14: modal — AuthExpiredModal

**Files:**
- Create: `internal/tui/modal/auth_expired.go`

- [ ] **Step 1: Write the modal**

```go
package modal

import (
	"fmt"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

// AuthExpiredRetryMsg is emitted when the user presses R to retry.
// AppModel handles it by re-issuing the failed fetch.
type AuthExpiredRetryMsg struct{}

// AuthExpiredQuitMsg is emitted when the user presses Q to quit cloudpilot.
type AuthExpiredQuitMsg struct{}

// AuthExpiredModal blocks the UI when AWS credentials have expired and
// prompts the user to run `aws sso login --profile <profile>` then press R.
type AuthExpiredModal struct {
	Profile string
	done    bool
	quit    bool
}

func NewAuthExpired(profile string) *AuthExpiredModal {
	return &AuthExpiredModal{Profile: profile}
}

func (m *AuthExpiredModal) Update(msg tea.Msg) (Modal, tea.Cmd, bool) {
	k, ok := msg.(tea.KeyMsg)
	if !ok {
		return m, nil, false
	}
	switch strings.ToLower(k.String()) {
	case "r":
		m.done = true
		return m, func() tea.Msg { return AuthExpiredRetryMsg{} }, false
	case "q":
		m.done = true
		m.quit = true
		return m, func() tea.Msg { return AuthExpiredQuitMsg{} }, false
	}
	return m, nil, false
}

func (m *AuthExpiredModal) View() string {
	cmd := fmt.Sprintf("aws sso login --profile %s", m.Profile)
	body := fmt.Sprintf(
		"SSO Session Expired\n\nRun this in another terminal, then press R:\n\n    %s\n\n[R] retry    [Q] quit cloudpilot",
		cmd,
	)
	return lipgloss.NewStyle().
		Border(lipgloss.RoundedBorder()).
		Padding(1, 3).
		Render(body)
}

func (m *AuthExpiredModal) Done() bool { return m.done }
func (m *AuthExpiredModal) Quit() bool { return m.quit }
```

- [ ] **Step 2: Verify build**

```bash
go build ./internal/tui/modal
```

Expected: PASS.

- [ ] **Step 3: Commit**

```bash
git add internal/tui/modal/auth_expired.go
git commit -m "feat(modal): AuthExpiredModal with [R] retry / [Q] quit"
```

---

### Task 15: statusbar — mode indicator

**Files:**
- Create: `internal/tui/statusbar.go`

- [ ] **Step 1: Write the helper**

```go
package tui

import (
	"github.com/charmbracelet/lipgloss"

	"github.com/nchillal/cloudpilot/internal/session"
)

// dryRunBadgeStyle renders the DRY-RUN badge in green (safe).
var dryRunBadgeStyle = lipgloss.NewStyle().
	Foreground(lipgloss.Color("#a6e3a1")).
	Bold(true)

// applyBadgeStyle renders the APPLY badge in red (destructive).
var applyBadgeStyle = lipgloss.NewStyle().
	Foreground(lipgloss.Color("#f38ba8")).
	Bold(true)

// RenderModeIndicator returns a colored short string suitable for inclusion
// in the AppModel status bar footer.
//
// Returns an empty string if s is nil (no session yet — e.g., pre-feature).
func RenderModeIndicator(s *session.State) string {
	if s == nil {
		return ""
	}
	if s.Mode == session.Apply {
		return applyBadgeStyle.Render("APPLY")
	}
	return dryRunBadgeStyle.Render("DRY-RUN")
}
```

- [ ] **Step 2: Verify build**

```bash
go build ./internal/tui
```

Expected: PASS (the import of session brings it into the tui package; no use error).

- [ ] **Step 3: Commit**

```bash
git add internal/tui/statusbar.go
git commit -m "feat(tui): RenderModeIndicator status-bar badge"
```

---

### Task 16: banner — read-only banner

**Files:**
- Create: `internal/tui/banner.go`

- [ ] **Step 1: Write the banner helper**

```go
package tui

import (
	"fmt"

	"github.com/charmbracelet/lipgloss"

	"github.com/nchillal/cloudpilot/internal/session"
)

var readOnlyBannerStyle = lipgloss.NewStyle().
	Foreground(lipgloss.Color("#f9e2af")). // yellow
	Border(lipgloss.NormalBorder(), false, false, true, false).
	BorderForeground(lipgloss.Color("#585b70")).
	Width(0).
	Padding(0, 1)

// writeActionPrefixes are IAM action prefixes that imply mutating capability.
// If none of these are present in IAMCaps with a true value, the user is
// considered read-only and the banner is shown.
var writeActionPrefixes = []string{
	"ec2:Reboot", "ec2:Stop", "ec2:Start", "ec2:Terminate",
	"rds:Reboot", "rds:Failover",
	"lambda:Update",
	"eks:Update",
	"cloudformation:Delete", "cloudformation:Cancel", "cloudformation:Continue",
	"elasticloadbalancing:Deregister",
	"guardduty:Archive", "guardduty:Update",
	"route53:Change",
	"secretsmanager:Rotate",
	"sns:Publish",
	"sqs:PurgeQueue",
}

// RenderReadOnlyBanner returns a non-empty banner string for two cases:
//
//   - s.IAMCaps == nil (Simulate* itself failed or not called yet): "IAM detection
//     unavailable" — permissive mode; per-action failures will surface at execute
//     time (spec §8.2 row 3).
//   - s.IAMCaps non-nil but contains no write capability: "Read-only profile" with
//     an aws sts assume-role suggestion (spec §5.4).
//
// Returns empty string when at least one write action is allowed.
func RenderReadOnlyBanner(s *session.State, width int) string {
	if s == nil {
		return ""
	}
	style := readOnlyBannerStyle
	if width > 0 {
		style = style.Width(width)
	}

	if s.IAMCaps == nil {
		return style.Render(
			"IAM detection unavailable — action gating is permissive; failures will surface at execute time.",
		)
	}
	for action, allowed := range s.IAMCaps {
		if !allowed {
			continue
		}
		for _, prefix := range writeActionPrefixes {
			if len(action) >= len(prefix) && action[:len(prefix)] == prefix {
				return "" // user has at least one write action; no banner
			}
		}
	}
	return style.Render(fmt.Sprintf(
		"Read-only profile detected. To enable write actions:\n  aws sts assume-role --role-arn <arn> --role-session-name cloudpilot --profile %s",
		s.Profile,
	))
}
```

- [ ] **Step 2: Verify build**

```bash
go build ./internal/tui
```

Expected: PASS.

- [ ] **Step 3: Commit**

```bash
git add internal/tui/banner.go
git commit -m "feat(tui): RenderReadOnlyBanner suggesting assume-role"
```

---

### Task 17: AppModel — add session and modal stack fields

**Files:**
- Modify: `internal/tui/app.go`

- [ ] **Step 1: Add new imports**

In the import block at the top of `internal/tui/app.go`, add:

```go
	"github.com/nchillal/cloudpilot/internal/aws/awserr"
	"github.com/nchillal/cloudpilot/internal/session"
	"github.com/nchillal/cloudpilot/internal/tui/modal"
```

- [ ] **Step 2: Add fields to AppModel struct**

Inside the `AppModel` struct (around line 63), add these fields after `showHelp bool`:

```go
	// Session-wide state (mode, IAM caps, audit, pinned).
	// Populated after region selection in clientPoolReadyMsg.
	session *session.State

	// Modal overlay stack (auth-expired, typed-confirm, etc.).
	modals modal.Stack
```

- [ ] **Step 3: Verify build**

```bash
go build ./internal/tui
```

Expected: PASS.

- [ ] **Step 4: Commit**

```bash
git add internal/tui/app.go
git commit -m "refactor(app): add session and modal stack fields to AppModel"
```

---

### Task 18: AppModel — populate session after region selection

**Files:**
- Modify: `internal/tui/app.go`

- [ ] **Step 1: Add a new message type**

Near the top of `app.go` with the other navigation messages (around line 22), add:

```go
	// sessionReadyMsg carries the populated session after IAM caps load.
	sessionReadyMsg struct {
		Session *session.State
		Err     error
	}
```

- [ ] **Step 2: Add a tea.Cmd to build the session**

Append to the bottom of `app.go` (before `errorf`). Add to the existing import block: `"github.com/aws/aws-sdk-go-v2/service/sts"`.

```go
// initSession asynchronously builds session.State: caller identity, IAM
// caps, pinned resources, audit log. Errors are non-fatal — the session
// is returned with partial data and inspectors degrade gracefully.
func (m AppModel) initSession() tea.Cmd {
	profile := m.profile
	region := ""
	if len(m.regions) == 1 {
		region = m.regions[0]
	}
	pool := m.clientPool
	return func() tea.Msg {
		ctx := context.Background()
		s, err := session.New(profile, region)
		if err != nil {
			return sessionReadyMsg{Err: err}
		}
		_ = s.LoadPinned() // fail-open
		_ = s.OpenAudit()  // fail-open per spec §8.6

		// Caller identity (best-effort). Pass a non-nil empty input per SDK convention.
		stsClient := pool.GetSTSClient()
		ident, err := stsClient.GetCallerIdentity(ctx, &sts.GetCallerIdentityInput{})
		if err == nil && ident.Arn != nil {
			s.IAMArn = *ident.Arn
		}

		// IAM caps (best-effort). If callerArn is empty we can't simulate;
		// leave caps nil → "IAM detection unavailable" banner (spec §8.2).
		if s.IAMArn != "" {
			caps, err := awsClient.PopulateCaps(ctx, pool.GetIAMClient(), s.IAMArn, awsClient.SREActions)
			if err != nil {
				// Distinguish: AccessDenied on Simulate* itself means caps are
				// permanently unavailable for this session → permissive mode
				// (all actions enabled, banner explains the situation). Any
				// other error is transient — also permissive but worth logging.
				// Either way we leave s.IAMCaps nil so RenderReadOnlyBanner
				// renders the "IAM detection unavailable" message.
				_ = err
			} else {
				s.IAMCaps = caps
			}
		}
		return sessionReadyMsg{Session: s}
	}
}

// classifyAndModal converts an err into an auth-expired modal push if applicable.
// Returns true if the error was handled (caller should not display it again).
func (m *AppModel) classifyAndModal(err error) bool {
	if err == nil {
		return false
	}
	if awserr.Classify(err) == awserr.AuthExpired {
		m.modals.Push(modal.NewAuthExpired(m.profile))
		return true
	}
	return false
}
```

- [ ] **Step 3: Trigger initSession after RegionsSelectedMsg**

**IMPORTANT — do all three edits below as one transactional change, then build once.** Editing them in isolation leaves the file in a state where `launchFeature` has wrong arity.

Edit (a) — `RegionsSelectedMsg` case in `Update` (around line 220):

```go
		// before
		case RegionsSelectedMsg:
			m.regions = msg.Regions
			return m.launchFeature()

		// after
		case RegionsSelectedMsg:
			m.regions = msg.Regions
			// Kick off session init in parallel; the feature launches immediately
			// and the session populates as background work completes. Inspectors
			// that need IAMCaps must handle nil during the gap.
			return m.launchFeature(m.initSession())
```

Edit (b) — `launchFeature` signature at line ~303:

```go
// before
func (m AppModel) launchFeature() (AppModel, tea.Cmd) {

// after
func (m AppModel) launchFeature(extraCmds ...tea.Cmd) (AppModel, tea.Cmd) {
```

Edit (c) — every `return m, ctrl.Init()` inside `launchFeature` (8 sites). Change each to:

```go
			return m, tea.Batch(append([]tea.Cmd{ctrl.Init()}, extraCmds...)...)
```

After all three edits are made, run `go build ./...` once.

- [ ] **Step 4: Handle sessionReadyMsg in Update**

After the `clientPoolReadyMsg` case (around line 207), add:

```go
		case sessionReadyMsg:
			if msg.Err != nil {
				if !m.classifyAndModal(msg.Err) {
					m.err = msg.Err
				}
				return m, nil
			}
			m.session = msg.Session
			return m, nil
```

- [ ] **Step 5: Verify build**

```bash
go build ./...
```

Expected: PASS. (Existing controllers don't yet accept session — that comes in Task 20.)

- [ ] **Step 6: Commit**

```bash
git add internal/tui/app.go
git commit -m "feat(app): kick off session init alongside feature launch"
```

---

### Task 19: AppModel — wire modal stack into Update and View

**Files:**
- Modify: `internal/tui/app.go`

- [ ] **Step 1: Add modal short-circuit as the first lines inside the existing `case tea.KeyMsg:` arm**

Locate `case tea.KeyMsg:` inside `Update` (currently `app.go:139`). The arm currently begins:

```go
		case tea.KeyMsg:
			// Help overlay is modal — only allow "?" and "ctrl+c" while shown.
			if m.showHelp {
				switch msg.String() {
				case "?":
					m.showHelp = false
				case "ctrl+c":
					return m, tea.Quit
				}
				return m, nil
			}
```

Insert the modal short-circuit **above** the help-overlay block (modals are more urgent than help; if both are active a modal wins). The modified arm becomes:

```go
		case tea.KeyMsg:
			// Modal overlay takes input precedence over everything except ctrl+c
			// and the help overlay short-circuit below.
			if m.modals.Active() != nil {
				if msg.String() == "ctrl+c" {
					return m, tea.Quit
				}
				cmd, _ := m.modals.Update(msg)
				return m, cmd
			}
			// Help overlay is modal — only allow "?" and "ctrl+c" while shown.
			if m.showHelp {
				switch msg.String() {
				case "?":
					m.showHelp = false
				case "ctrl+c":
					return m, tea.Quit
				}
				return m, nil
			}
```

No other restructuring. Do NOT duplicate the `case tea.KeyMsg:` arm. The remainder of the arm (`switch msg.String() { case "ctrl+c": ... case "?": ... }`) stays untouched.

- [ ] **Step 2: Handle modal-emitted retry message**

Add a new case in the outer type switch in `Update` (next to the existing message cases):

```go
		case modal.AuthExpiredRetryMsg:
			// Re-issue the failed fetch. If the user was in StateLoadingRegions
			// (most common), re-dispatch fetchRegions. Otherwise dispatch
			// session init.
			if m.clientPool == nil {
				m.state = StateLoadingRegions
				m.loadingMsg = "Retrying after re-auth..."
				return m, tea.Batch(m.spinner.Tick, m.fetchRegions())
			}
			return m, m.initSession()

		case modal.AuthExpiredQuitMsg:
			return m, tea.Quit
```

- [ ] **Step 3: Render the modal in View**

In `View()` (around line 366), before the help-overlay short-circuit, add modal handling:

```go
func (m AppModel) View() string {
	if m.showHelp {
		return m.renderHelp()
	}

	body := m.renderBody()
	// If a modal is active, overlay it over the body (centered).
	if active := m.modals.Active(); active != nil {
		modalView := active.View()
		body = lipgloss.Place(m.width, m.height-layoutChrome,
			lipgloss.Center, lipgloss.Center,
			modalView,
		)
	}

	breadcrumb := m.buildBreadcrumb()
	footer := renderFooter(m.contextFooter(), m.width)
	return renderLayout(breadcrumb, body, footer, m.width, m.height)
}
```

Note: `lipgloss` is already imported.

- [ ] **Step 4: Replace ad-hoc SSO renew detection in clientPoolReadyMsg**

Locate the existing `case clientPoolReadyMsg:` (around line 181-207). Replace the `IsSSORenewError(msg.Err)` branch:

```go
		case clientPoolReadyMsg:
			if msg.Err != nil {
				if m.classifyAndModal(msg.Err) {
					return m, nil
				}
				m.err = msg.Err
				m.state = StateProfiles
				return m, nil
			}
			// ... unchanged from here
```

Note: this removes the inline `ssoLoginCmd` invocation. The user now triggers it manually by running `aws sso login` in another terminal and pressing R in the modal. This is the explicit UX from spec §8.3 ("Run this in another terminal, then press R").

If you want to preserve the convenience of automatic `aws sso login` invocation as an option, add it to AuthExpiredModal as a `[L] login automatically` key in a follow-up; out of scope for Plan 0.

- [ ] **Step 5: Verify build and run existing tests**

```bash
go build ./...
go test ./internal/tui
```

Expected: build PASSes; existing tui tests PASS.

- [ ] **Step 6: Commit**

```bash
git add internal/tui/app.go
git commit -m "refactor(app): modal stack + classifyAndModal replace SSO heuristic"
```

---

### Task 20: FeatureController — accept session via constructor

**Files:**
- Modify: `internal/tui/feature.go` (doc comment only)
- Modify: `internal/tui/ec2_controller.go`
- Modify: `internal/tui/subnets_controller.go`
- Modify: `internal/tui/paramstore_controller.go`
- Modify: `internal/tui/secretsmanager_controller.go`
- Modify: `internal/tui/ebs_controller.go`
- Modify: `internal/tui/iam_controller.go`
- Modify: `internal/tui/s3_controller.go`
- Modify: `internal/tui/kms_controller.go`
- Modify: `internal/tui/app.go` (launchFeature call sites)

- [ ] **Step 1: Update feature.go doc comment**

Replace the doc block above `FeatureController`:

```go
// FeatureController is implemented by each top-level feature (EC2, Subnets,
// ConfigViewer, EBSStorage). It owns its own internal state machine so that
// app.go only dispatches to the active feature, not to individual substates.
//
// Constructors accept *session.State as the final argument. The session
// carries dry-run/apply mode, IAM capability cache, pinned resources, and
// the audit writer. New controllers may pass nil during construction if
// they do not yet use the session (Plan 0 wires the parameter without
// requiring all controllers to consume it).
```

- [ ] **Step 2: Add `sess *session.State` to each existing constructor**

**Sequencing note:** Steps 2 and 3 change 8 constructor signatures and 8 `launchFeature` call sites. Build will be red until **all 16 edits** are complete. Do not run `go build` between sub-steps; run it once at Step 4. Use a single editor session and search-replace if available.

For each of the eight controller files, change the constructor signature to add `sess *session.State` as the final parameter, and store it in a `sess *session.State` field on the struct. Example for `ec2_controller.go`:

```go
// before
func NewEC2Controller(pool *awsClient.ClientPool, regions []string, cfg *config.Config) *EC2Controller {

// after
func NewEC2Controller(pool *awsClient.ClientPool, regions []string, cfg *config.Config, sess *session.State) *EC2Controller {
```

Add the field on the struct:

```go
type EC2Controller struct {
	// ... existing fields ...
	sess *session.State
}
```

Assign in the constructor body:

```go
	return &EC2Controller{
		// ... existing fields ...
		sess: sess,
	}
```

Repeat for `NewSubnetsController`, `NewParamStoreController`, `NewSecretsManagerController`, `NewEBSController`, `NewIAMController`, `NewS3Controller`, `NewKMSController`. The field name is `sess` in every case for consistency.

- [ ] **Step 3: Update `launchFeature` call sites in app.go**

Each `case` in the switch (around lines 304-360) currently calls a constructor without `sess`. Update each to pass `m.session`:

```go
		case "ec2":
			ctrl := NewEC2Controller(m.clientPool, m.regions, m.config, m.session)
			// ... unchanged
```

Repeat for all eight cases. Note: at the moment `m.session` may be `nil` because `initSession` is in flight when `launchFeature` runs. Controllers must handle `sess == nil` gracefully (treat as "no caps, no audit, no pinned").

- [ ] **Step 4: Verify build and tests**

```bash
go build ./...
go test ./...
```

Expected: PASS. No new tests required — the parameter is accepted but unused in existing controllers.

- [ ] **Step 5: Commit**

```bash
git add internal/tui
git commit -m "refactor(controllers): plumb *session.State through constructors"
```

---

### Task 21: main.go — defer audit close

**Files:**
- Modify: `main.go`

- [ ] **Step 1: Read main.go to see the current shape**

(Engineer: open `main.go` first; the exact structure depends on the current file.)

- [ ] **Step 2: Add an exported AppModel.Close method**

Append to `internal/tui/app.go`:

```go
// Close releases AppModel-owned resources (audit log). Safe to call on a
// type-asserted value from Program.Run() — Close only releases file
// handles via session.Close, no AppModel mutation is required to persist.
func (m AppModel) Close() error {
	if m.session == nil {
		return nil
	}
	return m.session.Close(context.Background())
}
```

Value receiver is intentional: `tea.NewProgram(AppModel{...})` passes by value, and bubbletea's eventLoop preserves the final value via `Program.Run()`'s return. The Close path only releases an `*audit.Writer` (already a pointer with internal mutex), so a value copy is fine.

- [ ] **Step 3: Hook into main.go shutdown**

In `main.go`, locate the call to `tea.NewProgram(...).Run()`. Capture the returned model and call Close, **logging any error to stderr** (silent fail-open here would mask a stuck audit file handle):

```go
final, err := p.Run()
if err != nil {
    log.Fatal(err)
}
if m, ok := final.(tui.AppModel); ok {
    if closeErr := m.Close(); closeErr != nil {
        fmt.Fprintf(os.Stderr, "cloudpilot: shutdown: %v\n", closeErr)
    }
}
```

Add `"fmt"` and `"os"` to main.go imports if not already present.

- [ ] **Step 4: Verify build and run**

```bash
go build ./...
./cloudpilot --help 2>/dev/null || true   # just exercise startup path
```

Expected: build PASS.

- [ ] **Step 5: Commit**

```bash
git add main.go internal/tui/app.go
git commit -m "feat(main): defer session.Close for audit log flush on exit"
```

---

### Task 22: Status-bar mode indicator in footer

**Files:**
- Modify: `internal/tui/app.go` (contextFooter)

- [ ] **Step 1: Append mode indicator to context footer**

Locate `contextFooter` (around line 424). Wrap the existing return values to prepend the mode indicator when a session exists:

```go
func (m AppModel) contextFooter() string {
	base := m.contextFooterBase()
	mode := RenderModeIndicator(m.session)
	if mode == "" {
		return base
	}
	return mode + "  " + base
}

// contextFooterBase is the existing contextFooter body — rename the old
// function and have the new contextFooter call it.
func (m AppModel) contextFooterBase() string {
	// ... existing switch-on-state body
}
```

- [ ] **Step 2: Verify build**

```bash
go build ./...
```

Expected: PASS.

- [ ] **Step 3: Commit**

```bash
git add internal/tui/app.go
git commit -m "feat(app): status-bar shows DRY-RUN/APPLY mode indicator"
```

---

### Task 23: Read-only banner in renderBody

**Files:**
- Modify: `internal/tui/app.go` (renderBody)

- [ ] **Step 1: Inject banner above body content for StateFeature**

Locate `renderBody` (around line 379). Modify the `StateFeature` arm:

```go
		case StateFeature:
			if m.activeFeature != nil {
				banner := RenderReadOnlyBanner(m.session, m.width)
				if banner == "" {
					return m.activeFeature.View()
				}
				return banner + "\n" + m.activeFeature.View()
			}
```

- [ ] **Step 2: Verify build**

```bash
go build ./...
```

Expected: PASS.

- [ ] **Step 3: Commit**

```bash
git add internal/tui/app.go
git commit -m "feat(app): show read-only banner above feature view"
```

---

### Task 24: Convention doc for hand-rolled fakes

**Files:**
- Create: `docs/superpowers/conventions/testing.md`

- [ ] **Step 1: Write the convention doc**

```markdown
# CloudPilot Testing Conventions

This document codifies the test patterns used in CloudPilot. Plans 1–6 of
the SRE feature set rely on these conventions; deviating creates churn.

## Layers

| Layer | What | Where |
|---|---|---|
| Pure logic | Type/value transformations | `*_test.go` next to the code |
| AWS interaction | Inspector + Action behavior, with a fake SDK client | `*_test.go` next to the code |
| TUI Update | Bubble Tea Update state transitions | `*_test.go` in `internal/tui` |
| Integration (opt-in) | Read-only against a real AWS sandbox | `*_test.go` with `//go:build integration` |

## Hand-rolled fakes against narrow interfaces

CloudPilot does **not** use `gomock` / `testify/mock`. Each file that calls
the AWS SDK defines a small interface containing only the SDK methods it
actually uses, then accepts the interface as a parameter. Tests substitute
a hand-rolled fake struct.

### Why

- Tiny interfaces are stable; they don't grow when the SDK adds methods.
- Hand-rolled fakes produce clear failure messages.
- No mocking-framework dependency.

### Example: `internal/aws/iam_simulate.go`

```go
// Production code defines the interface and accepts it.
type SimActionsClient interface {
    SimulatePrincipalPolicy(ctx context.Context,
        in *iam.SimulatePrincipalPolicyInput,
        opts ...func(*iam.Options),
    ) (*iam.SimulatePrincipalPolicyOutput, error)
}

func PopulateCaps(ctx context.Context, c SimActionsClient, ...) (map[string]bool, error) {
    // ... calls c.SimulatePrincipalPolicy ...
}
```

```go
// Test defines a fake satisfying the interface.
type fakeSimClient struct {
    calls []iam.SimulatePrincipalPolicyInput
    resp  func(in *iam.SimulatePrincipalPolicyInput) (*iam.SimulatePrincipalPolicyOutput, error)
}

func (f *fakeSimClient) SimulatePrincipalPolicy(_ context.Context,
    in *iam.SimulatePrincipalPolicyInput, _ ...func(*iam.Options),
) (*iam.SimulatePrincipalPolicyOutput, error) {
    f.calls = append(f.calls, *in)
    return f.resp(in)
}
```

Tests record calls on `f.calls` for assertion, and inject behavior via the
`resp` function field.

## Bubble Tea Update tests

Test transitions and key-bindings directly against `Update(model, msg)`. Do
**not** snapshot-test `View()` output — ANSI codes, terminal-width line
breaks, and lipgloss styling make snapshots brittle. Assert on substrings
or structured render output instead. Example: `internal/tui/instances_test.go`.

## Table-driven tests

Prefer table-driven tests for any function with multiple branches.
`internal/aws/awserr/classify_test.go` has 30+ cases in one table.

## Integration tests

Gated by `//go:build integration`. Skip if the `CLOUDPILOT_INT_PROFILE`
env var is unset, so non-AWS contributors can run `go test ./...`.

```go
//go:build integration

package myservice

import (
    "os"
    "testing"
)

func TestList_Real(t *testing.T) {
    profile := os.Getenv("CLOUDPILOT_INT_PROFILE")
    if profile == "" {
        t.Skip("set CLOUDPILOT_INT_PROFILE to run integration tests")
    }
    // ...
}
```
```

- [ ] **Step 2: Verify file exists**

```bash
ls docs/superpowers/conventions/testing.md
```

- [ ] **Step 3: Commit**

```bash
git add docs/superpowers/conventions/testing.md
git commit -m "docs: hand-rolled fake convention for inspector AWS tests"
```

---

### Task 25: Manual smoke test

**Files:** none.

- [ ] **Step 1: Build and run**

```bash
go build -o cloudpilot
./cloudpilot
```

- [ ] **Step 2: Verify the foundation behaviors**

Walk through each of the following:

1. Select a profile and a single region. Open any inspector (e.g., EC2).
2. **Status bar shows `DRY-RUN`** in green at the right of the footer. PASS / FAIL?
3. **No regressions** in EC2 inspector navigation, search, sort, detail view, refresh.
4. Force credential expiry: `unset AWS_PROFILE; rm -rf ~/.aws/sso/cache/*` (or equivalent), launch again.
5. **AuthExpired modal appears** with `[R] retry  [Q] quit cloudpilot` text. Run `aws sso login` in another terminal, press R, verify the app continues to region selection. PASS / FAIL?
6. **`~/.cloudpilot/audit.jsonl`** has been created (empty is fine — no actions yet). Verify with `ls -la ~/.cloudpilot/`.
7. **`~/.cloudpilot/pinned.json`** does NOT exist yet (no pins). Verify.
8. Switch to a profile with no write permissions (or one where `iam:SimulatePrincipalPolicy` returns no allows for `SREActions`). Banner appears above the inspector body with the `aws sts assume-role` suggestion. PASS / FAIL?
9. Quit cleanly with `q` from the main menu. Verify `~/.cloudpilot/audit.jsonl` is still readable (file handle closed).

- [ ] **Step 3: Document any failures**

If any check failed, create a follow-up issue or fix before Plan 1.

- [ ] **Step 4: Final commit (if checklist required adjustments)**

Otherwise no commit; Plan 0 is complete.

---

## Self-Review Checklist

Run through the spec sections this plan covers:

- §6.2 package layout — `internal/session`, `internal/audit`, `internal/aws/awserr` packages exist ✓
- §6.3 key types — `Mode`, `State`, `ResourceRef` exist ✓
- §6.6 audit log — JSONL writer exists, path `~/.cloudpilot/audit.jsonl` ✓
- §8.1 error taxonomy — 7 Categories, table-driven test with 30+ cases ✓
- §8.2 IAM degradation — `IAMCaps` populated; nil-map → "IAM detection unavailable" banner (3-state RenderReadOnlyBanner); per-action failures surface at execute time in Plans 2+ ✓
- §8.3 credential lifecycle — `AuthExpiredModal` with `[R] retry  [Q] quit` ✓
- §8.6 audit fail-open — Open returns error but session.OpenAudit caller ignores via `_ = ` ✓
- §9.2 mock strategy — hand-rolled fake example in iam_simulate_test ✓, documented in conventions ✓
- §9.4 critical tests — awserr.Classify, audit concurrent-write, IAM simulate batching are all covered ✓

Items deferred (intentional; later plans):

- DRY-RUN safety contract test for concrete Actions — Plan 2 (no Actions exist yet in Plan 0)
- `triage.Aggregator.Snapshot` partial-success test — Plan 1
- Bulk action partial failure — Plan 2
- Panic safety wrapper — Plan 2 (when Action execution starts mutating state)
- ConfigService client — added in Task 10 ClientPool extension ✓

---

## Out of Scope (Plan 0)

- Triage Console UI — Plan 1
- Action Pad menu, typed-confirm modal, blast-radius preview — Plan 2
- Any of the 9 new service inspectors — Plans 3, 4
- Global `/` search, pinned-resources view UI, recent-changes panel — Plan 5
- Inspector enhancements (EC2 alarm badges, S3 public flag, etc.) — Plan 6

---

## Known Issues to Fix in Plan 1

These were identified during devil's-advocate review of Plan 0 but defer cleanly because no Plan 0 code consumes the affected paths:

1. **Session not invalidated on profile/region change.** `goBack()` (`app.go:443`) transitions back to `StateProfiles` or `StateRegions` without clearing `m.session`. Plan 0 has no consumers of `m.session.IAMCaps`, so the stale cache is harmless. Plan 1's Triage Console *does* consume it — Plan 1 must add session invalidation in `goBack` and re-dispatch `initSession` on the next region selection.

2. **Pinned-file race across concurrent cloudpilot processes.** `SavePinned()` uses atomic write-temp-rename but does not `flock` the file. Two processes Pin()-ing simultaneously will last-writer-win. Spec §7.8 does not require multi-process safety, but if users run multiple TUIs the silent pin-loss is surprising. Plan 5 (pinned UI) should add `golang.org/x/sys/unix` `flock` around the read-modify-write.

3. **`SREActions` allow-list rots.** Currently hand-curated in `iam_simulate.go`. Each new mutating inspector means a code change in two places. Plan 2 (Action Pad framework) should decentralize via per-Action `RequiredIAM() []string` and have a session-level aggregator collect the union from all registered Actions.

4. **Audit JSONL atomicity assumes ≤512B per entry.** POSIX `O_APPEND` guarantees concurrent appends within PIPE_BUF (512 on macOS) don't interleave. A long ARN + long error message can exceed 512B and interleave under contention. Add a length check + `flock` fallback in Plan 2 when bulk-action audit volume grows.

5. **`RenderReadOnlyBanner` is O(actions × prefixes) per render.** ~370 comparisons per frame; not a concern at typical render rates. Cache on `session.State` if profiling shows it matters in Plan 6 or later.

---

## Execution Notes

- **Commit cadence:** every task ends with a commit. 25 tasks ≈ 25 commits. If a task's tests fail unexpectedly, fix in-place; do not roll a commit forward with red tests.
- **Test discipline:** TDD where the test is the spec (Tasks 3, 7, 9, 11, 13). For pure scaffolding (Task 2, 6, 8, 12) the test follows in the next task.
- **The in-flight EC2 detail work** (precondition 1) should be its own commit *before* Task 1. Do not bundle it into Plan 0 commits.
- **Build discipline:** run `go build ./...` at the end of every task. Tasks 18 and 20 have explicit notes about transitional red states — only those two tasks tolerate intermediate broken builds within their own steps.
