// Package viewmodel turns a recorded Aylmeri run into the read-only
// shapes the desktop window displays. It imports no GUI code, so its
// tests run headless, and it records only what the store actually
// contains: there is no policy_allowed event in the core, so a
// proposal is described by the event that followed it (a denial, an
// observation, a tool error), never by an invented kernel reason.
package viewmodel

import (
	"encoding/json"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/montagoc/aylmeri"
)

// Model is everything one window shows.
type Model struct {
	Demo        bool
	RunDir      string
	Scope       *aylmeri.Scope
	ScopeHash   string
	HarnessHash string
	ModelName   string
	Task        string
	Started     time.Time

	Tools        []ToolView
	Targets      []TargetView
	Proposals    []ProposalView
	Observations []aylmeri.Observation
	Claims       []ClaimView
	Events       []EventView
	Evidence     []EvidenceView
	Report       string
	Trajectory   string
	Stats        aylmeri.Stats
	Status       string
	StatusDetail string
	Approval     string

	toolErrorEvidence []string
}

type ToolView struct {
	Name    string
	Effect  string
	Limit   string
	InScope bool
}

type TargetView struct {
	Address      string // exactly as the scope file spells it
	CIDR         bool
	State        string // "Evidence recorded", "Proposal denied", "Not contacted"
	Observations []aylmeri.Observation
	Denied       []ProposalView
}

type ProposalView struct {
	Seq    int
	Time   time.Time
	Action aylmeri.Action
	// Status is the last recorded decision or result for the action:
	// "Allowed", "Awaiting approval", "Approved", "Operator rejected",
	// "Operator cancelled", "Approval unavailable", "Denied",
	// "Observation recorded", "Tool error recorded", "Claims rejected",
	// "Claims recorded" or "No result recorded".
	Status string
	Detail string
}

type ClaimView struct {
	Claim     aylmeri.Claim
	Supported bool
	Detail    string
}

type EventView struct {
	Seq     int
	Time    time.Time
	Type    string
	Actor   string
	Summary string
}

type EvidenceView struct {
	ID      string
	Bytes   int
	Kinds   string
	Preview string // plain text, truncated; untrusted tool output
	Err     string
}

// Counts are labelled for what the store records. Proposals are not
// model calls (malformed-output retries are not recorded) and
// observations are not tool calls (one call may error, or in future
// emit several observations), so the window shows these counts next
// to the scope's budget limits without claiming budget usage.
type Counts struct {
	Events, Proposals, Denied, Observations, ToolErrors int
	Claims, Supported, Allowed, NotApproved             int
}

func (m *Model) Counts() Counts {
	c := Counts{Events: len(m.Events), Proposals: len(m.Proposals),
		Observations: len(m.Observations), Claims: len(m.Claims)}
	for _, p := range m.Proposals {
		switch p.Status {
		case "Denied":
			c.Denied++
		case "Tool error recorded":
			c.ToolErrors++
		case "Operator rejected", "Operator cancelled", "Approval unavailable":
			c.NotApproved++
		}
	}
	for _, cl := range m.Claims {
		if cl.Supported {
			c.Supported++
		}
	}
	return c
}

type runStarted struct {
	Scope         string           `json:"scope"`
	ScopeHash     string           `json:"scope_hash"`
	Authorization string           `json:"authorization"`
	HarnessHash   string           `json:"harness_hash"`
	Model         string           `json:"model"`
	Settings      aylmeri.Settings `json:"settings"`
	Task          string           `json:"task"`
	Approval      string           `json:"approval"`
}

// Display limits. The core bounds a real run far below these (at most
// 1000 model calls, 100 claims, 1 MiB artifacts); the caps exist so a
// hostile or corrupt run directory cannot hang the window or bury it
// in widgets.
const (
	maxEventsBytes  = 16 << 20
	maxEvents       = 10000
	maxClaims       = 1000
	maxFields       = 64
	maxObservations = 2000 // each may mean an artifact read
)

// clean makes one untrusted string safe for a plain-text label: valid
// UTF-8, no control or bidirectional-override characters (a banner
// must not be able to reorder the text around it), bounded length.
// Newlines survive only where keepNewlines is set.
func clean(s string, limit int) string { return cleanText(s, limit, false) }

