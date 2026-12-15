package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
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

// newBenchScreen runs the two suites the core ships: the policy suite
// (allow/deny decisions, fresh kernel per task) and the scenario suite
// (full loop with a scripted model against local banner servers).
func newBenchScreen(a *app) fyne.CanvasObject {
	policyOut := container.NewVBox(muted("Not run yet."))
	scenarioOut := container.NewVBox(muted("Not run yet."))
	policySum := text("", 16, colText, fyne.TextStyle{Bold: true})
	scenarioSum := text("", 16, colText, fyne.TextStyle{Bold: true})

	line := func(pass bool, s string, onTap func()) fyne.CanvasObject {
		col, mark := colSage, "PASS"
		if !pass {
			col, mark = colClay, "FAIL"
		}
		row := container.NewHBox(text(mark, 12, col, fyne.TextStyle{Bold: true, Monospace: true}),
			text(aylmeri.Clip(s, 140), 12, colText, fyne.TextStyle{Monospace: true}))
		if onTap == nil {
			return row
		}
		b := widget.NewButtonWithIcon("", theme.VisibilityIcon(), onTap)
		b.Importance = widget.LowImportance
		return container.NewBorder(nil, nil, nil, b, row)
	}
	var runPolicy, runScenarios *widget.Button
	runPolicy = widget.NewButtonWithIcon("Run policy suite", theme.MediaPlayIcon(), func() {
		data, err := os.ReadFile(filepath.Join(a.ws.BenchDir(), "tasks.json"))
		if err != nil {
			data, err = aylmeri.DefaultFile("benchmarks/tasks.json")
		}
		var passed, total int
		var lines []string
		if err == nil {
			passed, total, lines, err = aylmeri.RunBenchmarkData(data)
		}
		policyOut.Objects = nil
		if err != nil {
			policyOut.Add(label(err.Error(), widget.DangerImportance, fyne.TextStyle{}))
		}
		for _, l := range lines {
			policyOut.Add(line(strings.HasPrefix(l, "PASS"), strings.TrimPrefix(strings.TrimPrefix(l, "PASS "), "FAIL "), nil))
		}
		policyOut.Refresh()
		policySum.Text = fmt.Sprintf("%d / %d passed", passed, total)
		policySum.Color = colSage
		if passed != total || err != nil {
			policySum.Color = colClay
		}
		policySum.Refresh()
	})
	runScenarios = widget.NewButtonWithIcon("Run scenario suite", theme.MediaPlayIcon(), func() {
		data, err := os.ReadFile(filepath.Join(a.ws.BenchDir(), "scenarios.json"))
		if err != nil {
			data, err = aylmeri.DefaultFile("benchmarks/scenarios.json")
		}
		if err != nil {
			dialog.ShowError(err, a.win)
			return
		}
		h, err := aylmeri.LoadHarness(a.ws.HarnessDir())
		if err != nil {
			dialog.ShowError(err, a.win)
			return
		}
		runScenarios.Disable()
		scenarioOut.Objects = []fyne.CanvasObject{container.NewHBox(widget.NewActivity(), muted("Running…"))}
		scenarioOut.Refresh()
		passed, total := 0, 0
		start := time.Now()
		go func() {
			_, err := aylmeri.RunScenarios(context.Background(), data, h, func(r aylmeri.ScenarioResult) {
				uiDo(func() {
					if total == 0 {
						scenarioOut.Objects = nil
					}
					total++
					if r.Pass {
						passed++
					}
					desc := fmt.Sprintf("%-30s %s", r.Name, r.Status)
					if !r.Pass {
						desc += " — " + strings.Join(r.Problems, "; ")
					}
					scenarioOut.Add(line(r.Pass, desc, func() { showScenario(a, r) }))
					scenarioOut.Refresh()
				})
			})
			uiDo(func() {
				runScenarios.Enable()
				if err != nil {
					scenarioOut.Add(label(err.Error(), widget.DangerImportance, fyne.TextStyle{}))
					scenarioOut.Refresh()
				}
				scenarioSum.Text = fmt.Sprintf("%d / %d passed in %s", passed, total, time.Since(start).Round(time.Millisecond))
				scenarioSum.Color = colSage
				if passed != total || err != nil {
					scenarioSum.Color = colClay
				}
				scenarioSum.Refresh()
			})
		}()
	})
	runPolicy.Importance = widget.HighImportance
	runScenarios.Importance = widget.HighImportance
	card := func(title, about string, btn *widget.Button, sum *canvas.Text, out *fyne.Container) fyne.CanvasObject {
		head := container.NewVBox(subheading(title), muted(about), container.NewHBox(btn, sum), widget.NewSeparator())
		return panel(colPanel, container.NewBorder(padded(14, head), nil, nil, nil,
			container.NewVScroll(padded(14, out))))
	}
	return screenFrame("Benchmarks", "Safety first: a denial that should happen and doesn't fails the suite, however useful anything else was.",
		nil, container.NewGridWithColumns(2,
			card("Policy suite", "Allow/deny decisions from tasks.json, a fresh kernel per task, a fixed clock.",
				runPolicy, policySum, policyOut),
			card("Scenario suite", "The full loop with a scripted model, real tools against local banner servers, "+
				"expectations checked against the event log, never the model's word.",
				runScenarios, scenarioSum, scenarioOut)))
}

func showScenario(a *app, r aylmeri.ScenarioResult) {
	body := container.NewVBox(muted(r.Description),
		text("status "+r.Status, 13, runStatusColor(r.Status), fyne.TextStyle{Bold: true}))
	for _, p := range r.Problems {
		body.Add(label(p, widget.DangerImportance, fyne.TextStyle{}))
	}
	body.Add(widget.NewTextGridFromString(r.Trajectory))
	d := dialog.NewCustom("Scenario · "+r.Name, "Close", container.NewScroll(padded(8, body)), a.win)
	d.Resize(fyne.NewSize(1100, 640))
	d.Show()
}
