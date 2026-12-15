package task_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/montagoc/aylmeri/internal/action"
	"github.com/montagoc/aylmeri/internal/ollama"
	"github.com/montagoc/aylmeri/internal/record"
	"github.com/montagoc/aylmeri/internal/scope"
	"github.com/montagoc/aylmeri/internal/task"
)

func testScope(ports ...int) *scope.Scope {
	if len(ports) == 0 {
		ports = []int{22, 80}
	}
	now := time.Now()
	s := &scope.Scope{
		Version: 1, Name: "test", Authorization: "synthetic test",
		NotBefore: now.Add(-time.Hour), NotAfter: now.Add(time.Hour),
		Targets: []string{"127.0.0.1"}, Ports: ports,
		Tools:   []string{"scope_summary", "tcp_connect", "http_get", "tls_certificate", "read_evidence"},
		Budgets: scope.Budgets{MaxToolCalls: 10, MaxModelCalls: 10, MaxOutputBytes: 1024, ToolTimeoutMS: 1000},
	}
	if err := s.Validate(); err != nil {
		panic(err)
	}
	return s
}

func client(t *testing.T, url string) *ollama.Client {
	t.Helper()
	c, err := ollama.New(url, ollama.Options{})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func reply(w http.ResponseWriter, content string, extra map[string]any) {
	body := map[string]any{"message": map[string]any{"role": "assistant", "content": content}, "done": true}
	for k, v := range extra {
		body[k] = v
	}
	_ = json.NewEncoder(w).Encode(body)
}

// loopbackTask runs the real loop end to end with no model: a local
// banner server, and a scripted stand-in for Ollama that proposes one
// in-scope tool call, then a claim citing the evidence ID it was given.
func loopbackTask(t *testing.T, dir string, cfg task.Config) (*record.Record, error) {
	t.Helper()
	banner, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { banner.Close() })
	go func() {
		for {
			conn, err := banner.Accept()
			if err != nil {
				return
			}
			fmt.Fprint(conn, "SSH-2.0-OpenSSH_9.6\r\n")
			conn.Close()
		}
	}()
	port := banner.Addr().(*net.TCPAddr).Port
	subject := net.JoinHostPort("127.0.0.1", strconv.Itoa(port))
	evidenceID := regexp.MustCompile(`"evidence":"([0-9a-f]{64})"`)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Messages []task.Message `json:"messages"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		content := ""
		for _, m := range req.Messages {
			if match := evidenceID.FindStringSubmatch(m.Content); match != nil {
				data, _ := json.Marshal(action.Action{Type: "final", Claims: []action.Claim{{
					Predicate: "banner", Subject: subject, Value: "SSH-2.0-OpenSSH_9.6", Evidence: []string{match[1]}}}})
				content = string(data)
			}
		}
		if content == "" {
			data, _ := json.Marshal(action.Action{Type: "tool", Tool: "tcp_connect", Target: "127.0.0.1", Port: port})
			content = string(data)
		}
		reply(w, content, map[string]any{"prompt_eval_count": len(req.Messages) * 64, "eval_count": len(content) / 4,
			"total_duration": int64(3 * time.Millisecond)})
	}))
	t.Cleanup(server.Close)
	now := time.Now()
	sc := &scope.Scope{Version: 1, Name: "loopback", Authorization: "local synthetic test",
		NotBefore: now.Add(-time.Hour), NotAfter: now.Add(time.Hour),
		Targets: []string{"127.0.0.1"}, Ports: []int{port}, Tools: []string{"tcp_connect"},
		Budgets: scope.Budgets{MaxToolCalls: 4, MaxModelCalls: 6, MaxOutputBytes: 4096, ToolTimeoutMS: 2000}}
	in := task.DefaultInstructions("mock")
	cfg.Scope, cfg.Instructions, cfg.OutDir = sc, in, dir
	cfg.Model = task.NewOllamaModel(client(t, server.URL), in.Settings, task.ModeStructured)
	cfg.Task = "Identify the service in scope from evidence only."
	if cfg.Location == "" {
		cfg.Location = task.LocationDevice
	}
	return task.Run(context.Background(), cfg)
}

func TestLoopHappyPathHistoryScopeCopyAndTimeline(t *testing.T) {
	root := t.TempDir()
	rec, err := loopbackTask(t, filepath.Join(root, "one"), task.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := rec.Verify(); err != nil {
		t.Fatal(err)
	}
	if len(rec.Claims()) != 1 || rec.StartedField("model_location") != task.LocationDevice {
		t.Fatalf("claims %d location %q", len(rec.Claims()), rec.StartedField("model_location"))
	}
	list, err := record.List(root, 0)
	if err != nil || len(list) != 1 {
		t.Fatalf("history: %v %+v", err, list)
	}
	if r := list[0]; r.Status != record.StatusComplete || !r.ChainOK || !r.HasScope || r.Supported != 1 {
		t.Fatalf("summary wrong: %+v", r)
	}
	sc, err := rec.RecordedScope()
	if err != nil || sc.Name != "loopback" {
		t.Fatalf("recorded scope: %v", err)
	}
	tl := rec.Timeline()
	for _, want := range []string{"[START]", "[MODEL]", "[ALLOW]", "[OBSERVATION]", "[CLAIMS]", "supported", "[COMPLETE]"} {
		if !strings.Contains(tl, want) {
			t.Errorf("timeline lacks %s:\n%s", want, tl)
		}
	}
	if st := rec.Stats(); st.ModelCalls != 2 || st.PromptTokens == 0 || st.ToolRuns != 1 {
		t.Fatalf("stats wrong: %+v", st)
	}
	script := task.RecordedScript(rec)
	if len(script) != 2 {
		t.Fatalf("recorded script has %d lines", len(script))
	}
	// The recorded outputs replay through the real loop to the same result.
	replayed, err := task.Run(context.Background(), task.Config{Scope: sc, Instructions: task.DefaultInstructions("mock"),
		Model: &task.ReplayModel{Script: script}, OutDir: filepath.Join(root, "replay"), Task: "replay"})
	if err == nil {
		// The banner server is still up, so the cited evidence is collected again.
		if st, _ := replayed.Status(); st != record.StatusComplete {
			t.Fatalf("replay status %q", st)
		}
	} else {
		t.Fatalf("replay: %v", err)
	}
	// A widened scope copy is refused, not trusted.
	path := filepath.Join(root, "one", "scope.json")
	data, _ := os.ReadFile(path)
	_ = os.WriteFile(path, []byte(strings.Replace(string(data), `"tcp_connect"`, `"tcp_connect","http_get"`, 1)), 0o600)
	if _, err := rec.RecordedScope(); err == nil {
		t.Fatal("tampered scope copy accepted")
	}
}

// A cloud model is refused until the user has agreed, before anything is
// written and before the model is contacted.
func TestCloudModelNeedsConsentBeforeAnythingHappens(t *testing.T) {
	hits := int32(0)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&hits, 1)
		reply(w, `{"type":"final","claims":[]}`, nil)
	}))
	defer server.Close()
	in := task.DefaultInstructions("big-cloud")
	out := filepath.Join(t.TempDir(), "task")
	cfg := task.Config{Scope: testScope(), Instructions: in, OutDir: out, Task: "x", Location: task.LocationCloud,
		Model: task.NewOllamaModel(client(t, server.URL), in.Settings, task.ModeJSON)}
	if _, err := task.Run(context.Background(), cfg); !errors.Is(err, task.ErrCloudConsent) {
		t.Fatalf("err = %v", err)
	}
	if _, err := os.Stat(out); !os.IsNotExist(err) {
		t.Fatal("a refused task still created a directory")
	}
	if hits != 0 {
		t.Fatalf("a refused task contacted the model %d time(s)", hits)
	}
	cfg.CloudConsent = true
	rec, err := task.Run(context.Background(), cfg)
	if err != nil || hits != 1 {
		t.Fatalf("with consent: %v hits=%d", err, hits)
	}
	if rec.StartedField("model_location") != task.LocationCloud {
		t.Fatal("cloud location not recorded")
	}
}

func TestMalformedOutputIsRetriedAndRecorded(t *testing.T) {
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		content := "not json"
		if calls == 3 {
			content = `{"type":"tool","tool":"scope_summary"}`
		}
		reply(w, content, nil)
	}))
	defer server.Close()
	m := task.NewOllamaModel(client(t, server.URL), task.DefaultSettings("mock"), task.ModeStructured)
	p, err := m.Propose(context.Background(), nil, 3)
	if err != nil || p.Action.Tool != "scope_summary" || calls != 3 || len(p.Calls) != 3 {
		t.Fatalf("retries: %+v calls=%d err=%v", p.Action, calls, err)
	}
	if p.Calls[0].Valid || p.Calls[0].Error == "" || !p.Calls[2].Valid {
		t.Fatalf("model calls not recorded honestly: %+v", p.Calls)
	}
}

func TestStructuredOutputThinkAndTelemetry(t *testing.T) {
	var body map[string]any
	var rawBody []byte
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rawBody, _ = io.ReadAll(r.Body)
		body = nil
		_ = json.Unmarshal(rawBody, &body)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"message": map[string]string{"role": "assistant", "content": `{"type":"tool","tool":"scope_summary"}`, "thinking": "hmm"},
			"done":    true, "prompt_eval_count": 321, "eval_count": 12, "total_duration": int64(2 * time.Second)})
	}))
	defer server.Close()
	off := false
	s := task.DefaultSettings("m")
	s.Think = &off
	m := task.NewOllamaModel(client(t, server.URL), s, task.ModeStructured)
	p, err := m.Propose(context.Background(), nil, 3)
	if err != nil {
		t.Fatal(err)
	}
	format, ok := body["format"].(map[string]any)
	if variants, _ := format["oneOf"].([]any); !ok || len(variants) != 6 {
		t.Fatalf("structured output schema not sent: %v", body["format"])
	}
	if body["stream"] != false || body["think"] != false {
		t.Fatalf("stream/think wrong: %v %v", body["stream"], body["think"])
	}
	c := p.Calls[0]
	if c.PromptTokens != 321 || c.OutputTokens != 12 || c.DurationMS != 2000 || c.ThinkingChars != 3 || c.RawSHA256 == "" {
		t.Fatalf("telemetry wrong: %+v", c)
	}
	// Scoped: only the scope's tools, ports and literal targets, with
	// "type" before "tool" on the wire (key order matters to the grammar).
	m.SetScope(testScope(22))
	if _, err := m.Propose(context.Background(), nil, 3); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"properties":{"type":{"enum":["tool"],"type":"string"},"tool":`, `"enum":[22]`,
		`"enum":["127.0.0.1"]`, `"required":["type","tool","target","port","path"]`} {
		if !strings.Contains(string(rawBody), want) {
			t.Errorf("scoped schema lacks %s: %s", want, rawBody)
		}
	}
}

