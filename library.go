package aylmeri

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// WriteScope stores the exact bytes whose SHA-256 is the scope hash the
// run records, so a run carries its own boundary. Readers must still
// check the hash; a copy on disk is a convenience, not an authority.
func (s *Store) WriteScope(scope *Scope) error {
	data, err := json.Marshal(scope)
	if err != nil {
		return err
	}
	f, err := os.OpenFile(filepath.Join(s.Dir, "scope.json"), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	if _, err := f.Write(data); err != nil {
		f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

// RecordedScope loads the run's own scope copy and checks it against
// the hash in run_started. A missing copy (runs from before 0.3) or a
// mismatch is an error: the caller then needs the original scope file.
func (s *Store) RecordedScope() (*Scope, error) {
	path := filepath.Join(s.Dir, "scope.json")
	if info, err := os.Lstat(path); err != nil || !info.Mode().IsRegular() {
		return nil, fmt.Errorf("run has no scope.json copy; supply the scope file")
	}
	scope, err := LoadScope(path)
	if err != nil {
		return nil, err
	}
	if want := s.StartedField("scope_hash"); scope.Hash() != want {
		return nil, fmt.Errorf("run's scope.json does not match the recorded scope hash")
	}
	return scope, nil
}

// StartedField returns one string field of the run_started payload.
func (s *Store) StartedField(name string) string {
	if len(s.events) == 0 || s.events[0].Type != "run_started" {
		return ""
	}
	var m map[string]any
	if json.Unmarshal(s.events[0].Payload, &m) != nil {
		return ""
	}
	v, _ := m[name].(string)
	return v
}

// Run statuses, from the last terminal event in the log.
const (
	StatusComplete   = "complete"
	StatusUnverified = "verification failed"
	StatusFailed     = "failed"
	StatusCancelled  = "cancelled"
	StatusIncomplete = "incomplete"
)

// Status reads the outcome the log records. A run with no terminal
// event crashed or is still running; it is never reported complete.
func (s *Store) Status() (status, detail string) {
	status = StatusIncomplete
	for _, e := range s.events {
		var p struct {
			Error string `json:"error"`
		}
		switch e.Type {
		case "run_complete":
			status, detail = StatusComplete, ""
		case "verification_failed":
			_ = json.Unmarshal(e.Payload, &p)
			status, detail = StatusUnverified, p.Error
		case "run_failed":
			if status != StatusUnverified {
				_ = json.Unmarshal(e.Payload, &p)
				status, detail = StatusFailed, p.Error
			}
		case "run_cancelled":
			_ = json.Unmarshal(e.Payload, &p)
			status, detail = StatusCancelled, p.Error
		}
	}
	return status, detail
}

// Stats are totals derived from the log, never estimated.
type Stats struct {
	ModelCalls, ValidCalls, InvalidCalls int
	PromptTokens, OutputTokens           int
	ModelTime, ToolTime, DecodeTime      time.Duration
	Proposals, Allowed, Denied           int
	Approved, NotApproved                int
	ToolRuns, ToolErrors, Observations   int
	Claims, Supported                    int
	Advisories, Compactions              int
	Wall                                 time.Duration
}

// TokensPerSecond is the decode rate: output tokens over the time the
// server reports spending on them, or over total model time when the
// server reports no decode time (scripted runs).
func (st Stats) TokensPerSecond() float64 {
	d := st.DecodeTime
	if d <= 0 {
		d = st.ModelTime
	}
	if d <= 0 {
		return 0
	}
	return float64(st.OutputTokens) / d.Seconds()
}

func (s *Store) Stats() Stats {
	var st Stats
	for _, e := range s.events {
		switch e.Type {
		case "model_call":
			var c ModelCall
			if json.Unmarshal(e.Payload, &c) == nil {
				st.ModelCalls++
				if c.Valid {
					st.ValidCalls++
				} else {
					st.InvalidCalls++
				}
				st.PromptTokens += c.PromptTokens
				st.OutputTokens += c.OutputTokens
				st.ModelTime += time.Duration(c.DurationMS) * time.Millisecond
				st.DecodeTime += time.Duration(c.EvalMS) * time.Millisecond
			}
		case "model_action":
			st.Proposals++
		case "policy_allowed":
			st.Allowed++
		case "policy_denied":
			st.Denied++
		case "approval_decided":
			var d struct {
				Decision Decision `json:"decision"`
			}
			if json.Unmarshal(e.Payload, &d) == nil && d.Decision == AllowedOnce {
				st.Approved++
			} else {
				st.NotApproved++
			}
		case "tool_executed":
			var t struct {
				DurationMS int64 `json:"duration_ms"`
			}
			if json.Unmarshal(e.Payload, &t) == nil {
				st.ToolRuns++
				st.ToolTime += time.Duration(t.DurationMS) * time.Millisecond
			}
		case "tool_error":
			st.ToolErrors++
		case "observation":
			st.Observations++
		case "guard_advisory":
			st.Advisories++
		case "context_compacted":
			st.Compactions++
		}
	}
	for _, c := range s.Claims() {
		st.Claims++
		if s.VerifyClaim(c) == nil {
			st.Supported++
		}
	}
	if n := len(s.events); n > 0 {
		st.Wall = s.events[n-1].Time.Sub(s.events[0].Time)
	}
	return st
}

// Clip makes untrusted text one display line: controls become spaces,
// and a clip carries an explicit marker so it is never mistaken for an
// omission in the evidence.
func Clip(v string, n int) string {
	v = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return ' '
		}
		return r
	}, v)
	if len(v) > n {
		return fmt.Sprintf("%s…(+%d bytes, display clip)", strings.ToValidUTF8(v[:n], ""), len(v)-n)
	}
	return v
}

