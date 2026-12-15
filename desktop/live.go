package main

import (
	"context"
	"encoding/json"
	"fmt"
	"image/color"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/layout"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"github.com/montagoc/aylmeri"
)

const demoModel = "Demo · scripted model, synthetic lab"

const (
	modeKernel   = "Kernel only"
	modeApproval = "Kernel + approve each action"
)

type liveRow struct {
	seq  int
	at   time.Time
	tag  string
	line string
}

// liveScreen starts and watches one run at a time. Every event comes
// from the run's Observer and is rendered by aylmeri.DescribeEvent;
// the screen keeps counters, not a second copy of the truth.
type liveScreen struct {
	a    *app
	root fyne.CanvasObject

	scopeSel *widget.Select
	scopes   map[string]string
	modelSel *widget.Select
	modelMsg *widget.Label
	task     *widget.Entry
	mode     *widget.RadioGroup
	startBtn *widget.Button
	stopBtn  *widget.Button

	rows    []liveRow
	list    *widget.List
	detail  *widget.Label
	banner  *fyne.Container
	approve *fyne.Container

	phase    *canvas.Text
	activity *widget.Activity
	toolBar  *widget.ProgressBar
	modelBar *widget.ProgressBar
	statText map[string]*canvas.Text

	cancel  context.CancelFunc
	running bool
	runDir  string

	maxTools, maxModel                      int
	modelCalls, toolCalls, denied, obs      int
	promptTok, outTok                       int
	evalMS                                  int64
	advisories, compactions, rejectedClaims int
	approvals, rejections                   int
}

func newLiveScreen(a *app) *liveScreen {
	l := &liveScreen{a: a, scopes: map[string]string{}, statText: map[string]*canvas.Text{}}
	l.root = l.build()
	return l
}

