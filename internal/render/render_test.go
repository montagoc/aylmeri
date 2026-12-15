package render_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/montagoc/aylmeri/internal/render"
)

func find(n render.Node, t string) []render.Node {
	var out []render.Node
	if n.T == t {
		out = append(out, n)
	}
	for _, c := range n.C {
		out = append(out, find(c, t)...)
	}
	return out
}

func TestMarkdownBecomesKnownNodesOnly(t *testing.T) {
	src := "# Title\n\nSome **bold** and *soft* text with `code` and ~~gone~~.\n\n" +
		"1. one\n2. two\n\n- [x] done\n- [ ] todo\n\n> quoted\n\n---\n\n" +
		"| Port | Service |\n|-----:|:--------|\n| 22 | ssh |\n\n" +
		"```python\ndef f(x):\n    return \"s\"  # c\n```\n\n[site](https://example.org/a) <https://auto.example>\n"
	doc := render.Markdown(src)
	known := map[string]bool{}
	for _, k := range []string{render.Doc, render.Paragraph, render.Heading, render.List, render.Ordered, render.Item,
		render.Quote, render.Code, render.Token, render.Rule, render.Table, render.Row, render.Cell, render.Text,
		render.Emphasis, render.Strong, render.Strike, render.CodeSpan, render.Link, render.Break} {
		known[k] = true
	}
	var check func(n render.Node)
	check = func(n render.Node) {
		if !known[n.T] {
			t.Errorf("unknown node type %q", n.T)
		}
		for _, c := range n.C {
			check(c)
		}
	}
	check(doc)
	for typ, want := range map[string]int{render.Heading: 1, render.Strong: 1, render.Emphasis: 1, render.CodeSpan: 1,
		render.Strike: 1, render.Ordered: 1, render.List: 1, render.Item: 4, render.Quote: 1, render.Rule: 1,
		render.Table: 1, render.Row: 2, render.Cell: 4, render.Code: 1, render.Link: 2} {
		if got := len(find(doc, typ)); got != want {
			t.Errorf("%s: %d nodes, want %d", typ, got, want)
		}
	}
	items := find(doc, render.Item)
	if items[2].K != "done" || items[3].K != "todo" {
		t.Errorf("task items: %q %q", items[2].K, items[3].K)
	}
	cells := find(doc, render.Cell)
	if cells[0].K != "right" || cells[1].K != "left" || find(doc, render.Row)[0].K != "head" {
		t.Errorf("table alignment or header lost: %+v", cells[:2])
	}
	code := find(doc, render.Code)[0]
	classes := map[string]bool{}
	text := ""
	for _, tok := range code.C {
		classes[tok.K] = true
		text += tok.S
	}
	if code.K != "python" || !classes["k"] || !classes["s"] || !classes["c"] || text != "def f(x):\n    return \"s\"  # c" {
		t.Errorf("highlighting: %v %q", classes, text)
	}
	if links := find(doc, render.Link); links[0].S != "https://example.org/a" || links[1].S != "https://auto.example" {
		t.Errorf("links: %+v", links)
	}
}

// A model's output can contain anything. None of it may become markup.
func TestHostileMarkdownStaysText(t *testing.T) {
	src := "<script>alert(1)</script>\n\n<img src=x onerror=alert(1)>\n\ninline <b onclick=\"x()\">b</b> text\n\n" +
		"![pixel](https://tracker.example/p.gif)\n\n[click](javascript:alert(1))\n\n<details><summary>x</summary>\n\nhidden\n\n</details>\n"
	doc := render.Markdown(src)
	data, _ := json.Marshal(doc)
	for _, n := range find(doc, render.Text) {
		_ = n
	}
	plain := render.PlainText(doc)
	for _, want := range []string{"<script>alert(1)</script>", "<img src=x onerror=alert(1)>", `<b onclick="x()">`,
		"[image: pixel] (https://tracker.example/p.gif)"} {
		if !strings.Contains(plain, want) {
			t.Errorf("hostile source not kept as text %q:\n%s", want, plain)
		}
	}
	// The only node types are the whitelisted ones, and the javascript:
	// address is data on a link node the front end never follows.
	if strings.Contains(string(data), `"t":"html"`) || strings.Contains(string(data), `"t":"img"`) {
		t.Fatalf("an HTML or image node escaped: %s", data)
	}
	if l := find(doc, render.Link); len(l) != 1 || l[0].S != "javascript:alert(1)" {
		t.Fatalf("links: %+v", l)
	}
}

func TestUnknownLanguageAndPlain(t *testing.T) {
	doc := render.Markdown("```nosuchlang\nx <y> z\n```\n\n    indented\n")
	codes := find(doc, render.Code)
	if len(codes) != 2 || len(codes[0].C) != 1 || codes[0].C[0].S != "x <y> z" || codes[1].C[0].S != "indented" {
		t.Fatalf("code blocks: %+v", codes)
	}
	p := render.Plain("# not a heading\n<b>")
	if len(find(p, render.Heading)) != 0 || render.PlainText(p) != "# not a heading\n<b>" {
		t.Fatalf("plain: %+v", p)
	}
	if empty := render.Markdown(""); empty.T != render.Doc || len(empty.C) != 0 {
		t.Fatalf("empty: %+v", empty)
	}
	// Unfinished Markdown, as seen mid-stream, still renders.
	half := render.Markdown("Here is code:\n\n```bash\nnmap -sV 10.0.0")
	if c := find(half, render.Code); len(c) != 1 || !strings.Contains(render.PlainText(half), "nmap -sV 10.0.0") {
		t.Fatalf("half-written block: %+v", half)
	}
}
