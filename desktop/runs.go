package main

import (
	"context"
	"fmt"
	"strings"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"github.com/montagoc/aylmeri"
)

// newRunsScreen lists every run in the workspace with the status its
// log records. A run that cannot be read is listed with its error.
func newRunsScreen(a *app) fyne.CanvasObject {
	var runs []aylmeri.RunSummary
	var selected = -1
	filter := widget.NewEntry()
	filter.SetPlaceHolder("Filter by name, model, scope, status or task")
	var shown []int
	detail := container.NewVBox(muted("Select a run."))

	list := widget.NewList(func() int { return len(shown) },
		func() fyne.CanvasObject {
			dot := text("●", 14, colMuted, fyne.TextStyle{})
			name := text("run", 14, colText, fyne.TextStyle{Bold: true, Monospace: true})
			sub := widget.NewLabel("")
			sub.Truncation = fyne.TextTruncateEllipsis
			sub.Importance = widget.LowImportance
			return container.NewBorder(nil, nil, dot, nil, container.NewVBox(name, sub))
		},
		func(id widget.ListItemID, o fyne.CanvasObject) {
			r := runs[shown[id]]
			b := o.(*fyne.Container)
			box := b.Objects[0].(*fyne.Container)
			dot := b.Objects[1].(*canvas.Text)
			name := box.Objects[0].(*canvas.Text)
			sub := box.Objects[1].(*widget.Label)
			name.Text = r.Name
			status := r.Status
			if r.Err != "" {
				status = "unreadable"
			}
			dot.Color = runStatusColor(status)
			sub.SetText(fmt.Sprintf("%s · %s · %s · claims %d/%d", status, r.Model, r.Scope, r.Supported, r.Claims))
			name.Refresh()
			dot.Refresh()
		})

	var reload func()
	showDetail := func(i int) {
		r := runs[i]
		row := func(k, v string) fyne.CanvasObject {
			return container.NewGridWithColumns(2, muted(k), mono(aylmeri.Clip(v, 300), widget.MediumImportance))
		}
		chain := "intact"
		if !r.ChainOK {
			chain = "BROKEN — refuse to trust this run"
		}
		items := []fyne.CanvasObject{
			text(r.Name, 18, colText, fyne.TextStyle{Bold: true, Monospace: true}),
			text(strings.ToUpper(r.Status), 14, runStatusColor(r.Status), fyne.TextStyle{Bold: true}),
		}
		if r.Err != "" {
			items = append(items, label(r.Err, widget.DangerImportance, fyne.TextStyle{}))
		} else {
			items = append(items,
				row("Started", r.Started.Local().Format("2006-01-02 15:04:05")),
				row("Scope", r.Scope), row("Model", r.Model),
				row("Claims supported", fmt.Sprintf("%d of %d", r.Supported, r.Claims)),
				row("Events", fmt.Sprint(r.Events)), row("Hash chain", chain),
				row("Scope copy", map[bool]string{true: "present (hash-checked on open)", false: "absent: needs the scope file"}[r.HasScope]),
				row("Task", r.Task))
			if r.Detail != "" {
				items = append(items, label(aylmeri.Clip(r.Detail, 400), widget.DangerImportance, fyne.TextStyle{}))
			}
		}
		open := widget.NewButtonWithIcon("Open", theme.VisibilityIcon(), func() { a.openRun(r.Dir) })
		open.Importance = widget.HighImportance
		verify := widget.NewButtonWithIcon("Verify", theme.ConfirmIcon(), func() {
			st, err := aylmeri.OpenStore(r.Dir)
			if err == nil {
				err = st.Verify()
			}
			if err != nil {
				dialog.ShowError(fmt.Errorf("verification failed: %w", err), a.win)
				return
			}
			dialog.ShowInformation("Verified", fmt.Sprintf("Chain intact, every artifact matches its hash, "+
				"and all %d recorded claim(s) are supported by cited observations.", len(st.Claims())), a.win)
		})
		replay := widget.NewButtonWithIcon("Replay", theme.MediaReplayIcon(), func() {
			replayRun(a, r, reload)
		})
		copyPath := widget.NewButtonWithIcon("Copy path", theme.ContentCopyIcon(), func() {
			a.win.Clipboard().SetContent(r.Dir)
		})
		items = append(items, widget.NewSeparator(),
			container.NewGridWithColumns(2, open, verify),
			container.NewGridWithColumns(2, replay, copyPath),
			muted("Replay feeds this run's recorded model outputs back through the real loop, "+
				"kernel and tools, into a new run. Network results may differ from the original."))
		detail.Objects = items
		detail.Refresh()
	}
	list.OnSelected = func(id widget.ListItemID) {
		selected = shown[id]
		showDetail(selected)
	}
	applyFilter := func() {
		q := strings.ToLower(strings.TrimSpace(filter.Text))
		shown = shown[:0]
		for i, r := range runs {
			hay := strings.ToLower(strings.Join([]string{r.Name, r.Model, r.Scope, r.Status, r.Task}, " "))
			if q == "" || strings.Contains(hay, q) {
				shown = append(shown, i)
			}
		}
		list.UnselectAll()
		list.Refresh()
	}
	filter.OnChanged = func(string) { applyFilter() }
	countText := text("", 12, colMuted, fyne.TextStyle{})
	reload = func() {
		var err error
		runs, err = aylmeri.ListRuns(a.ws.RunsDir(), 1000)
		if err != nil {
			dialog.ShowError(err, a.win)
		}
		complete := 0
		for _, r := range runs {
			if r.Status == aylmeri.StatusComplete {
				complete++
			}
		}
		countText.Text = fmt.Sprintf("%d run(s) · %d complete", len(runs), complete)
		countText.Refresh()
		applyFilter()
		detail.Objects = []fyne.CanvasObject{muted("Select a run.")}
		detail.Refresh()
	}
	reload()
	refresh := widget.NewButtonWithIcon("Refresh", theme.ViewRefreshIcon(), reload)
	openOther := widget.NewButtonWithIcon("Open folder…", theme.FolderOpenIcon(), func() {
		dialog.ShowFolderOpen(func(dir fyne.ListableURI, err error) {
			if err == nil && dir != nil {
				a.openRun(dir.Path())
			}
		}, a.win)
	})
	leftPane := container.NewBorder(padded(8, container.NewVBox(filter, countText)), nil, nil, nil, list)
	split := container.NewHSplit(leftPane, panel(colPanel, container.NewVScroll(padded(18, detail))))
	split.Offset = 0.58
	return screenFrame("Run library", a.ws.RunsDir(), []fyne.CanvasObject{openOther, refresh}, split)
}

