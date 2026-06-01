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
