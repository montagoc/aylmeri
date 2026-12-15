package main

import (
	"strings"
	"testing"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/widget"

	"github.com/montagoc/aylmeri"
)

func findButton(root fyne.CanvasObject, label string) *widget.Button {
	var found *widget.Button
	walk(root, func(o fyne.CanvasObject) {
		if b, ok := o.(*widget.Button); ok && b.Text == label && found == nil {
			found = b
		}
	})
	return found
}

func findText(root fyne.CanvasObject, contains string) string {
	var found string
	walk(root, func(o fyne.CanvasObject) {
		if t, ok := o.(*canvas.Text); ok && found == "" && strings.Contains(t.Text, contains) {
			found = t.Text
		}
	})
	return found
}

// uiQueue stands in for the driver's UI thread: goroutines enqueue,
// the test goroutine runs them in pump.
type uiQueue chan func()

func (q uiQueue) pump() {
	for {
		select {
		case f := <-q:
			f()
		default:
			return
		}
	}
}

func newTestApp(t *testing.T) (*app, fyne.Window, uiQueue) {
	t.Helper()
	q := make(uiQueue, 4096)
	old := uiDo
	uiDo = func(f func()) { q <- f }
	t.Cleanup(func() { uiDo = old })
	fa := test.NewTempApp(t)
	fa.Settings().SetTheme(newTheme()) // the real theme, as main sets it
	ws, err := aylmeri.InitWorkspace(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	win := test.NewWindow(nil)
	t.Cleanup(win.Close)
	// Port 1 refuses at once: the Models list stays empty, the demo still runs.
	a := newApp(fa, win, ws, "http://127.0.0.1:1")
	win.SetContent(a.build())
	t.Cleanup(a.shutdown)
	win.Resize(fyne.NewSize(1500, 940))
	q.pump()
	return a, win, q
}

func TestEveryScreenBuildsAndTheSidebarFoldsWhenNarrow(t *testing.T) {
	a, win, _ := newTestApp(t)
	for _, s := range screens {
		a.navigate(s.id)
		if a.current != s.id || len(a.content.Objects) != 1 || a.content.Objects[0] == nil {
			t.Fatalf("screen %s did not show", s.id)
		}
		// A half-screen tile on a 2560 px, 1.6-scale laptop is ~780 px.
		if w := win.Content().MinSize().Width; w > 760 {
			t.Fatalf("screen %s needs %v px; it must fit a tiled half-screen window", s.id, w)
		}
		for _, b := range a.navBtns[s.id] {
			if b.Importance != widget.HighImportance {
				t.Fatalf("nav button for %s not highlighted", s.id)
			}
		}
	}
	shell := win.Content().(*fyne.Container)
	if !shell.Objects[0].Visible() || shell.Objects[1].Visible() {
		t.Fatal("wide window should show the full sidebar only")
	}
	win.Resize(fyne.NewSize(760, 900))
	if shell.Objects[0].Visible() || !shell.Objects[1].Visible() {
		t.Fatal("narrow window should fold the sidebar to the icon rail")
	}
	if x, w := shell.Objects[2].Position().X, shell.Objects[2].Size().Width; x != railWidth || x+w != shell.Size().Width {
		t.Fatalf("content at x=%v width %v in a shell %v wide", x, w, shell.Size().Width)
	}
}

// TestApprovedDemoRunEndToEnd drives Mission Control the way an operator
// does: demo model, approval mode, Start, Approve once on every card,
// then the run opens in the viewer from its verified scope copy.
func TestApprovedDemoRunEndToEnd(t *testing.T) {
	a, _, q := newTestApp(t)
	a.navigate("live")
	q.pump()
	l := a.live
	l.modelSel.SetSelected(demoModel)
	l.mode.SetSelected(modeApproval)
	test.Tap(l.startBtn)

	approved := 0
	deadline := time.Now().Add(60 * time.Second)
	for q.pump(); l.running; q.pump() {
		if time.Now().After(deadline) {
			t.Fatal("demo run did not finish")
		}
		if b := findButton(l.approve, "Approve once"); b != nil {
			test.Tap(b)
			approved++
		}
		time.Sleep(10 * time.Millisecond)
	}
	if approved == 0 {
		t.Fatal("no approval card appeared in approval mode")
	}
	if got := findText(l.banner, "COMPLETE"); got == "" {
		t.Fatalf("no COMPLETE banner; phase %q", l.phase.Text)
	}
	store, err := aylmeri.OpenStore(l.runDir)
	if err != nil {
		t.Fatal(err)
	}
	if status, detail := store.Status(); status != aylmeri.StatusComplete {
		t.Fatalf("status %s: %s", status, detail)
	}
	if st := store.Stats(); st.Approved != approved || st.NotApproved != 0 {
		t.Fatalf("store approved %d not-approved %d; operator tapped %d", st.Approved, st.NotApproved, approved)
	}
	if l.approvals != approved {
		t.Fatalf("live counter %d, tapped %d", l.approvals, approved)
	}

	a.openRun(l.runDir)
	if a.current != "viewer" || a.viewer.model.Status != aylmeri.StatusComplete {
		t.Fatalf("viewer: current %s status %q", a.current, a.viewer.model.Status)
	}
	runs, err := aylmeri.ListRuns(a.ws.RunsDir(), 10)
	if err != nil || len(runs) != 1 {
		t.Fatalf("run library: %v %v", runs, err)
	}
}

func TestRejectedDemoActionNeverRuns(t *testing.T) {
	a, _, q := newTestApp(t)
	a.navigate("live")
	q.pump()
	l := a.live
	l.modelSel.SetSelected(demoModel)
	l.mode.SetSelected(modeApproval)
	test.Tap(l.startBtn)
	deadline := time.Now().Add(60 * time.Second)
	for q.pump(); l.running; q.pump() {
		if time.Now().After(deadline) {
			t.Fatal("demo run did not finish")
		}
		if b := findButton(l.approve, "Reject"); b != nil {
			test.Tap(b)
		}
		time.Sleep(10 * time.Millisecond)
	}
	store, err := aylmeri.OpenStore(l.runDir)
	if err != nil {
		t.Fatal(err)
	}
	if st := store.Stats(); st.ToolRuns != 0 || st.NotApproved == 0 {
		t.Fatalf("rejected every action, yet tool runs %d, not approved %d", st.ToolRuns, st.NotApproved)
	}
}

func TestBenchScreenRunsBothSuites(t *testing.T) {
	a, _, q := newTestApp(t)
	a.navigate("bench")
	q.pump()
	screen := a.content.Objects[0]
	test.Tap(findButton(screen, "Run policy suite"))
	if got := strings.Fields(findText(screen, "passed")); len(got) < 3 || got[0] != got[2] || got[0] == "0" {
		t.Fatalf("policy suite summary %q", got) // "N / N passed"
	}
	test.Tap(findButton(screen, "Run scenario suite"))
	deadline := time.Now().Add(120 * time.Second)
	var got string
	for got == "" {
		if time.Now().After(deadline) {
			t.Fatal("scenario suite did not finish")
		}
		time.Sleep(20 * time.Millisecond)
		q.pump()
		got = findText(screen, "passed in")
	}
	parts := strings.Fields(got) // "N / M passed in D"
	if parts[0] != parts[2] || parts[0] == "0" {
		t.Fatalf("scenario suite: %q", got)
	}
}
