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
