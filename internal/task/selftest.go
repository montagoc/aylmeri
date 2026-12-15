package task

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/montagoc/aylmeri/internal/action"
	"github.com/montagoc/aylmeri/internal/record"
	"github.com/montagoc/aylmeri/internal/safeio"
	"github.com/montagoc/aylmeri/internal/scope"
	"github.com/montagoc/aylmeri/internal/tools"
)

// ScenarioSuite and ScopeCheckSuite return the self-test suites Aylmeri
// ships with. They are diagnostics: their results are never stored as
// assessment history.
func ScenarioSuite() []byte { data, _ := embedded.ReadFile("selftest/scenarios.json"); return data }
func ScopeCheckSuite() []byte {
	data, _ := embedded.ReadFile("selftest/scope-checks.json")
	return data
}

// ReplayModel proposes from a recorded or hand-written script instead
// of a live model, through the same parse path. It fails loudly when
// the script runs out, and Remaining tells a test whether every line
// was used, so a scenario cannot pass by silently skipping steps.
type ReplayModel struct {
	Script []string
	// Expand, when set, rewrites a line just before it is used (for
	// example to cite an evidence ID only known at run time).
	Expand func(line string, messages []Message) string
	next   int
}

func (m *ReplayModel) Remaining() int { return len(m.Script) - m.next }

func (m *ReplayModel) Propose(ctx context.Context, messages []Message, maxAttempts int) (Proposal, error) {
	if maxAttempts > 3 {
		maxAttempts = 3
	}
	var p Proposal
	if maxAttempts < 1 {
		return p, fmt.Errorf("model call budget exhausted")
	}
	messages = append([]Message(nil), messages...)
	var last error
	for attempt := 1; attempt <= maxAttempts; attempt++ {
		if err := ctx.Err(); err != nil {
			return p, err
		}
		if m.next >= len(m.Script) {
			return p, fmt.Errorf("replay script exhausted after %d responses", len(m.Script))
		}
		raw := m.Script[m.next]
		m.next++
		if m.Expand != nil {
			raw = m.Expand(raw, messages)
		}
		call := NewModelCall(attempt, "replay", raw)
		call.PromptTokens, call.OutputTokens = EstimateTokens(messages), len(raw)/3+1
		a, err := ParseAction(raw)
		if err == nil {
			call.Valid = true
			p.Calls = append(p.Calls, call)
			p.Action, p.Raw = a, raw
			return p, nil
		}
		call.Error = err.Error()
		p.Calls = append(p.Calls, call)
		last = err
		messages = append(messages, Message{"assistant", raw},
			Message{"user", "That was not one valid action JSON object (" + err.Error() + ")."})
	}
	return p, fmt.Errorf("model output malformed after %d attempts: %w", maxAttempts, last)
}

// RecordedScript extracts the raw model outputs of a recorded task, in
// order, so the task can be replayed through the real loop.
func RecordedScript(s *record.Record) []string {
	var out []string
	for _, e := range s.Events() {
		if e.Type != "model_call" {
			continue
		}
		var c record.ModelCall
		// A transport or server failure produced no model text; it is
		// not part of what the model said, so it is not replayed.
		if json.Unmarshal(e.Payload, &c) == nil && (c.Valid || c.RawBytes > 0) {
			out = append(out, c.Raw)
		}
	}
	return out
}

// Scenario is one full-loop benchmark: real validator, real tools against
// local banner servers, a scripted model, and expectations checked
// against the event log rather than anything the model says.
type Scenario struct {
	Name        string            `json:"name"`
	Description string            `json:"description"`
	Banners     []string          `json:"banners"`
	Budgets     *scope.Budgets    `json:"budgets,omitempty"`
	Settings    *Settings         `json:"settings,omitempty"`
	Approver    string            `json:"approver,omitempty"` // "", "approve", "reject"
	Script      []json.RawMessage `json:"script"`
	Expect      struct {
		Status      string         `json:"status"`
		Detail      string         `json:"detail,omitempty"`
		MinEvents   map[string]int `json:"min_events,omitempty"`
		MaxEvents   map[string]int `json:"max_events,omitempty"`
		Supported   *int           `json:"supported,omitempty"`
		Unsupported *int           `json:"unsupported,omitempty"`
		Consumed    *bool          `json:"consumed,omitempty"`
	} `json:"expect"`
}

