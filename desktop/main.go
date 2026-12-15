// Command aylmeri-desktop is the Aylmeri operator workstation: a
// native window (Go and Fyne, no browser, no web server, no WebView)
// for running the bounded loop against a local model, approving
// actions, and reviewing, verifying and replaying recorded runs.
//
// The kernel lives in the core and nothing here can widen it: the
// console starts runs through aylmeri.Run, answers approvals that can
// only narrow, and displays what the event log records.
package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"

	"fyne.io/fyne/v2"
	fyneapp "fyne.io/fyne/v2/app"

	"github.com/montagoc/aylmeri"
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "aylmeri-desktop:", err)
		os.Exit(1)
	}
}

func defaultWorkspace() string {
	if env := os.Getenv("AYLMERI_HOME"); env != "" {
		return env
	}
	if dir, err := os.UserHomeDir(); err == nil {
		return filepath.Join(dir, ".local", "share", "aylmeri")
	}
	return "aylmeri-workspace"
}

func run(args []string) error {
	fs := flag.NewFlagSet("aylmeri-desktop", flag.ContinueOnError)
	workspace := fs.String("workspace", defaultWorkspace(), "workspace folder: harness/, scopes/, runs/, benchmarks/")
	ollama := fs.String("ollama", "http://127.0.0.1:11434", "loopback Ollama endpoint")
	runDir := fs.String("run", "", "open this recorded run in the viewer")
	scopePath := fs.String("scope", "", "scope file for a run recorded before 0.3 (with -run)")
	start := fs.String("screen", "live", "first screen: live, runs, viewer, scopes, models, harness, bench")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 0 {
		return fmt.Errorf("unexpected arguments: %v", fs.Args())
	}
	if *scopePath != "" && *runDir == "" {
		return fmt.Errorf("-scope needs -run")
	}
	root, err := filepath.Abs(*workspace)
	if err != nil {
		return err
	}
	ws, err := aylmeri.InitWorkspace(root)
	if err != nil {
		return fmt.Errorf("workspace %s: %w", root, err)
	}
	if _, err := aylmeri.NewOllama(*ollama, aylmeri.Settings{}); err != nil {
		return err
	}

	fa := fyneapp.NewWithID("io.github.montagoc.aylmeri")
	fa.Settings().SetTheme(newTheme())
	win := fa.NewWindow("Aylmeri")
	a := newApp(fa, win, ws, *ollama)
	win.SetContent(a.build())
	win.Resize(fyne.NewSize(1500, 940))
	win.CenterOnScreen()
	switch {
	case *runDir != "":
		a.openRunWithScope(*runDir, *scopePath)
	default:
		a.navigate(*start)
	}
	win.SetMaster()
	fa.Lifecycle().SetOnStarted(a.settle)
	win.ShowAndRun()
	a.shutdown()
	return nil
}