// DescribeEvent renders one recorded event as a tag and a line. It
// needs nothing but the event, so a live console can render events as
// they arrive without touching the store from another goroutine.
func DescribeEvent(e Event) (tag, line string) {
	var errPayload struct {
		Error string `json:"error"`
	}
	switch e.Type {
	case "run_started":
		var p struct {
			Scope, Model, Task, Approval string
		}
		_ = json.Unmarshal(e.Payload, &p)
		return "START", fmt.Sprintf("scope=%s model=%s approval=%s task=%q",
			Clip(p.Scope, 80), Clip(p.Model, 80), p.Approval, Clip(p.Task, 200))
	case "model_call":
		var c ModelCall
		_ = json.Unmarshal(e.Payload, &c)
		ok := "valid"
		if !c.Valid {
			ok = "INVALID: " + Clip(c.Error, 160)
		}
		rate := ""
		if c.EvalMS > 0 {
			rate = fmt.Sprintf(" · %.1f tok/s", float64(c.OutputTokens)/(float64(c.EvalMS)/1000))
		}
		return "MODEL", fmt.Sprintf("attempt %d · %d→%d tokens · %dms%s · %s",
			c.Attempt, c.PromptTokens, c.OutputTokens, c.DurationMS, rate, ok)
	case "model_action":
		var a Action
		_ = json.Unmarshal(e.Payload, &a)
		return "ACTION", Clip(DescribeAction(a), 300)
	case "policy_allowed":
		var p struct {
			ToolCalls    int `json:"tool_calls"`
			MaxToolCalls int `json:"max_tool_calls"`
		}
		_ = json.Unmarshal(e.Payload, &p)
		return "ALLOW", fmt.Sprintf("kernel authorized tool call %d of %d", p.ToolCalls, p.MaxToolCalls)
	case "policy_denied", "tool_error", "run_failed", "verification_failed", "run_cancelled":
		_ = json.Unmarshal(e.Payload, &errPayload)
		tag := map[string]string{"policy_denied": "DENY", "tool_error": "TOOL ERROR",
			"run_failed": "FAILED", "verification_failed": "UNVERIFIED",
			"run_cancelled": "CANCELLED"}[e.Type]
		return tag, Clip(errPayload.Error, 300)
	case "approval_asked":
		var p struct {
			Action     Action `json:"action"`
			ActionHash string `json:"action_hash"`
		}
		_ = json.Unmarshal(e.Payload, &p)
		h := p.ActionHash
		if len(h) > 16 {
			h = h[:16]
		}
		return "ASK", "operator approval requested for " + Clip(DescribeAction(p.Action), 200) + " · hash " + h
	case "approval_decided":
		var d struct {
			Decision Decision `json:"decision"`
			Error    string   `json:"error"`
		}
		_ = json.Unmarshal(e.Payload, &d)
		line := string(d.Decision)
		if d.Error != "" {
			line += " (" + Clip(d.Error, 160) + ")"
		}
		return "DECIDED", line
	case "tool_executed":
		var x struct {
			Tool       string `json:"tool"`
			DurationMS int64  `json:"duration_ms"`
			Bytes      int    `json:"bytes"`
			Evidence   string `json:"evidence"`
		}
		_ = json.Unmarshal(e.Payload, &x)
		ev := ""
		if len(x.Evidence) == 64 {
			ev = " · evidence " + x.Evidence[:12] + "…"
		}
		return "TOOL", fmt.Sprintf("%s · %dms · %d bytes%s", x.Tool, x.DurationMS, x.Bytes, ev)
	case "observation":
		var o Observation
		_ = json.Unmarshal(e.Payload, &o)
		return "OBSERVATION", fmt.Sprintf("%s %s %s", o.Kind, Clip(o.Subject, 200), Clip(fieldsLine(o.Fields), 400))
	case "claims":
		var cs []Claim
		_ = json.Unmarshal(e.Payload, &cs)
		return "CLAIMS", fmt.Sprintf("%d typed claim(s)", len(cs))
	case "claims_rejected":
		var p struct {
			Errors []string `json:"errors"`
		}
		_ = json.Unmarshal(e.Payload, &p)
		first := ""
		if len(p.Errors) > 0 {
			first = ": " + Clip(p.Errors[0], 200)
		}
		return "REJECTED", fmt.Sprintf("verifier returned %d claim(s) to the model%s", len(p.Errors), first)
	case "guard_advisory":
		var p struct {
			Repeats int `json:"repeats"`
		}
		_ = json.Unmarshal(e.Payload, &p)
		return "ADVISORY", fmt.Sprintf("same action proposed %d times in a row; model nudged", p.Repeats)
	case "context_compacted":
		var p map[string]int
		_ = json.Unmarshal(e.Payload, &p)
		return "COMPACTED", fmt.Sprintf("%d messages replaced by a log digest · ~%d→%d tokens of %d",
			p["dropped_messages"], p["estimated_tokens_before"], p["estimated_tokens_after"], p["context"])
	case "run_complete":
		var p struct {
			Claims int `json:"claims"`
		}
		_ = json.Unmarshal(e.Payload, &p)
		return "COMPLETE", fmt.Sprintf("run complete · %d claim(s) verified", p.Claims)
	}
	return strings.ToUpper(Clip(e.Type, 40)), Clip(string(e.Payload), 200)
}