func cleanText(s string, limit int, keepNewlines bool) string {
	s = strings.ToValidUTF8(s, "·")
	s = strings.Map(func(r rune) rune {
		if keepNewlines && r == '\n' {
			return r
		}
		if !unicode.IsPrint(r) || (r >= 0x202a && r <= 0x202e) ||
			(r >= 0x2066 && r <= 0x2069) || r == 0x200e || r == 0x200f ||
			r == 0x061c || r == 0xfeff {
			return '·'
		}
		return r
	}, s)
	if r := []rune(s); len(r) > limit {
		s = string(r[:limit]) + "… truncated for display"
	}
	return s
}

func cleanAction(a aylmeri.Action) aylmeri.Action {
	a.Type, a.Tool = clean(a.Type, 64), clean(a.Tool, 64)
	a.Target, a.Path = clean(a.Target, 128), clean(a.Path, 512)
	a.Evidence = clean(a.Evidence, 128)
	if len(a.Claims) > maxClaims {
		a.Claims = a.Claims[:maxClaims]
	} // count only; contents come from the claims event
	for i := range a.Claims {
		a.Claims[i] = aylmeri.Claim{}
	}
	return a
}

// Load opens a recorded run together with its scope file.
// run_started records only the scope name, hash and authorization
// note — not the targets, ports, budgets or validity window — so the
// scope file must be supplied again, and it is accepted only when
// its hash equals the hash recorded at run start. A broken event
// chain is refused too. Unsupported claims are shown, not hidden:
// opening a run is not the same as verifying it.
func Load(runDir, scopePath string) (*Model, error) {
	scope, err := aylmeri.LoadScope(scopePath)
	if err != nil {
		return nil, err
	}
	store, err := openChecked(runDir)
	if err != nil {
		return nil, err
	}
	return fromStore(runDir, store, scope)
}

// LoadRun opens a run that carries its own scope copy (runs recorded
// by 0.3 and later). The copy is accepted only when its hash equals
// the hash run_started recorded; otherwise the caller must supply the
// original scope file through Load.
func LoadRun(runDir string) (*Model, error) {
	store, err := openChecked(runDir)
	if err != nil {
		return nil, err
	}
	scope, err := store.RecordedScope()
	if err != nil {
		return nil, err
	}
	return fromStore(runDir, store, scope)
}

func openChecked(runDir string) (*aylmeri.Store, error) {
	// Refuse a symlinked or oversized event log, and a symlinked
	// artifacts directory, before the core reads anything.
	if info, err := os.Lstat(filepath.Join(runDir, "events.jsonl")); err != nil ||
		!info.Mode().IsRegular() {
		return nil, fmt.Errorf("events.jsonl is not a regular file")
	} else if info.Size() > maxEventsBytes {
		return nil, fmt.Errorf("events.jsonl is %d bytes, limit %d", info.Size(), maxEventsBytes)
	}
	if info, err := os.Lstat(filepath.Join(runDir, "artifacts")); err == nil &&
		info.Mode()&os.ModeSymlink != 0 {
		return nil, fmt.Errorf("artifacts is a symlink")
	}
	return aylmeri.OpenStore(runDir)
}

func fromStore(runDir string, store *aylmeri.Store, scope *aylmeri.Scope) (*Model, error) {
	if err := store.VerifyChain(); err != nil {
		return nil, fmt.Errorf("refusing to display this run: %w", err)
	}
	events := store.Events()
	if len(events) == 0 || events[0].Type != "run_started" {
		return nil, fmt.Errorf("run does not start with run_started")
	}
	var started runStarted
	if err := json.Unmarshal(events[0].Payload, &started); err != nil {
		return nil, fmt.Errorf("run_started: %w", err)
	}
	if scope.Hash() != started.ScopeHash {
		return nil, fmt.Errorf(
			"scope file does not match this run: scope hash %s, run recorded %s",
			short(scope.Hash()), short(started.ScopeHash))
	}
	m, err := build(scope, events, store.VerifyClaim)
	if err != nil {
		return nil, err
	}
	// Hash matched above; only now clean scope text for display.
	scope.Name = clean(scope.Name, 128)
	scope.Authorization = clean(scope.Authorization, 512)
	m.RunDir = runDir
	m.ScopeHash = started.ScopeHash
	m.HarnessHash = clean(started.HarnessHash, 128)
	m.ModelName = clean(started.Model, 256)
	m.Task = clean(started.Task, 1024)
	m.Started = events[0].Time
	m.Report = cleanText(store.Report(), 100000, true)
	m.Trajectory = cleanText(store.Trajectory(), 200000, true)
	m.Stats = store.Stats()
	m.Status, m.StatusDetail = store.Status()
	m.StatusDetail = clean(m.StatusDetail, 512)
	m.Approval = clean(started.Approval, 32)
	m.Evidence = evidenceViews(m, store)
	return m, nil
}

