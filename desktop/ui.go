package main

import (
	"fmt"
	"image/color"
	"strconv"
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
	"github.com/montagoc/aylmeri/desktop/internal/viewmodel"
)

// One window, three panels, tabs below the graph: typed tools on the
// left, the authorized boundary in the centre, the selected target,
// proposals and claims on the right. Read-only throughout — there is
// no shell, no tool button and no endpoint to call. Tool output is
// untrusted data and is only ever put in plain-text labels.

type console struct {
	win      fyne.Window
	app      *app
	model    *viewmodel.Model
	selected int
	detail   *fyne.Container
}

func padded(p float32, o fyne.CanvasObject) fyne.CanvasObject {
	return container.New(layout.NewCustomPaddedLayout(p, p, p, p), o)
}

func label(s string, imp widget.Importance, style fyne.TextStyle) *widget.Label {
	l := widget.NewLabel(s)
	l.Importance = imp
	l.TextStyle = style
	l.Wrapping = fyne.TextWrapWord
	return l
}

func body(s string) *widget.Label { return label(s, widget.MediumImportance, fyne.TextStyle{}) }
func muted(s string) *widget.Label {
	return label(s, widget.LowImportance, fyne.TextStyle{})
}
func mono(s string, imp widget.Importance) *widget.Label {
	l := label(s, imp, fyne.TextStyle{Monospace: true})
	l.Wrapping = fyne.TextWrapWord
	return l
}
func heading(s string) *canvas.Text {
	return text(s, 18, colText, fyne.TextStyle{Bold: true})
}
func subheading(s string) *canvas.Text {
	return text(s, 15, colText, fyne.TextStyle{Bold: true})
}

func panel(c color.Color, content fyne.CanvasObject) fyne.CanvasObject {
	return container.NewStack(canvas.NewRectangle(c), content)
}

func truncate(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n-1]) + "…"
}

// columnsLayout keeps the rails at readable widths and gives the
// graph whatever is left.
type columnsLayout struct{ left, right float32 }

func (l columnsLayout) Layout(objects []fyne.CanvasObject, size fyne.Size) {
	if size.Width < 1000 {
		// Narrow (a tiled window): stack both rails in one column so the
		// centre keeps a readable width.
		rail, top := float32(290), size.Height*0.6
		place(objects[0], 0, 0, rail, top)
		place(objects[2], 0, top, rail, size.Height-top)
		place(objects[1], rail, 0, size.Width-rail, size.Height)
		return
	}
	left, right := l.left, l.right
	if size.Width < 1180 {
		left, right = 210, 300
	}
	centre := size.Width - left - right
	place(objects[0], 0, 0, left, size.Height)
	place(objects[1], left, 0, centre, size.Height)
	place(objects[2], left+centre, 0, right, size.Height)
}

func (l columnsLayout) MinSize([]fyne.CanvasObject) fyne.Size {
	return fyne.NewSize(640, 480)
}

func (c *console) build() fyne.CanvasObject {
	c.detail = container.NewVBox()
	c.refreshDetail()
	columns := container.New(columnsLayout{left: 244, right: 360},
		c.leftRail(), c.centre(), c.rightRail())
	return container.NewBorder(c.header(), nil, nil, nil, columns)
}

