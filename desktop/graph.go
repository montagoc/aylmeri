package main

import (
	"fmt"
	"image/color"
	"math"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/widget"

	"github.com/montagoc/aylmeri/desktop/internal/viewmodel"
)

// The authorized boundary, drawn as one custom canvas widget: the
// written scope as a ring, the policy kernel at the centre, and one
// node per scope target, exactly as the scope file spells it. A CIDR
// is one node; nothing invents hosts inside it. Nodes are clickable
// and drive the detail rail. Beyond maxGraphNodes the graph says so
// instead of pretending to be a network map.
const maxGraphNodes = 16

type graph struct {
	widget.BaseWidget
	targets  []viewmodel.TargetView
	selected int
	onSelect func(int)
	rects    []fyne.Position // node origins, for hit testing
	nodeSize fyne.Size
}

func newGraph(targets []viewmodel.TargetView, onSelect func(int)) *graph {
	g := &graph{targets: targets, onSelect: onSelect}
	g.ExtendBaseWidget(g)
	return g
}

func (g *graph) shown() int { return min(len(g.targets), maxGraphNodes) }

func (g *graph) Tapped(e *fyne.PointEvent) {
	for i, pos := range g.rects {
		if e.Position.X >= pos.X && e.Position.X <= pos.X+g.nodeSize.Width &&
			e.Position.Y >= pos.Y && e.Position.Y <= pos.Y+g.nodeSize.Height {
			g.selected = i
			g.Refresh()
			if g.onSelect != nil {
				g.onSelect(i)
			}
			return
		}
	}
}

func stateColor(state string) color.Color {
	switch state {
	case "Evidence recorded":
		return colSage
	case "Proposal denied":
		return colClay
	}
	return colMuted
}

type graphRenderer struct {
	g       *graph
	bg      *canvas.Rectangle
	grid    []*canvas.Line
	ring    *canvas.Ellipse
	ringTag *canvas.Text
	links   []*canvas.Line
	nodes   []*canvas.Rectangle
	addrs   []*canvas.Text
	kinds   []*canvas.Text
	states  []*canvas.Text
	kernel  *canvas.Rectangle
	kTitle  *canvas.Text
	kSub    *canvas.Text
	kSub2   *canvas.Text
	more    *canvas.Text
}

func text(s string, size float32, c color.Color, style fyne.TextStyle) *canvas.Text {
	t := canvas.NewText(s, c)
	t.TextSize = size
	t.TextStyle = style
	return t
}

func (g *graph) CreateRenderer() fyne.WidgetRenderer {
	r := &graphRenderer{g: g}
	r.bg = canvas.NewRectangle(colGraph)
	r.bg.StrokeColor = colLine
	r.bg.StrokeWidth = 1
	r.bg.CornerRadius = 14
	for i := 0; i < 28; i++ {
		l := canvas.NewLine(colGrid)
		l.StrokeWidth = 1
		r.grid = append(r.grid, l)
	}
	r.ring = canvas.NewEllipse(color.Transparent)
	r.ring.StrokeColor = color.NRGBA{R: 0xc9, G: 0x9a, B: 0x4a, A: 0x59}
	r.ring.StrokeWidth = 1
	r.ringTag = text("written scope", 12, colBrass, fyne.TextStyle{Bold: true})
	r.ringTag.Alignment = fyne.TextAlignCenter
	for i := 0; i < g.shown(); i++ {
		t := g.targets[i]
		link := canvas.NewLine(color.NRGBA{R: 0xc9, G: 0x9a, B: 0x4a, A: 0x4d})
		link.StrokeWidth = 2
		r.links = append(r.links, link)
		node := canvas.NewRectangle(colPanel)
		node.CornerRadius = 12
		node.StrokeWidth = 1
		r.nodes = append(r.nodes, node)
		size := float32(15)
		if len(t.Address) > 18 {
			size = 11
		} else if len(t.Address) > 13 {
			size = 13
		}
		r.addrs = append(r.addrs, text(t.Address, size, colText,
			fyne.TextStyle{Bold: true, Monospace: true}))
		kind := "host in scope"
		if t.CIDR {
			kind = "CIDR in scope"
		}
		r.kinds = append(r.kinds, text(kind, 12, colMuted, fyne.TextStyle{}))
		r.states = append(r.states, text("● "+t.State, 12, stateColor(t.State),
			fyne.TextStyle{Bold: true}))
	}
	r.kernel = canvas.NewRectangle(colBrassHi)
	r.kernel.CornerRadius = 12
	r.kTitle = text("Policy kernel", 18, colInk, fyne.TextStyle{Bold: true})
	r.kTitle.Alignment = fyne.TextAlignCenter
	r.kSub = text("fail closed · budgets", 12, colInk, fyne.TextStyle{})
	r.kSub.Alignment = fyne.TextAlignCenter
	r.kSub2 = text("loopback model", 12, colInk, fyne.TextStyle{})
	r.kSub2.Alignment = fyne.TextAlignCenter
	r.more = text("", 12, colMuted, fyne.TextStyle{})
	r.more.Alignment = fyne.TextAlignCenter
	if extra := len(g.targets) - g.shown(); extra > 0 {
		r.more.Text = fmt.Sprintf("+%d more target(s) in the scope file, not drawn", extra)
	}
	r.Refresh()
	return r
}

