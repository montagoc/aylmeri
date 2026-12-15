// Package task runs one model-driven task inside a scope. The loop is
// deliberately small enough to read in one sitting:
//
//	the model proposes one action
//	the scope validator decides, in code
//	the user is asked, if approval is on
//	one typed tool runs
//	the raw result is recorded as evidence
//	... repeat ...
//	the model's final claims are verified against that evidence
//
// The model never authorizes anything. Its text is a proposal and nothing
// more.
package task

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/montagoc/aylmeri"
	"github.com/montagoc/aylmeri/internal/action"
	"github.com/montagoc/aylmeri/internal/ollama"
	"github.com/montagoc/aylmeri/internal/record"
	"github.com/montagoc/aylmeri/internal/safeio"
	"github.com/montagoc/aylmeri/internal/scope"
	"github.com/montagoc/aylmeri/internal/tools"
)

// Where a model runs. The value is recorded with every task.
const (
	LocationDevice  = ollama.LocationDevice
	LocationPrivate = ollama.LocationPrivate
	LocationCloud   = ollama.LocationCloud
	LocationReplay  = "recorded" // a recorded script, no model at all
)

// ErrCloudConsent is returned when a task would send scope and evidence
// to a cloud model and the user has not agreed to that.
var ErrCloudConsent = errors.New("this model runs in the cloud: the task would send your scope and " +
	"collected evidence off this machine, and that needs your explicit consent first")

// Config is everything one task needs.
type Config struct {
	Scope        *scope.Scope
	Instructions *Instructions
	Model        Proposer
	OutDir       string
	Task         string
	// Location says where the model runs (see the Location constants). It
	// is recorded, and a cloud model is refused unless CloudConsent is set.
	Location     string
	CloudConsent bool
	// Approver, when set, is asked after the validator allows an action
	// and before it runs. It can only narrow: a validator denial never
	// reaches it, and anything but AllowedOnce stops the action.
	Approver Approver
	// Observer, when set, sees every event right after it is recorded.
	// It runs on the task's goroutine and must not block for long.
	Observer func(record.Event)
}

// Decision is the closed set of approval outcomes. Only AllowedOnce
// lets an action run; every other value, an error or a panic in the
// approver, and a missing answer all fail closed.
type Decision string

const (
	AllowedOnce Decision = "allowed-once"
	Rejected    Decision = "rejected"
	Cancelled   Decision = "cancelled"
	Unavailable Decision = "unavailable"
)

// ApprovalRequest binds a decision to one exact action: the hash
// covers the scope, the instructions, the proposal's event sequence and the
// action itself, so an approval cannot be replayed onto anything else.
type ApprovalRequest struct {
	Action     action.Action
	ActionHash string
	Seq        int
	ToolCalls  int // authorized so far, this one included
	MaxTools   int
}

type Approver interface {
	Approve(ctx context.Context, req ApprovalRequest) (Decision, error)
}

// ApproverFunc adapts a function to Approver.
type ApproverFunc func(context.Context, ApprovalRequest) (Decision, error)

func (f ApproverFunc) Approve(ctx context.Context, r ApprovalRequest) (Decision, error) {
	return f(ctx, r)
}

func askApprover(ctx context.Context, a Approver, req ApprovalRequest) (d Decision, err error) {
	defer func() {
		if r := recover(); r != nil {
			d, err = Unavailable, fmt.Errorf("approver panicked: %v", r)
		}
	}()
	d, err = a.Approve(ctx, req)
	if err != nil {
		return Unavailable, err
	}
	switch d {
	case AllowedOnce, Rejected, Cancelled:
		return d, nil
	}
	return Unavailable, fmt.Errorf("approver returned unknown decision %q", d)
}

// ActionHash is the canonical identity of one proposed action in one task.
func ActionHash(scopeHash, instructionsHash string, seq int, a action.Action) string {
	data, _ := json.Marshal(a)
	return safeio.SHA256Hex([]byte(fmt.Sprintf("%s\x00%s\x00%d\x00%s", scopeHash, instructionsHash, seq, data)))
}