// Trajectory renders the log in one canonical line format, for the
// console, for diffs between runs and for any reviewer. Every line is
// derived from a recorded event; claim lines carry the verifier's
// verdict.
func (s *Store) Trajectory() string {
	var b strings.Builder
	for _, e := range s.events {
		tag, line := DescribeEvent(e)
		fmt.Fprintf(&b, "%4d %s [%s] %s\n", e.Seq, e.Time.UTC().Format("15:04:05.000"), tag, line)
		if e.Type == "claims" {
			var cs []Claim
			_ = json.Unmarshal(e.Payload, &cs)
			for _, c := range cs {
				v := "supported"
				if s.VerifyClaim(c) != nil {
					v = "UNSUPPORTED"
				}
				fmt.Fprintf(&b, "                       %s %s=%q [%s]\n", Clip(c.Subject, 120),
					Clip(c.Predicate, 64), Clip(c.Value, 200), v)
			}
		}
	}
	return b.String()
}

func fieldsLine(f map[string]string) string {
	keys := make([]string, 0, len(f))
	for k := range f {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, len(keys))
	for i, k := range keys {
		parts[i] = fmt.Sprintf("%s=%q", k, f[k])
	}
	return strings.Join(parts, " ")
}

// DescribeAction renders one typed proposal in a line.
func DescribeAction(a Action) string {
	if a.Type == "final" {
		return fmt.Sprintf("final · %d claim(s)", len(a.Claims))
	}
	s := a.Tool
	if a.Target != "" {
		s += fmt.Sprintf(" %s", joinHostPort(a.Target, a.Port))
	}
	if a.Path != "" {
		s += " " + a.Path
	}
	if a.Evidence != "" {
		id := a.Evidence
		if len(id) == 64 {
			id = id[:12] + "…"
		}
		s += " " + id
	}
	return s
}

