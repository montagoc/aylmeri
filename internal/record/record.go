// Package record is the durable record of one task: a hash-chained log
// of everything that happened (events.jsonl) and the raw bytes every
// tool collected, stored once under their SHA-256 (artifacts/).
//
// The chain detects casual alteration. It is not a signature and not a
// backup.
package record

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/montagoc/aylmeri/internal/action"
	"github.com/montagoc/aylmeri/internal/safeio"
	"github.com/montagoc/aylmeri/internal/scope"
)

// oldNames maps event types written by version 0.3 to today's names. A
// recorded log is never rewritten (its hashes cover the type), so old
// logs are read through this table instead.
var oldNames = map[string]string{
	"run_started": "task_started", "run_complete": "task_complete",
	"run_failed": "task_failed", "run_cancelled": "task_cancelled",
	"policy_denied": "scope_denied", "policy_allowed": "scope_allowed",
}

// Canonical returns today's name for an event type.
func Canonical(typ string) string {
	if n, ok := oldNames[typ]; ok {
		return n
	}
	return typ
}

// Kind is the event's type under today's names.
func (e Event) Kind() string { return Canonical(e.Type) }

// ModelCall is one request to the model, recorded whether or not it
// produced a valid action. Retries count against the limit and are
// recorded too, so counts shown anywhere are model calls, not just
// proposals.
type ModelCall struct {
	Attempt       int    `json:"attempt"`
	Model         string `json:"model"`
	PromptTokens  int    `json:"prompt_tokens"`
	OutputTokens  int    `json:"output_tokens"`
	DurationMS    int64  `json:"duration_ms"`
	LoadMS        int64  `json:"load_ms,omitempty"`
	PromptEvalMS  int64  `json:"prompt_eval_ms,omitempty"`
	EvalMS        int64  `json:"eval_ms,omitempty"`
	ThinkingChars int    `json:"thinking_chars,omitempty"`
	Valid         bool   `json:"valid"`
	Error         string `json:"error,omitempty"`
	Raw           string `json:"raw"` // bounded copy of the model output
	RawBytes      int    `json:"raw_bytes"`
	RawSHA256     string `json:"raw_sha256"`
}

// AllowedOnce is the one approval decision that lets an action run.
const AllowedOnce = "allowed-once"

// Event is one hash-chained line of events.jsonl. The chain detects
// casual alteration; it is not a signature and not a backup.
type Event struct {
	Seq     int             `json:"seq"`
	Time    time.Time       `json:"time"`
	Type    string          `json:"type"`
	Actor   string          `json:"actor"`
	Payload json.RawMessage `json:"payload"`
	Prev    string          `json:"prev"`
	Hash    string          `json:"hash"`
}

func (e Event) computeHash() string {
	e.Hash = ""
	data, _ := json.Marshal(e)
	return safeio.SHA256Hex(data)
}

// Record is one task directory: events.jsonl plus content-addressed
// raw artifacts under artifacts/<sha256>.
type Record struct {
	Dir    string
	mu     sync.Mutex
	events []Event
}

func Create(dir string) (*Record, error) {
	if parent := filepath.Dir(dir); parent != "." {
		if err := os.MkdirAll(parent, 0o700); err != nil {
			return nil, err
		}
	}
	// Mkdir, not MkdirAll: an existing directory (or symlink) is refused,
	// so a task never inherits someone else's files.
	if err := os.Mkdir(dir, 0o700); err != nil {
		return nil, fmt.Errorf("task directory: %w", err)
	}
	if err := os.Mkdir(filepath.Join(dir, "artifacts"), 0o700); err != nil {
		return nil, err
	}
	return &Record{Dir: dir}, nil
}

func Open(dir string) (*Record, error) {
	f, err := os.Open(filepath.Join(dir, "events.jsonl"))
	if err != nil {
		return nil, err
	}
	defer f.Close()
	s := &Record{Dir: dir}
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64*1024), 4<<20)
	for sc.Scan() {
		if len(bytes.TrimSpace(sc.Bytes())) == 0 {
			continue
		}
		var e Event
		if err := safeio.DecodeStrict(sc.Bytes(), 4<<20, &e); err != nil {
			return nil, fmt.Errorf("events.jsonl: %w", err)
		}
		s.events = append(s.events, e)
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}
	if len(s.events) == 0 {
		return nil, fmt.Errorf("events.jsonl is empty")
	}
	return s, nil
}

func (s *Record) Events() []Event { return s.events }

