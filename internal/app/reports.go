package app

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/montagoc/aylmeri/internal/evidence"
	"github.com/montagoc/aylmeri/internal/record"
	"github.com/montagoc/aylmeri/internal/report"
	"github.com/montagoc/aylmeri/internal/safeio"
)

var reportIDPattern = regexp.MustCompile(`^r[0-9]{8}-[0-9]{6}-[0-9a-f]{8}$`)

func newReportID(now time.Time) string {
	var b [4]byte
	_, _ = rand.Read(b[:])
	return "r" + now.UTC().Format("20060102-150405") + "-" + hex.EncodeToString(b[:])
}

func (a *App) reportPath(id string) (string, error) {
	if !reportIDPattern.MatchString(id) {
		return "", fmt.Errorf("that report name is not valid")
	}
	return filepath.Join(a.paths.Reports(), id+".json"), nil
}

// ReportSummary is one row of the Reports list.
type ReportSummary struct {
	ID         string    `json:"id"`
	Title      string    `json:"title"`
	Updated    time.Time `json:"updated"`
	Created    time.Time `json:"created"`
	Findings   int       `json:"findings"`
	Unverified int       `json:"unverified"`
	TaskID     string    `json:"task_id,omitempty"`
}

// Reports lists saved reports, most recently updated first.
func (a *App) Reports() []ReportSummary {
	out := []ReportSummary{}
	entries, err := os.ReadDir(a.paths.Reports())
	if err != nil {
		return out
	}
	for _, e := range entries {
		if e.IsDir() || filepath.Ext(e.Name()) != ".json" {
			continue
		}
		var r report.Report
		if err := safeio.ReadJSON(filepath.Join(a.paths.Reports(), e.Name()), 4<<20, &r); err != nil {
			continue
		}
		s := ReportSummary{ID: r.ID, Title: r.Title, Updated: r.Updated, Created: r.Created, TaskID: r.TaskID, Findings: len(r.Findings)}
		for _, f := range r.Findings {
			if !f.EvidenceBacked() {
				s.Unverified++
			}
		}
		out = append(out, s)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Updated.After(out[j].Updated) })
	return out
}

// Report returns one saved report.
func (a *App) Report(id string) (report.Report, error) {
	path, err := a.reportPath(id)
	if err != nil {
		return report.Report{}, err
	}
	var r report.Report
	if err := safeio.ReadJSON(path, 4<<20, &r); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return report.Report{}, fmt.Errorf("that report no longer exists")
		}
		return report.Report{}, fmt.Errorf("the report could not be read: %w", err)
	}
	return r, nil
}

// SaveReport validates and stores a report. An empty ID creates one.
func (a *App) SaveReport(in report.Report) (report.Report, error) {
	now := time.Now().UTC()
	in.Title = strings.TrimSpace(in.Title)
	if in.ID == "" {
		in.ID = newReportID(now)
		in.Created = now
	} else {
		path, err := a.reportPath(in.ID)
		if err != nil {
			return report.Report{}, err
		}
		if _, serr := os.Stat(path); serr == nil {
			// An existing report keeps its creation time; an unreadable
			// existing file is reported, never overwritten silently.
			old, rerr := a.Report(in.ID)
			if rerr != nil {
				return report.Report{}, rerr
			}
			in.Created = old.Created
		}
	}
	in.Updated = now
	if in.Created.IsZero() {
		in.Created = now
	}
	for i := range in.Findings {
		if in.Findings[i].ID == "" {
			in.Findings[i].ID = "f" + newID()
		}
		in.Findings[i].Evidence = cleanList(in.Findings[i].Evidence)
	}
	for i := range in.Notes {
		if in.Notes[i].ID == "" {
			in.Notes[i].ID = "n" + newID()
		}
		if in.Notes[i].At.IsZero() {
			in.Notes[i].At = now
		}
	}
	if err := in.Validate(); err != nil {
		return report.Report{}, err
	}
	path, err := a.reportPath(in.ID)
	if err != nil {
		return report.Report{}, err
	}
	if err := safeio.WriteJSON(path, in); err != nil {
		return report.Report{}, fmt.Errorf("the report could not be saved: %w", err)
	}
	a.emit("reports.changed", nil)
	return in, nil
}

