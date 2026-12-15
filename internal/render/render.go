// Package render turns Markdown written by a model, a user or a tool
// into a small tree of known node types. Nothing in the tree is HTML:
// the desktop front end builds DOM nodes from it, the report exporter
// writes HTML and PDF from it, and anything the parser does not
// recognise becomes plain text. Raw HTML in the source is shown as
// text, never interpreted, and links and images are never fetched.
package render

import (
	"strings"

	"github.com/alecthomas/chroma/v2"
	"github.com/alecthomas/chroma/v2/lexers"
	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/extension"
	east "github.com/yuin/goldmark/extension/ast"
	"github.com/yuin/goldmark/text"
)

// Node types.
const (
	Doc       = "doc"
	Paragraph = "p"
	Heading   = "h"  // N is the level, 1 to 6
	List      = "ul" // unordered
	Ordered   = "ol" // N is the first number
	Item      = "li" // K is "todo" or "done" for task items
	Quote     = "quote"
	Code      = "code" // a code block; K is the language; children are "tok"
	Token     = "tok"  // K is a highlight class, S the text
	Rule      = "hr"
	Table     = "table"
	Row       = "tr"   // K is "head" for the header row
	Cell      = "td"   // K is "left", "right", "center" or ""
	Text      = "text" // S
	Emphasis  = "em"
	Strong    = "strong"
	Strike    = "del"
	CodeSpan  = "codespan" // S
	Link      = "link"     // S is the address; it is shown, never followed
	Break     = "br"
)

// Node is one element of the tree.
type Node struct {
	T string `json:"t"`
	S string `json:"s,omitempty"`
	K string `json:"k,omitempty"`
	N int    `json:"n,omitempty"`
	C []Node `json:"c,omitempty"`
}

const maxSource = 2 << 20 // more than this is shown as plain text

var md = goldmark.New(goldmark.WithExtensions(extension.Table, extension.Strikethrough, extension.TaskList))

// Markdown parses Markdown into a tree.
func Markdown(source string) Node {
	if len(source) > maxSource {
		return Plain(source)
	}
	src := []byte(source)
	root := md.Parser().Parse(text.NewReader(src))
	return Node{T: Doc, C: blocks(root, src)}
}

// Plain wraps text that must be shown exactly as it is.
func Plain(source string) Node {
	return Node{T: Doc, C: []Node{{T: Code, C: []Node{{T: Token, S: source}}}}}
}

func lines(n ast.Node, src []byte) string {
	var b strings.Builder
	l := n.Lines()
	for i := 0; i < l.Len(); i++ {
		seg := l.At(i)
		b.Write(seg.Value(src))
	}
	return b.String()
}

func blocks(parent ast.Node, src []byte) []Node {
	var out []Node
	for n := parent.FirstChild(); n != nil; n = n.NextSibling() {
		switch v := n.(type) {
		case *ast.Paragraph, *ast.TextBlock:
			if kids := inlines(n, src); len(kids) > 0 {
				out = append(out, Node{T: Paragraph, C: kids})
			}
		case *ast.Heading:
			out = append(out, Node{T: Heading, N: v.Level, C: inlines(n, src)})
		case *ast.Blockquote:
			out = append(out, Node{T: Quote, C: blocks(n, src)})
		case *ast.List:
			list := Node{T: List}
			if v.IsOrdered() {
				list.T, list.N = Ordered, v.Start
			}
			for li := n.FirstChild(); li != nil; li = li.NextSibling() {
				item := Node{T: Item, C: blocks(li, src)}
				if box := findCheckBox(li); box != nil {
					item.K = "todo"
					if box.IsChecked {
						item.K = "done"
					}
				}
				list.C = append(list.C, item)
			}
			out = append(out, list)
		case *ast.FencedCodeBlock:
			lang := strings.ToLower(strings.TrimSpace(string(v.Language(src))))
			out = append(out, CodeBlock(lang, strings.TrimSuffix(lines(n, src), "\n")))
		case *ast.CodeBlock:
			out = append(out, CodeBlock("", strings.TrimSuffix(lines(n, src), "\n")))
		case *ast.ThematicBreak:
			out = append(out, Node{T: Rule})
		case *ast.HTMLBlock:
			// Raw HTML is shown as the text it is.
			raw := lines(n, src)
			if v.HasClosure() {
				raw += string(v.ClosureLine.Value(src))
			}
			out = append(out, Node{T: Paragraph, C: []Node{{T: Text, S: strings.TrimRight(raw, "\n")}}})
		case *east.Table:
			tbl := Node{T: Table}
			for r := n.FirstChild(); r != nil; r = r.NextSibling() {
				row := Node{T: Row}
				if _, head := r.(*east.TableHeader); head {
					row.K = "head"
				}
				for c := r.FirstChild(); c != nil; c = c.NextSibling() {
					cell := Node{T: Cell, C: inlines(c, src)}
					if tc, ok := c.(*east.TableCell); ok {
						switch tc.Alignment {
						case east.AlignLeft:
							cell.K = "left"
						case east.AlignRight:
							cell.K = "right"
						case east.AlignCenter:
							cell.K = "center"
						}
					}
					row.C = append(row.C, cell)
				}
				tbl.C = append(tbl.C, row)
			}
			out = append(out, tbl)
		default:
			// An unknown block: keep its text, drop its meaning.
			if kids := inlines(n, src); len(kids) > 0 {
				out = append(out, Node{T: Paragraph, C: kids})
			} else if n.HasChildren() {
				out = append(out, blocks(n, src)...)
			}
		}
	}
	return out
}