func (s *Record) Append(typ, actor string, payload any) (Event, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	raw, err := json.Marshal(payload)
	if err != nil {
		return Event{}, err
	}
	e := Event{Seq: len(s.events) + 1, Time: time.Now().UTC(), Type: typ,
		Actor: actor, Payload: raw}
	if len(s.events) > 0 {
		e.Prev = s.events[len(s.events)-1].Hash
	}
	e.Hash = e.computeHash()
	line, _ := json.Marshal(e)
	f, err := os.OpenFile(filepath.Join(s.Dir, "events.jsonl"),
		os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return Event{}, err
	}
	defer f.Close()
	if _, err := f.Write(append(line, '\n')); err != nil {
		return Event{}, err
	}
	if err := f.Sync(); err != nil {
		return Event{}, err
	}
	s.events = append(s.events, e)
	return e, nil
}

// PutArtifact stores raw bytes once, addressed by their SHA-256.
// That hash is the evidence ID claims cite.
func (s *Record) PutArtifact(data []byte) (string, error) {
	id := safeio.SHA256Hex(data)
	path := filepath.Join(s.Dir, "artifacts", id)
	// O_EXCL: never follow a pre-planted symlink or overwrite in place.
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if os.IsExist(err) {
		_, err := s.ReadArtifact(id) // existing bytes must match the hash
		return id, err
	}
	if err != nil {
		return "", err
	}
	defer f.Close()
	if _, err := f.Write(data); err != nil {
		return "", err
	}
	return id, f.Sync()
}

func (s *Record) ReadArtifact(id string) ([]byte, error) {
	if !action.ValidEvidenceID(id) {
		return nil, fmt.Errorf("bad evidence ID")
	}
	path := filepath.Join(s.Dir, "artifacts", id)
	if info, err := os.Lstat(path); err != nil || !info.Mode().IsRegular() {
		return nil, fmt.Errorf("artifact %s is not a regular file", id)
	}
	data, err := safeio.ReadLimited(path, 1<<20)
	if err != nil {
		return nil, err
	}
	if safeio.SHA256Hex(data) != id {
		return nil, fmt.Errorf("artifact %s does not match its hash", id)
	}
	return data, nil
}

func (s *Record) VerifyChain() error {
	prev := ""
	for i, e := range s.events {
		if e.Seq != i+1 || e.Prev != prev || e.Hash != e.computeHash() {
			return fmt.Errorf("event chain broken at sequence %d", e.Seq)
		}
		prev = e.Hash
	}
	return nil
}

func (s *Record) Observations() []action.Observation {
	var out []action.Observation
	for _, e := range s.events {
		if e.Kind() == "observation" {
			var o action.Observation
			if json.Unmarshal(e.Payload, &o) == nil {
				out = append(out, o)
			}
		}
	}
	return out
}

func (s *Record) Claims() []action.Claim {
	var out []action.Claim
	for _, e := range s.events {
		if e.Kind() == "claims" {
			var claims []action.Claim
			if json.Unmarshal(e.Payload, &claims) == nil {
				out = append(out, claims...)
			}
		}
	}
	return out
}

// VerifyClaim is deterministic and narrow on purpose: a claim is
// supported only when a cited artifact exists and an observation
// extracted from it has exactly this subject, field and value.
// Citation existence alone is not truth, and a banner never proves
// a CVE; there is no CVE predicate in the MVP.
func (s *Record) VerifyClaim(c action.Claim) error {
	if c.Predicate == "" || c.Subject == "" || len(c.Evidence) == 0 ||
		len(c.Evidence) > 16 || len(c.Predicate) > 64 || len(c.Subject) > 512 ||
		len(c.Value) > 4096 {
		return fmt.Errorf("claim needs bounded predicate, subject, value and evidence")
	}
	cited := map[string]bool{}
	for _, id := range c.Evidence {
		if _, err := s.ReadArtifact(id); err != nil {
			return fmt.Errorf("evidence %s: %w", id, err)
		}
		cited[id] = true
	}
	for _, o := range s.Observations() {
		value, present := o.Fields[c.Predicate]
		if cited[o.Evidence] && o.Subject == c.Subject && present && value == c.Value {
			return nil
		}
	}
	return fmt.Errorf("no cited observation supports %s %s=%q",
		c.Subject, c.Predicate, c.Value)
}

func (s *Record) Verify() error {
	if len(s.events) == 0 || s.events[0].Kind() != "task_started" {
		return fmt.Errorf("the record does not begin with a start event")
	}
	if err := s.VerifyChain(); err != nil {
		return err
	}
	for _, e := range s.events { // malformed payloads are errors, not skips
		var err error
		switch e.Kind() {
		case "observation":
			var o action.Observation
			err = safeio.DecodeStrict(e.Payload, 4<<20, &o)
		case "claims":
			var c []action.Claim
			err = safeio.DecodeStrict(e.Payload, 4<<20, &c)
		}
		if err != nil {
			return fmt.Errorf("event %d (%s): %w", e.Seq, e.Type, err)
		}
	}
	for _, o := range s.Observations() {
		if _, err := s.ReadArtifact(o.Evidence); err != nil {
			return err
		}
	}
	for _, c := range s.Claims() {
		if err := s.VerifyClaim(c); err != nil {
			return err
		}
	}
	return nil
}