func replayRun(a *app, r aylmeri.RunSummary, done func()) {
	src, err := aylmeri.OpenStore(r.Dir)
	if err != nil {
		dialog.ShowError(err, a.win)
		return
	}
	scope, err := src.RecordedScope()
	if err != nil {
		dialog.ShowError(err, a.win)
		return
	}
	if now := time.Now(); now.Before(scope.NotBefore) || now.After(scope.NotAfter) {
		dialog.ShowError(fmt.Errorf("the recorded scope's window has closed (%s); the kernel would deny every tool",
			scope.NotAfter.Local().Format(time.RFC822)), a.win)
		return
	}
	harness, err := aylmeri.LoadHarness(a.ws.HarnessDir())
	if err != nil {
		dialog.ShowError(err, a.win)
		return
	}
	model := &aylmeri.ReplayModel{Script: aylmeri.RecordedScript(src)}
	out := aylmeri.NewRunDir(a.ws.RunsDir(), "replay-"+scope.Name)
	prog := dialog.NewCustomWithoutButtons("Replaying", container.NewVBox(widget.NewProgressBarInfinite(),
		muted(fmt.Sprintf("%d recorded model output(s) through the live kernel…", len(model.Script)))), a.win)
	prog.Show()
	go func() {
		store, err := aylmeri.Run(context.Background(), aylmeri.RunConfig{Scope: scope, Harness: harness,
			Model: model, OutDir: out, Task: src.StartedField("task")})
		uiDo(func() {
			prog.Hide()
			done()
			if store == nil {
				dialog.ShowError(err, a.win)
				return
			}
			status, _ := store.Status()
			msg := fmt.Sprintf("Replay finished: %s. %d recorded output(s) unused.", status, model.Remaining())
			if err != nil {
				msg += "\n" + err.Error()
			}
			dialog.ShowConfirm("Replay finished", msg+"\n\nOpen the replay?", func(ok bool) {
				if ok {
					a.openRun(out)
				}
			}, a.win)
		})
	}()
}
