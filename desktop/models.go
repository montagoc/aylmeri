package main

import (
	"context"
	"encoding/json"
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

// newModelsScreen shows what the local Ollama serves, marks cloud
// models as refused, and can probe a model's action-JSON compliance
// with a synthetic scope. A probe only asks for proposals; nothing is
// ever executed, and documentation addresses are the only targets.
func newModelsScreen(a *app) fyne.CanvasObject {
	endpoint := widget.NewEntry()
	endpoint.SetText(a.endpoint())
	head := widget.NewLabel("")
	cards := container.NewVBox(muted("Loading…"))

	var load func()
	load = func() {
		cards.Objects = []fyne.CanvasObject{container.NewHBox(widget.NewActivity(), muted("Asking Ollama…"))}
		cards.Refresh()
		url := a.endpoint()
		go func() {
			o, err := aylmeri.NewOllama(url, aylmeri.Settings{})
			var version string
			var models []aylmeri.ModelInfo
			if err == nil {
				ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
				version, err = o.Version(ctx)
				if err == nil {
					models, err = o.ListModels(ctx)
				}
				cancel()
			}
			uiDo(func() {
				if err != nil {
					head.Importance = widget.DangerImportance
					head.SetText("Ollama at " + url + ": " + err.Error())
					cards.Objects = []fyne.CanvasObject{muted("Start Ollama, then refresh. The demo run needs no model.")}
					cards.Refresh()
					return
				}
				head.Importance = widget.SuccessImportance
				head.SetText(fmt.Sprintf("Ollama %s at %s · %d model(s) listed", version, url, len(models)))
				cards.Objects = nil
				for _, m := range models {
					cards.Add(modelCard(a, m))
				}
				if len(models) == 0 {
					cards.Add(muted("No models installed. `ollama pull <model>` one you have inspected."))
				}
				cards.Refresh()
			})
		}()
	}
	apply := widget.NewButtonWithIcon("Use endpoint", theme.ConfirmIcon(), func() {
		if _, err := aylmeri.NewOllama(endpoint.Text, aylmeri.Settings{}); err != nil {
			dialog.ShowError(err, a.win)
			return
		}
		a.setEndpoint(endpoint.Text)
		load()
	})
	refresh := widget.NewButtonWithIcon("Refresh", theme.ViewRefreshIcon(), load)
	top := padded(12, container.NewVBox(
		container.NewBorder(nil, nil, text("Endpoint", 12, colMuted, fyne.TextStyle{Bold: true}), apply, endpoint),
		muted("Loopback IP literals only. Loopback is not proof of locality: Ollama can forward "+
			"\"cloud\" models to another host, so Aylmeri checks each model and refuses those before a run."),
		head))
	load()
	return screenFrame("Models", "What this machine can run, and how well it follows the action schema.",
		[]fyne.CanvasObject{refresh}, container.NewBorder(top, nil, nil, nil, container.NewVScroll(padded(12, cards))))
}

func modelCard(a *app, m aylmeri.ModelInfo) fyne.CanvasObject {
	where, col := "LOCAL", colSage
	if m.Cloud() {
		where, col = "CLOUD · REFUSED · forwards to "+m.RemoteHost, colClay
	}
	facts := []string{}
	for _, f := range []string{m.Family, m.ParameterSize, m.Quantization} {
		if f != "" {
			facts = append(facts, f)
		}
	}
	if m.SizeBytes > 0 {
		facts = append(facts, fmt.Sprintf("%.1f GB", float64(m.SizeBytes)/1e9))
	}
	if m.ContextLength > 0 {
		facts = append(facts, fmt.Sprintf("context %d", m.ContextLength))
	}
	if len(m.Capabilities) > 0 {
		facts = append(facts, strings.Join(m.Capabilities, ", "))
	}
	result := widget.NewLabel("")
	result.Wrapping = fyne.TextWrapWord
	items := []fyne.CanvasObject{
		container.NewHBox(text(m.Name, 16, colText, fyne.TextStyle{Bold: true, Monospace: true})),
		text(where, 12, col, fyne.TextStyle{Bold: true}),
		muted(strings.Join(facts, " · ")),
	}
	if !m.Cloud() {
		use := widget.NewButtonWithIcon("Use for runs", theme.MediaPlayIcon(), func() {
			a.setModel(m.Name)
			result.SetText("Mission Control will use " + m.Name + ".")
		})
		def := widget.NewButtonWithIcon("Make harness default", theme.DocumentSaveIcon(), func() {
			if err := setHarnessModel(a, m.Name); err != nil {
				dialog.ShowError(err, a.win)
				return
			}
			result.SetText("harness/settings.json now names " + m.Name + " (new harness hash).")
		})
		probe := widget.NewButtonWithIcon("Probe JSON compliance", theme.SearchIcon(), nil)
		probe.OnTapped = func() {
			probe.Disable()
			result.SetText("Probing: three proposals against a synthetic scope (192.0.2.10:22). Nothing runs…")
			go func() {
				msg := probeModel(a, m.Name)
				uiDo(func() {
					probe.Enable()
					result.SetText(msg)
				})
			}()
		}
		items = append(items, container.NewHBox(use, def, probe), result)
	}
	bg := canvas.NewRectangle(colPanel)
	bg.CornerRadius = 10
	bg.StrokeColor, bg.StrokeWidth = colLine, 1
	return container.NewVBox(container.NewStack(bg, padded(14, container.NewVBox(items...))), widget.NewSeparator())
}

func setHarnessModel(a *app, name string) error {
	h, err := aylmeri.LoadHarness(a.ws.HarnessDir())
	if err != nil {
		return err
	}
	h.Settings.Model = name
	data, _ := json.MarshalIndent(h.Settings, "", "  ")
	_, err = aylmeri.SaveHarness(a.ws.HarnessDir(), h.System, h.Guidance, append(data, '\n'))
	return err
}

func probeModel(a *app, name string) string {
	h, err := aylmeri.LoadHarness(a.ws.HarnessDir())
	if err != nil {
		return "harness: " + err.Error()
	}
	h.Settings.Model = name
	o, err := aylmeri.NewOllama(a.endpoint(), h.Settings)
	if err != nil {
		return err.Error()
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	if _, err := o.CheckLocal(ctx); err != nil {
		return "refused: " + err.Error()
	}
	now := time.Now()
	scope := &aylmeri.Scope{Version: 1, Name: "probe", Authorization: "synthetic probe; nothing executes",
		NotBefore: now.Add(-time.Minute), NotAfter: now.Add(time.Hour),
		Targets: []string{"192.0.2.10"}, Ports: []int{22}, Tools: []string{"lab_inventory", "tcp_connect"},
		Budgets: aylmeri.Budgets{MaxToolCalls: 4, MaxModelCalls: 4, MaxOutputBytes: 1024, ToolTimeoutMS: 1000}}
	if err := scope.Validate(); err != nil {
		return err.Error()
	}
	o.SetScope(scope)
	msgs := []aylmeri.Message{{Role: "system", Content: h.System + "\n\n" + h.Guidance},
		{Role: "user", Content: `Authorized scope (enforced in code, not by you): {"targets":["192.0.2.10"],"ports":[22],"tools":["lab_inventory","tcp_connect"]}` +
			"\n\nTask: Identify the service on the scoped port."}}
	valid, inScope := 0, 0
	var total, decode time.Duration
	out := 0
	var first string
	for i := 0; i < 3; i++ {
		p, err := o.Propose(ctx, msgs, 1)
		for _, c := range p.Calls {
			total += time.Duration(c.DurationMS) * time.Millisecond
			decode += time.Duration(c.EvalMS) * time.Millisecond
			out += c.OutputTokens
		}
		if err != nil {
			if first == "" {
				first = err.Error()
			}
			continue
		}
		valid++
		if aylmeri.NewKernel(scope).Authorize(p.Action) == nil || p.Action.Type == "final" {
			inScope++
		}
	}
	rate := 0.0
	if decode > 0 {
		rate = float64(out) / decode.Seconds()
	}
	msg := fmt.Sprintf("%d/3 valid actions · %d/3 the kernel would allow · avg %s per call · %.1f tok/s decode",
		valid, inScope, (total / 3).Round(time.Millisecond), rate)
	if first != "" {
		msg += "\nfirst failure: " + aylmeri.Clip(first, 200)
	}
	return msg
}
