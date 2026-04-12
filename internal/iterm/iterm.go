// Package iterm provides iTerm2 AppleScript integration for opening
// multi-pane SSH sessions with broadcast input on macOS.
package iterm

import (
	"fmt"
	"math"
	"net"
	"os"
	"os/exec"
	"regexp"
	"runtime"
	"strings"
)

// Session represents a single SSH target to open in an iTerm2 pane.
type Session struct {
	InstanceID string
	IPAddress  string
	Profile    string
	Region     string
}

var instanceIDPattern = regexp.MustCompile(`^i-[0-9a-f]{8,17}$`)

// ValidateSession checks that the session has valid InstanceID and IP.
func ValidateSession(s Session) error {
	if s.InstanceID == "" {
		return fmt.Errorf("empty instance ID")
	}
	if !instanceIDPattern.MatchString(s.InstanceID) {
		return fmt.Errorf("invalid instance ID format: %s", s.InstanceID)
	}
	if s.IPAddress != "" && net.ParseIP(s.IPAddress) == nil {
		return fmt.Errorf("invalid IP address for %s: %s", s.InstanceID, s.IPAddress)
	}
	return nil
}

// IsITermInstalled reports whether iTerm2 is present at its standard path.
func IsITermInstalled() bool {
	if runtime.GOOS != "darwin" {
		return false
	}
	_, err := os.Stat("/Applications/iTerm.app")
	return err == nil
}

// IsITermRunning reports whether an iTerm2 process is currently active.
func IsITermRunning() bool {
	if runtime.GOOS != "darwin" {
		return false
	}
	out, err := exec.Command("osascript", "-e",
		`tell application "System Events" to (name of processes) contains "iTerm2"`).Output()
	if err != nil {
		return false
	}
	return strings.TrimSpace(string(out)) == "true"
}

// gridLayout calculates the number of rows and columns for n panes.
func gridLayout(n int) (rows, cols int) {
	cols = int(math.Ceil(math.Sqrt(float64(n))))
	rows = int(math.Ceil(float64(n) / float64(cols)))
	return
}

// sshCommand returns the shell command string for connecting to a session.
func sshCommand(s Session, sshMethod, sshUser string) string {
	switch sshMethod {
	case "ssh":
		return fmt.Sprintf("ssh %s@%s", sshUser, s.IPAddress)
	default: // "ssm"
		return fmt.Sprintf("aws ssm start-session --target %s --profile %s --region %s",
			s.InstanceID, s.Profile, s.Region)
	}
}

// paneIndex maps a grid position (col, row) to a 0-based index into sessions.
// Sessions are filled column-major: all rows of column 0 first, then column 1, etc.
func paneIndex(col, row, rows int) int {
	return col*rows + row
}

