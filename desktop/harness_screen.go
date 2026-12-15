package main

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"github.com/montagoc/aylmeri"
)

// newHarnessScreen edits the strap: prompt, guidance and bounded model
// settings. It cannot touch scope, tools, budgets or the verifier, and
// every save is validated by the core and changes the harness hash.
func newHarnessScreen(a *app) fyne.CanvasObject {
	system := widget.NewMultiLineEntry()
	system.Wrapping = fyne.TextWrapWord
	system.SetMinRowsVisible(12)
	guidance := widget.NewMultiLineEntry()
	guidance.Wrapping = fyne.TextWrapWord
	guidance.SetMinRowsVisible(12)
	model, ctxSize, temp, seed, maxTok := widget.NewEntry(), widget.NewEntry(), widget.NewEntry(), widget.NewEntry(), widget.NewEntry()
	think := widget.NewSelect([]string{"model default", "on", "off"}, nil)
	status := widget.NewLabel("")
	status.Wrapping = fyne.TextWrapWord
	var savedHash string

	settingsJSON := func() ([]byte, error) {
		var s aylmeri.Settings
		var err error
		s.Model = strings.TrimSpace(model.Text)
		if s.Context, err = strconv.Atoi(strings.TrimSpace(ctxSize.Text)); err != nil {
			return nil, fmt.Errorf("context must be a whole number")
		}
		if s.Temperature, err = strconv.ParseFloat(strings.TrimSpace(temp.Text), 64); err != nil {
			return nil, fmt.Errorf("temperature must be a number")
		}
		if s.Seed, err = strconv.Atoi(strings.TrimSpace(seed.Text)); err != nil {
			return nil, fmt.Errorf("seed must be a whole number")
		}
		if s.MaxTokens, err = strconv.Atoi(strings.TrimSpace(maxTok.Text)); err != nil {
			return nil, fmt.Errorf("max tokens must be a whole number")
		}
		switch think.Selected {
		case "on":
			v := true
			s.Think = &v
		case "off":
			v := false
			s.Think = &v
		}
		data, _ := json.MarshalIndent(s, "", "  ")
		return append(data, '\n'), nil
	}
	check := func() {
		data, err := settingsJSON()
		var h *aylmeri.Harness
		if err == nil {
			h, err = aylmeri.ParseHarnessFiles(system.Text, guidance.Text, data)
		}
		if err != nil {
			status.Importance = widget.DangerImportance
			status.SetText("Not valid: " + err.Error())
			return
		}
		changed := "unchanged"
		if h.Hash != savedHash {
			changed = "UNSAVED CHANGES"
		}
		status.Importance = widget.SuccessImportance
		status.SetText(fmt.Sprintf("Valid · %s · harness hash %s", changed, h.Hash))
	}
	load := func() {
		h, err := aylmeri.LoadHarness(a.ws.HarnessDir())
		if err != nil {
			status.Importance = widget.DangerImportance
			status.SetText("Current harness does not load: " + err.Error())
			return
		}
		savedHash = h.Hash
		system.SetText(h.System)
		guidance.SetText(h.Guidance)
		model.SetText(h.Settings.Model)
		ctxSize.SetText(strconv.Itoa(h.Settings.Context))
		temp.SetText(strconv.FormatFloat(h.Settings.Temperature, 'f', -1, 64))
		seed.SetText(strconv.Itoa(h.Settings.Seed))
		maxTok.SetText(strconv.Itoa(h.Settings.MaxTokens))
		switch {
		case h.Settings.Think == nil:
			think.SetSelected("model default")
		case *h.Settings.Think:
			think.SetSelected("on")
		default:
			think.SetSelected("off")
		}
		check()
	}
	for _, e := range []*widget.Entry{system, guidance, model, ctxSize, temp, seed, maxTok} {
		e.OnChanged = func(string) { check() }
	}
	think.OnChanged = func(string) { check() }
	load()

	save := widget.NewButtonWithIcon("Save harness", theme.DocumentSaveIcon(), func() {
		data, err := settingsJSON()
		if err != nil {
			dialog.ShowError(err, a.win)
			return
		}
		h, err := aylmeri.SaveHarness(a.ws.HarnessDir(), system.Text, guidance.Text, data)
		if err != nil {
			dialog.ShowError(err, a.win)
			return
		}
		savedHash = h.Hash
		check()
		dialog.ShowInformation("Saved", "New harness hash "+h.Hash+
			"\nRuns record this hash; earlier runs keep theirs.", a.win)
	})
	save.Importance = widget.HighImportance
	revert := widget.NewButtonWithIcon("Revert", theme.ViewRefreshIcon(), load)
	field := func(label string, w fyne.CanvasObject) fyne.CanvasObject {
		return container.NewVBox(text(label, 12, colMuted, fyne.TextStyle{Bold: true}), w)
	}
	settings := container.NewGridWithColumns(3,
		field("Model", model), field("Context (1024–131072)", ctxSize), field("Temperature (0–1)", temp),
		field("Seed", seed), field("Max tokens (1–8192)", maxTok), field("Thinking", think))
	body := container.NewVBox(
		subheading("Model settings"), settings,
		muted("Thinking off is usually faster and steadier for structured actions on local models."),
		container.NewGridWithColumns(2,
			container.NewVBox(subheading("system.md"), system),
			container.NewVBox(subheading("guidance.md"), guidance)),
	)
	foot := padded(10, container.NewVBox(panel(colPanelHi, padded(12, status)),
		container.NewHBox(save, revert)))
	return screenFrame("Harness", "The strap: editable prompt and settings, hashed into every run. It cannot change the kernel.",
		nil, container.NewBorder(nil, foot, nil, nil, container.NewVScroll(padded(18, body))))
}