func (l *liveScreen) build() fyne.CanvasObject {
	l.scopeSel = widget.NewSelect(nil, func(name string) {
		// Idle preview: the bars show the chosen scope's budgets.
		if l.running || l.toolBar == nil {
			return
		}
		if s, err := aylmeri.LoadScope(l.scopes[name]); err == nil {
			l.toolBar.Max, l.modelBar.Max = float64(s.Budgets.MaxToolCalls), float64(s.Budgets.MaxModelCalls)
			l.toolBar.Refresh()
			l.modelBar.Refresh()
		}
	})
	l.scopeSel.PlaceHolder = "Choose a scope file"
	l.modelSel = widget.NewSelect([]string{demoModel}, func(s string) {
		if s != demoModel {
			l.a.setModel(s)
		}
	})
	l.modelMsg = muted("Loading local models…")
	l.task = widget.NewMultiLineEntry()
	l.task.SetText("Identify the services on the scoped ports from evidence only. " +
		"Report each service banner or HTTP server header as a claim.")
	l.task.SetMinRowsVisible(4)
	l.task.Wrapping = fyne.TextWrapWord
	l.mode = widget.NewRadioGroup([]string{modeKernel, modeApproval}, nil)
	l.mode.SetSelected(modeApproval)
	l.startBtn = widget.NewButtonWithIcon("Start run", theme.MediaPlayIcon(), l.start)
	l.startBtn.Importance = widget.HighImportance
	l.stopBtn = widget.NewButtonWithIcon("Stop", theme.MediaStopIcon(), l.cancelRun)
	l.stopBtn.Importance = widget.DangerImportance
	l.stopBtn.Disable()
	newScope := widget.NewButtonWithIcon("", theme.ContentAddIcon(), func() { l.a.navigate("scopes") })
	reload := widget.NewButtonWithIcon("", theme.ViewRefreshIcon(), l.refreshChoices)

	form := container.NewVBox(
		subheading("Scope"),
		container.NewBorder(nil, nil, nil, container.NewHBox(reload, newScope), l.scopeSel),
		muted("The human-authored boundary. The kernel enforces it; the model cannot widen it."),
		subheading("Model"), l.modelSel, l.modelMsg,
		subheading("Task"), l.task,
		subheading("Control"), l.mode,
		muted("With approval on, every action the kernel allows waits for you. "+
			"You can only narrow: a kernel denial never reaches you."),
		container.NewGridWithColumns(2, l.startBtn, l.stopBtn),
	)
	left := panel(colPanel, container.NewVScroll(padded(16, form)))

	l.list = widget.NewList(func() int { return len(l.rows) },
		func() fyne.CanvasObject {
			seq := text("0000", 12, colMuted, fyne.TextStyle{Monospace: true})
			tag := text("OBSERVATION", 12, colText, fyne.TextStyle{Monospace: true, Bold: true})
			line := widget.NewLabel("")
			line.Truncation = fyne.TextTruncateEllipsis
			line.TextStyle = fyne.TextStyle{Monospace: true}
			return container.NewBorder(nil, nil, container.NewHBox(seq,
				container.NewGridWrap(fyne.NewSize(112, 18), tag)), nil, line)
		},
		func(id widget.ListItemID, o fyne.CanvasObject) {
			if id >= len(l.rows) {
				return
			}
			r := l.rows[id]
			b := o.(*fyne.Container)
			line := b.Objects[0].(*widget.Label)
			left := b.Objects[1].(*fyne.Container)
			seq := left.Objects[0].(*canvas.Text)
			tag := left.Objects[1].(*fyne.Container).Objects[0].(*canvas.Text)
			seq.Text = fmt.Sprintf("%4d", r.seq)
			tag.Text, tag.Color = r.tag, tagColor(r.tag)
			line.SetText(r.line)
			seq.Refresh()
			tag.Refresh()
		})
	l.detail = mono("Select an event to read it in full.", widget.LowImportance)
	l.list.OnSelected = func(id widget.ListItemID) {
		if id < len(l.rows) {
			r := l.rows[id]
			l.detail.SetText(fmt.Sprintf("#%d  %s  [%s]\n%s", r.seq,
				r.at.Local().Format("15:04:05.000"), r.tag, r.line))
		}
	}
	l.phase = text("Idle — choose a scope and a model, then start.", 14, colMuted, fyne.TextStyle{Bold: true})
	l.activity = widget.NewActivity()
	l.banner = container.NewVBox()
	l.approve = container.NewVBox()
	streamHead := container.NewVBox(
		container.NewHBox(l.activity, l.phase),
		l.approve, l.banner)
	split := container.NewVSplit(padded(6, l.list),
		panel(colBG, container.NewVScroll(padded(10, l.detail))))
	split.Offset = 0.8
	centre := container.NewBorder(padded(12, streamHead), nil, nil, nil, split)

	l.toolBar = widget.NewProgressBar()
	l.modelBar = widget.NewProgressBar()
	l.toolBar.TextFormatter = func() string {
		return fmt.Sprintf("%d / %d tool calls", int(l.toolBar.Value), int(l.toolBar.Max))
	}
	l.modelBar.TextFormatter = func() string {
		return fmt.Sprintf("%d / %d model calls", int(l.modelBar.Value), int(l.modelBar.Max))
	}
	stat := func(key, name string) fyne.CanvasObject {
		v := text("—", 20, colText, fyne.TextStyle{Bold: true})
		l.statText[key] = v
		return container.NewVBox(text(name, 11, colMuted, fyne.TextStyle{}), v)
	}
	right := panel(colPanel, container.NewVScroll(padded(16, container.NewVBox(
		subheading("Budget"), l.modelBar, l.toolBar,
		muted("Bars fill from recorded model_call and policy_allowed events, never estimates."),
		widget.NewSeparator(), subheading("Telemetry"),
		container.NewGridWithColumns(2,
			stat("rate", "Decode tok/s"), stat("tokens", "Tokens in → out"),
			stat("denied", "Kernel denials"), stat("obs", "Observations"),
			stat("approvals", "Approved · rejected"), stat("guards", "Advisories · compactions"),
		),
		widget.NewSeparator(), subheading("Legend"),
		legend("ALLOW / OBSERVATION / COMPLETE", colSage),
		legend("DENY / TOOL ERROR / FAILED", colClay),
		legend("ASK / ADVISORY / COMPACTED / REJECTED", colBrassHi),
	))))
	cols := container.New(columnsLayout{left: 330, right: 300}, left, centre, right)
	return screenFrame("Mission Control", "Run the bounded loop against a local model and watch every event land.",
		nil, cols)
}