func findCheckBox(li ast.Node) *east.TaskCheckBox {
	first := li.FirstChild()
	if first == nil {
		return nil
	}
	box, _ := first.FirstChild().(*east.TaskCheckBox)
	return box
}

func inlines(parent ast.Node, src []byte) []Node {
	var out []Node
	add := func(n Node) {
		if n.T == Text && len(out) > 0 && out[len(out)-1].T == Text {
			out[len(out)-1].S += n.S
			return
		}
		out = append(out, n)
	}
	for n := parent.FirstChild(); n != nil; n = n.NextSibling() {
		switch v := n.(type) {
		case *ast.Text:
			add(Node{T: Text, S: string(v.Segment.Value(src))})
			if v.HardLineBreak() {
				add(Node{T: Break})
			} else if v.SoftLineBreak() {
				add(Node{T: Text, S: "\n"})
			}
		case *ast.String:
			add(Node{T: Text, S: string(v.Value)})
		case *ast.CodeSpan:
			add(Node{T: CodeSpan, S: plainText(n, src)})
		case *ast.Emphasis:
			t := Emphasis
			if v.Level >= 2 {
				t = Strong
			}
			add(Node{T: t, C: inlines(n, src)})
		case *east.Strikethrough:
			add(Node{T: Strike, C: inlines(n, src)})
		case *ast.Link:
			add(Node{T: Link, S: string(v.Destination), C: inlines(n, src)})
		case *ast.AutoLink:
			url := string(v.URL(src))
			add(Node{T: Link, S: url, C: []Node{{T: Text, S: string(v.Label(src))}}})
		case *ast.Image:
			// Images are never loaded. Show what the source said.
			add(Node{T: Text, S: "[image: " + plainText(n, src) + "] (" + string(v.Destination) + ")"})
		case *ast.RawHTML:
			var b strings.Builder
			for i := 0; i < v.Segments.Len(); i++ {
				seg := v.Segments.At(i)
				b.Write(seg.Value(src))
			}
			add(Node{T: Text, S: b.String()})
		case *east.TaskCheckBox:
			// Shown by the list item.
		default:
			for _, k := range inlines(n, src) {
				add(k)
			}
		}
	}
	return out
}

func plainText(n ast.Node, src []byte) string {
	var b strings.Builder
	for c := n.FirstChild(); c != nil; c = c.NextSibling() {
		switch v := c.(type) {
		case *ast.Text:
			b.Write(v.Segment.Value(src))
		case *ast.String:
			b.Write(v.Value)
		default:
			b.WriteString(plainText(c, src))
		}
	}
	return b.String()
}

const maxHighlight = 200 << 10 // larger blocks are shown without colour

// CodeBlock builds a code block, coloured when the language is known.
func CodeBlock(lang, code string) Node {
	node := Node{T: Code, K: lang}
	var lexer chroma.Lexer
	if lang != "" && len(code) <= maxHighlight {
		lexer = lexers.Get(lang)
	}
	if lexer == nil {
		node.C = []Node{{T: Token, S: code}}
		return node
	}
	it, err := chroma.Coalesce(lexer).Tokenise(nil, code)
	if err != nil {
		node.C = []Node{{T: Token, S: code}}
		return node
	}
	for _, tok := range it.Tokens() {
		if tok.Value == "" {
			continue
		}
		class := tokenClass(tok.Type)
		if n := len(node.C); n > 0 && node.C[n-1].K == class {
			node.C[n-1].S += tok.Value
			continue
		}
		node.C = append(node.C, Node{T: Token, K: class, S: tok.Value})
	}
	return node
}

// tokenClass maps the highlighter's many token types onto a few classes
// the themes colour.
func tokenClass(t chroma.TokenType) string {
	switch {
	case t.InCategory(chroma.Comment):
		return "c"
	case t.InCategory(chroma.Keyword):
		if t == chroma.KeywordType {
			return "t"
		}
		return "k"
	case t.InSubCategory(chroma.LiteralString):
		return "s"
	case t.InSubCategory(chroma.LiteralNumber):
		return "n"
	case t == chroma.NameFunction, t == chroma.NameFunctionMagic, t == chroma.NameBuiltin:
		return "f"
	case t == chroma.NameClass, t == chroma.NameNamespace, t == chroma.NameException, t == chroma.NameBuiltinPseudo:
		return "t"
	case t == chroma.NameAttribute, t == chroma.NameTag, t == chroma.NameVariable, t == chroma.NameConstant, t == chroma.NameDecorator:
		return "v"
	case t.InCategory(chroma.Operator):
		return "o"
	case t.InCategory(chroma.Generic):
		switch t {
		case chroma.GenericInserted:
			return "ins"
		case chroma.GenericDeleted:
			return "rem"
		case chroma.GenericHeading, chroma.GenericSubheading:
			return "k"
		}
	}
	return ""
}

// PlainText flattens a tree to readable text.
func PlainText(n Node) string {
	var b strings.Builder
	var walk func(n Node, depth int)
	walk = func(n Node, depth int) {
		switch n.T {
		case Text, Token, CodeSpan:
			b.WriteString(n.S)
		case Break:
			b.WriteString("\n")
		}
		for _, c := range n.C {
			walk(c, depth+1)
		}
		switch n.T {
		case Paragraph, Heading, Code, Item, Row, Rule:
			b.WriteString("\n")
		case Cell:
			b.WriteString("\t")
		case Link:
			if n.S != "" && n.S != PlainText(Node{C: n.C}) {
				b.WriteString(" (" + n.S + ")")
			}
		}
	}
	walk(n, 0)
	return strings.TrimRight(b.String(), "\n")
}
