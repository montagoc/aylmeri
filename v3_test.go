package aylmeri_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/montagoc/aylmeri"
)

func tagsServer(t *testing.T, models []map[string]any, chat http.HandlerFunc) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("/api/tags", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"models": models})
	})
	if chat != nil {
		mux.HandleFunc("/api/chat", chat)
	}
	s := httptest.NewServer(mux)
	t.Cleanup(s.Close)
	return s
}

func defaultHarness(t *testing.T) *aylmeri.Harness {
	t.Helper()
	h, err := aylmeri.LoadHarness("harness")
	if err != nil {
		t.Fatal(err)
	}
	return h
}

func TestCloudModelRefusedBeforeAnythingIsWritten(t *testing.T) {
	chatHits := int32(0)
	server := tagsServer(t, []map[string]any{
		{"name": "big:cloud-tag-cloud", "remote_model": "big", "remote_host": "https://ollama.com"},
		{"name": "sneaky:latest", "remote_host": "https://example.invalid"},
		{"name": "qwen-local:latest", "size": 1000},
	}, func(w http.ResponseWriter, r *http.Request) { atomic.AddInt32(&chatHits, 1) })
	for _, name := range []string{"big:cloud-tag-cloud", "sneaky", "missing-model"} {
		o, err := aylmeri.NewOllama(server.URL, aylmeri.Settings{Model: name})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := o.CheckLocal(context.Background()); err == nil {
			t.Errorf("model %q accepted as local", name)
		}
		out := filepath.Join(t.TempDir(), "run")
		_, err = aylmeri.Run(context.Background(), aylmeri.RunConfig{Scope: testScope(),
			Harness: defaultHarness(t), Model: o, OutDir: out, Task: "x"})
		if err == nil {
			t.Errorf("run with %q started", name)
		}
		if _, serr := os.Stat(out); !os.IsNotExist(serr) {
			t.Errorf("refused run for %q still created a run directory", name)
		}
	}
	if chatHits != 0 {
		t.Fatalf("a refused model was sent %d chat request(s)", chatHits)
	}
	o, _ := aylmeri.NewOllama(server.URL, aylmeri.Settings{Model: "qwen-local"})
	if info, err := o.CheckLocal(context.Background()); err != nil || info.Name != "qwen-local:latest" {
		t.Fatalf("local model refused: %v %+v", err, info)
	}
}

func TestStructuredOutputThinkAndTelemetry(t *testing.T) {
	var body map[string]any
	var rawBody []byte
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rawBody, _ = io.ReadAll(r.Body)
		_ = json.Unmarshal(rawBody, &body)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"message":           map[string]string{"role": "assistant", "content": `{"type":"tool","tool":"lab_inventory"}`, "thinking": "hmm"},
			"prompt_eval_count": 321, "eval_count": 12, "total_duration": int64(2 * time.Second)})
	}))
	defer server.Close()
	off := false
	o, _ := aylmeri.NewOllama(server.URL, aylmeri.Settings{Model: "m", Think: &off})
	p, err := o.Propose(context.Background(), nil, 3)
	if err != nil {
		t.Fatal(err)
	}
	format, ok := body["format"].(map[string]any)
	if variants, _ := format["oneOf"].([]any); !ok || len(variants) != 6 {
		t.Fatalf("structured output schema not sent: %v", body["format"])
	}
	// Scoped: only the scope's tools, ports and literal targets.
	o.SetScope(testScope(22))
	p, err = o.Propose(context.Background(), nil, 3)
	if err != nil {
		t.Fatal(err)
	}
	scoped := rawBody // the wire bytes: key order matters to the grammar
	for _, want := range []string{`"properties":{"type":{"enum":["tool"],"type":"string"},"tool":`, `"enum":[22]`, `"enum":["127.0.0.1"]`, `"required":["type","tool","target","port","path"]`} {
		if !strings.Contains(string(scoped), want) {
			t.Errorf("scoped schema lacks %s: %s", want, scoped)
		}
	}
	if body["think"] != false {
		t.Fatalf("think setting not sent: %v", body["think"])
	}
	c := p.Calls[0]
	if c.PromptTokens != 321 || c.OutputTokens != 12 || c.DurationMS != 2000 || c.ThinkingChars != 3 || c.RawSHA256 == "" {
		t.Fatalf("telemetry wrong: %+v", c)
	}
}

func TestServerErrorRetriedThenRecovers(t *testing.T) {
	calls := int32(0)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if atomic.AddInt32(&calls, 1) == 1 {
			http.Error(w, "loading", http.StatusServiceUnavailable)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"message": map[string]string{"content": `{"type":"final","claims":[]}`}})
	}))
	defer server.Close()
	o, _ := aylmeri.NewOllama(server.URL, aylmeri.Settings{Model: "m"})
	o.Backoff = time.Millisecond
	p, err := o.Propose(context.Background(), nil, 3)
	if err != nil || len(p.Calls) != 2 || p.Calls[0].Valid || p.Action.Type != "final" {
		t.Fatalf("retry: err=%v calls=%+v", err, p.Calls)
	}
}