func legend(s string, c color.Color) fyne.CanvasObject {
	return container.NewHBox(text("●", 12, c, fyne.TextStyle{}), text(s, 11, colMuted, fyne.TextStyle{}))
}

func tagColor(tag string) color.Color {
	switch tag {
	case "ALLOW", "OBSERVATION", "COMPLETE", "CLAIMS":
		return colSage
	case "DENY", "TOOL ERROR", "FAILED", "UNVERIFIED", "CANCELLED":
		return colClay
	case "ASK", "ADVISORY", "COMPACTED", "REJECTED", "DECIDED":
		return colBrassHi
	case "MODEL", "TOOL":
		return colMuted
	}
	return colText
}

// refreshChoices reloads scope files and local models. Cloud models are
// left out of the list entirely: the core would refuse them anyway.
func (l *liveScreen) refreshChoices() {
	entries, _ := os.ReadDir(l.a.ws.ScopesDir())
	var names []string
	l.scopes = map[string]string{}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		path := filepath.Join(l.a.ws.ScopesDir(), e.Name())
		label := strings.TrimSuffix(e.Name(), ".json")
		if s, err := aylmeri.LoadScope(path); err != nil {
			label += "  (invalid)"
		} else if now := time.Now(); now.Before(s.NotBefore) || now.After(s.NotAfter) {
			label += "  (window closed)"
		}
		l.scopes[label] = path
		names = append(names, label)
	}
	sort.Strings(names)
	prev := l.scopeSel.Selected
	l.scopeSel.SetOptions(names)
	if _, ok := l.scopes[prev]; ok {
		l.scopeSel.SetSelected(prev)
	} else if len(names) > 0 {
		l.scopeSel.SetSelected(names[0])
	}
	go l.loadModels()
}

func (l *liveScreen) loadModels() {
	o, err := aylmeri.NewOllama(l.a.endpoint(), aylmeri.Settings{})
	var models []aylmeri.ModelInfo
	if err == nil {
		ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
		models, err = o.ListModels(ctx)
		cancel()
	}
	h, herr := aylmeri.LoadHarness(l.a.ws.HarnessDir())
	uiDo(func() {
		opts := []string{demoModel}
		cloud := 0
		for _, m := range models {
			if m.Cloud() {
				cloud++
				continue
			}
			opts = append(opts, m.Name)
		}
		l.modelSel.SetOptions(opts)
		want := l.a.chosenModel()
		if want == "" && herr == nil {
			want = h.Settings.Model
		}
		picked := false
		for _, o := range opts {
			if o != demoModel && (o == want || o == want+":latest") {
				l.modelSel.SetSelected(o)
				picked = true
			}
		}
		if !picked && l.modelSel.Selected == "" {
			if len(opts) > 1 {
				l.modelSel.SetSelected(opts[1])
			} else {
				l.modelSel.SetSelected(demoModel)
			}
		}
		switch {
		case err != nil:
			l.modelMsg.SetText("Ollama unreachable at " + l.a.endpoint() + ". The demo still runs.")
		case cloud > 0:
			l.modelMsg.SetText(fmt.Sprintf("%d local model(s). %d cloud model(s) hidden: "+
				"Ollama would forward them off this machine, so Aylmeri refuses them.", len(opts)-1, cloud))
		default:
			l.modelMsg.SetText(fmt.Sprintf("%d local model(s) installed.", len(opts)-1))
		}
	})
}