// DeleteReport removes a saved report.
func (a *App) DeleteReport(id string) error {
	path, err := a.reportPath(id)
	if err != nil {
		return err
	}
	if err := os.Remove(path); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("that report no longer exists")
		}
		return err
	}
	a.emit("reports.changed", nil)
	return nil
}

// ExportReport renders one saved report in the chosen format.
func (a *App) ExportReport(id, format string) (name string, data []byte, err error) {
	r, err := a.Report(id)
	if err != nil {
		return "", nil, err
	}
	base := safeFileName(r.Title)
	if base == "aylmeri-export" {
		base = "report"
	}
	switch format {
	case "md", "":
		return base + ".md", []byte(r.Markdown()), nil
	case "html":
		return base + ".html", []byte(r.HTML()), nil
	case "pdf":
		return base + ".pdf", r.PDF(), nil
	}
	return "", nil, fmt.Errorf("unknown export format %q", format)
}

// ReportFromTask drafts a report from a recorded task. Nothing is saved
// until the user saves it.
func (a *App) ReportFromTask(taskID string) (report.Report, error) {
	dir, err := a.taskDir(taskID)
	if err != nil {
		return report.Report{}, err
	}
	rec, err := record.Open(dir)
	if err != nil {
		return report.Report{}, fmt.Errorf("that task's record could not be read: %w", err)
	}
	// Map raw artifact hashes to evidence item IDs, so a finding cites
	// the copy in Evidence that the user can open.
	byHash := map[string]string{}
	for _, it := range a.ext.evidence.All() {
		byHash[it.SHA256] = it.ID + " (" + it.Name + ")"
	}
	title := "Assessment report"
	scopeName := rec.StartedField("scope")
	if scopeName != "" {
		title = "Assessment report: " + scopeName
	}
	now := time.Now().UTC()
	r := report.Report{ID: "", Title: title, TaskID: taskID, Created: now, Updated: now,
		Method: "Aylmeri ran task " + taskID + " with model " + rec.StartedField("model") +
			" under scope “" + scopeName + "”. Each proposed action was checked in code against the scope before it ran" +
			approvalSentence(rec) + ". Raw tool output was stored with its SHA-256 hash and every finding below is a claim the verifier matched against that output."}

	var scopeText strings.Builder
	if sc, err := rec.RecordedScope(); err == nil {
		fmt.Fprintf(&scopeText, "Authorized scope: %s\nAuthorization: %s\nTargets: %s\nPorts: %v\nTools: %s\nValid: %s to %s (UTC)\n",
			sc.Name, sc.Authorization, strings.Join(sc.Targets, ", "), sc.Ports, strings.Join(sc.Tools, ", "),
			sc.NotBefore.UTC().Format(time.RFC3339), sc.NotAfter.UTC().Format(time.RFC3339))
	} else {
		scopeText.WriteString("Scope: " + scopeName + " (the recorded scope copy could not be read: " + err.Error() + ")\n")
	}
	r.Scope = scopeText.String()

	var obs strings.Builder
	started := rec.StartedField("task")
	if started != "" {
		fmt.Fprintf(&obs, "Task given to the model:\n%s\n\n", started)
	}
	os := rec.Observations()
	fmt.Fprintf(&obs, "Recorded observations (%d):\n", len(os))
	for _, o := range os {
		fmt.Fprintf(&obs, "- %s %s:", o.Kind, o.Subject)
		keys := make([]string, 0, len(o.Fields))
		for k := range o.Fields {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			fmt.Fprintf(&obs, " %s=%q", k, safeOneLine(o.Fields[k], 400))
		}
		ref := o.Evidence
		if mapped, ok := byHash[o.Evidence]; ok {
			ref = mapped
		}
		fmt.Fprintf(&obs, " [evidence %s]\n", safeOneLine(ref, 300))
	}
	if len(os) == 0 {
		obs.WriteString("- (none recorded)\n")
	}
	st := rec.Stats()
	fmt.Fprintf(&obs, "\nThe task record also holds %d denied proposal(s) and %d tool error(s).\n", st.Denied, st.ToolErrors)
	r.Observe = obs.String()

	for _, c := range rec.Claims() {
		f := report.Finding{Title: c.Subject + " " + c.Predicate + " = " + c.Value, Severity: "unrated",
			Description: fmt.Sprintf("Recorded claim: %s %s is %q.", c.Subject, c.Predicate, c.Value)}
		// Every claim is checked again against the record.
		if err := rec.VerifyClaim(c); err != nil {
			f.Description += " Aylmeri's verifier did not match this claim to a recorded observation: " + err.Error()
		}
		for _, id := range c.Evidence {
			ref := id
			if mapped, ok := byHash[id]; ok {
				ref = mapped
			}
			f.Evidence = append(f.Evidence, ref)
		}
		r.Findings = append(r.Findings, f)
	}
	r.Limits = "This draft was assembled from recorded task events. Aylmeri did not rate severity; where a rating appears it is the source tool’s own. A finding without a cited evidence reference is an unverified interpretation. The record’s hash chain detects casual alteration; it is not a signature."
	r.Summary = fmt.Sprintf("This report covers task %s, which reached %s with %d finding(s), of which Aylmeri could match %d to recorded observations.",
		taskID, statusOf(rec), st.Claims, st.Supported)
	return r, nil
}