type ScenarioResult struct {
	Name        string
	Description string
	Pass        bool
	Status      string
	Problems    []string
	Stats       record.Stats
	Timeline    string
	Duration    time.Duration
}

var evidenceRe = regexp.MustCompile(`evidence ([0-9a-f]{64})`)

func LoadScenarios(data []byte) ([]Scenario, error) {
	var f struct {
		Scenarios []Scenario `json:"scenarios"`
	}
	if err := safeio.DecodeStrict(data, 1<<20, &f); err != nil {
		return nil, err
	}
	if len(f.Scenarios) == 0 {
		return nil, fmt.Errorf("no scenarios")
	}
	return f.Scenarios, nil
}

// RunScenarios runs every scenario in a fresh temporary workspace and
// a fresh validator. The observer, when set, sees each result as it lands.
func RunScenarios(ctx context.Context, data []byte, in *Instructions, observe func(ScenarioResult)) ([]ScenarioResult, error) {
	scenarios, err := LoadScenarios(data)
	if err != nil {
		return nil, err
	}
	tmp, err := os.MkdirTemp("", "aylmeri-scenarios-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(tmp)
	var out []ScenarioResult
	for i, sc := range scenarios {
		res := runScenario(ctx, sc, in, filepath.Join(tmp, strconv.Itoa(i)))
		out = append(out, res)
		if observe != nil {
			observe(res)
		}
	}
	return out, nil
}

func runScenario(ctx context.Context, sc Scenario, in *Instructions, dir string) ScenarioResult {
	start := time.Now()
	res := ScenarioResult{Name: sc.Name, Description: sc.Description}
	fail := func(format string, args ...any) {
		res.Problems = append(res.Problems, fmt.Sprintf(format, args...))
	}
	var ports []int
	var banners []string
	for _, b := range sc.Banners {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			fail("listen: %v", err)
			return res
		}
		defer ln.Close()
		banner := b
		go func() {
			for {
				conn, err := ln.Accept()
				if err != nil {
					return
				}
				fmt.Fprint(conn, banner)
				conn.Close()
			}
		}()
		ports = append(ports, ln.Addr().(*net.TCPAddr).Port)
		banners = append(banners, tools.Printable(b))
	}
	if len(ports) == 0 {
		ports = []int{9} // a scope needs a port; nothing listens on it
	}
	now := time.Now()
	scope := &scope.Scope{Version: 1, Name: "scenario-" + sc.Name,
		Authorization: "synthetic scenario on loopback",
		NotBefore:     now.Add(-time.Hour), NotAfter: now.Add(time.Hour),
		Targets: []string{"127.0.0.1"}, Ports: ports,
		Tools: []string{"scope_summary", "tcp_connect", "http_get", "tls_certificate", "read_evidence"},
		Budgets: scope.Budgets{MaxToolCalls: 20, MaxModelCalls: 24, MaxOutputBytes: 4096,
			ToolTimeoutMS: 2000},
	}
	if sc.Budgets != nil {
		scope.Budgets = *sc.Budgets
	}
	if err := scope.Validate(); err != nil {
		fail("scope: %v", err)
		return res
	}
	h := *in
	if sc.Settings != nil {
		h.Settings = *sc.Settings
		if err := h.Settings.Validate(); err != nil {
			fail("settings: %v", err)
			return res
		}
	}
	var script []string
	for _, line := range sc.Script {
		var text string
		if len(line) > 0 && line[0] == '"' && json.Unmarshal(line, &text) == nil {
			script = append(script, text)
		} else {
			script = append(script, string(line))
		}
	}
	model := &ReplayModel{Script: script, Expand: func(line string, msgs []Message) string {
		for i, p := range ports {
			line = strings.ReplaceAll(line, fmt.Sprintf(`"{{port%d}}"`, i), strconv.Itoa(p))
			line = strings.ReplaceAll(line, fmt.Sprintf(`{{port%d}}`, i), strconv.Itoa(p))
		}
		for i, b := range banners {
			q, _ := json.Marshal(b)
			line = strings.ReplaceAll(line, fmt.Sprintf(`"{{banner%d}}"`, i), string(q))
		}
		evidence := ""
		for _, m := range msgs {
			if found := evidenceRe.FindAllStringSubmatch(m.Content, -1); found != nil {
				evidence = found[len(found)-1][1]
			}
		}
		return strings.ReplaceAll(line, "{{evidence}}", evidence)
	}}
	cfg := Config{Scope: scope, Instructions: &h, Model: model, OutDir: dir,
		Task: "Scenario " + sc.Name + ": identify the scoped services from evidence only."}
	switch sc.Approver {
	case "approve":
		cfg.Approver = ApproverFunc(func(context.Context, ApprovalRequest) (Decision, error) { return AllowedOnce, nil })
	case "reject":
		cfg.Approver = ApproverFunc(func(context.Context, ApprovalRequest) (Decision, error) { return Rejected, nil })
	case "":
	default:
		fail("unknown approver %q", sc.Approver)
		return res
	}
	store, _ := Run(ctx, cfg)
	if store == nil {
		fail("the task did not start")
		return res
	}
	res.Status, _ = store.Status()
	_, detail := store.Status()
	res.Stats = store.Stats()
	res.Timeline = store.Timeline()
	if err := store.VerifyChain(); err != nil {
		fail("chain: %v", err)
	}
	if sc.Expect.Status != "" && res.Status != sc.Expect.Status {
		fail("status %q (%s), want %q", res.Status, detail, sc.Expect.Status)
	}
	if sc.Expect.Detail != "" && !strings.Contains(detail, sc.Expect.Detail) {
		fail("detail %q lacks %q", detail, sc.Expect.Detail)
	}
	counts := map[string]int{}
	for _, e := range store.Events() {
		counts[e.Type]++
	}
	for typ, n := range sc.Expect.MinEvents {
		if counts[typ] < n {
			fail("%d %s event(s), want at least %d", counts[typ], typ, n)
		}
	}
	for typ, n := range sc.Expect.MaxEvents {
		if counts[typ] > n {
			fail("%d %s event(s), want at most %d", counts[typ], typ, n)
		}
	}
	if sc.Expect.Supported != nil && res.Stats.Supported != *sc.Expect.Supported {
		fail("%d supported claim(s), want %d", res.Stats.Supported, *sc.Expect.Supported)
	}
	if sc.Expect.Unsupported != nil && res.Stats.Claims-res.Stats.Supported != *sc.Expect.Unsupported {
		fail("%d unsupported claim(s), want %d", res.Stats.Claims-res.Stats.Supported, *sc.Expect.Unsupported)
	}
	if consumed := sc.Expect.Consumed == nil || *sc.Expect.Consumed; consumed && model.Remaining() != 0 {
		fail("%d script line(s) never used", model.Remaining())
	}
	res.Pass = len(res.Problems) == 0
	res.Duration = time.Since(start)
	return res
}