func (c *console) header() fyne.CanvasObject {
	m, s := c.model, c.model.Scope
	now := time.Now()
	state, stateCol := "Scope active", color.Color(colSage)
	if now.Before(s.NotBefore) {
		state, stateCol = "Scope not yet valid", colBrassHi
	} else if now.After(s.NotAfter) {
		state, stateCol = "Scope window ended", colClay
	}
	targets := strings.Join(s.Targets, ", ")
	if len(s.Targets) > 2 {
		targets = fmt.Sprintf("%d targets", len(s.Targets))
	}
	ports := make([]string, len(s.Ports))
	for i, p := range s.Ports {
		ports[i] = strconv.Itoa(p)
	}
	portText := "ports " + strings.Join(ports, ", ")
	if len(ports) > 8 {
		portText = fmt.Sprintf("%d ports", len(ports))
	}
	window := s.NotBefore.Local().Format("2006-01-02 15:04") + " to " +
		s.NotAfter.Local().Format("15:04 MST")
	if s.NotBefore.Local().Day() != s.NotAfter.Local().Day() {
		window = s.NotBefore.Local().Format("2006-01-02 15:04") + " to " +
			s.NotAfter.Local().Format("2006-01-02 15:04 MST")
	}
	name := widget.NewLabel(s.Name)
	name.TextStyle = fyne.TextStyle{Bold: true}
	name.SizeName = theme.SizeNameSubHeadingText
	name.Truncation = fyne.TextTruncateEllipsis
	status, statusCol := m.Status, runStatusColor(m.Status)
	if m.Demo {
		status, statusCol = "Synthetic demo", colBrassHi
	}
	details := widget.NewLabel(fmt.Sprintf("· %s · %s · %s · %s", window, targets, portText, s.Authorization))
	details.Importance = widget.LowImportance
	details.Truncation = fyne.TextTruncateEllipsis
	left := container.NewVBox(
		container.NewBorder(nil, nil, nil, text(status, 14, statusCol, fyne.TextStyle{Bold: true}), name),
		container.NewBorder(nil, nil, text(state, 13, stateCol, fyne.TextStyle{Bold: true}), nil, details),
	)
	counts := m.Counts()
	open := widget.NewButtonWithIcon("", theme.FolderOpenIcon(), c.openRun)
	right := container.NewHBox(
		stat("Proposals", strconv.Itoa(counts.Proposals),
			fmt.Sprintf("model limit %d", s.Budgets.MaxModelCalls), colBrass),
		stat("Observations", strconv.Itoa(counts.Observations),
			fmt.Sprintf("tool limit %d", s.Budgets.MaxToolCalls), colBrass),
		stat("Events", strconv.Itoa(counts.Events),
			fmt.Sprintf("%d denied", counts.Denied), colSage),
		open,
	)
	bar := container.NewBorder(nil, nil, nil, right, left)
	return panel(colPanel, container.NewBorder(nil, widget.NewSeparator(), nil, nil,
		container.New(layout.NewCustomPaddedLayout(10, 10, 18, 18), bar)))
}

// stat shows a recorded count next to the scope's limit, never as
// budget usage: the store records proposals and observations, not
// model retries or authorized calls.
func stat(name, value, note string, accent color.Color) fyne.CanvasObject {
	line := canvas.NewRectangle(accent)
	return container.NewGridWrap(fyne.NewSize(104, 54), container.NewVBox(
		text(name, 12, colMuted, fyne.TextStyle{}),
		text(value, 17, colText, fyne.TextStyle{Bold: true}),
		text(note, 11, colMuted, fyne.TextStyle{}),
		container.NewGridWrap(fyne.NewSize(92, 3), line),
	))
}