// Report renders only recorded events, observations and claims.
// It adds no facts of its own.
func (s *Record) Markdown() string {
	var b strings.Builder
	b.WriteString("# Task record\n\n")
	for _, e := range s.events {
		if e.Kind() == "task_started" {
			fmt.Fprintf(&b, "Started %s\n\n```json\n%s\n```\n\n",
				e.Time.Format(time.RFC3339), mdSafe(string(e.Payload)))
		}
		if e.Kind() == "scope_denied" {
			fmt.Fprintf(&b, "- Not allowed by the scope: %q\n", string(e.Payload))
		}
	}
	b.WriteString("\n## Observations\n\n")
	for _, o := range s.Observations() {
		keys := make([]string, 0, len(o.Fields))
		for k := range o.Fields {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		fmt.Fprintf(&b, "- %s %q (evidence `%s`)", o.Kind, o.Subject, o.Evidence)
		for _, k := range keys {
			fmt.Fprintf(&b, " %s=%q", k, o.Fields[k])
		}
		b.WriteString("\n")
	}
	b.WriteString("\n## Claims\n\n")
	for _, c := range s.Claims() {
		status := "supported"
		if err := s.VerifyClaim(c); err != nil {
			status = "UNSUPPORTED: " + err.Error()
		}
		fmt.Fprintf(&b, "- %q %s=%q [%s] evidence %s\n",
			c.Subject, c.Predicate, c.Value, status, strings.Join(c.Evidence, ", "))
	}
	return b.String()
}

// mdSafe keeps recorded JSON from closing the report's code fence.
func mdSafe(s string) string { return strings.ReplaceAll(s, "```", "` ` `") }

// WriteScope stores the exact bytes whose SHA-256 is the scope hash the
// task records, so a task carries its own boundary. Readers must still
// check the hash; a copy on disk is a convenience, not an authority.
func (s *Record) WriteScope(sc *scope.Scope) error {
	data, err := json.Marshal(sc)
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

// RecordedScope loads the task's own scope copy and checks it against
// the hash in the start event. A missing copy (tasks from before 0.3) or a
// mismatch is an error: the caller then needs the original scope file.
func (s *Record) RecordedScope() (*scope.Scope, error) {
	path := filepath.Join(s.Dir, "scope.json")
	if info, err := os.Lstat(path); err != nil || !info.Mode().IsRegular() {
		return nil, fmt.Errorf("this task has no scope.json copy; supply the scope file")
	}
	sc, err := scope.Load(path)
	if err != nil {
		return nil, err
	}
	if want := s.StartedField("scope_hash"); sc.Hash() != want {
		return nil, fmt.Errorf("this task's scope.json does not match the recorded scope hash")
	}
	return sc, nil
}

// StartedField returns one string field of the start event.
func (s *Record) StartedField(name string) string {
	if len(s.events) == 0 || s.events[0].Kind() != "task_started" {
		return ""
	}
	var m map[string]any
	if json.Unmarshal(s.events[0].Payload, &m) != nil {
		return ""
	}
	v, _ := m[name].(string)
	if v == "" && name == "instructions_hash" {
		v, _ = m["harness_hash"].(string) // the 0.3 name
	}
	return v
}

// Task statuses, from the last terminal event in the log.
const (
	StatusComplete   = "complete"
	StatusUnverified = "verification failed"
	StatusFailed     = "failed"
	StatusCancelled  = "cancelled"
	StatusIncomplete = "incomplete"
)

// Status reads the outcome the log records. A task with no terminal
// event crashed or is still running; it is never reported complete.
func (s *Record) Status() (status, detail string) {
	status = StatusIncomplete
	for _, e := range s.events {
		var p struct {
			Error string `json:"error"`
		}
		switch e.Kind() {
		case "task_complete":
			status, detail = StatusComplete, ""
		case "verification_failed":
			_ = json.Unmarshal(e.Payload, &p)
			status, detail = StatusUnverified, p.Error
		case "task_failed":
			if status != StatusUnverified {
				_ = json.Unmarshal(e.Payload, &p)
				status, detail = StatusFailed, p.Error
			}
		case "task_cancelled":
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

func (s *Record) Stats() Stats {
	var st Stats
	for _, e := range s.events {
		switch e.Kind() {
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
		case "scope_allowed":
			st.Allowed++
		case "scope_denied":
			st.Denied++
		case "approval_decided":
			var d struct {
				Decision string `json:"decision"`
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
	switch e.Kind() {
	case "task_started":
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
		var a action.Action
		_ = json.Unmarshal(e.Payload, &a)
		return "ACTION", Clip(action.Describe(a), 300)
	case "scope_allowed":
		var p struct {
			ToolCalls    int `json:"tool_calls"`
			MaxToolCalls int `json:"max_tool_calls"`
		}
		_ = json.Unmarshal(e.Payload, &p)
		return "ALLOW", fmt.Sprintf("allowed by the scope: tool call %d of %d", p.ToolCalls, p.MaxToolCalls)
	case "scope_denied":
		var d struct {
			Error string `json:"error"`
			Code  string `json:"code"`
			Why   string `json:"why"`
			Fix   string `json:"fix"`
		}
		_ = json.Unmarshal(e.Payload, &d)
		line := Clip(d.Error, 300)
		if d.Why != "" {
			line += " — " + Clip(d.Why, 240)
		}
		if d.Fix != "" {
			line += " Fix: " + Clip(d.Fix, 240)
		}
		return "DENY", line
	case "tool_error", "task_failed", "verification_failed", "task_cancelled":
		_ = json.Unmarshal(e.Payload, &errPayload)
		tag := map[string]string{"tool_error": "TOOL ERROR",
			"task_failed": "FAILED", "verification_failed": "UNVERIFIED",
			"task_cancelled": "CANCELLED"}[e.Kind()]
		return tag, Clip(errPayload.Error, 300)
	case "approval_asked":
		var p struct {
			Action     action.Action `json:"action"`
			ActionHash string        `json:"action_hash"`
		}
		_ = json.Unmarshal(e.Payload, &p)
		h := p.ActionHash
		if len(h) > 16 {
			h = h[:16]
		}
		return "ASK", "approval requested for " + Clip(action.Describe(p.Action), 200) + " · hash " + h
	case "approval_decided":
		var d struct {
			Decision string `json:"decision"`
			Error    string `json:"error"`
		}
		_ = json.Unmarshal(e.Payload, &d)
		line := d.Decision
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
		var o action.Observation
		_ = json.Unmarshal(e.Payload, &o)
		return "OBSERVATION", fmt.Sprintf("%s %s %s", o.Kind, Clip(o.Subject, 200), Clip(fieldsLine(o.Fields), 400))
	case "claims":
		var cs []action.Claim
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
		return "REJECTED", fmt.Sprintf("%d claim(s) sent back to the model%s", len(p.Errors), first)
	case "guard_advisory":
		var p struct {
			Repeats int `json:"repeats"`
		}
		_ = json.Unmarshal(e.Payload, &p)
		return "ADVISORY", fmt.Sprintf("same action proposed %d times in a row; the model was told", p.Repeats)
	case "context_compacted":
		var p map[string]int
		_ = json.Unmarshal(e.Payload, &p)
		return "COMPACTED", fmt.Sprintf("%d messages replaced by a log digest · ~%d→%d tokens of %d",
			p["dropped_messages"], p["estimated_tokens_before"], p["estimated_tokens_after"], p["context"])
	case "task_complete":
		var p struct {
			Claims int `json:"claims"`
		}
		_ = json.Unmarshal(e.Payload, &p)
		return "COMPLETE", fmt.Sprintf("task complete · %d claim(s) verified", p.Claims)
	}
	return strings.ToUpper(Clip(e.Type, 40)), Clip(string(e.Payload), 200)
}

// Timeline renders the log in one canonical line format, for the
// console, for diffs between runs and for any reviewer. Every line is
// derived from a recorded event; claim lines carry the verifier's
// verdict.
func (s *Record) Timeline() string {
	var b strings.Builder
	for _, e := range s.events {
		tag, line := DescribeEvent(e)
		fmt.Fprintf(&b, "%4d %s [%s] %s\n", e.Seq, e.Time.UTC().Format("15:04:05.000"), tag, line)
		if e.Kind() == "claims" {
			var cs []action.Claim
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

// Summary is one row of the task history.
type Summary struct {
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

// List reads every task directory under root, newest first. A task
// that cannot be read is still listed, with the error, never hidden.
func List(root string, limit int) ([]Summary, error) {
	entries, err := os.ReadDir(root)
	if err != nil {
		return nil, err
	}
	var out []Summary
	for _, ent := range entries {
		if !ent.IsDir() || ent.Type()&os.ModeSymlink != 0 {
			continue
		}
		dir := filepath.Join(root, ent.Name())
		info, err := os.Lstat(filepath.Join(dir, "events.jsonl"))
		if err != nil || !info.Mode().IsRegular() {
			continue
		}
		sum := Summary{Dir: dir, Name: ent.Name(), Started: info.ModTime()}
		if info.Size() > 64<<20 {
			sum.Err = "events.jsonl over 64 MiB, not read"
			out = append(out, sum)
			continue
		}
		st, err := Open(dir)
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

// NewDir returns a fresh, sortable task directory name under root.
func NewDir(root, label string) string {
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
		slug = "task"
	}
	return filepath.Join(root, time.Now().Format("20060102-150405")+"-"+slug)
}