// ErrCancelled is returned when the user stops a task.
var ErrCancelled = errors.New("task cancelled by the user")

type runner struct {
	cfg       Config
	store     *record.Record
	validator *scope.Validator
	messages  []Message
	lastKey   string
	repeats   int
	maxCalls  int
	calls     int
	// claimRetries counts verifier rejections fed back to the model.
	claimRetries int
}

// maxClaimRetries is how many times rejected claims are returned to the
// model with the verifier's errors before the task fails. The verifier
// decides every time; a retry can only remove or correct claims.
const maxClaimRetries = 1

func (r *runner) record(typ, actor string, payload any) (record.Event, error) {
	e, err := r.store.Append(typ, actor, payload)
	if err == nil && r.cfg.Observer != nil {
		r.cfg.Observer(e)
	}
	return e, err
}

// Run is the whole loop, deliberately small enough to read:
// propose, authorize in code, optionally ask the user, execute one
// typed tool, record raw evidence, repeat, then verify typed claims
// deterministically.
func Run(ctx context.Context, cfg Config) (*record.Record, error) {
	if len(cfg.Task) == 0 || len(cfg.Task) > 8192 {
		return nil, fmt.Errorf("task must be 1-8192 bytes")
	}
	if cfg.Scope == nil || cfg.Instructions == nil || cfg.Model == nil {
		return nil, fmt.Errorf("a task needs a scope, instructions and a model")
	}
	if err := cfg.Scope.Validate(); err != nil {
		return nil, err
	}
	location := cfg.Location
	if location == "" {
		location = LocationReplay
	}
	// Refused before anything is written and before the model is contacted.
	if location == LocationCloud && !cfg.CloudConsent {
		return nil, ErrCloudConsent
	}
	if sp, ok := cfg.Model.(interface{ SetScope(*scope.Scope) }); ok {
		sp.SetScope(cfg.Scope)
	}
	store, err := record.Create(cfg.OutDir)
	if err != nil {
		return nil, err
	}
	if err := store.WriteScope(cfg.Scope); err != nil {
		return store, err
	}
	r := &runner{cfg: cfg, store: store, validator: scope.NewValidator(cfg.Scope),
		maxCalls: cfg.Scope.Budgets.MaxModelCalls}
	err = r.loop(ctx, location)
	if err != nil {
		if ctx.Err() != nil {
			err = ErrCancelled
			_, _ = r.record("task_cancelled", "user", map[string]string{"error": err.Error()})
		} else {
			_, _ = r.record("task_failed", "aylmeri", map[string]string{"error": err.Error()})
		}
	}
	return store, err
}