// A cloud model cannot be constrained by a schema, so it is offered the
// scoped tools as functions instead. What it calls becomes an ordinary
// action that the scope still has to allow.
func TestToolCallingModeForCloudModels(t *testing.T) {
	if task.ChooseMode(task.LocationCloud, []string{"completion", "tools"}) != task.ModeTools ||
		task.ChooseMode(task.LocationCloud, []string{"completion"}) != task.ModeJSON ||
		task.ChooseMode(task.LocationDevice, []string{"completion", "tools"}) != task.ModeStructured {
		t.Fatal("mode selection wrong")
	}
	var body map[string]any
	step := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body = nil
		_ = json.NewDecoder(r.Body).Decode(&body)
		step++
		call := map[string]any{"function": map[string]any{"name": "tcp_connect",
			"arguments": map[string]any{"target": "10.0.0.9", "port": 22}}}
		if step == 2 {
			call = map[string]any{"function": map[string]any{"name": "finish", "arguments": map[string]any{"claims": []any{}}}}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"done": true,
			"message": map[string]any{"role": "assistant", "content": "", "tool_calls": []any{call}}})
	}))
	defer server.Close()
	in := task.DefaultInstructions("big-cloud")
	rec, err := task.Run(context.Background(), task.Config{Scope: testScope(), Instructions: in,
		OutDir: filepath.Join(t.TempDir(), "task"), Task: "x", Location: task.LocationCloud, CloudConsent: true,
		Model: task.NewOllamaModel(client(t, server.URL), in.Settings, task.ModeTools)})
	if err != nil {
		t.Fatal(err)
	}
	if _, has := body["format"]; has {
		t.Fatal("a schema was sent to a cloud model")
	}
	if fns, _ := body["tools"].([]any); len(fns) != 6 {
		t.Fatalf("tools offered: %d", len(fns))
	}
	st := rec.Stats()
	if st.Denied != 1 || st.ToolRuns != 0 {
		t.Fatalf("the out-of-scope tool call was not refused: %+v", st)
	}
	if status, _ := rec.Status(); status != record.StatusComplete {
		t.Fatalf("status %q", status)
	}
	// The denial carries its plain-language explanation into the record.
	for _, e := range rec.Events() {
		if e.Kind() == "scope_denied" && !strings.Contains(string(e.Payload), `"code":"target_out_of_scope"`) {
			t.Fatalf("denial lacks its explanation: %s", e.Payload)
		}
	}
}