func (l *liveScreen) reset(maxTools, maxModel int) {
	l.rows = nil
	l.maxTools, l.maxModel = maxTools, maxModel
	l.modelCalls, l.toolCalls, l.denied, l.obs = 0, 0, 0, 0
	l.promptTok, l.outTok, l.evalMS = 0, 0, 0
	l.advisories, l.compactions, l.rejectedClaims, l.approvals, l.rejections = 0, 0, 0, 0, 0
	l.toolBar.Max, l.modelBar.Max = float64(maxTools), float64(maxModel)
	l.toolBar.SetValue(0)
	l.modelBar.SetValue(0)
	l.banner.Objects = nil
	l.banner.Refresh()
	l.approve.Objects = nil
	l.approve.Refresh()
	l.detail.SetText("Select an event to read it in full.")
	l.list.Refresh()
	l.updateStats()
}

func (l *liveScreen) setPhase(s string, c color.Color) {
	l.phase.Text, l.phase.Color = s, c
	l.phase.Refresh()
}

func (l *liveScreen) start() {
	if l.running {
		return
	}
	harness, err := aylmeri.LoadHarness(l.a.ws.HarnessDir())
	if err != nil {
		dialog.ShowError(fmt.Errorf("harness: %w", err), l.a.win)
		return
	}
	task := strings.TrimSpace(l.task.Text)
	if task == "" {
		dialog.ShowError(fmt.Errorf("write a task for the model first"), l.a.win)
		return
	}
	cfg := aylmeri.RunConfig{Harness: harness, Task: task, Observer: l.observe}
	if l.mode.Selected == modeApproval {
		cfg.Approver = aylmeri.ApproverFunc(l.ask)
	}
	demo := l.modelSel.Selected == demoModel
	label := "demo"
	if demo {
		l.reset(4, 6)
	} else {
		path, ok := l.scopes[l.scopeSel.Selected]
		if !ok {
			dialog.ShowError(fmt.Errorf("choose a scope file (Scope builder makes one)"), l.a.win)
			return
		}
		scope, err := aylmeri.LoadScope(path)
		if err != nil {
			dialog.ShowError(err, l.a.win)
			return
		}
		if now := time.Now(); now.Before(scope.NotBefore) || now.After(scope.NotAfter) {
			dialog.ShowError(fmt.Errorf("scope %q is not valid now (%s to %s); "+
				"the kernel would deny every tool", scope.Name,
				scope.NotBefore.Local().Format(time.RFC822), scope.NotAfter.Local().Format(time.RFC822)), l.a.win)
			return
		}
		if l.modelSel.Selected == "" {
			dialog.ShowError(fmt.Errorf("choose a model"), l.a.win)
			return
		}
		harness.Settings.Model = l.modelSel.Selected
		model, err := aylmeri.NewOllama(l.a.endpoint(), harness.Settings)
		if err != nil {
			dialog.ShowError(err, l.a.win)
			return
		}
		cfg.Scope, cfg.Model = scope, model
		label = scope.Name
		l.reset(scope.Budgets.MaxToolCalls, scope.Budgets.MaxModelCalls)
	}
	cfg.OutDir = aylmeri.NewRunDir(l.a.ws.RunsDir(), label)
	l.runDir = cfg.OutDir
	ctx, cancel := context.WithCancel(context.Background())
	l.cancel, l.running = cancel, true
	l.startBtn.Disable()
	l.stopBtn.Enable()
	l.activity.Start()
	l.setPhase("Checking the model is local…", colBrassHi)
	go func() {
		var store *aylmeri.Store
		var err error
		if demo {
			store, err = aylmeri.DemoWith(ctx, cfg)
		} else {
			store, err = aylmeri.Run(ctx, cfg)
		}
		uiDo(func() { l.finish(store, err) })
	}()
}