func (c *console) leftRail() fyne.CanvasObject {
	m := c.model
	rows := []fyne.CanvasObject{
		heading("Typed tools"),
		muted("Five capabilities. No shell, no free-form flags."),
	}
	for _, t := range m.Tools {
		imp, dotCol, scope := widget.MediumImportance, color.Color(colSage), "in scope"
		if !t.InScope {
			imp, dotCol, scope = widget.LowImportance, colLine, "not in scope"
		}
		name := mono(t.Name, imp)
		name.TextStyle = fyne.TextStyle{Monospace: true, Bold: true}
		rows = append(rows, widget.NewSeparator(), container.NewVBox(
			container.NewBorder(nil, nil, nil,
				text("●", 11, dotCol, fyne.TextStyle{}), name),
			muted(t.Limit),
			text(t.Effect+" · "+scope, 11, colMuted, fyne.TextStyle{Monospace: true}),
		))
	}
	anklet := panel(colBG, padded(14, container.NewVBox(
		text("The anklet stays on.", 13, colBrassHi, fyne.TextStyle{Bold: true}),
		muted("Scope, budgets and policy are reviewed Go. "+
			"The model proposes. Code decides."),
	)))
	run := m.RunDir
	if m.Demo {
		run = "no run loaded"
	}
	rows = append(rows, anklet, subheading("Run"),
		mono(run+"\nscope "+viewmodel.ShortHash(m.ScopeHash)+
			"\nharness "+viewmodel.ShortHash(m.HarnessHash)+
			"\nmodel "+m.ModelName, widget.LowImportance),
		muted(m.Task),
		muted(fmt.Sprintf("Budgets: %d tool calls · %d model calls · "+
			"%d output bytes · %d ms timeout · %d ms apart",
			m.Scope.Budgets.MaxToolCalls, m.Scope.Budgets.MaxModelCalls,
			m.Scope.Budgets.MaxOutputBytes, m.Scope.Budgets.ToolTimeoutMS,
			m.Scope.Budgets.MinToolIntervalMS)),
	)
	return panel(colPanel, container.NewVScroll(padded(18, container.NewVBox(rows...))))
}

func (c *console) centre() fyne.CanvasObject {
	g := newGraph(c.model.Targets, func(i int) {
		c.selected = i
		c.refreshDetail()
	})
	g.selected = c.selected
	top := container.New(layout.NewCustomPaddedLayout(16, 4, 20, 20),
		container.NewVBox(heading("Authorized boundary"),
			muted("Targets appear because the scope names them, "+
				"not because a scan found them. Click one for its evidence.")))
	graphArea := container.NewBorder(top, nil, nil, nil,
		container.New(layout.NewCustomPaddedLayout(6, 12, 20, 20), g))
	tabs := container.NewAppTabs(
		container.NewTabItem("Trajectory", c.trajectory()),
		container.NewTabItem("Stats", c.stats()),
		container.NewTabItem("Event log", c.eventLog()),
		container.NewTabItem("Evidence", c.evidence()),
		container.NewTabItem("Report", container.NewVScroll(
			padded(16, mono(c.model.Report, widget.MediumImportance)))),
	)
	split := container.NewVSplit(graphArea, tabs)
	split.Offset = 0.62
	return split
}

func (c *console) eventLog() fyne.CanvasObject {
	rows := []fyne.CanvasObject{}
	for _, e := range c.model.Events {
		imp := widget.MediumImportance
		if e.Type == "policy_denied" || e.Type == "verification_failed" {
			imp = widget.DangerImportance
		}
		rows = append(rows, container.NewBorder(nil, nil,
			text(fmt.Sprintf("%s  %-8s", e.Time.Local().Format("15:04:05"), e.Actor),
				12, colMuted, fyne.TextStyle{Monospace: true}),
			nil, mono(e.Summary, imp)))
	}
	if len(rows) == 0 {
		rows = append(rows, muted("No events recorded."))
	}
	return container.NewVScroll(padded(14, container.NewVBox(rows...)))
}

func (c *console) evidence() fyne.CanvasObject {
	rows := []fyne.CanvasObject{
		muted("Content-addressed artifacts, shown as plain text. " +
			"Tool output is untrusted data; the bytes on disk are the evidence."),
	}
	for _, e := range c.model.Evidence {
		rows = append(rows, widget.NewSeparator(),
			mono(e.ID, widget.HighImportance),
			muted(fmt.Sprintf("%s · %d bytes", e.Kinds, e.Bytes)))
		if e.Err != "" {
			rows = append(rows, label(e.Err, widget.DangerImportance, fyne.TextStyle{}))
		} else {
			rows = append(rows, mono(strings.TrimRight(e.Preview, "\n"),
				widget.LowImportance))
		}
	}
	if len(c.model.Evidence) == 0 {
		rows = append(rows, muted("No artifacts recorded."))
	}
	return container.NewVScroll(padded(14, container.NewVBox(rows...)))
}