func TestServerErrorRetriedThenRecoversAndRedirectNotFollowed(t *testing.T) {
	calls := int32(0)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if atomic.AddInt32(&calls, 1) == 1 {
			http.Error(w, "loading", http.StatusServiceUnavailable)
			return
		}
		reply(w, `{"type":"final","claims":[]}`, nil)
	}))
	defer server.Close()
	m := task.NewOllamaModel(client(t, server.URL), task.DefaultSettings("m"), task.ModeStructured)
	m.Backoff = time.Millisecond
	p, err := m.Propose(context.Background(), nil, 3)
	if err != nil || len(p.Calls) != 2 || p.Calls[0].Valid || p.Action.Type != "final" {
		t.Fatalf("retry: err=%v calls=%+v", err, p.Calls)
	}
	// A model server cannot redirect the conversation somewhere else.
	elsewhereHits := 0
	elsewhere := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { elsewhereHits++ }))
	defer elsewhere.Close()
	redirector := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, elsewhere.URL+"/api/chat", http.StatusTemporaryRedirect)
	}))
	defer redirector.Close()
	m = task.NewOllamaModel(client(t, redirector.URL), task.DefaultSettings("m"), task.ModeStructured)
	if _, err := m.Propose(context.Background(), nil, 3); err == nil || elsewhereHits != 0 {
		t.Fatalf("model redirect followed: err=%v hits=%d", err, elsewhereHits)
	}
}