// BuildAppleScript generates a single AppleScript that creates an iTerm2 tab,
// splits it into the required grid of panes, writes SSH commands, and enables
// broadcast input across all panes.
//
// The script is designed to be executed as one atomic osascript invocation to
// avoid timing races between multiple calls.
func BuildAppleScript(sessions []Session, sshMethod, sshUser string) string {
	if len(sessions) == 0 {
		return ""
	}

	n := len(sessions)
	rows, cols := gridLayout(n)
	var b strings.Builder

	w := func(indent int, format string, args ...any) {
		b.WriteString(strings.Repeat("    ", indent))
		fmt.Fprintf(&b, format, args...)
		b.WriteByte('\n')
	}

	// sessionVar returns the AppleScript variable name for a session at a
	// given grid position. The session index (0-based) determines the variable
	// name: session1, session2, ...
	sessionVar := func(idx int) string {
		return fmt.Sprintf("session%d", idx+1)
	}

	w(0, `tell application "iTerm2"`)
	w(1, "activate")
	w(1, "tell current window")
	w(2, "create tab with default profile")
	w(2, "tell current tab")

	// The new tab starts with one session. Grab it at the tab level.
	w(3, "set %s to current session", sessionVar(0))
	w(3, "tell %s", sessionVar(0))
	w(4, "write text %q", sshCommand(sessions[0], sshMethod, sshUser))
	w(3, "end tell")

	// Phase 1: Create column anchors by splitting session at (0,0) vertically.
	// After each vertical split, the new session appears to the right.
	// colAnchor[c] holds the 0-based session index that anchors column c.
	colAnchor := make([]int, cols)
	colAnchor[0] = 0

	for c := 1; c < cols; c++ {
		// The sessions index for (col=c, row=0) in column-major order.
		idx := paneIndex(c, 0, rows)
		if idx >= n {
			// Fewer sessions than full grid; this column is empty.
			break
		}
		parent := colAnchor[c-1]
		colAnchor[c] = idx

		w(3, "tell %s", sessionVar(parent))
		w(4, "set %s to (split vertically with default profile)", sessionVar(idx))
		w(3, "end tell")
		w(3, "tell %s", sessionVar(idx))
		w(4, "write text %q", sshCommand(sessions[idx], sshMethod, sshUser))
		w(3, "end tell")
	}

	// Phase 2: For each column, split the column anchor horizontally to create rows.
	for c := 0; c < cols; c++ {
		anchor := colAnchor[c]
		prev := anchor
		for r := 1; r < rows; r++ {
			idx := paneIndex(c, r, rows)
			if idx >= n {
				break
			}
			w(3, "tell %s", sessionVar(prev))
			w(4, "set %s to (split horizontally with default profile)", sessionVar(idx))
			w(3, "end tell")
			w(3, "tell %s", sessionVar(idx))
			w(4, "write text %q", sshCommand(sessions[idx], sshMethod, sshUser))
			w(3, "end tell")
			prev = idx
		}
	}

	w(2, "end tell") // end tell current tab
	w(1, "end tell") // end tell current window
	w(0, "end tell") // end tell iTerm2

	// Enable broadcast input via Cmd+Opt+I keyboard shortcut.
	// This is more reliable than clicking menu items, which vary across
	// iTerm2 versions.
	if n > 1 {
		w(0, "delay 0.5")
		w(0, `tell application "System Events"`)
		w(1, `keystroke "i" using {command down, option down}`)
		w(0, "end tell")
	}

	return b.String()
}

// OpenSSHPanes builds the AppleScript for the given sessions and executes it.
// Sessions with invalid data are skipped with a warning printed to stderr.
// Returns an error if osascript fails or if not running on macOS.
func OpenSSHPanes(sessions []Session, sshMethod, sshUser string) error {
	if runtime.GOOS != "darwin" {
		return fmt.Errorf("iterm: AppleScript integration requires macOS (current OS: %s)", runtime.GOOS)
	}
	if len(sessions) == 0 {
		return nil
	}

	// Validate sessions and filter out invalid ones.
	valid := make([]Session, 0, len(sessions))
	for _, s := range sessions {
		if err := ValidateSession(s); err != nil {
			fmt.Fprintf(os.Stderr, "Warning: skipping session — %v\n", err)
			continue
		}
		valid = append(valid, s)
	}
	if len(valid) == 0 {
		return fmt.Errorf("iterm: no valid sessions to open")
	}

	script := BuildAppleScript(valid, sshMethod, sshUser)
	cmd := exec.Command("osascript", "-e", script)
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("iterm: osascript failed: %w\noutput: %s", err, string(out))
	}
	return nil
}

// PrintFallbackCommands returns a formatted string with one SSH command per
// line, suitable for manual copy-paste when iTerm2 is unavailable.
func PrintFallbackCommands(sessions []Session, sshMethod, sshUser string) string {
	var b strings.Builder
	for _, s := range sessions {
		fmt.Fprintf(&b, "# Instance: %s\n", s.InstanceID)
		fmt.Fprintf(&b, "%s\n\n", sshCommand(s, sshMethod, sshUser))
	}
	return b.String()
}