func approvalSentence(rec *record.Record) string {
	if rec.StartedField("approval") == "user" {
		return " and, where required, after the user approved that exact action"
	}
	return ""
}

func statusOf(rec *record.Record) string {
	s, _ := rec.Status()
	return s
}

func safeOneLine(s string, max int) string {
	s = strings.ReplaceAll(s, "\r", " ")
	s = strings.ReplaceAll(s, "\n", " ")
	if len(s) > max {
		s = strings.ToValidUTF8(s[:max], "") + "…"
	}
	return s
}

// ReportFromEvidence drafts a report from imported evidence items.
func (a *App) ReportFromEvidence(ids []string) (report.Report, error) {
	if len(ids) == 0 {
		return report.Report{}, fmt.Errorf("choose at least one evidence item")
	}
	now := time.Now().UTC()
	r := report.Report{Title: "Assessment report", Created: now, Updated: now}
	var names, methods, observations strings.Builder
	var totalHosts, totalFindings int
	for i, id := range ids {
		it, err := a.ext.evidence.Get(id)
		if err != nil {
			return report.Report{}, err
		}
		if i == 0 {
			r.Title = "Assessment report: " + strings.TrimSuffix(it.Name, filepath.Ext(it.Name))
		}
		if i > 0 {
			names.WriteString(", ")
		}
		names.WriteString(it.Name)
		fmt.Fprintf(&methods, "- %s (%s, SHA-256 %s, imported %s)\n", it.Name, evidence.FormatNames[it.Format], it.SHA256, it.Imported.UTC().Format("2006-01-02 15:04 UTC"))
		if it.Parsed == nil {
			fmt.Fprintf(&observations, "- %s: no structured hosts or findings could be read; the original is kept and can be reviewed directly.\n", it.Name)
			continue
		}
		p := it.Parsed
		fmt.Fprintf(&observations, "- %s: %s", it.Name, p.Summary)
		if p.Scanner != "" {
			fmt.Fprintf(&observations, " (produced by %s", p.Scanner)
			if p.Command != "" {
				fmt.Fprintf(&observations, ", command: %s", safeOneLine(p.Command, 200))
			}
			observations.WriteString(")")
		}
		observations.WriteString("\n")
		for _, h := range p.Hosts {
			totalHosts++
			fmt.Fprintf(&observations, "  - Host %s", h.Address)
			if len(h.Hostnames) > 0 {
				fmt.Fprintf(&observations, " (%s)", h.Hostnames[0])
			}
			if h.State != "" {
				fmt.Fprintf(&observations, " — %s", h.State)
			}
			var ports []string
			for _, pt := range h.Ports {
				if pt.State == "open" {
					svc := strings.TrimSpace(pt.Service + " " + pt.Product + " " + pt.Version)
					if svc != "" {
						ports = append(ports, fmt.Sprintf("%d/%s %s", pt.Port, pt.Proto, svc))
					} else {
						ports = append(ports, fmt.Sprintf("%d/%s open", pt.Port, pt.Proto))
					}
				}
			}
			if len(ports) > 0 {
				fmt.Fprintf(&observations, ": %s", strings.Join(ports, "; "))
			}
			observations.WriteString("\n")
		}
		for _, f := range p.Findings {
			totalFindings++
			sev := strings.ToLower(strings.TrimSpace(f.Severity))
			if sev == "" {
				sev = "unrated"
			}
			desc := f.Description
			if f.Host != "" {
				desc = fmt.Sprintf("Host %s%s. %s", f.Host, portPart(f.Port), desc)
			}
			if len(f.CVEs) > 0 {
				desc += " References: " + strings.Join(f.CVEs, ", ") + "."
			}
			if f.Ref != "" {
				desc += " Source reference: " + f.Ref + "."
			}
			r.Findings = append(r.Findings, report.Finding{
				Title: f.Title, Severity: sev, Description: strings.TrimSpace(desc),
				Recommendation: strings.TrimSpace(f.Solution),
				Evidence:       []string{fmt.Sprintf("%s (%s)", it.ID, it.Name)},
			})
		}
	}
	r.Scope = "Evidence reviewed: " + names.String() + "."
	r.Method = "This draft was assembled from imported evidence. The items listed below were read by Aylmeri’s parsers, and findings and ratings are the producing tools’ own:\n" + methods.String()
	if observations.Len() == 0 {
		r.Observe = "No hosts or findings were read from the selected evidence."
	} else {
		r.Observe = observations.String()
	}
	r.Summary = fmt.Sprintf("This report covers %d evidence item(s), reporting %d host record(s) and %d scanner finding(s). Severity ratings are the scanner’s own; each finding below cites the evidence item it came from.", len(ids), totalHosts, totalFindings)
	r.Limits = "Imported evidence is kept unchanged with its hash, but Aylmeri does not verify the scan itself, resolve names or infer unobserved hosts. A reported issue is a lead to confirm, not proof. A finding without a cited evidence reference is an unverified interpretation."
	return r, nil
}