func (l *liveScreen) cancelRun() {
	if l.cancel != nil {
		l.cancel()
	}
}

// observe runs on the run goroutine; everything visual hops to the
// UI thread. The event is rendered from its own payload only.
func (l *liveScreen) observe(e aylmeri.Event) {
	tag, line := aylmeri.DescribeEvent(e)
	uiDo(func() {
		l.rows = append(l.rows, liveRow{seq: e.Seq, at: e.Time, tag: tag, line: line})
		switch e.Type {
		case "model_call":
			var c aylmeri.ModelCall
			if jsonUnmarshal(e.Payload, &c) == nil {
				l.modelCalls++
				l.promptTok += c.PromptTokens
				l.outTok += c.OutputTokens
				l.evalMS += c.EvalMS
			}
			l.setPhase("Model answered · kernel deciding", colText)
		case "policy_allowed":
			l.toolCalls++
			l.setPhase("Kernel allowed the action", colSage)
		case "policy_denied":
			l.denied++
			l.setPhase("Kernel denied the action · model asked again", colClay)
		case "approval_asked":
			l.setPhase("Waiting for your decision", colBrassHi)
		case "approval_decided":
			if strings.Contains(string(e.Payload), `"allowed-once"`) {
				l.approvals++
			} else {
				l.rejections++
			}
			l.approve.Objects = nil
			l.approve.Refresh()
		case "tool_executed":
			l.setPhase("Tool ran · evidence recorded · asking the model", colText)
		case "observation":
			l.obs++
		case "guard_advisory":
			l.advisories++
		case "context_compacted":
			l.compactions++
		case "claims_rejected":
			l.rejectedClaims++
			l.setPhase("Verifier returned claims to the model", colBrassHi)
		case "run_started":
			l.setPhase("Running · waiting for the model", colText)
		}
		l.updateStats()
		l.list.Refresh()
		l.list.ScrollToBottom()
	})
}

func (l *liveScreen) updateStats() {
	l.modelBar.SetValue(float64(min(l.modelCalls, l.maxModel)))
	l.toolBar.SetValue(float64(min(l.toolCalls, l.maxTools)))
	set := func(k, v string) {
		if t, ok := l.statText[k]; ok {
			t.Text = v
			t.Refresh()
		}
	}
	rate := "—"
	if l.evalMS > 0 {
		rate = fmt.Sprintf("%.1f", float64(l.outTok)/(float64(l.evalMS)/1000))
	}
	set("rate", rate)
	set("tokens", fmt.Sprintf("%d → %d", l.promptTok, l.outTok))
	set("denied", fmt.Sprint(l.denied))
	set("obs", fmt.Sprint(l.obs))
	set("approvals", fmt.Sprintf("%d · %d", l.approvals, l.rejections))
	set("guards", fmt.Sprintf("%d · %d", l.advisories, l.compactions))
}

// ask is the Approver. It shows one card bound to one action hash and
// blocks the run until the operator decides or the run is stopped.
func (l *liveScreen) ask(ctx context.Context, req aylmeri.ApprovalRequest) (aylmeri.Decision, error) {
	answer := make(chan aylmeri.Decision, 1)
	uiDo(func() { l.showApproval(req, answer) })
	select {
	case d := <-answer:
		return d, nil
	case <-ctx.Done():
		uiDo(func() {
			l.approve.Objects = nil
			l.approve.Refresh()
		})
		return aylmeri.Cancelled, ctx.Err()
	}
}