func short(hash string) string {
	if len(hash) == 64 { // a real SHA-256; synthetic IDs stay whole
		return hash[:12] + "…"
	}
	return hash
}

// ShortHash is short for display outside the package.
func ShortHash(hash string) string { return short(hash) }

var toolLimits = []struct{ name, limit string }{
	{"lab_inventory", "Scope and budgets, as written"},
	{"tcp_connect", "Bounded banner read"},
	{"http_get", "No redirects, capped output"},
	{"tls_certificate", "Recorded, never trusted"},
	{"read_evidence", "One cited artifact, by hash"},
}

func toolViews(scope *aylmeri.Scope) []ToolView {
	in := map[string]bool{}
	for _, t := range scope.Tools {
		in[t] = true
	}
	var out []ToolView
	for _, t := range toolLimits {
		out = append(out, ToolView{Name: t.name, Limit: t.limit,
			Effect: aylmeri.Tools[t.name].Effect, InScope: in[t.name]})
	}
	return out
}

type deniedPayload struct {
	Action aylmeri.Action `json:"action"`
	Error  string         `json:"error"`
}

type toolErrorPayload struct {
	Action   aylmeri.Action `json:"action"`
	Error    string         `json:"error"`
	Evidence string         `json:"evidence"`
}

// build derives the display model from events in recorded order.
// The runner writes a proposal and then its outcome, so each outcome
// event settles the most recent unsettled proposal.
func build(scope *aylmeri.Scope, events []aylmeri.Event,
	verify func(aylmeri.Claim) error) (*Model, error) {
	if len(events) > maxEvents {
		return nil, fmt.Errorf("run has %d events, limit %d", len(events), maxEvents)
	}
	m := &Model{Scope: scope, Tools: toolViews(scope)}
	open := -1 // index of the proposal still awaiting an outcome
	settle := func(status, detail string) {
		if open >= 0 {
			m.Proposals[open].Status = status
			m.Proposals[open].Detail = clean(detail, 512)
			open = -1
		}
	}
	for _, e := range events {
		summary := ""
		switch e.Type {
		case "run_started":
			var s runStarted
			_ = json.Unmarshal(e.Payload, &s)
			summary = fmt.Sprintf("scope %s · model %s · %s", s.Scope, s.Model, s.Task)
		case "model_action":
			var a aylmeri.Action
			if err := json.Unmarshal(e.Payload, &a); err != nil {
				return nil, fmt.Errorf("event %d (model_action): %w", e.Seq, err)
			}
			a = cleanAction(a)
			settle("No result recorded",
				"No denial, observation or error followed this proposal.")
			m.Proposals = append(m.Proposals, ProposalView{
				Seq: e.Seq, Time: e.Time, Action: a,
				Status: "No result recorded",
				Detail: "No denial, observation or error followed this proposal."})
			open = len(m.Proposals) - 1
			summary = "proposed " + DescribeAction(a)
		case "policy_allowed":
			if open >= 0 {
				m.Proposals[open].Status = "Allowed"
				m.Proposals[open].Detail = "The kernel authorized it; no result recorded yet."
			}
			summary = "kernel authorized the action"
		case "approval_asked":
			if open >= 0 {
				m.Proposals[open].Status = "Awaiting approval"
				m.Proposals[open].Detail = "Allowed by the kernel; waiting for the operator."
			}
			summary = "operator approval requested"
		case "approval_decided":
			var d struct {
				Decision string `json:"decision"`
				Error    string `json:"error"`
			}
			_ = json.Unmarshal(e.Payload, &d)
			switch d.Decision {
			case string(aylmeri.AllowedOnce):
				if open >= 0 {
					m.Proposals[open].Status = "Approved"
					m.Proposals[open].Detail = "Allowed by the kernel and approved once by the operator."
				}
			case string(aylmeri.Rejected):
				settle("Operator rejected", "Allowed by the kernel; the operator rejected it, so it never ran.")
			case string(aylmeri.Cancelled):
				settle("Operator cancelled", "The run was stopped while this action waited for approval.")
			default:
				settle("Approval unavailable", "No valid approval was given, so it never ran. "+d.Error)
			}
			summary = "operator decision: " + d.Decision
		case "model_call":
			var c aylmeri.ModelCall
			_ = json.Unmarshal(e.Payload, &c)
			verdict := "valid"
			if !c.Valid {
				verdict = "invalid: " + c.Error
			}
			summary = fmt.Sprintf("model call %d · %d→%d tokens · %d ms · %s",
				c.Attempt, c.PromptTokens, c.OutputTokens, c.DurationMS, verdict)
		case "claims_rejected":
			var d struct {
				Errors []string `json:"errors"`
			}
			_ = json.Unmarshal(e.Payload, &d)
			settle("Claims rejected", fmt.Sprintf("The verifier returned %d claim(s) to the model.", len(d.Errors)))
			_, summary = aylmeri.DescribeEvent(e)
		case "tool_executed", "guard_advisory", "context_compacted", "run_failed", "run_cancelled":
			_, summary = aylmeri.DescribeEvent(e)
		case "policy_denied":
			var d deniedPayload
			if err := json.Unmarshal(e.Payload, &d); err != nil {
				return nil, fmt.Errorf("event %d (policy_denied): %w", e.Seq, err)
			}
			settle("Denied", d.Error)
			summary = "denied " + DescribeAction(cleanAction(d.Action)) + " — " + d.Error
		case "observation":
			var o aylmeri.Observation
			if err := json.Unmarshal(e.Payload, &o); err != nil {
				return nil, fmt.Errorf("event %d (observation): %w", e.Seq, err)
			}
			if len(m.Observations) >= maxObservations {
				return nil, fmt.Errorf("run has over %d observations", maxObservations)
			}
			if len(o.Fields) > maxFields {
				return nil, fmt.Errorf("event %d: observation has %d fields, limit %d",
					e.Seq, len(o.Fields), maxFields)
			}
			o.Evidence, o.Kind = clean(o.Evidence, 128), clean(o.Kind, 64)
			o.Subject = clean(o.Subject, 512)
			for k, v := range o.Fields {
				delete(o.Fields, k)
				o.Fields[clean(k, 64)] = clean(v, 512)
			}
			m.Observations = append(m.Observations, o)
			// Further observations from the same call keep the
			// status; only the first settles the proposal.
			settle("Observation recorded",
				"No policy_denied event recorded.")
			summary = o.Kind + " " + o.Subject + " " + FieldsText(o.Fields)
		case "tool_error":
			var t toolErrorPayload
			if err := json.Unmarshal(e.Payload, &t); err != nil {
				return nil, fmt.Errorf("event %d (tool_error): %w", e.Seq, err)
			}
			if t.Evidence != "" {
				m.toolErrorEvidence = append(m.toolErrorEvidence, clean(t.Evidence, 128))
			}
			settle("Tool error recorded", t.Error)
			summary = DescribeAction(cleanAction(t.Action)) + " — " + t.Error
		case "claims":
			var claims []aylmeri.Claim
			if err := json.Unmarshal(e.Payload, &claims); err != nil {
				return nil, fmt.Errorf("event %d (claims): %w", e.Seq, err)
			}
			if len(m.Claims)+len(claims) > maxClaims {
				return nil, fmt.Errorf("run has over %d claims", maxClaims)
			}
			for _, c := range claims {
				verdict := verify(c) // original bytes; display copy is cleaned
				if len(c.Evidence) > 16 {
					c.Evidence = c.Evidence[:16]
				}
				for i := range c.Evidence {
					c.Evidence[i] = clean(c.Evidence[i], 128)
				}
				c.Predicate, c.Subject = clean(c.Predicate, 64), clean(c.Subject, 512)
				c.Value = clean(c.Value, 512)
				cv := ClaimView{Claim: c, Supported: true,
					Detail: "Exact cited-observation match."}
				if verdict != nil {
					cv.Supported = false
					cv.Detail = clean(verdict.Error(), 512)
				}
				m.Claims = append(m.Claims, cv)
			}
			settle("Claims recorded",
				fmt.Sprintf("%d typed claim(s) citing evidence.", len(claims)))
			summary = fmt.Sprintf("%d typed claim(s) citing evidence IDs", len(claims))
		case "verification_failed":
			var v struct {
				Error string `json:"error"`
			}
			_ = json.Unmarshal(e.Payload, &v)
			summary = "verification failed — " + v.Error
		case "run_complete":
			var v struct {
				Claims int `json:"claims"`
			}
			_ = json.Unmarshal(e.Payload, &v)
			summary = fmt.Sprintf("run complete · %d claim(s) verified", v.Claims)
		default:
			summary = string(e.Payload)
		}
		m.Events = append(m.Events, EventView{Seq: e.Seq, Time: e.Time,
			Type: clean(e.Type, 64), Actor: clean(e.Actor, 64),
			Summary: clean(summary, 1024)})
	}
	m.Targets = targetViews(scope, m)
	return m, nil
}

