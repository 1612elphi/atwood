package store

import (
	"os/exec"
	"runtime"
	"strings"

	tea "charm.land/bubbletea/v2"
)

// PasteTextMsg carries the system clipboard text; empty on failure.
type PasteTextMsg struct{ Text string }

// Copy sets the clipboard via OSC 52 and the platform's clipboard tool.
func Copy(s string) tea.Cmd {
	return tea.Batch(tea.SetClipboard(s), func() tea.Msg {
		var tools [][]string
		switch runtime.GOOS {
		case "darwin":
			tools = [][]string{{"pbcopy"}}
		case "linux":
			tools = [][]string{{"wl-copy"}, {"xclip", "-selection", "clipboard"}}
		}
		for _, t := range tools {
			c := exec.Command(t[0], t[1:]...)
			c.Stdin = strings.NewReader(s)
			if c.Run() == nil {
				break
			}
		}
		return nil
	})
}

// Paste reads the clipboard with the platform's clipboard tool.
func Paste() tea.Cmd {
	return func() tea.Msg {
		var tools [][]string
		switch runtime.GOOS {
		case "darwin":
			tools = [][]string{{"pbpaste"}}
		case "linux":
			tools = [][]string{{"wl-paste", "-n"}, {"xclip", "-o", "-selection", "clipboard"}}
		}
		for _, t := range tools {
			if out, err := exec.Command(t[0], t[1:]...).Output(); err == nil {
				return PasteTextMsg{string(out)}
			}
		}
		return PasteTextMsg{}
	}
}