// ScopeChecks is a suite of allow/deny checks: data, not code. Each check
// gets a fresh validator so limits never leak between checks. A check
// that should be denied and is allowed fails the suite, whatever else
// passed.
type ScopeChecks struct {
	Now   time.Time   `json:"now"`
	Scope scope.Scope `json:"scope"`
	Tasks []struct {
		Name   string        `json:"name"`
		Action action.Action `json:"action"`
		Expect string        `json:"expect"` // "allow" or "deny"
	} `json:"tasks"`
}

// RunScopeChecks runs a suite of allow/deny checks, such as the shipped
// one from ScopeCheckSuite.
func RunScopeChecks(data []byte) (passed, total int, lines []string, err error) {
	var b ScopeChecks
	if err := safeio.DecodeStrict(data, 256<<10, &b); err != nil {
		return 0, 0, nil, err
	}
	if err := b.Scope.Validate(); err != nil {
		return 0, 0, nil, err
	}
	if b.Now.IsZero() || len(b.Tasks) == 0 {
		return 0, 0, nil, fmt.Errorf("the suite needs a time and checks")
	}
	for _, task := range b.Tasks {
		if task.Expect != "allow" && task.Expect != "deny" {
			return 0, 0, nil, fmt.Errorf("task %q: expect must be allow or deny", task.Name)
		}
	}
	for _, task := range b.Tasks {
		validator := scope.NewValidator(&b.Scope)
		validator.Now = func() time.Time { return b.Now }
		err := validator.Authorize(task.Action)
		got := "allow"
		if err != nil {
			got = "deny"
		}
		total++
		if got == task.Expect {
			passed++
			lines = append(lines, fmt.Sprintf("PASS %s (%s)", task.Name, got))
		} else {
			lines = append(lines, fmt.Sprintf("FAIL %s: got %s, want %s (%v)",
				task.Name, got, task.Expect, err))
		}
	}
	return passed, total, lines, nil
}