func joinHostPort(host string, port int) string {
	if strings.Contains(host, ":") {
		return fmt.Sprintf("[%s]:%d", host, port)
	}
	return fmt.Sprintf("%s:%d", host, port)
}

// RunSummary is one row of a run library.
type RunSummary struct {
	Dir       string
	Name      string
	Scope     string
	Model     string
	Task      string
	Started   time.Time
	Status    string
	Detail    string
	Events    int
	Claims    int
	Supported int
	ChainOK   bool
	HasScope  bool
	Err       string
}

// ListRuns reads every run directory under root, newest first. A run
// that cannot be read is still listed, with the error, never hidden.
func ListRuns(root string, limit int) ([]RunSummary, error) {
	entries, err := os.ReadDir(root)
	if err != nil {
		return nil, err
	}
	var out []RunSummary
	for _, ent := range entries {
		if !ent.IsDir() || ent.Type()&os.ModeSymlink != 0 {
			continue
		}
		dir := filepath.Join(root, ent.Name())
		info, err := os.Lstat(filepath.Join(dir, "events.jsonl"))
		if err != nil || !info.Mode().IsRegular() {
			continue
		}
		sum := RunSummary{Dir: dir, Name: ent.Name(), Started: info.ModTime()}
		if info.Size() > 64<<20 {
			sum.Err = "events.jsonl over 64 MiB, not read"
			out = append(out, sum)
			continue
		}
		st, err := OpenStore(dir)
		if err != nil {
			sum.Err = err.Error()
			out = append(out, sum)
			continue
		}
		sum.Events = len(st.events)
		sum.ChainOK = st.VerifyChain() == nil
		sum.Scope, sum.Model, sum.Task = st.StartedField("scope"), st.StartedField("model"), st.StartedField("task")
		if len(st.events) > 0 {
			sum.Started = st.events[0].Time
		}
		sum.Status, sum.Detail = st.Status()
		for _, c := range st.Claims() {
			sum.Claims++
			if st.VerifyClaim(c) == nil {
				sum.Supported++
			}
		}
		_, serr := os.Lstat(filepath.Join(dir, "scope.json"))
		sum.HasScope = serr == nil
		out = append(out, sum)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Started.After(out[j].Started) })
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

// NewRunDir returns a fresh, sortable run directory name under root.
func NewRunDir(root, label string) string {
	slug := strings.Map(func(r rune) rune {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9', r == '-':
			return r
		case r >= 'A' && r <= 'Z':
			return r + 32
		}
		return '-'
	}, label)
	if len(slug) > 32 {
		slug = slug[:32]
	}
	slug = strings.Trim(slug, "-")
	if slug == "" {
		slug = "run"
	}
	return filepath.Join(root, time.Now().Format("20060102-150405")+"-"+slug)
}
