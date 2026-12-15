package report

import (
	"bytes"
	"fmt"
	"strings"
	"unicode/utf8"
)

// PDF renders the report as a small, valid PDF 1.4 document (A4, two
// built-in Helvetica fonts, no external dependency). Text outside
// Windows-1252 is replaced with '?'; the HTML and Markdown exports keep
// the original characters.
func (r Report) PDF() []byte {
	lines := r.Lines()
	return WritePDF(lines)
}

type pdfLine struct {
	style string
	text  string
}

// WritePDF lays lines out on A4 pages and returns the PDF bytes.
func WritePDF(input []Line) []byte {
	const (
		pageW   = 595.28
		pageH   = 841.89
		marginX = 50.0
		topY    = 790.0
		bottomY = 52.0
		maxW    = pageW - 2*marginX
	)
	sizeOf := func(style string) (float64, float64) {
		switch style {
		case "title":
			return 18, 24
		case "heading":
			return 13, 18
		default:
			return 10, 14
		}
	}
	// Estimate Helvetica average glyph width: 0.5 em for body, 0.56 for bold.
	widthOf := func(s string, size float64, bold bool) float64 {
		f := 0.5
		if bold {
			f = 0.56
		}
		return float64(utf8.RuneCountInString(s)) * size * f
	}
	wrap := func(text string, size float64, bold bool) []string {
		text = cleanPDFText(text)
		if text == "" {
			return []string{""}
		}
		var out []string
		for _, para := range []string{text} {
			words := strings.Fields(para)
			if len(words) == 0 {
				out = append(out, "")
				continue
			}
			cur := ""
			for _, w := range words {
				// A very long word (a hash, a URL) is cut into pieces.
				for widthOf(w, size, bold) > maxW && len(w) > 1 {
					cut := int(maxW / (size * 0.5))
					if cut < 1 {
						cut = 1
					}
					if cut > len(w) {
						cut = len(w)
					}
					if cur != "" {
						out = append(out, cur)
						cur = ""
					}
					out = append(out, w[:cut])
					w = w[cut:]
				}
				next := w
				if cur != "" {
					next = cur + " " + w
				}
				if widthOf(next, size, bold) > maxW && cur != "" {
					out = append(out, cur)
					cur = w
				} else {
					cur = next
				}
			}
			if cur != "" {
				out = append(out, cur)
			}
		}
		if len(out) == 0 {
			out = append(out, "")
		}
		return out
	}
	var pages [][]pdfLine
	var page []pdfLine
	y := topY
	newPage := func() {
		pages = append(pages, page)
		page = nil
		y = topY
	}
	for _, ln := range input {
		size, leading := sizeOf(ln.Style)
		if ln.Style == "heading" && y < topY {
			y -= 6
		}
		for _, w := range wrap(ln.Text, size, ln.Style != "body") {
			if y-leading < bottomY {
				newPage()
			}
			page = append(page, pdfLine{style: ln.Style, text: w})
			y -= leading
		}
	}
	pages = append(pages, page)

	// Build the PDF objects. 1 catalog, 2 pages, 3 font regular,
	// 4 font bold, then a content stream and a page per page.
	var objs []string
	objs = append(objs, "<< /Type /Catalog /Pages 2 0 R >>")
	kids := make([]string, len(pages))
	for i := range pages {
		kids[i] = fmt.Sprintf("%d 0 R", 5+2*i)
	}
	objs = append(objs, fmt.Sprintf("<< /Type /Pages /Kids [%s] /Count %d >>", strings.Join(kids, " "), len(pages)))
	objs = append(objs, "<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica /Encoding /WinAnsiEncoding >>")
	objs = append(objs, "<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica-Bold /Encoding /WinAnsiEncoding >>")
	for i, lines := range pages {
		var content bytes.Buffer
		content.WriteString("BT\n")
		cy := topY
		for _, ln := range lines {
			size, leading := sizeOf(ln.style)
			cy -= size // baseline below the top of the line box
			font := "F1"
			if ln.style != "body" {
				font = "F2"
			}
			fmt.Fprintf(&content, "/%s %.2f Tf\n1 0 0 1 %.2f %.2f Tm\n", font, size, marginX, cy)
			fmt.Fprintf(&content, "(%s) Tj\n", escapePDF(ln.text))
			cy -= leading - size
		}
		content.WriteString("ET\n")
		stream := content.String()
		objs = append(objs, fmt.Sprintf("<< /Length %d >>\nstream\n%sendstream", len(stream), stream))
		objs = append(objs, fmt.Sprintf("<< /Type /Page /Parent 2 0 R /MediaBox [0 0 %.2f %.2f] /Resources << /Font << /F1 3 0 R /F2 4 0 R >> >> /Contents %d 0 R >>",
			pageW, pageH, 6+2*i))
	}
	var out bytes.Buffer
	out.WriteString("%PDF-1.4\n%\xe2\xe3\xcf\xd3\n")
	offsets := make([]int, len(objs)+1)
	for i, o := range objs {
		offsets[i+1] = out.Len()
		fmt.Fprintf(&out, "%d 0 obj\n%s\nendobj\n", i+1, o)
	}
	xref := out.Len()
	fmt.Fprintf(&out, "xref\n0 %d\n0000000000 65535 f \n", len(objs)+1)
	for i := 1; i <= len(objs); i++ {
		fmt.Fprintf(&out, "%010d 00000 n \n", offsets[i])
	}
	fmt.Fprintf(&out, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(objs)+1, xref)
	return out.Bytes()
}

func cleanPDFText(s string) string {
	s = strings.Map(func(r rune) rune {
		switch r {
		case '\t':
			return ' '
		case '\r':
			return -1
		}
		if r < 32 {
			return -1
		}
		if r > 255 {
			return '?'
		}
		return r
	}, s)
	return strings.TrimRight(s, " ")
}

func escapePDF(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch c {
		case '\\', '(', ')':
			b.WriteByte('\\')
			b.WriteByte(c)
		case '\n':
			b.WriteString("\\n")
		default:
			// Bytes above 127 are written as octal so WinAnsi decoding is literal.
			if c > 127 {
				fmt.Fprintf(&b, "\\%03o", c)
			} else {
				b.WriteByte(c)
			}
		}
	}
	return b.String()
}
