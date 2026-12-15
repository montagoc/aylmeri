// Command aylmeri-desktop is the read-only operator console: a
// native desktop window over one recorded run and the scope file
// whose hash that run recorded. It runs no tools, calls no model,
// makes no network connections and serves no page. With no flags it shows a
// clearly labelled synthetic demo.
package main

import (
	"flag"
	"fmt"
	"os"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/app"

	"github.com/montagoc/aylmeri/desktop/internal/viewmodel"
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "aylmeri-desktop:", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	fs := flag.NewFlagSet("aylmeri-desktop", flag.ContinueOnError)
	runDir := fs.String("run", "", "recorded run directory (needs -scope)")
	scopePath := fs.String("scope", "", "scope JSON file the run recorded (needs -run)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 0 {
		return fmt.Errorf("unexpected arguments: %v", fs.Args())
	}
	if (*runDir == "") != (*scopePath == "") {
		return fmt.Errorf("-run and -scope go together: a run records only " +
			"the scope hash, so the scope file must be supplied and matched")
	}

	model := viewmodel.Demo(time.Now())
	if *runDir != "" {
		loaded, err := viewmodel.Load(*runDir, *scopePath)
		if err != nil {
			return err
		}
		model = loaded
	}

	a := app.NewWithID("io.github.montagoc.aylmeri")
	a.Settings().SetTheme(newTheme())
	win := a.NewWindow("Aylmeri")
	c := &console{win: win, model: model}
	win.SetContent(c.build())
	win.Resize(fyne.NewSize(1440, 900))
	win.CenterOnScreen()

	win.ShowAndRun()
	return nil
}
