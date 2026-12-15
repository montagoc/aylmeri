// Package report holds assessment reports: the narrative a person
// writes around findings, and the exports they hand to someone else.
//
// A finding is evidence-backed when it lists at least one evidence
// reference. A finding with no reference is exported as an unverified
// interpretation, never as a fact.
package report

import (
	"fmt"
	"html"
	"strings"
	"time"
)

// Finding is one statement about a weakness or an observation.
type Finding struct {
	ID             string   `json:"id"`
	Title          string   `json:"title"`
	Severity       string   `json:"severity"` // critical, high, medium, low, info or unrated
	Description    string   `json:"description"`
	Recommendation string   `json:"recommendation,omitempty"`
	Evidence       []string `json:"evidence,omitempty"` // evidence IDs or names that support it
}

// EvidenceBacked reports whether the finding cites at least one piece of
// evidence. This is a statement about the report, not a judgement about
// whether the finding is true.
func (f Finding) EvidenceBacked() bool {
	for _, ref := range f.Evidence {
		if strings.TrimSpace(ref) != "" {
			return true
		}
	}
	return false
}

// Status is the label an export gives a finding.
func (f Finding) Status() string {
	if f.EvidenceBacked() {
		return "Supported by cited evidence"
	}
	return "Unverified interpretation — no evidence linked"
}

// Note is an annotation the user added to a report.
type Note struct {
	ID   string    `json:"id"`
	At   time.Time `json:"at"`
	Text string    `json:"text"`
}

// Report is one editable assessment report.
type Report struct {
	ID        string    `json:"id"`
	Title     string    `json:"title"`
	TaskID    string    `json:"task_id,omitempty"`
	Created   time.Time `json:"created"`
	Updated   time.Time `json:"updated"`
	Summary   string    `json:"summary"`
	Scope     string    `json:"scope"`
	Method    string    `json:"methodology"`
	Observe   string    `json:"observations"`
	Risk      string    `json:"risk"`
	Remediate string    `json:"remediation"`
	Limits    string    `json:"limitations"`
	Findings  []Finding `json:"findings"`
	Notes     []Note    `json:"notes,omitempty"`
}

// Validate checks the bounds of a report.
func (r Report) Validate() error {
	if strings.TrimSpace(r.Title) == "" || len(r.Title) > 200 {
		return fmt.Errorf("a report needs a title of at most 200 characters")
	}
	for _, field := range []struct {
		name string
		val  string
	}{{"executive summary", r.Summary}, {"scope", r.Scope}, {"methodology", r.Method},
		{"observations", r.Observe}, {"risk", r.Risk}, {"remediation", r.Remediate}, {"limitations", r.Limits}} {
		if len(field.val) > 200_000 {
			return fmt.Errorf("the %s is too long", field.name)
		}
	}
	if len(r.Findings) > 500 {
		return fmt.Errorf("a report can hold at most 500 findings")
	}
	for i := range r.Findings {
		f := &r.Findings[i]
		f.Title = strings.TrimSpace(f.Title)
		if f.Title == "" || len(f.Title) > 300 {
			return fmt.Errorf("finding %d needs a title of at most 300 characters", i+1)
		}
		if len(f.Description) > 100_000 || len(f.Recommendation) > 100_000 {
			return fmt.Errorf("finding %d is too long", i+1)
		}
		if len(f.Evidence) > 100 {
			return fmt.Errorf("finding %d cites too many references", i+1)
		}
		for _, ref := range f.Evidence {
			if len(ref) > 300 {
				return fmt.Errorf("finding %d has an evidence reference that is too long", i+1)
			}
		}
		sev := strings.ToLower(strings.TrimSpace(f.Severity))
		if sev == "" {
			sev = "unrated"
		}
		f.Severity = sev
	}
	if len(r.Notes) > 200 {
		return fmt.Errorf("a report can hold at most 200 notes")
	}
	return nil
}