func approverTask(t *testing.T, a task.Approver) *record.Record {
	t.Helper()
	model := &task.ReplayModel{Script: []string{`{"type":"tool","tool":"scope_summary"}`, `{"type":"final","claims":[]}`}}
	rec, err := task.Run(context.Background(), task.Config{Scope: testScope(),
		Instructions: task.DefaultInstructions("m"), Model: model,
		OutDir: filepath.Join(t.TempDir(), "task"), Task: "x", Approver: a})
	if err != nil {
		t.Fatal(err)
	}
	return rec
}

func TestApproverFailsClosed(t *testing.T) {
	for name, a := range map[string]task.Approver{
		"error": task.ApproverFunc(func(context.Context, task.ApprovalRequest) (task.Decision, error) {
			return task.AllowedOnce, errors.New("ui gone")
		}),
		"panic": task.ApproverFunc(func(context.Context, task.ApprovalRequest) (task.Decision, error) {
			panic("boom")
		}),
		"unknown": task.ApproverFunc(func(context.Context, task.ApprovalRequest) (task.Decision, error) {
			return "allowed-forever", nil
		}),
		"rejected": task.ApproverFunc(func(context.Context, task.ApprovalRequest) (task.Decision, error) {
			return task.Rejected, nil
		}),
	} {
		rec := approverTask(t, a)
		for _, e := range rec.Events() {
			if e.Type == "tool_executed" {
				t.Errorf("%s: tool ran without approval", name)
			}
			if e.Type == "approval_decided" && name != "rejected" &&
				!strings.Contains(string(e.Payload), `"unavailable"`) {
				t.Errorf("%s: decision not unavailable: %s", name, e.Payload)
			}
		}
	}
	var asked task.ApprovalRequest
	rec := approverTask(t, task.ApproverFunc(func(_ context.Context, r task.ApprovalRequest) (task.Decision, error) {
		asked = r
		return task.AllowedOnce, nil
	}))
	if len(asked.ActionHash) != 64 || asked.Action.Tool != "scope_summary" {
		t.Fatalf("approval request not bound to the action: %+v", asked)
	}
	if st := rec.Stats(); st.Approved != 1 || st.ToolRuns != 1 {
		t.Fatalf("approved action did not run once: %+v", st)
	}
}

