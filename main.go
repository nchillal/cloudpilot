package main

import (
	"fmt"
	"os"

	tea "github.com/charmbracelet/bubbletea"

	"github.pie.apple.com/nchillalemohan/cloudpilot/internal/config"
	"github.pie.apple.com/nchillalemohan/cloudpilot/internal/iterm"
	"github.pie.apple.com/nchillalemohan/cloudpilot/internal/tui"
)

func main() {
	cfg := config.Load()

	app := tui.NewAppModel(cfg)
	p := tea.NewProgram(app, tea.WithAltScreen(), tea.WithMouseCellMotion())

	finalModel, err := p.Run()
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		os.Exit(1)
	}

	// After the TUI exits, check if the user requested SSH sessions.
	appModel, ok := finalModel.(tui.AppModel)
	if !ok {
		return
	}

	selected := appModel.SSHInstances()
	if len(selected) == 0 {
		return
	}

	// Build iTerm2 sessions from the selected instances.
	sessions := make([]iterm.Session, len(selected))
	for i, inst := range selected {
		sessions[i] = iterm.Session{
			InstanceID: inst.InstanceID,
			IPAddress:  inst.IPAddress,
			Profile:    appModel.Profile(),
			Region:     inst.Region,
		}
	}

	// Check iTerm2 availability and open panes.
	if !iterm.IsITermInstalled() {
		fmt.Fprintln(os.Stderr, "iTerm2 is not installed at /Applications/iTerm.app")
		fmt.Fprintln(os.Stderr, "\nFallback — copy these commands manually:")
		fmt.Print(iterm.PrintFallbackCommands(sessions, cfg.SSHMethod, cfg.SSHUser))
		os.Exit(1)
	}

	if !iterm.IsITermRunning() {
		fmt.Fprintln(os.Stderr, "iTerm2 is not running. Please start iTerm2 and try again.")
		fmt.Fprintln(os.Stderr, "\nFallback — copy these commands manually:")
		fmt.Print(iterm.PrintFallbackCommands(sessions, cfg.SSHMethod, cfg.SSHUser))
		os.Exit(1)
	}

	fmt.Printf("Opening %d SSH session(s) in iTerm2...\n", len(sessions))

	if err := iterm.OpenSSHPanes(sessions, cfg.SSHMethod, cfg.SSHUser); err != nil {
		fmt.Fprintf(os.Stderr, "iTerm2 automation failed: %v\n", err)
		fmt.Fprintln(os.Stderr, "\nFallback — copy these commands manually:")
		fmt.Print(iterm.PrintFallbackCommands(sessions, cfg.SSHMethod, cfg.SSHUser))
		os.Exit(1)
	}
}