// Markdown renders the report as a Markdown document. Nothing is added
// that the report does not contain, apart from the evidence status line.
func (r Report) Markdown() string {
	var b strings.Builder
	fmt.Fprintf(&b, "# %s\n\n", mdLine(r.Title))
	fmt.Fprintf(&b, "_Updated %s_\n\n", r.Updated.Format("2006-01-02 15:04 UTC"))
	section(&b, "Executive summary", r.Summary)
	section(&b, "Assessment scope", r.Scope)
	section(&b, "Methodology", r.Method)
	section(&b, "Observations", r.Observe)
	b.WriteString("## Security findings\n\n")
	if len(r.Findings) == 0 {
		b.WriteString("_No findings recorded._\n\n")
	}
	for i, f := range r.Findings {
		sev := f.Severity
		if sev == "" {
			sev = "unrated"
		}
		fmt.Fprintf(&b, "### %d. %s\n\n", i+1, mdLine(f.Title))
		fmt.Fprintf(&b, "- **Severity:** %s (as rated by the source, not by Aylmeri)\n", mdLine(sev))
		fmt.Fprintf(&b, "- **Status:** %s\n\n", f.Status())
		if strings.TrimSpace(f.Description) != "" {
			b.WriteString(strings.TrimSpace(f.Description) + "\n\n")
		}
		if len(f.Evidence) > 0 {
			b.WriteString("Evidence references:\n\n")
			for _, ref := range f.Evidence {
				if strings.TrimSpace(ref) != "" {
					fmt.Fprintf(&b, "- `%s`\n", mdLine(ref))
				}
			}
			b.WriteString("\n")
		}
		if strings.TrimSpace(f.Recommendation) != "" {
			fmt.Fprintf(&b, "**Recommendation:** %s\n\n", strings.TrimSpace(f.Recommendation))
		}
	}
	section(&b, "Risk explanation", r.Risk)
	section(&b, "Remediation recommendations", r.Remediate)
	section(&b, "Limitations", r.Limits)
	b.WriteString("## Annotations\n\n")
	if len(r.Notes) == 0 {
		b.WriteString("_None._\n\n")
	}
	for _, n := range r.Notes {
		fmt.Fprintf(&b, "- **%s:** %s\n", n.At.UTC().Format("2006-01-02 15:04"), mdLine(n.Text))
	}
	return b.String()
}

func section(b *strings.Builder, title, body string) {
	fmt.Fprintf(b, "## %s\n\n", title)
	if strings.TrimSpace(body) == "" {
		b.WriteString("_Not written._\n\n")
		return
	}
	b.WriteString(strings.TrimSpace(body) + "\n\n")
}

func mdLine(s string) string {
	s = strings.ReplaceAll(s, "\r", " ")
	s = strings.ReplaceAll(s, "\n", " ")
	return strings.TrimSpace(s)
}

// HTML renders the report as one self-contained page. Every value is
// escaped; the page loads nothing from the network.
func (r Report) HTML() string {
	e := html.EscapeString
	var b strings.Builder
	b.WriteString("<!doctype html>\n<html lang=\"en\"><head><meta charset=\"utf-8\">\n")
	fmt.Fprintf(&b, "<meta name=\"viewport\" content=\"width=device-width, initial-scale=1\">\n<title>%s</title>\n", e(r.Title))
	b.WriteString(`<style>
body{font:15px/1.6 system-ui,-apple-system,"Segoe UI",sans-serif;color:#1b1f24;background:#fff;max-width:860px;margin:0 auto;padding:40px 28px 80px}
h1{font-size:28px;margin:0 0 4px}h2{font-size:19px;margin:32px 0 8px;border-bottom:1px solid #dfe2e6;padding-bottom:4px}
h3{font-size:16px;margin:22px 0 4px}.meta{color:#707a86;font-size:13px}
.pre{white-space:pre-wrap;overflow-wrap:anywhere}
.finding{border:1px solid #dfe2e6;border-radius:8px;padding:14px 16px;margin:12px 0}
.badge{display:inline-block;font-size:12px;padding:1px 8px;border-radius:10px;background:#eef1f5;color:#4d5661;margin-right:6px}
.badge.ok{background:#e2f3ea;color:#1d7f4f}.badge.warn{background:#fbf0d6;color:#8f6200}
ul{margin:6px 0 6px 1.2em;padding:0}code{font-family:ui-monospace,monospace;font-size:13px}
table{border-collapse:collapse;margin:8px 0}td,th{padding:3px 10px;border:1px solid #dfe2e6;text-align:left;font-size:13px}
@media print{body{padding:0;max-width:none}.finding{break-inside:avoid}}
</style></head><body>
`)
	fmt.Fprintf(&b, "<h1>%s</h1>\n<div class=\"meta\">Updated %s</div>\n", e(r.Title), r.Updated.Format("2006-01-02 15:04 UTC"))
	htmlSection(&b, "Executive summary", e(r.Summary))
	htmlSection(&b, "Assessment scope", e(r.Scope))
	htmlSection(&b, "Methodology", e(r.Method))
	htmlSection(&b, "Observations", e(r.Observe))
	b.WriteString("<h2>Security findings</h2>\n")
	if len(r.Findings) == 0 {
		b.WriteString("<p class=\"meta\">No findings recorded.</p>\n")
	}
	for i, f := range r.Findings {
		sev := f.Severity
		if sev == "" {
			sev = "unrated"
		}
		cls := "warn"
		if f.EvidenceBacked() {
			cls = "ok"
		}
		fmt.Fprintf(&b, "<div class=\"finding\"><h3>%d. %s</h3>\n", i+1, e(f.Title))
		fmt.Fprintf(&b, "<div><span class=\"badge\">Severity: %s</span><span class=\"badge %s\">%s</span></div>\n", e(sev), cls, e(f.Status()))
		if strings.TrimSpace(f.Description) != "" {
			fmt.Fprintf(&b, "<div class=\"pre\">%s</div>\n", e(strings.TrimSpace(f.Description)))
		}
		if len(f.Evidence) > 0 {
			b.WriteString("<div><strong>Evidence references:</strong><ul>")
			for _, ref := range f.Evidence {
				if strings.TrimSpace(ref) != "" {
					fmt.Fprintf(&b, "<li><code>%s</code></li>", e(ref))
				}
			}
			b.WriteString("</ul></div>\n")
		}
		if strings.TrimSpace(f.Recommendation) != "" {
			fmt.Fprintf(&b, "<div><strong>Recommendation:</strong> <span class=\"pre\">%s</span></div>\n", e(strings.TrimSpace(f.Recommendation)))
		}
		b.WriteString("</div>\n")
	}
	htmlSection(&b, "Risk explanation", e(r.Risk))
	htmlSection(&b, "Remediation recommendations", e(r.Remediate))
	htmlSection(&b, "Limitations", e(r.Limits))
	b.WriteString("<h2>Annotations</h2>\n")
	if len(r.Notes) == 0 {
		b.WriteString("<p class=\"meta\">None.</p>\n")
	} else {
		b.WriteString("<ul>")
		for _, n := range r.Notes {
			fmt.Fprintf(&b, "<li><strong>%s:</strong> %s</li>", n.At.UTC().Format("2006-01-02 15:04"), e(n.Text))
		}
		b.WriteString("</ul>\n")
	}
	b.WriteString("</body></html>\n")
	return b.String()
}