// DescribeAction renders one typed proposal in a line.
func DescribeAction(a aylmeri.Action) string {
	if a.Type == "final" {
		return fmt.Sprintf("final · %d claim(s)", len(a.Claims))
	}
	s := a.Tool
	if a.Target != "" {
		s += " " + net.JoinHostPort(a.Target, strconv.Itoa(a.Port))
	}
	if a.Path != "" {
		s += " " + a.Path
	}
	if a.Evidence != "" {
		s += " " + short(a.Evidence)
	}
	return s
}

// FieldsText renders observation fields in sorted key order.
func FieldsText(fields map[string]string) string {
	keys := make([]string, 0, len(fields))
	for k := range fields {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		parts = append(parts, k+"="+fields[k])
	}
	return strings.Join(parts, " · ")
}

// subjectHost extracts the host from an observation subject such as
// "192.0.2.10:22", "192.0.2.11:80/" or "[2001:db8::1]:443". Subjects
// that name no host (the scope name, an evidence ID) return nil.
func subjectHost(subject string) net.IP {
	if strings.HasPrefix(subject, "[") {
		if end := strings.Index(subject, "]"); end > 0 {
			return net.ParseIP(subject[1:end])
		}
		return nil
	}
	host, _, found := strings.Cut(subject, ":")
	if !found {
		return nil
	}
	return net.ParseIP(host)
}