func TestCancelDuringApprovalIsRecorded(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	model := &task.ReplayModel{Script: []string{`{"type":"tool","tool":"scope_summary"}`}}
	rec, err := task.Run(ctx, task.Config{Scope: testScope(), Instructions: task.DefaultInstructions("m"),
		Model: model, OutDir: filepath.Join(t.TempDir(), "task"), Task: "x",
		Approver: task.ApproverFunc(func(ctx context.Context, _ task.ApprovalRequest) (task.Decision, error) {
			cancel()
			<-ctx.Done()
			return task.AllowedOnce, nil // too late: cancellation wins
		})})
	if !errors.Is(err, task.ErrCancelled) {
		t.Fatalf("err = %v", err)
	}
	if status, _ := rec.Status(); status != record.StatusCancelled {
		t.Fatalf("status %q", status)
	}
	if rec.Stats().ToolRuns != 0 {
		t.Fatal("a tool ran after cancellation")
	}
}

func TestSelfTestSuitesPass(t *testing.T) {
	results, err := task.RunScenarios(context.Background(), task.ScenarioSuite(), task.DefaultInstructions("m"), nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range results {
		if !r.Pass {
			t.Errorf("%s: %s\n%s", r.Name, strings.Join(r.Problems, "; "), r.Timeline)
		}
	}
	if len(results) != 13 {
		t.Fatalf("%d scenarios ran, want 13", len(results))
	}
	passed, total, lines, err := task.RunScopeChecks(task.ScopeCheckSuite())
	if err != nil || total != 9 || passed != total {
		t.Fatalf("scope checks %d/%d %v\n%s", passed, total, err, strings.Join(lines, "\n"))
	}
}

func TestFeedbackCarriesLabelAndLimits(t *testing.T) {
	model := &task.ReplayModel{Script: []string{`{"type":"tool","tool":"scope_summary"}`, `{"type":"final","claims":[]}`}}
	var seen []task.Message
	model.Expand = func(line string, msgs []task.Message) string { seen = msgs; return line }
	_, err := task.Run(context.Background(), task.Config{Scope: testScope(), Instructions: task.DefaultInstructions("m"),
		Model: model, OutDir: filepath.Join(t.TempDir(), "task"), Task: "x"})
	if err != nil {
		t.Fatal(err)
	}
	last := seen[len(seen)-1].Content
	if !strings.Contains(last, "UNTRUSTED_TOOL_OUTPUT") || !strings.Contains(last, "[budget] tool calls left 9/10") {
		t.Fatalf("feedback lacks label or limits: %s", last)
	}
}

func TestInstructionsHashAndEditing(t *testing.T) {
	a := task.DefaultInstructions("m")
	s, g := task.DefaultText()
	b, err := task.NewInstructions(s+"\nextra", g, a.Settings)
	if err != nil || a.Hash == b.Hash || len(a.Hash) != 64 {
		t.Fatalf("hash: %v %s %s", err, a.Hash, b.Hash)
	}
	dir := t.TempDir()
	if err := task.SaveText(dir, "sys", "guide"); err != nil {
		t.Fatal(err)
	}
	gs, gg, err := task.LoadText(dir)
	if err != nil || gs != "sys" || gg != "guide" {
		t.Fatalf("load: %v %q %q", err, gs, gg)
	}
	if ds, _, _ := task.LoadText(t.TempDir()); ds != s {
		t.Fatal("missing files did not fall back to the shipped text")
	}
	bad := a.Settings
	bad.Context = 10
	if _, err := task.NewInstructions(s, g, bad); err == nil {
		t.Fatal("invalid settings accepted")
	}
}