func (l *liveScreen) showApproval(req aylmeri.ApprovalRequest, answer chan aylmeri.Decision) {
	decided := false
	decide := func(d aylmeri.Decision) {
		if decided {
			return
		}
		decided = true
		answer <- d
		l.approve.Objects = nil
		l.approve.Refresh()
	}
	yes := widget.NewButtonWithIcon("Approve once", theme.ConfirmIcon(), func() { decide(aylmeri.AllowedOnce) })
	yes.Importance = widget.HighImportance
	no := widget.NewButtonWithIcon("Reject", theme.CancelIcon(), func() { decide(aylmeri.Rejected) })
	no.Importance = widget.DangerImportance
	a := req.Action
	details := fmt.Sprintf("tool %s", a.Tool)
	if a.Target != "" {
		details += fmt.Sprintf(" · target %s · port %d", a.Target, a.Port)
	}
	if a.Path != "" {
		details += " · path " + a.Path
	}
	if a.Evidence != "" {
		details += " · evidence " + viewmodelShort(a.Evidence)
	}
	effect := aylmeri.Tools[a.Tool].Effect
	card := container.NewVBox(
		container.NewHBox(text("APPROVAL NEEDED", 13, colBrassHi, fyne.TextStyle{Bold: true}),
			layout.NewSpacer(),
			text(fmt.Sprintf("tool call %d of %d", req.ToolCalls, req.MaxTools), 12, colMuted, fyne.TextStyle{})),
		text(aylmeri.Clip(aylmeri.DescribeAction(a), 120), 17, colText, fyne.TextStyle{Bold: true, Monospace: true}),
		muted(aylmeri.Clip(details, 300)+" · effect "+effect),
		text("action hash "+req.ActionHash, 10, colMuted, fyne.TextStyle{Monospace: true}),
		muted("The kernel already allowed this. Approving runs it exactly once; rejecting tells the model to choose again."),
		container.NewGridWithColumns(2, yes, no),
	)
	bg := canvas.NewRectangle(colPanelHi)
	bg.StrokeColor, bg.StrokeWidth, bg.CornerRadius = colBrass, 2, 10
	l.approve.Objects = []fyne.CanvasObject{container.NewStack(bg, padded(12, card))}
	l.approve.Refresh()
	l.a.win.RequestFocus()
}

func (l *liveScreen) finish(store *aylmeri.Store, err error) {
	l.running = false
	l.cancel = nil
	l.activity.Stop()
	l.startBtn.Enable()
	l.stopBtn.Disable()
	l.approve.Objects = nil
	l.approve.Refresh()
	status, detail := aylmeri.StatusFailed, ""
	if err != nil {
		detail = err.Error()
	}
	if store != nil {
		status, detail = store.Status()
	}
	if store == nil && err != nil {
		l.setPhase("Run refused before it started", colClay)
		dialog.ShowError(err, l.a.win)
		return
	}
	col := runStatusColor(status)
	l.setPhase("Run "+status, col)
	st := store.Stats()
	msg := fmt.Sprintf("%s · %d of %d claim(s) supported · %d model calls · %d tool runs · %s",
		strings.ToUpper(status), st.Supported, st.Claims, st.ModelCalls, st.ToolRuns, st.Wall.Round(time.Millisecond))
	open := widget.NewButtonWithIcon("Open in viewer", theme.VisibilityIcon(), func() { l.a.openRun(l.runDir) })
	open.Importance = widget.HighImportance
	items := []fyne.CanvasObject{text(msg, 14, col, fyne.TextStyle{Bold: true})}
	if detail != "" {
		items = append(items, muted(aylmeri.Clip(detail, 400)))
	}
	items = append(items, container.NewHBox(open,
		widget.NewButtonWithIcon("Run library", theme.HistoryIcon(), func() { l.a.navigate("runs") })))
	bg := canvas.NewRectangle(colPanelHi)
	bg.StrokeColor, bg.StrokeWidth, bg.CornerRadius = col, 1, 10
	l.banner.Objects = []fyne.CanvasObject{container.NewStack(bg, padded(12, container.NewVBox(items...)))}
	l.banner.Refresh()
}

func jsonUnmarshal(data []byte, v any) error { return json.Unmarshal(data, v) }

func viewmodelShort(id string) string {
	if len(id) == 64 {
		return id[:12] + "…"
	}
	return id
}