func approverRun(t *testing.T, a aylmeri.Approver) *aylmeri.Store {
	t.Helper()
	model := &aylmeri.ReplayModel{Script: []string{
		`{"type":"tool","tool":"lab_inventory"}`, `{"type":"final","claims":[]}`}}
	store, err := aylmeri.Run(context.Background(), aylmeri.RunConfig{Scope: testScope(),
		Harness: defaultHarness(t), Model: model, OutDir: filepath.Join(t.TempDir(), "run"),
		Task: "x", Approver: a})
	if err != nil {
		t.Fatal(err)
	}
	return store
}

func TestApproverFailsClosed(t *testing.T) {
	for name, a := range map[string]aylmeri.Approver{
		"error": aylmeri.ApproverFunc(func(context.Context, aylmeri.ApprovalRequest) (aylmeri.Decision, error) {
			return aylmeri.AllowedOnce, errors.New("ui gone")
		}),
		"panic": aylmeri.ApproverFunc(func(context.Context, aylmeri.ApprovalRequest) (aylmeri.Decision, error) {
			panic("boom")
		}),
		"unknown": aylmeri.ApproverFunc(func(context.Context, aylmeri.ApprovalRequest) (aylmeri.Decision, error) {
			return "allowed-forever", nil
		}),
		"rejected": aylmeri.ApproverFunc(func(context.Context, aylmeri.ApprovalRequest) (aylmeri.Decision, error) {
			return aylmeri.Rejected, nil
		}),
	} {
		store := approverRun(t, a)
		for _, e := range store.Events() {
			if e.Type == "tool_executed" {
				t.Errorf("%s: tool ran without approval", name)
			}
			if e.Type == "approval_decided" && name != "rejected" &&
				!strings.Contains(string(e.Payload), `"unavailable"`) {
				t.Errorf("%s: decision not unavailable: %s", name, e.Payload)
			}
		}
	}
	var asked aylmeri.ApprovalRequest
	store := approverRun(t, aylmeri.ApproverFunc(func(_ context.Context, r aylmeri.ApprovalRequest) (aylmeri.Decision, error) {
		asked = r
		return aylmeri.AllowedOnce, nil
	}))
	if len(asked.ActionHash) != 64 || asked.Action.Tool != "lab_inventory" {
		t.Fatalf("approval request not bound to the action: %+v", asked)
	}
	if st := store.Stats(); st.Approved != 1 || st.ToolRuns != 1 {
		t.Fatalf("approved action did not run once: %+v", st)
	}
}

func TestCancelDuringApprovalIsRecorded(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	model := &aylmeri.ReplayModel{Script: []string{`{"type":"tool","tool":"lab_inventory"}`}}
	store, err := aylmeri.Run(ctx, aylmeri.RunConfig{Scope: testScope(), Harness: defaultHarness(t),
		Model: model, OutDir: filepath.Join(t.TempDir(), "run"), Task: "x",
		Approver: aylmeri.ApproverFunc(func(ctx context.Context, _ aylmeri.ApprovalRequest) (aylmeri.Decision, error) {
			cancel()
			<-ctx.Done()
			return aylmeri.AllowedOnce, nil // too late: cancellation wins
		})})
	if !errors.Is(err, aylmeri.ErrCancelled) {
		t.Fatalf("err = %v", err)
	}
	if status, _ := store.Status(); status != aylmeri.StatusCancelled {
		t.Fatalf("status %q", status)
	}
	if store.Stats().ToolRuns != 0 {
		t.Fatal("a tool ran after cancellation")
	}
}