func portPart(port int) string {
	if port > 0 {
		return fmt.Sprintf(" port %d", port)
	}
	return ""
}

// CompareAssessments lists the differences between two evidence items.
func (a *App) CompareAssessments(leftID, rightID string) (report.Comparison, error) {
	left, err := a.ext.evidence.Get(leftID)
	if err != nil {
		return report.Comparison{}, err
	}
	right, err := a.ext.evidence.Get(rightID)
	if err != nil {
		return report.Comparison{}, err
	}
	reader := func(id string, max int) (string, error) {
		text, _, err := a.ext.evidence.ReadText(id, max)
		return text, err
	}
	return report.Compare(left, right, reader), nil
}

func (a *App) reportHandlers(h map[string]Handler) {
	h["reports.list"] = handle(func(_ context.Context, _ struct{}) (any, error) { return a.Reports(), nil })
	h["reports.get"] = handle(func(_ context.Context, in idArg) (any, error) { return a.Report(in.ID) })
	h["reports.save"] = handle(func(_ context.Context, in report.Report) (any, error) { return a.SaveReport(in) })
	h["reports.delete"] = handle(func(_ context.Context, in idArg) (any, error) { return nil, a.DeleteReport(in.ID) })
	h["reports.fromTask"] = handle(func(_ context.Context, in idArg) (any, error) { return a.ReportFromTask(in.ID) })
	h["reports.fromEvidence"] = handle(func(_ context.Context, in struct {
		IDs []string `json:"ids"`
	}) (any, error) {
		return a.ReportFromEvidence(in.IDs)
	})
	h["reports.preview"] = handle(func(_ context.Context, in struct {
		Report report.Report `json:"report"`
		Format string        `json:"format"`
	}) (any, error) {
		if err := in.Report.Validate(); err != nil {
			return nil, err
		}
		switch in.Format {
		case "html":
			return map[string]any{"text": in.Report.HTML()}, nil
		case "pdf":
			return nil, fmt.Errorf("preview is available for Markdown and HTML; save the PDF to open it")
		default:
			return map[string]any{"text": in.Report.Markdown()}, nil
		}
	})
	h["assessments.compare"] = handle(func(_ context.Context, in struct {
		Left  string `json:"left"`
		Right string `json:"right"`
	}) (any, error) {
		return a.CompareAssessments(in.Left, in.Right)
	})
}
