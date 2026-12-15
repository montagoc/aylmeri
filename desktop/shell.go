package main

import (
	"context"
	"fmt"
	"image/color"
	"os"
	"sync"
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

// app is the workstation: a sidebar of screens over one workspace.
// Mission Control is built once and kept, so a run keeps streaming
// while the operator looks at other screens.
type app struct {
	fa  fyne.App
	win fyne.Window
	ws  aylmeri.Workspace

	mu        sync.Mutex
	ollamaURL string
	model     string // chosen for runs; "" means the harness default

	content *fyne.Container
	navBtns map[string][]*widget.Button
	current string

	live   *liveScreen
	viewer *console

	ollamaDot  *canvas.Circle
	ollamaMini *canvas.Circle
	ollamaText *canvas.Text
	stop       context.CancelFunc
}

// uiDo runs f on the UI thread. Every goroutine hops through it; tests
// swap in a queue they drain themselves, which models the driver's single
// UI thread and keeps the race detector meaningful.
var uiDo = fyne.Do

type screenDef struct {
	id, title string
	icon      func() fyne.Resource // resolved after the app starts: theme icons need it
}

var screens = []screenDef{
	{"live", "Mission Control", theme.MediaPlayIcon},
	{"runs", "Run library", theme.HistoryIcon},
	{"viewer", "Run viewer", theme.VisibilityIcon},
	{"scopes", "Scope builder", theme.DocumentIcon},
	{"models", "Models", theme.ComputerIcon},
	{"harness", "Harness", theme.SettingsIcon},
	{"bench", "Benchmarks", theme.ConfirmIcon},
}

func newApp(fa fyne.App, win fyne.Window, ws aylmeri.Workspace, ollamaURL string) *app {
	a := &app{fa: fa, win: win, ws: ws, ollamaURL: ollamaURL, navBtns: map[string][]*widget.Button{}}
	a.viewer = &console{win: win, model: viewmodel.Demo(time.Now()), app: a}
	return a
}

func (a *app) endpoint() string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.ollamaURL
}

func (a *app) setEndpoint(u string) {
	a.mu.Lock()
	a.ollamaURL = u
	a.mu.Unlock()
}

func (a *app) chosenModel() string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.model
}

func (a *app) setModel(m string) {
	a.mu.Lock()
	a.model = m
	a.mu.Unlock()
}

func (a *app) build() fyne.CanvasObject {
	a.content = container.NewStack()
	a.live = newLiveScreen(a)
	ctx, cancel := context.WithCancel(context.Background())
	a.stop = cancel
	go a.watchOllama(ctx)
	return container.New(shellLayout{}, a.sidebar(), a.rail(), a.content)
}

// compactBelow is the window width under which the sidebar shrinks to
// an icon rail, so a tiled half-screen window keeps room for content.
const compactBelow = 1100

const (
	sidebarWidth = 236
	railWidth    = 60
)

type shellLayout struct{}

func (shellLayout) Layout(o []fyne.CanvasObject, size fyne.Size) {
	show, hide, w := o[0], o[1], float32(sidebarWidth)
	if size.Width < compactBelow {
		show, hide, w = o[1], o[0], railWidth
	}
	if hide.Visible() {
		hide.Hide()
	}
	if !show.Visible() {
		show.Show()
	}
	place(show, 0, 0, w, size.Height)
	place(o[2], w, 0, size.Width-w, size.Height)
}

func (shellLayout) MinSize(o []fyne.CanvasObject) fyne.Size {
	c := o[2].MinSize()
	return fyne.NewSize(railWidth+c.Width, max(c.Height, o[1].MinSize().Height))
}

func brandMark() fyne.CanvasObject {
	ring := canvas.NewCircle(color.Transparent)
	ring.StrokeColor = colBrass
	ring.StrokeWidth = 2
	dot := canvas.NewCircle(colBrassHi)
	return container.NewGridWrap(fyne.NewSize(30, 30), container.NewStack(ring,
		container.New(layout.NewCustomPaddedLayout(10, 10, 10, 10), dot)))
}

// rail is the compact sidebar: the same screens as icons.
func (a *app) rail() fyne.CanvasObject {
	items := []fyne.CanvasObject{container.NewCenter(padded(6, brandMark())), widget.NewSeparator()}
	for _, s := range screens {
		s := s
		b := widget.NewButtonWithIcon("", s.icon(), func() { a.navigate(s.id) })
		b.Importance = widget.LowImportance
		a.navBtns[s.id] = append(a.navBtns[s.id], b)
		items = append(items, b)
	}
	a.ollamaMini = canvas.NewCircle(colMuted)
	foot := container.NewCenter(container.NewGridWrap(fyne.NewSize(10, 10), a.ollamaMini))
	side := container.NewBorder(container.NewVBox(items...), padded(10, foot), nil, nil)
	return container.NewStack(canvas.NewRectangle(colPanel), padded(6, side))
}

func (a *app) shutdown() {
	if a.stop != nil {
		a.stop()
	}
	a.live.cancelRun()
}