func TestScenarioSuitePasses(t *testing.T) {
	data, err := os.ReadFile("benchmarks/scenarios.json")
	if err != nil {
		t.Fatal(err)
	}
	results, err := aylmeri.RunScenarios(context.Background(), data, defaultHarness(t), nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range results {
		if !r.Pass {
			t.Errorf("%s: %s\n%s", r.Name, strings.Join(r.Problems, "; "), r.Trajectory)
		}
	}
	if len(results) < 10 {
		t.Fatalf("only %d scenarios ran", len(results))
	}
}

func TestLibraryStatusScopeCopyAndTrajectory(t *testing.T) {
	root := t.TempDir()
	store, err := aylmeri.Demo(context.Background(), filepath.Join(root, "demo"), defaultHarness(t))
	if err != nil {
		t.Fatal(err)
	}
	runs, err := aylmeri.ListRuns(root, 0)
	if err != nil || len(runs) != 1 {
		t.Fatalf("runs: %v %+v", err, runs)
	}
	r := runs[0]
	if r.Status != aylmeri.StatusComplete || !r.ChainOK || !r.HasScope || r.Supported != 1 {
		t.Fatalf("summary wrong: %+v", r)
	}
	scope, err := store.RecordedScope()
	if err != nil || scope.Name != "demo" {
		t.Fatalf("recorded scope: %v", err)
	}
	traj := store.Trajectory()
	for _, want := range []string{"[START]", "[MODEL]", "[ALLOW]", "[OBSERVATION]", "[CLAIMS]", "supported", "[COMPLETE]"} {
		if !strings.Contains(traj, want) {
			t.Errorf("trajectory lacks %s:\n%s", want, traj)
		}
	}
	if st := store.Stats(); st.ModelCalls != 2 || st.PromptTokens == 0 || st.ToolRuns != 1 {
		t.Fatalf("stats wrong: %+v", st)
	}
	if got := aylmeri.RecordedScript(store); len(got) != 2 {
		t.Fatalf("recorded script has %d lines", len(got))
	}
	// A widened scope copy is refused, not trusted.
	path := filepath.Join(root, "demo", "scope.json")
	data, _ := os.ReadFile(path)
	_ = os.WriteFile(path, []byte(strings.Replace(string(data), `"tcp_connect"`, `"tcp_connect","http_get"`, 1)), 0o600)
	if _, err := store.RecordedScope(); err == nil {
		t.Fatal("tampered scope copy accepted")
	}
}

func TestPruningKeepsHeadTailAndEvidence(t *testing.T) {
	model := &aylmeri.ReplayModel{}
	var seen []aylmeri.Message
	model.Script = []string{`{"type":"tool","tool":"lab_inventory"}`, `{"type":"final","claims":[]}`}
	model.Expand = func(line string, msgs []aylmeri.Message) string { seen = msgs; return line }
	s := testScope()
	s.Targets = []string{"127.0.0.1"}
	_, err := aylmeri.Run(context.Background(), aylmeri.RunConfig{Scope: s, Harness: defaultHarness(t),
		Model: model, OutDir: filepath.Join(t.TempDir(), "run"), Task: "x"})
	if err != nil {
		t.Fatal(err)
	}
	last := seen[len(seen)-1].Content
	if !strings.Contains(last, "UNTRUSTED_TOOL_OUTPUT") || !strings.Contains(last, "[budget] tool calls left 9/10") {
		t.Fatalf("feedback lacks label or budget: %s", last)
	}
}

func TestWorkspaceAndHarnessSave(t *testing.T) {
	root := filepath.Join(t.TempDir(), "ws")
	w, err := aylmeri.InitWorkspace(root)
	if err != nil {
		t.Fatal(err)
	}
	h, err := aylmeri.LoadHarness(w.HarnessDir())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := aylmeri.LoadScope(filepath.Join(w.ScopesDir(), "example-loopback.json")); err != nil {
		t.Fatal(err)
	}
	settings := []byte(`{"model":"qwen-local","context":8192,"temperature":0.2,"seed":7,"max_tokens":512,"think":false}`)
	h2, err := aylmeri.SaveHarness(w.HarnessDir(), h.System, h.Guidance, settings)
	if err != nil || h2.Hash == h.Hash || h2.Settings.Think == nil || *h2.Settings.Think {
		t.Fatalf("save: %v %+v", err, h2)
	}
	if _, err := aylmeri.InitWorkspace(root); err != nil {
		t.Fatal(err)
	}
	again, _ := aylmeri.LoadHarness(w.HarnessDir())
	if again.Hash != h2.Hash {
		t.Fatal("InitWorkspace overwrote an edited harness")
	}
	if _, err := aylmeri.SaveHarness(w.HarnessDir(), "", "", []byte(`{"model":"x","context":10}`)); err == nil {
		t.Fatal("invalid settings saved")
	}
}

func TestDeterministicRepeatDeniedNetworkRepeatAllowed(t *testing.T) {
	k := aylmeri.NewKernel(testScope())
	inv := aylmeri.Action{Type: "tool", Tool: "lab_inventory"}
	if err := k.Authorize(inv); err != nil {
		t.Fatal(err)
	}
	if err := k.Authorize(inv); err == nil || !strings.Contains(err.Error(), "cannot change") {
		t.Fatalf("repeat inventory allowed: %v", err)
	}
	ev := aylmeri.Action{Type: "tool", Tool: "read_evidence", Evidence: strings.Repeat("a", 64)}
	other := aylmeri.Action{Type: "tool", Tool: "read_evidence", Evidence: strings.Repeat("b", 64)}
	if k.Authorize(ev) != nil || k.Authorize(other) != nil || k.Authorize(ev) == nil {
		t.Fatal("read_evidence repeat rule wrong")
	}
	// A banner can change between connections, so probes may repeat.
	probe := aylmeri.Action{Type: "tool", Tool: "tcp_connect", Target: "127.0.0.1", Port: 22}
	if k.Authorize(probe) != nil || k.Authorize(probe) != nil {
		t.Fatal("network probe repeat denied")
	}
	if k.ToolCalls() != 5 {
		t.Fatalf("denied repeats spent budget: %d", k.ToolCalls())
	}
}

func TestShippedBenchmarkRunsFromEmbeddedCopy(t *testing.T) {
	data, err := aylmeri.DefaultFile("benchmarks/tasks.json")
	if err != nil {
		t.Fatal(err)
	}
	passed, total, _, err := aylmeri.RunBenchmarkData(data)
	if err != nil || total == 0 || passed != total {
		t.Fatalf("embedded suite: %d/%d %v", passed, total, err)
	}
}