func (r *graphRenderer) Destroy() {}

func (r *graphRenderer) MinSize() fyne.Size { return fyne.NewSize(420, 300) }

func (r *graphRenderer) Objects() []fyne.CanvasObject {
	out := []fyne.CanvasObject{r.bg}
	for _, l := range r.grid {
		out = append(out, l)
	}
	out = append(out, r.ring)
	for _, l := range r.links {
		out = append(out, l)
	}
	for i := range r.nodes {
		out = append(out, r.nodes[i], r.addrs[i], r.kinds[i], r.states[i])
	}
	return append(out, r.kernel, r.kTitle, r.kSub, r.kSub2, r.ringTag, r.more)
}

func (r *graphRenderer) Refresh() {
	for i, node := range r.nodes {
		if i == r.g.selected {
			node.StrokeColor = colBrassHi
			node.StrokeWidth = 2
			node.FillColor = colPanelHi
		} else {
			node.StrokeColor = colLine
			node.StrokeWidth = 1
			node.FillColor = colPanel
		}
		node.Refresh()
	}
}

func place(o fyne.CanvasObject, x, y, w, h float32) {
	o.Move(fyne.NewPos(x, y))
	o.Resize(fyne.NewSize(w, h))
}

func (r *graphRenderer) Layout(size fyne.Size) {
	w, h := size.Width, size.Height
	place(r.bg, 0, 0, w, h)
	// Faint graph paper, clipped by simply staying inside the panel.
	for i, l := range r.grid {
		if i < 16 {
			x := w * float32(i+1) / 17
			l.Position1, l.Position2 = fyne.NewPos(x, 8), fyne.NewPos(x, h-8)
		} else {
			y := h * float32(i-15) / 13
			l.Position1, l.Position2 = fyne.NewPos(8, y), fyne.NewPos(w-8, y)
		}
	}
	cx, cy := w/2, h/2
	rx, ry := w*0.36, h*0.34
	place(r.ring, cx-rx, cy-ry, rx*2, ry*2)
	place(r.ringTag, cx-90, cy-ry-24, 180, 18)

	n := r.g.shown()
	node := fyne.NewSize(176, 82)
	if n > 6 {
		node = fyne.NewSize(150, 72)
	}
	r.g.nodeSize = node
	r.g.rects = r.g.rects[:0]
	for i := 0; i < n; i++ {
		angle := -3*math.Pi/4 + float64(i)*2*math.Pi/float64(max(n, 1))
		if n == 1 {
			angle = -math.Pi / 2
		}
		if n == 2 {
			angle = math.Pi + float64(i)*math.Pi
		}
		if n == 4 { // reading order: top row, then bottom row
			angle = []float64{-3 * math.Pi / 4, -math.Pi / 4,
				3 * math.Pi / 4, math.Pi / 4}[i]
		}
		x := cx + rx*float32(math.Cos(angle)) - node.Width/2
		y := cy + ry*float32(math.Sin(angle)) - node.Height/2
		x = min(max(x, 14), w-node.Width-14)
		y = min(max(y, 14), h-node.Height-14)
		r.g.rects = append(r.g.rects, fyne.NewPos(x, y))
		r.links[i].Position1 = fyne.NewPos(cx, cy)
		r.links[i].Position2 = fyne.NewPos(x+node.Width/2, y+node.Height/2)
		place(r.nodes[i], x, y, node.Width, node.Height)
		place(r.addrs[i], x+16, y+10, node.Width-24, 22)
		place(r.kinds[i], x+16, y+34, node.Width-24, 18)
		place(r.states[i], x+16, y+54, node.Width-24, 18)
	}
	kw, kh := float32(190), float32(92)
	place(r.kernel, cx-kw/2, cy-kh/2, kw, kh)
	place(r.kTitle, cx-kw/2, cy-kh/2+12, kw, 26)
	place(r.kSub, cx-kw/2, cy-kh/2+42, kw, 18)
	place(r.kSub2, cx-kw/2, cy-kh/2+60, kw, 18)
	place(r.more, cx-220, h-24, 440, 18)
}
