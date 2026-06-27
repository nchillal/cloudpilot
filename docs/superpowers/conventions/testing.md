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