func targetViews(scope *aylmeri.Scope, m *Model) []TargetView {
	views := make([]TargetView, len(scope.Targets))
	for i, t := range scope.Targets {
		views[i] = TargetView{Address: t, CIDR: strings.Contains(t, "/"),
			State: "Not contacted"}
	}
	// An exact host target wins over a CIDR that also contains it.
	// A CIDR stays one node: the window never invents hosts inside
	// it, though observations may name concrete subjects.
	place := func(ip net.IP) int {
		if ip == nil {
			return -1
		}
		for i, v := range views {
			if !v.CIDR && net.ParseIP(v.Address).Equal(ip) {
				return i
			}
		}
		for i, v := range views {
			if v.CIDR {
				if _, n, err := net.ParseCIDR(v.Address); err == nil && n.Contains(ip) {
					return i
				}
			}
		}
		return -1
	}
	for _, o := range m.Observations {
		if i := place(subjectHost(o.Subject)); i >= 0 {
			views[i].Observations = append(views[i].Observations, o)
		}
	}
	for _, p := range m.Proposals {
		if p.Status == "Denied" && p.Action.Target != "" {
			if i := place(net.ParseIP(p.Action.Target)); i >= 0 {
				views[i].Denied = append(views[i].Denied, p)
			}
		}
	}
	for i := range views {
		switch {
		case len(views[i].Observations) > 0:
			views[i].State = "Evidence recorded"
		case len(views[i].Denied) > 0:
			views[i].State = "Proposal denied"
		}
	}
	return views
}

func evidenceViews(m *Model, store *aylmeri.Store) []EvidenceView {
	seen := map[string]*EvidenceView{}
	var order []string
	add := func(id, kind string) {
		if id == "" {
			return
		}
		v, ok := seen[id]
		if !ok {
			v = &EvidenceView{ID: id}
			seen[id] = v
			order = append(order, id)
		}
		if kind != "" && !strings.Contains(v.Kinds, kind) {
			if v.Kinds != "" {
				v.Kinds += ", "
			}
			v.Kinds += kind
		}
	}
	for _, o := range m.Observations {
		add(o.Evidence, o.Kind)
	}
	for _, id := range m.toolErrorEvidence {
		add(id, "tool error")
	}
	out := make([]EvidenceView, 0, len(order))
	for _, id := range order {
		v := seen[id]
		data, err := store.ReadArtifact(id)
		if err != nil {
			v.Err = err.Error()
		} else {
			v.Bytes = len(data)
			v.Preview = PreviewText(data)
		}
		out = append(out, *v)
	}
	return out
}

// PreviewText makes raw artifact bytes safe to put in a plain-text
// label: printable characters and newlines only, no bidirectional
// overrides, truncated. The artifact on disk keeps every byte.
func PreviewText(data []byte) string {
	if len(data) > 4096 {
		data = data[:4096]
	}
	return cleanText(string(data), 2000, true)
}