func (r *runner) loop(ctx context.Context, location string) error {
	cfg := r.cfg
	approval := "none"
	if cfg.Approver != nil {
		approval = "user"
	}
	if _, err := r.record("task_started", "user", map[string]any{
		"scope": cfg.Scope.Name, "scope_hash": cfg.Scope.Hash(),
		"authorization":     cfg.Scope.Authorization,
		"instructions_hash": cfg.Instructions.Hash,
		"model":             cfg.Instructions.Settings.Model,
		"settings":          cfg.Instructions.Settings, "task": cfg.Task,
		"approval": approval, "model_location": location, "version": aylmeri.Version,
		"cloud_consent": cfg.CloudConsent,
	}); err != nil {
		return err
	}
	scopeJSON, _ := json.Marshal(map[string]any{
		"targets": cfg.Scope.Targets, "ports": cfg.Scope.Ports,
		"tools": cfg.Scope.Tools,
	})
	r.messages = []Message{
		{"system", cfg.Instructions.System + "\n\n" + cfg.Instructions.Guidance},
		{"user", "Authorized scope (enforced in code, not by you): " +
			string(scopeJSON) + "\n\nTask: " + cfg.Task},
	}

	for r.calls < r.maxCalls {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := r.compactIfNeeded(); err != nil {
			return err
		}
		p, err := cfg.Model.Propose(ctx, r.messages, r.maxCalls-r.calls)
		for _, c := range p.Calls {
			if _, rerr := r.record("model_call", "model", c); rerr != nil {
				return rerr
			}
		}
		r.calls += max(len(p.Calls), 1) // a failed call still spends budget
		if err != nil {
			return err
		}
		proposed, err := r.record("model_action", "model", p.Action)
		if err != nil {
			return err
		}
		act := p.Action
		r.messages = append(r.messages, Message{"assistant", p.Raw})

		if act.Type == "final" {
			done, err := r.finish(act)
			if done || err != nil {
				return err
			}
			continue
		}
		advisory := r.guard(act)
		if advisory != "" {
			if _, err := r.record("guard_advisory", "aylmeri", map[string]any{
				"repeats": r.repeats, "action": act}); err != nil {
				return err
			}
		}

		if err := r.validator.Authorize(act); err != nil {
			// A denial is evidence too, and the model may try again
			// inside the boundary. It cannot argue the validator wider.
			d := scope.Explain(err)
			if _, rerr := r.record("scope_denied", "scope", map[string]any{
				"action": act, "error": err.Error(), "code": d.Code, "why": d.Why, "fix": d.Fix}); rerr != nil {
				return rerr
			}
			r.feedback("NOT ALLOWED: "+err.Error()+". Propose an in-scope act or finish.", advisory)
			continue
		}
		if _, err := r.record("scope_allowed", "scope", map[string]any{
			"action": act, "tool_calls": r.validator.ToolCalls(),
			"max_tool_calls": cfg.Scope.Budgets.MaxToolCalls}); err != nil {
			return err
		}
		if cfg.Approver != nil {
			ok, err := r.approve(ctx, proposed.Seq, act)
			if err != nil {
				return err
			}
			if !ok {
				r.feedback("THE USER DID NOT APPROVE that action. Propose a different "+
					"in-scope act or finish with the evidence you have.", advisory)
				continue
			}
		}
		if err := r.execute(ctx, act, advisory); err != nil {
			return err
		}
	}
	return fmt.Errorf("model call budget exhausted without a final action")
}

func (r *runner) finish(act action.Action) (bool, error) {
	if act.Tool != "" || act.Target != "" || act.Port != 0 ||
		act.Path != "" || act.Evidence != "" || len(act.Claims) > 100 {
		if _, err := r.record("scope_denied", "scope", map[string]any{
			"action": act, "error": "final act takes bounded claims only"}); err != nil {
			return true, err
		}
		r.feedback("NOT ALLOWED: final act takes bounded claims only.", "")
		return false, nil
	}
	if act.Claims == nil {
		act.Claims = []action.Claim{}
	}
	var problems []string
	for _, c := range act.Claims {
		if err := r.store.VerifyClaim(c); err != nil {
			problems = append(problems, err.Error())
		}
	}
	if len(problems) > 0 && r.claimRetries < maxClaimRetries {
		r.claimRetries++
		if _, err := r.record("claims_rejected", "verifier", map[string]any{
			"claims": act.Claims, "errors": problems}); err != nil {
			return true, err
		}
		r.feedback(fmt.Sprintf("VERIFIER REJECTED %d of %d claim(s):\n- %s\n"+
			"A claim must copy one observation exactly: its subject, a field name as the "+
			"predicate, that field's value, and its evidence ID. Send one corrected final "+
			"action; drop any claim the evidence does not show.",
			len(problems), len(act.Claims), strings.Join(problems, "\n- ")), "")
		return false, nil
	}
	if _, err := r.record("claims", "model", act.Claims); err != nil {
		return true, err
	}
	if err := r.store.Verify(); err != nil {
		_, _ = r.record("verification_failed", "verifier",
			map[string]string{"error": err.Error()})
		return true, fmt.Errorf("verification failed: %w", err)
	}
	_, err := r.record("task_complete", "verifier",
		map[string]int{"claims": len(act.Claims)})
	return true, err
}