func htmlSection(b *strings.Builder, title, escaped string) {
	fmt.Fprintf(b, "<h2>%s</h2>\n", title)
	if strings.TrimSpace(escaped) == "" {
		b.WriteString("<p class=\"meta\">Not written.</p>\n")
		return
	}
	fmt.Fprintf(b, "<div class=\"pre\">%s</div>\n", escaped)
}

// PlainLines returns the report as lines of text with a style marker,
// used by the PDF writer. style is "title", "heading" or "body".
type Line struct {
	Style string
	Text  string
}

// Lines lays the report out as plain lines.
func (r Report) Lines() []Line {
	var out []Line
	add := func(style, text string) {
		for _, l := range strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n") {
			out = append(out, Line{Style: style, Text: l})
		}
	}
	add("title", r.Title)
	add("body", "Updated "+r.Updated.Format("2006-01-02 15:04 UTC"))
	heading := func(t, body string) {
		add("heading", t)
		if strings.TrimSpace(body) == "" {
			add("body", "Not written.")
		} else {
			add("body", body)
		}
	}
	heading("Executive summary", r.Summary)
	heading("Assessment scope", r.Scope)
	heading("Methodology", r.Method)
	heading("Observations", r.Observe)
	add("heading", "Security findings")
	if len(r.Findings) == 0 {
		add("body", "No findings recorded.")
	}
	for i, f := range r.Findings {
		sev := f.Severity
		if sev == "" {
			sev = "unrated"
		}
		add("heading", fmt.Sprintf("%d. %s", i+1, f.Title))
		add("body", fmt.Sprintf("Severity: %s (as rated by the source, not by Aylmeri)", sev))
		add("body", "Status: "+f.Status())
		if strings.TrimSpace(f.Description) != "" {
			add("body", f.Description)
		}
		if len(f.Evidence) > 0 {
			add("body", "Evidence references:")
			for _, ref := range f.Evidence {
				if strings.TrimSpace(ref) != "" {
					add("body", "  - "+ref)
				}
			}
		}
		if strings.TrimSpace(f.Recommendation) != "" {
			add("body", "Recommendation: "+f.Recommendation)
		}
	}
	heading("Risk explanation", r.Risk)
	heading("Remediation recommendations", r.Remediate)
	heading("Limitations", r.Limits)
	add("heading", "Annotations")
	if len(r.Notes) == 0 {
		add("body", "None.")
	}
	for _, n := range r.Notes {
		add("body", n.At.UTC().Format("2006-01-02 15:04")+": "+n.Text)
	}
	return out
}