func (a *app) sidebar() fyne.CanvasObject {
	brand := container.NewHBox(brandMark(), container.NewVBox(
		text("Aylmeri", 20, colText, fyne.TextStyle{Bold: true}),
		text("operator workstation · v"+aylmeri.Version, 11, colMuted, fyne.TextStyle{}),
	))
	items := []fyne.CanvasObject{padded(6, brand), widget.NewSeparator()}
	for _, s := range screens {
		s := s
		b := widget.NewButtonWithIcon(s.title, s.icon(), func() { a.navigate(s.id) })
		b.Alignment = widget.ButtonAlignLeading
		b.Importance = widget.LowImportance
		a.navBtns[s.id] = append(a.navBtns[s.id], b)
		items = append(items, b)
	}
	a.ollamaDot = canvas.NewCircle(colMuted)
	a.ollamaText = text("Ollama: checking…", 11, colMuted, fyne.TextStyle{})
	foot := container.NewVBox(widget.NewSeparator(),
		container.NewHBox(container.NewGridWrap(fyne.NewSize(9, 9), a.ollamaDot), a.ollamaText),
		text(truncate(a.ws.Root, 34), 10, colMuted, fyne.TextStyle{Monospace: true}),
		text("The model proposes. Code decides.", 11, colBrass, fyne.TextStyle{Italic: true}),
	)
	side := container.NewBorder(container.NewVBox(items...), padded(8, foot), nil, nil)
	bg := canvas.NewRectangle(colPanel)
	return container.NewStack(bg, padded(8, side))
}

func (a *app) navigate(id string) {
	var obj fyne.CanvasObject
	switch id {
	case "live":
		a.live.refreshChoices()
		obj = a.live.root
	case "runs":
		obj = newRunsScreen(a)
	case "viewer":
		obj = a.viewer.build()
	case "scopes":
		obj = newScopeScreen(a)
	case "models":
		obj = newModelsScreen(a)
	case "harness":
		obj = newHarnessScreen(a)
	case "bench":
		obj = newBenchScreen(a)
	default:
		id = "live"
		obj = a.live.root
	}
	a.current = id
	for sid, bs := range a.navBtns {
		for _, b := range bs {
			if sid == id {
				b.Importance = widget.HighImportance
			} else {
				b.Importance = widget.LowImportance
			}
			b.Refresh()
		}
	}
	a.content.Objects = []fyne.CanvasObject{obj}
	a.content.Refresh()
}

// openRun shows a recorded run. Runs since 0.3 carry a scope copy that
// is checked against the recorded hash; older runs ask for the file.
func (a *app) openRun(dir string) { a.openRunWithScope(dir, "") }

func (a *app) openRunWithScope(dir, scopePath string) {
	var m *viewmodel.Model
	var err error
	if scopePath != "" {
		m, err = viewmodel.Load(dir, scopePath)
	} else {
		m, err = viewmodel.LoadRun(dir)
	}
	if err != nil && scopePath == "" {
		dialog.ShowConfirm("Scope file needed",
			fmt.Sprintf("%v\n\nChoose the scope file this run was recorded with? "+
				"It is accepted only if its hash matches the run.", err),
			func(ok bool) {
				if !ok {
					return
				}
				dialog.ShowFileOpen(func(f fyne.URIReadCloser, ferr error) {
					if ferr != nil || f == nil {
						return
					}
					path := f.URI().Path()
					_ = f.Close()
					a.openRunWithScope(dir, path)
				}, a.win)
			}, a.win)
		return
	}
	if err != nil {
		dialog.ShowError(err, a.win)
		return
	}
	a.viewer.model, a.viewer.selected = m, 0
	a.navigate("viewer")
}

func (a *app) watchOllama(ctx context.Context) {
	check := func() {
		o, err := aylmeri.NewOllama(a.endpoint(), aylmeri.Settings{})
		status, col := "", colClay
		if err == nil {
			cctx, cancel := context.WithTimeout(ctx, 3*time.Second)
			v, verr := o.Version(cctx)
			models, merr := o.ListModels(cctx)
			cancel()
			switch {
			case verr != nil:
				status = "Ollama unreachable"
			case merr != nil:
				status = "Ollama " + v + " · models unreadable"
			default:
				local := 0
				for _, m := range models {
					if !m.Cloud() {
						local++
					}
				}
				status, col = fmt.Sprintf("Ollama %s · %d local model(s)", v, local), colSage
			}
		} else {
			status = "bad endpoint"
		}
		uiDo(func() {
			a.ollamaText.Text = status
			a.ollamaText.Refresh()
			for _, d := range []*canvas.Circle{a.ollamaDot, a.ollamaMini} {
				d.FillColor = col
				d.Refresh()
			}
		})
	}
	check()
	t := time.NewTicker(20 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			check()
		}
	}
}

// screenFrame gives every screen the same title bar.
func screenFrame(title, subtitle string, actions []fyne.CanvasObject, body fyne.CanvasObject) fyne.CanvasObject {
	sub := widget.NewLabel(subtitle) // ellipsizes, so a long path never widens the window
	sub.Importance = widget.LowImportance
	sub.Truncation = fyne.TextTruncateEllipsis
	head := container.NewVBox(text(title, 22, colText, fyne.TextStyle{Bold: true}), sub)
	bar := container.NewBorder(nil, nil, nil, container.NewHBox(actions...), head)
	top := container.NewVBox(container.New(layout.NewCustomPaddedLayout(14, 10, 20, 20), bar),
		widget.NewSeparator())
	return container.NewBorder(top, nil, nil, nil, body)
}

func fileExists(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}

// settle repaints every object once the compositor has configured the
// window. On Wayland the output scale can arrive after the first frame,
// and objects nothing else refreshes keep textures drawn at the old scale.
func (a *app) settle() {
	for _, d := range []time.Duration{300 * time.Millisecond, 1500 * time.Millisecond} {
		time.AfterFunc(d, func() { uiDo(func() { walk(a.win.Content(), fyne.CanvasObject.Refresh) }) })
	}
}

// walk visits every object under o, through containers, scrolls and splits.
func walk(o fyne.CanvasObject, visit func(fyne.CanvasObject)) {
	if o == nil {
		return
	}
	visit(o)
	switch v := o.(type) {
	case *fyne.Container:
		for _, c := range v.Objects {
			walk(c, visit)
		}
	case *container.Scroll:
		walk(v.Content, visit)
	case *container.Split:
		walk(v.Leading, visit)
		walk(v.Trailing, visit)
	}
}