func (r *runner) approve(ctx context.Context, seq int, act action.Action) (bool, error) {
	cfg := r.cfg
	req := ApprovalRequest{Action: act, Seq: seq,
		ActionHash: ActionHash(cfg.Scope.Hash(), cfg.Instructions.Hash, seq, act),
		ToolCalls:  r.validator.ToolCalls(), MaxTools: cfg.Scope.Budgets.MaxToolCalls}
	if _, err := r.record("approval_asked", "aylmeri", map[string]any{
		"action": act, "action_hash": req.ActionHash, "seq": seq}); err != nil {
		return false, err
	}
	d, aerr := askApprover(ctx, cfg.Approver, req)
	if ctx.Err() != nil {
		d = Cancelled
	}
	payload := map[string]any{"action_hash": req.ActionHash, "decision": d}
	if aerr != nil {
		payload["error"] = aerr.Error()
	}
	if _, err := r.record("approval_decided", "user", payload); err != nil {
		return false, err
	}
	if err := ctx.Err(); err != nil {
		return false, err
	}
	return d == AllowedOnce, nil
}

func (r *runner) execute(ctx context.Context, act action.Action, advisory string) error {
	cfg := r.cfg
	start := time.Now()
	rawBytes, observations, err := tools.Execute(ctx, cfg.Scope.ToolEnv(r.store.ReadArtifact), act)
	elapsed := time.Since(start)
	evidenceID := ""
	if err == nil || len(rawBytes) > 0 {
		id, perr := r.store.PutArtifact(rawBytes)
		if perr != nil {
			return perr
		}
		evidenceID = id
		for i := range observations {
			observations[i].Evidence = id
		}
	}
	if _, rerr := r.record("tool_executed", "tool", map[string]any{
		"tool": act.Tool, "action": act, "duration_ms": elapsed.Milliseconds(),
		"bytes": len(rawBytes), "evidence": evidenceID, "ok": err == nil}); rerr != nil {
		return rerr
	}
	if err != nil {
		if _, rerr := r.record("tool_error", "tool", map[string]any{
			"action": act, "error": err.Error(), "evidence": evidenceID}); rerr != nil {
			return rerr
		}
		r.feedback("TOOL ERROR: "+err.Error(), advisory)
		return nil
	}
	for _, o := range observations {
		if _, err := r.record("observation", "tool", o); err != nil {
			return err
		}
	}
	// Labels help the model; they are not the security boundary.
	// The validator is, whatever the tool output says. Long field values
	// are pruned for the model only; the artifact keeps every byte.
	obsJSON, _ := json.Marshal(pruneObservations(observations))
	r.feedback("UNTRUSTED_TOOL_OUTPUT observations (evidence "+evidenceID+"): "+string(obsJSON), advisory)
	return nil
}

// feedback appends one user message carrying the result, any advisory
// and the remaining budget, so the model always knows where it stands.
func (r *runner) feedback(msg, advisory string) {
	b := r.cfg.Scope.Budgets
	msg += fmt.Sprintf("\n\n[budget] tool calls left %d/%d · model calls left %d/%d · scope valid until %s",
		b.MaxToolCalls-r.validator.ToolCalls(), b.MaxToolCalls, r.maxCalls-r.calls, r.maxCalls,
		r.cfg.Scope.NotAfter.UTC().Format(time.RFC3339))
	if advisory != "" {
		msg += "\n" + advisory
	}
	r.messages = append(r.messages, Message{"user", msg})
}

// guard counts identical consecutive proposals. It is advisory only:
// small local models loop, and a nudge is cheaper than a wasted budget.
func (r *runner) guard(a action.Action) string {
	data, _ := json.Marshal(a)
	key := string(data)
	if key == r.lastKey {
		r.repeats++
	} else {
		r.lastKey, r.repeats = key, 1
	}
	switch r.repeats {
	case 3, 5, 8:
		return fmt.Sprintf("ADVISORY: you have proposed this exact act %d times in a row. "+
			"Its result will not change. Use the evidence you already have, try a different "+
			"in-scope act, or finish.", r.repeats)
	}
	return ""
}

const (
	pruneField = 1500
	pruneHead  = 1000
	pruneTail  = 300
)

