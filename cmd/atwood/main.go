// Command atwood is a terminal word processor for Markdown files.
package main

import (
	"fmt"
	"os"
	"os/signal"
	"syscall"

	tea "charm.land/bubbletea/v2"
	"github.com/1612elphi/atwood/internal/app"
	"github.com/1612elphi/atwood/internal/store"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "atwood:", err)
		os.Exit(1)
	}
}

func run() error {
	arg := ""
	if len(os.Args) > 1 {
		arg = os.Args[1]
	}
	// A broken config file aborts rather than being overwritten by the settings dialog.
	cfg, err := store.LoadConfig()
	if err != nil {
		return err
	}
	st, _ := store.LoadState()
	dir, file, err := store.Resolve(arg, st)
	if err != nil {
		return err
	}
	fi, err := os.Stat(arg)
	sidebar := arg == "" || (err == nil && fi.IsDir())
	m, err := app.New(dir, file, sidebar, cfg, st)
	if err != nil {
		return err
	}
	defer m.Close()

	p := tea.NewProgram(m)
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, syscall.SIGHUP, syscall.SIGTERM)
	go func() {
		for range sig {
			p.Send(app.QuitMsg{})
		}
	}()
	_, runErr := p.Run()
	signal.Stop(sig)
	if err := m.Flush(); err != nil {
		return err
	}
	return runErr
}