func (c *console) rightRail() fyne.CanvasObject {
	rows := []fyne.CanvasObject{c.detail, widget.NewSeparator(),
		subheading("Proposals"),
		muted("Every recorded model action, with the kernel's and the operator's decision."),
	}
	for _, p := range c.model.Proposals {
		col := color.Color(colMuted)
		switch p.Status {
		case "Denied", "Tool error recorded", "Operator rejected", "Operator cancelled", "Approval unavailable", "Claims rejected":
			col = colClay
		case "Observation recorded", "Claims recorded", "Allowed", "Approved":
			col = colSage
		}
		name := mono(viewmodel.DescribeAction(p.Action), widget.MediumImportance)
		name.TextStyle = fyne.TextStyle{Monospace: true, Bold: true}
		rows = append(rows, container.NewVBox(
			name,
			container.NewHBox(
				text("● "+p.Status, 12, col, fyne.TextStyle{Bold: true}),
				text(p.Time.Local().Format("15:04:05"), 11, colMuted,
					fyne.TextStyle{Monospace: true})),
			muted(p.Detail),
		), widget.NewSeparator())
	}
	if len(c.model.Proposals) == 0 {
		rows = append(rows, muted("No proposals recorded."))
	}
	rows = append(rows, subheading("Claims"))
	for _, cl := range c.model.Claims {
		verdict, col := "● Unsupported", color.Color(colClay)
		if cl.Supported {
			verdict, col = "● Supported", colSage
		}
		ids := make([]string, len(cl.Claim.Evidence))
		for i, id := range cl.Claim.Evidence {
			ids[i] = viewmodel.ShortHash(id)
		}
		rows = append(rows, container.NewVBox(
			text(verdict, 12, col, fyne.TextStyle{Bold: true}),
			mono(fmt.Sprintf("%s %s = %s", cl.Claim.Subject,
				cl.Claim.Predicate, cl.Claim.Value), widget.HighImportance),
			muted(cl.Detail+" Evidence "+strings.Join(ids, ", ")+"."),
		))
	}
	if len(c.model.Claims) == 0 {
		rows = append(rows, muted("No claims recorded."))
	}
	return panel(colPanel, container.NewVScroll(padded(18, container.NewVBox(rows...))))
}

func (c *console) refreshDetail() {
	c.detail.Objects = nil
	if len(c.model.Targets) == 0 {
		c.detail.Add(muted("No targets in scope."))
		c.detail.Refresh()
		return
	}
	if c.selected >= len(c.model.Targets) {
		c.selected = 0
	}
	t := c.model.Targets[c.selected]
	kind := "Host named in the scope file"
	if t.CIDR {
		kind = "CIDR named in the scope file — one node, no invented hosts"
	}
	c.detail.Add(text(t.Address, 20, colText,
		fyne.TextStyle{Bold: true, Monospace: true}))
	c.detail.Add(muted(kind))
	c.detail.Add(text("● "+t.State, 13, stateColor(t.State),
		fyne.TextStyle{Bold: true}))
	for _, o := range t.Observations {
		c.detail.Add(mono(o.Kind+"  "+o.Subject, widget.MediumImportance))
		c.detail.Add(muted(viewmodel.FieldsText(o.Fields)))
		c.detail.Add(mono("evidence "+viewmodel.ShortHash(o.Evidence),
			widget.LowImportance))
	}
	for _, p := range t.Denied {
		c.detail.Add(label("Denied: "+viewmodel.DescribeAction(p.Action)+
			" — "+p.Detail, widget.DangerImportance, fyne.TextStyle{}))
	}
	if len(t.Observations) == 0 && len(t.Denied) == 0 {
		c.detail.Add(muted("Nothing in the event log touches this target."))
	}
	c.detail.Refresh()
}