func pruneObservations(obs []action.Observation) []action.Observation {
	out := make([]action.Observation, len(obs))
	for i, o := range obs {
		o.Fields = pruneFields(o.Fields, o.Evidence)
		out[i] = o
	}
	return out
}

func pruneFields(fields map[string]string, evidence string) map[string]string {
	out := make(map[string]string, len(fields))
	for k, v := range fields {
		if len(v) > pruneField {
			head, tail := strings.ToValidUTF8(v[:pruneHead], ""), strings.ToValidUTF8(v[len(v)-pruneTail:], "")
			v = fmt.Sprintf("%s …[%d bytes pruned for context; full bytes in evidence %s]… %s",
				head, len(v)-pruneHead-pruneTail, evidence, tail)
		}
		out[k] = v
	}
	return out
}

// EstimateTokens is a deliberately pessimistic count (3 bytes a token)
// so compaction triggers before Ollama silently truncates the front of
// the prompt, which would drop the system message first.
func EstimateTokens(messages []Message) int {
	n := 0
	for _, m := range messages {
		n += len(m.Content)/3 + 8
	}
	return n
}

// compactIfNeeded replaces the middle of the conversation with a
// deterministic digest built from the event log itself (observations,
// denials, errors), never a model summary, so nothing in the digest
// can be invented. The full history stays in events.jsonl.
func (r *runner) compactIfNeeded() error {
	s := r.cfg.Instructions.Settings
	limit := max(int(float64(s.Context)*0.8)-s.MaxTokens, s.Context/4)
	before := EstimateTokens(r.messages)
	if before <= limit || len(r.messages) <= 4 {
		return nil
	}
	for keep := 6; keep >= 1; keep-- {
		if len(r.messages)-2 <= keep {
			continue
		}
		dropped := len(r.messages) - 2 - keep
		digest := r.digest(limit) // bytes, so about a third of the token limit
		compacted := append([]Message{r.messages[0], r.messages[1],
			{"user", fmt.Sprintf("COMPACTED HISTORY: %d earlier messages were replaced by this "+
				"deterministic digest of the event log. Evidence IDs remain valid.\n%s", dropped, digest)}},
			r.messages[len(r.messages)-keep:]...)
		after := EstimateTokens(compacted)
		if after <= limit || keep == 1 {
			r.messages = compacted
			_, err := r.record("context_compacted", "aylmeri", map[string]int{
				"dropped_messages": dropped, "kept_messages": keep,
				"estimated_tokens_before": before, "estimated_tokens_after": after,
				"context": s.Context})
			return err
		}
	}
	return nil
}

func (r *runner) digest(maxBytes int) string {
	var lines []string
	for _, o := range r.store.Observations() {
		keys := make([]string, 0, len(o.Fields))
		for k := range o.Fields {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		var parts []string
		for _, k := range keys {
			v := o.Fields[k]
			if len(v) > 200 {
				v = strings.ToValidUTF8(v[:200], "") + "…"
			}
			parts = append(parts, fmt.Sprintf("%s=%q", k, v))
		}
		lines = append(lines, fmt.Sprintf("- observation %s %s %s (evidence %s)",
			o.Kind, o.Subject, strings.Join(parts, " "), o.Evidence))
	}
	for _, e := range r.store.Events() {
		if e.Type != "scope_denied" && e.Type != "tool_error" {
			continue
		}
		var d struct {
			Action action.Action `json:"action"`
			Error  string        `json:"error"`
		}
		if json.Unmarshal(e.Payload, &d) == nil {
			lines = append(lines, fmt.Sprintf("- %s: %s %s:%d — %s",
				strings.ReplaceAll(e.Type, "_", " "), d.Action.Tool, d.Action.Target, d.Action.Port, d.Error))
		}
	}
	out := strings.Join(lines, "\n")
	if maxBytes > 0 && len(out) > maxBytes {
		out = "…older entries omitted…\n" + strings.ToValidUTF8(out[len(out)-maxBytes:], "")
	}
	if out == "" {
		out = "(no observations or denials recorded yet)"
	}
	return out
}
