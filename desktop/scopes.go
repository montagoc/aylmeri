package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"github.com/montagoc/aylmeri"
)

var allTools = []string{"lab_inventory", "tcp_connect", "http_get", "tls_certificate", "read_evidence"}

// newScopeScreen edits scope files with the core's own validation on
// every keystroke. It writes only files in the workspace scopes/
// folder; the hash shown is the hash a run will record.
func newScopeScreen(a *app) fyne.CanvasObject {
	name := widget.NewEntry()
	auth := widget.NewMultiLineEntry()
	auth.SetMinRowsVisible(3)
	auth.Wrapping = fyne.TextWrapWord
	notBefore, notAfter := widget.NewEntry(), widget.NewEntry()
	targets := widget.NewMultiLineEntry()
	targets.SetMinRowsVisible(4)
	ports := widget.NewEntry()
	tools := widget.NewCheckGroup(allTools, nil)
	tools.Horizontal = false
	budget := map[string]*widget.Entry{}
	for _, k := range []string{"max_tool_calls", "max_model_calls", "max_output_bytes", "tool_timeout_ms", "min_tool_interval_ms"} {
		budget[k] = widget.NewEntry()
	}
	status := widget.NewLabel("")
	status.Wrapping = fyne.TextWrapWord
	hashText := text("", 11, colMuted, fyne.TextStyle{Monospace: true})
	var loadedPath string

	build := func() (*aylmeri.Scope, error) {
		s := &aylmeri.Scope{Version: 1, Name: strings.TrimSpace(name.Text),
			Authorization: strings.TrimSpace(auth.Text)}
		var err error
		if s.NotBefore, err = time.Parse(time.RFC3339, strings.TrimSpace(notBefore.Text)); err != nil {
			return nil, fmt.Errorf("not before: use RFC 3339, like 2026-12-15T09:00:00-08:00")
		}
		if s.NotAfter, err = time.Parse(time.RFC3339, strings.TrimSpace(notAfter.Text)); err != nil {
			return nil, fmt.Errorf("not after: use RFC 3339, like 2026-12-15T17:00:00-08:00")
		}
		for _, line := range strings.FieldsFunc(targets.Text, func(r rune) bool { return r == '\n' || r == ',' || r == ' ' }) {
			s.Targets = append(s.Targets, strings.TrimSpace(line))
		}
		for _, p := range strings.FieldsFunc(ports.Text, func(r rune) bool { return r == ',' || r == ' ' }) {
			n, err := strconv.Atoi(strings.TrimSpace(p))
			if err != nil {
				return nil, fmt.Errorf("port %q is not a number", p)
			}
			s.Ports = append(s.Ports, n)
		}
		for _, t := range allTools {
			for _, sel := range tools.Selected {
				if sel == t {
					s.Tools = append(s.Tools, t)
				}
			}
		}
		num := func(k string) (int, error) {
			n, err := strconv.Atoi(strings.TrimSpace(budget[k].Text))
			if err != nil {
				return 0, fmt.Errorf("%s must be a whole number", strings.ReplaceAll(k, "_", " "))
			}
			return n, nil
		}
		var b aylmeri.Budgets
		var out int
		if b.MaxToolCalls, err = num("max_tool_calls"); err != nil {
			return nil, err
		}
		if b.MaxModelCalls, err = num("max_model_calls"); err != nil {
			return nil, err
		}
		if out, err = num("max_output_bytes"); err != nil {
			return nil, err
		}
		b.MaxOutputBytes = int64(out)
		if b.ToolTimeoutMS, err = num("tool_timeout_ms"); err != nil {
			return nil, err
		}
		if b.MinToolIntervalMS, err = num("min_tool_interval_ms"); err != nil {
			return nil, err
		}
		s.Budgets = b
		return s, s.Validate()
	}
	check := func() {
		s, err := build()
		if err != nil {
			status.Importance = widget.DangerImportance
			status.SetText("Not valid: " + err.Error())
			hashText.Text = ""
		} else {
			state := "active now"
			if now := time.Now(); now.Before(s.NotBefore) || now.After(s.NotAfter) {
				state = "valid, but its window is not open now"
			}
			status.Importance = widget.SuccessImportance
			status.SetText(fmt.Sprintf("Valid · %s · %d target(s), %d port(s), %d tool(s)",
				state, len(s.Targets), len(s.Ports), len(s.Tools)))
			hashText.Text = "scope hash " + s.Hash()
		}
		hashText.Refresh()
	}
	for _, e := range []*widget.Entry{name, auth, notBefore, notAfter, targets, ports} {
		e.OnChanged = func(string) { check() }
	}
	for _, e := range budget {
		e.OnChanged = func(string) { check() }
	}
	tools.OnChanged = func([]string) { check() }

	fill := func(s *aylmeri.Scope) {
		name.SetText(s.Name)
		auth.SetText(s.Authorization)
		notBefore.SetText(s.NotBefore.Local().Format(time.RFC3339))
		notAfter.SetText(s.NotAfter.Local().Format(time.RFC3339))
		targets.SetText(strings.Join(s.Targets, "\n"))
		ps := make([]string, len(s.Ports))
		for i, p := range s.Ports {
			ps[i] = strconv.Itoa(p)
		}
		ports.SetText(strings.Join(ps, ", "))
		tools.SetSelected(s.Tools)
		budget["max_tool_calls"].SetText(strconv.Itoa(s.Budgets.MaxToolCalls))
		budget["max_model_calls"].SetText(strconv.Itoa(s.Budgets.MaxModelCalls))
		budget["max_output_bytes"].SetText(strconv.FormatInt(s.Budgets.MaxOutputBytes, 10))
		budget["tool_timeout_ms"].SetText(strconv.Itoa(s.Budgets.ToolTimeoutMS))
		budget["min_tool_interval_ms"].SetText(strconv.Itoa(s.Budgets.MinToolIntervalMS))
		check()
	}
	blank := func() {
		now := time.Now().Truncate(time.Minute)
		loadedPath = ""
		fill(&aylmeri.Scope{Version: 1, Name: "new-lab",
			Authorization: "", NotBefore: now, NotAfter: now.Add(4 * time.Hour),
			Targets: []string{"127.0.0.1"}, Ports: []int{22, 80, 443},
			Tools: []string{"lab_inventory", "tcp_connect", "http_get", "tls_certificate"},
			Budgets: aylmeri.Budgets{MaxToolCalls: 20, MaxModelCalls: 24, MaxOutputBytes: 16384,
				ToolTimeoutMS: 3000, MinToolIntervalMS: 250}})
	}

	// The file list on the left.
	var files []string
	fileList := widget.NewList(func() int { return len(files) },
		func() fyne.CanvasObject { return widget.NewLabel("scope") },
		func(id widget.ListItemID, o fyne.CanvasObject) {
			o.(*widget.Label).SetText(strings.TrimSuffix(filepath.Base(files[id]), ".json"))
		})
	loadFiles := func() {
		entries, _ := os.ReadDir(a.ws.ScopesDir())
		files = files[:0]
		for _, e := range entries {
			if !e.IsDir() && strings.HasSuffix(e.Name(), ".json") {
				files = append(files, filepath.Join(a.ws.ScopesDir(), e.Name()))
			}
		}
		sort.Strings(files)
		fileList.Refresh()
	}
	fileList.OnSelected = func(id widget.ListItemID) {
		s, err := aylmeri.LoadScope(files[id])
		if err != nil {
			dialog.ShowError(fmt.Errorf("%s: %w", filepath.Base(files[id]), err), a.win)
			return
		}
		loadedPath = files[id]
		fill(s)
	}
	loadFiles()
	blank()

	window := func(h int) func() {
		return func() {
			now := time.Now().Truncate(time.Minute)
			notBefore.SetText(now.Format(time.RFC3339))
			notAfter.SetText(now.Add(time.Duration(h) * time.Hour).Format(time.RFC3339))
		}
	}
	save := widget.NewButtonWithIcon("Save scope", theme.DocumentSaveIcon(), nil)
	save.Importance = widget.HighImportance
	save.OnTapped = func() {
		s, err := build()
		if err != nil {
			dialog.ShowError(err, a.win)
			return
		}
		data, _ := json.MarshalIndent(s, "", "  ")
		path := filepath.Join(a.ws.ScopesDir(), slug(s.Name)+".json")
		write := func() {
			if err := os.WriteFile(path, append(data, '\n'), 0o600); err != nil {
				dialog.ShowError(err, a.win)
				return
			}
			loadedPath = path
			loadFiles()
			dialog.ShowInformation("Saved", fmt.Sprintf("%s\nhash %s", path, s.Hash()), a.win)
		}
		if fileExists(path) && path != loadedPath {
			dialog.ShowConfirm("Replace scope?", filepath.Base(path)+" already exists. Replace it?",
				func(ok bool) {
					if ok {
						write()
					}
				}, a.win)
			return
		}
		write()
	}
	use := widget.NewButtonWithIcon("Use in Mission Control", theme.MediaPlayIcon(), func() {
		if loadedPath == "" {
			dialog.ShowInformation("Save first", "Save this scope, then use it.", a.win)
			return
		}
		a.navigate("live")
		label := strings.TrimSuffix(filepath.Base(loadedPath), ".json")
		for k, p := range a.live.scopes {
			if p == loadedPath {
				label = k
			}
		}
		a.live.scopeSel.SetSelected(label)
	})
	field := func(label string, w fyne.CanvasObject, help string) fyne.CanvasObject {
		return container.NewVBox(text(label, 12, colMuted, fyne.TextStyle{Bold: true}), w, muted(help))
	}
	b := func(k string) fyne.CanvasObject { return budget[k] }
	form := container.NewVBox(
		container.NewGridWithColumns(2,
			field("Name", name, "1–128 characters."),
			field("Tools", tools, "Typed tools only. None is meant to change state."),
		),
		field("Authorization", auth, "Your written authorization note or reference. Required. Not a signature."),
		container.NewGridWithColumns(2,
			field("Not before", notBefore, "RFC 3339 time."),
			field("Not after", notAfter, "Keep the window to the run."),
		),
		container.NewHBox(widget.NewButton("Now → +2 h", window(2)), widget.NewButton("Now → +8 h", window(8)),
			widget.NewButton("Now → +24 h", window(24))),
		container.NewGridWithColumns(2,
			field("Targets", targets, "IP literals or CIDRs, one per line. No hostnames: no DNS to rebind."),
			field("Ports", ports, "Comma-separated, 1–65535."),
		),
		subheading("Budgets"),
		container.NewGridWithColumns(5,
			field("Tool calls", b("max_tool_calls"), "1–1000"),
			field("Model calls", b("max_model_calls"), "1–1000"),
			field("Output bytes", b("max_output_bytes"), "≤ 1 MiB"),
			field("Tool timeout ms", b("tool_timeout_ms"), "1–30000"),
			field("Min interval ms", b("min_tool_interval_ms"), "0–60000"),
		),
	)
	validation := panel(colPanelHi, padded(12, container.NewVBox(status, hashText)))
	editor := container.NewBorder(nil, padded(10, container.NewVBox(validation,
		container.NewHBox(save, use))), nil, nil, container.NewVScroll(padded(18, form)))
	newBtn := widget.NewButtonWithIcon("New", theme.ContentAddIcon(), func() {
		fileList.UnselectAll()
		blank()
	})
	left := panel(colPanel, container.NewBorder(padded(8, container.NewVBox(subheading("Scope files"),
		muted(a.ws.ScopesDir()))), padded(8, newBtn), nil, nil, fileList))
	split := container.NewHSplit(left, editor)
	split.Offset = 0.22
	return screenFrame("Scope builder", "The anklet: validated by the core as you type, hashed exactly as a run records it.",
		nil, split)
}

func slug(s string) string {
	out := strings.Map(func(r rune) rune {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9', r == '-', r == '_':
			return r
		case r >= 'A' && r <= 'Z':
			return r + 32
		}
		return '-'
	}, s)
	out = strings.Trim(out, "-")
	if out == "" {
		return "scope"
	}
	return out
}