// openRun asks for a run directory. A run that carries a verified
// scope copy opens directly; an older one asks for its scope file,
// because a run cannot be displayed honestly without the scope whose
// hash it recorded.
func (c *console) openRun() {
	dialog.ShowFolderOpen(func(dir fyne.ListableURI, err error) {
		if err != nil || dir == nil {
			return
		}
		if m, lerr := viewmodel.LoadRun(dir.Path()); lerr == nil {
			c.model, c.selected = m, 0
			c.app.navigate("viewer")
			return
		}
		dialog.ShowFileOpen(func(file fyne.URIReadCloser, err error) {
			if err != nil || file == nil {
				return
			}
			scopePath := file.URI().Path()
			_ = file.Close()
			model, err := viewmodel.Load(dir.Path(), scopePath)
			if err != nil {
				dialog.ShowError(err, c.win)
				return
			}
			c.model, c.selected = model, 0
			c.app.navigate("viewer")
		}, c.win)
	}, c.win)
}

func runStatusColor(status string) color.Color {
	switch status {
	case aylmeri.StatusComplete:
		return colSage
	case aylmeri.StatusIncomplete, aylmeri.StatusCancelled:
		return colBrassHi
	}
	return colClay
}

func (c *console) trajectory() fyne.CanvasObject {
	t := c.model.Trajectory
	if t == "" {
		t = "No trajectory: the synthetic demo is not a recorded run."
	}
	grid := widget.NewTextGridFromString(t)
	copyBtn := widget.NewButtonWithIcon("Copy", theme.ContentCopyIcon(), func() {
		c.win.Clipboard().SetContent(c.model.Trajectory)
	})
	return container.NewBorder(padded(6, container.NewHBox(
		muted("One line per recorded event. Tool output is untrusted; clips are marked."),
		layout.NewSpacer(), copyBtn)), nil, nil, nil, container.NewScroll(padded(10, grid)))
}

func (c *console) stats() fyne.CanvasObject {
	st := c.model.Stats
	if c.model.Demo {
		return padded(16, muted("Stats are derived from a recorded run's model_call and tool events. "+
			"Open a run to see them."))
	}
	row := func(k, v string) fyne.CanvasObject {
		return container.NewGridWithColumns(2, muted(k), mono(v, widget.MediumImportance))
	}
	ms := func(d time.Duration) string { return d.Round(time.Millisecond).String() }
	grid := container.NewVBox(
		subheading("Model"),
		row("Model calls", fmt.Sprintf("%d (%d valid, %d invalid)", st.ModelCalls, st.ValidCalls, st.InvalidCalls)),
		row("Tokens", fmt.Sprintf("%d prompt → %d output", st.PromptTokens, st.OutputTokens)),
		row("Decode rate", fmt.Sprintf("%.1f tok/s", st.TokensPerSecond())),
		row("Model time", ms(st.ModelTime)),
		widget.NewSeparator(), subheading("Kernel and operator"),
		row("Proposals", strconv.Itoa(st.Proposals)),
		row("Allowed / denied", fmt.Sprintf("%d / %d", st.Allowed, st.Denied)),
		row("Approved / not approved", fmt.Sprintf("%d / %d", st.Approved, st.NotApproved)),
		row("Advisories · compactions", fmt.Sprintf("%d · %d", st.Advisories, st.Compactions)),
		widget.NewSeparator(), subheading("Tools and evidence"),
		row("Tool runs (errors)", fmt.Sprintf("%d (%d)", st.ToolRuns, st.ToolErrors)),
		row("Tool time", ms(st.ToolTime)),
		row("Observations", strconv.Itoa(st.Observations)),
		row("Claims supported", fmt.Sprintf("%d of %d", st.Supported, st.Claims)),
		widget.NewSeparator(),
		row("Wall time", ms(st.Wall)),
		row("Status", c.model.Status+" "+c.model.StatusDetail),
		row("Approval mode", c.model.Approval),
	)
	return container.NewVScroll(padded(16, grid))
}
