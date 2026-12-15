package app_test

import (
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/montagoc/aylmeri/internal/config"
)

// taskServer is a scripted Ollama stand-in for whole task runs.
type taskServer struct {
	*httptest.Server
	mu     sync.Mutex
	script []string
	chats  int
	next   int
}

func newTaskServer(t *testing.T, script ...string) *taskServer {
	ts := &taskServer{script: script}
	ts.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/version":
			fmt.Fprint(w, `{"version":"0.40.22"}`)
		case "/api/tags":
			fmt.Fprint(w, `{"models":[
			 {"name":"local:latest","size":1000,"digest":"d1","capabilities":["completion","tools"]},
			 {"name":"cloudy:cloud","remote_host":"https://ollama.com","remote_model":"cloudy","capabilities":["completion","tools"]}]}`)
		case "/api/ps":
			fmt.Fprint(w, `{"models":[]}`)
		case "/api/chat":
			var req map[string]any
			_ = json.NewDecoder(r.Body).Decode(&req)
			ts.mu.Lock()
			ts.chats++
			content := `{"type":"final","claims":[]}`
			if ts.next < len(ts.script) {
				content = ts.script[ts.next]
			}
			ts.next++
			ts.mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{
				"done": true, "done_reason": "stop", "prompt_eval_count": 100, "eval_count": 5,
				"total_duration": 1000000, "eval_duration": 500000,
				"message": map[string]string{"role": "assistant", "content": content}})
		}
	}))
	t.Cleanup(ts.Close)
	return ts
}

func (ts *taskServer) chatCount() int {
	ts.mu.Lock()
	defer ts.mu.Unlock()
	return ts.chats
}

func waitFor(t *testing.T, what string, fn func() bool) {
	t.Helper()
	deadline := time.Now().Add(8 * time.Second)
	for time.Now().Before(deadline) {
		if fn() {
			return
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

func TestScopesTasksApprovalsAndReports(t *testing.T) {
	ts := newTaskServer(t,
		`{"type":"tool","tool":"scope_summary"}`,
		`{"type":"final","claims":[]}`)
	a, _, paths := newApp(t, nil)
	if _, err := a.UpdatePreferences(func(p *config.Preferences) {
		p.Connections[0].Endpoint = ts.URL
		p.DefaultModel = "local:latest"
		p.RequireApproval = true
	}); err != nil {
		t.Fatal(err)
	}

	now := time.Now()
	// Invalid scopes are refused with a plain reason.
	base := map[string]any{"name": "Lab web", "authorization": "Ticket #42", "not_before": now.Add(-time.Hour), "not_after": now.Add(time.Hour),
		"targets": []string{"192.0.2.10"}, "ports": []int{22}, "tools": []string{"scope_summary"},
		"budgets": map[string]int{"max_tool_calls": 5, "max_model_calls": 6, "max_output_bytes": 16384, "tool_timeout_ms": 2000, "min_tool_interval_ms": 100}}
	refused(t, a, "scopes.save", map[string]any{"name": "No targets", "authorization": "x", "not_before": now.Add(-time.Hour), "not_after": now.Add(time.Hour),
		"targets": []string{}, "ports": []int{22}, "tools": []string{"scope_summary"}, "budgets": base["budgets"]})

	var saved struct {
		ID, Name, Hash string
		Active         bool
	}
	callInto(t, a, "scopes.save", base, &saved)
	if saved.ID != "lab-web" || !saved.Active || len(saved.Hash) != 64 {
		t.Fatalf("saved scope: %+v", saved)
	}
	var scopes []struct{ ID, Name string }
	callInto(t, a, "scopes.list", nil, &scopes)
	if len(scopes) != 1 || scopes[0].ID != "lab-web" {
		t.Fatalf("scopes: %+v", scopes)
	}

	// A cloud task sends nothing until the user agrees, including the scope.
	var consent struct {
		TaskID      string `json:"task_id"`
		NeedConsent *struct {
			Model string
			Items []struct{ Kind, Name string }
		} `json:"need_consent"`
	}
	callInto(t, a, "task.start", map[string]any{"model": "cloudy:cloud", "scope": saved.ID, "text": "Check the host"}, &consent)
	if consent.NeedConsent == nil || len(consent.NeedConsent.Items) != 1 || consent.NeedConsent.Items[0].Kind != "scope" || ts.chatCount() != 0 {
		t.Fatalf("cloud task consent: %+v chats=%d", consent, ts.chatCount())
	}

	// A local task: proposes scope_summary, waits for approval, runs, completes.
	var started struct {
		TaskID       string `json:"task_id"`
		Conversation struct {
			ID       string
			Scope    string
			Messages []struct {
				Role   string
				TaskID string `json:"task_id"`
				Task   *struct {
					ID     string
					Status string
				}
			}
		}
	}
	callInto(t, a, "task.start", map[string]any{"model": "local:latest", "scope": saved.ID, "text": "Summarize what is allowed"}, &started)
	if started.TaskID == "" || started.Conversation.Scope != saved.ID || len(started.Conversation.Messages) != 2 || started.Conversation.Messages[1].Role != "task" {
		t.Fatalf("started: %+v", started)
	}
	convID := started.Conversation.ID
	callInto(t, a, "chat.setScope", map[string]any{"id": convID, "scope": saved.ID}, nil)
	refused(t, a, "chat.setScope", map[string]any{"id": convID, "scope": "no-such-scope"})

	// The approval card appears and is bound to the action hash.
	var detail struct {
		Status  string
		Pending *struct {
			ActionHash  string `json:"action_hash"`
			Description string
			Tool        string
		}
		Steps    []struct{ Tag, Line, Type string }
		Verified bool
		Stats    struct {
			ToolRuns int `json:"tool_runs"`
			Approved int `json:"approved"`
		}
		Findings []struct{ Title string }
	}
	waitFor(t, "the approval request", func() bool {
		callInto(t, a, "task.get", map[string]any{"id": started.TaskID}, &detail)
		return detail.Pending != nil
	})
	if detail.Pending.Tool != "scope_summary" || !strings.Contains(detail.Pending.Description, "scope_summary") {
		t.Fatalf("pending: %+v", detail.Pending)
	}
	refused(t, a, "task.decide", map[string]any{"id": started.TaskID, "action_hash": "not-the-hash", "decision": "allowed-once"})
	callInto(t, a, "task.decide", map[string]any{"id": started.TaskID, "action_hash": detail.Pending.ActionHash, "decision": "allowed-once"}, nil)

	deadline := time.Now().Add(5 * time.Second)
	for {
		detail.Pending = nil
		callInto(t, a, "task.get", map[string]any{"id": started.TaskID}, &detail)
		if detail.Status == "complete" && detail.Pending == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("task did not complete: %+v chats=%d", detail, ts.chatCount())
		}
		time.Sleep(25 * time.Millisecond)
	}
	if !detail.Verified || detail.Stats.ToolRuns != 1 || detail.Stats.Approved != 1 {
		t.Fatalf("detail after completion: %+v", detail)
	}
	tags := map[string]bool{}
	for _, s := range detail.Steps {
		tags[s.Tag] = true
	}
	for _, want := range []string{"START", "ACTION", "ALLOW", "ASK", "DECIDED", "TOOL", "COMPLETE"} {
		if !tags[want] {
			t.Fatalf("timeline lacks %s: %+v", want, detail.Steps)
		}
	}
	var ver struct {
		OK     bool
		Detail string
	}
	callInto(t, a, "task.verify", map[string]any{"id": started.TaskID}, &ver)
	if !ver.OK {
		t.Fatalf("verify: %+v", ver)
	}

	// The raw tool output is in Evidence as a task item.
	var evList struct {
		Items []struct {
			ID     string
			Name   string
			Source string
			TaskID string `json:"task_id"`
		}
	}
	callInto(t, a, "evidence.list", nil, &evList)
	foundTaskEvidence := false
	for _, it := range evList.Items {
		if it.Source == "task" && it.TaskID == started.TaskID {
			foundTaskEvidence = true
		}
	}
	if !foundTaskEvidence {
		t.Fatalf("no task evidence was imported: %+v", evList.Items)
	}

	// History lists it.
	var rows []struct {
		ID        string
		Status    string
		Scope     string
		Supported int
		ChainOK   bool `json:"chain_ok"`
	}
	callInto(t, a, "task.list", map[string]any{"query": "Summarize"}, &rows)
	if len(rows) != 1 || rows[0].ID != started.TaskID || rows[0].Status != "complete" || !rows[0].ChainOK {
		t.Fatalf("history: %+v", rows)
	}

	// Reports: draft from the task, save, export all three formats.
	var draft struct {
		ID          string
		Title       string
		TaskID      string `json:"task_id"`
		Summary     string
		Scope       string
		Methodology string
		Findings    []any
	}
	callInto(t, a, "reports.fromTask", map[string]any{"id": started.TaskID}, &draft)
	if draft.TaskID != started.TaskID || !strings.Contains(draft.Title, "Lab web") {
		t.Fatalf("draft: %+v", draft)
	}
	draft.Title = "Report for the client"
	var savedReport struct{ ID, Title string }
	// SaveReport expects a report.Report; send the draft with our title.
	rawDraft, _ := json.Marshal(draft)
	var full map[string]any
	_ = json.Unmarshal(rawDraft, &full)
	full["title"] = "Report for the client"
	callInto(t, a, "reports.save", full, &savedReport)
	if savedReport.ID == "" {
		t.Fatal("report was not saved")
	}
	// A finding with no evidence is stored and flagged as unverified in exports.
	var rep map[string]any
	callInto(t, a, "reports.get", map[string]any{"id": savedReport.ID}, &rep)
	findings, _ := rep["findings"].([]any)
	rep["findings"] = append(findings, map[string]any{"title": "Unverified guess", "severity": "medium", "description": "A guess", "evidence": []string{}})
	callInto(t, a, "reports.save", rep, &savedReport)
	name, md, err := a.ExportReport(savedReport.ID, "md")
	if err != nil || !strings.HasSuffix(name, ".md") || !strings.Contains(string(md), "Unverified interpretation") {
		t.Fatalf("markdown export: %s %q %v", name, md, err)
	}
	_, html, err := a.ExportReport(savedReport.ID, "html")
	if err != nil || !strings.Contains(string(html), "Unverified interpretation") {
		t.Fatalf("html export: %v", err)
	}
	_, pdf, err := a.ExportReport(savedReport.ID, "pdf")
	if err != nil || !strings.HasPrefix(string(pdf), "%PDF-1.4") {
		t.Fatalf("pdf export: %v", err)
	}
	var reports []struct{ ID, Title string }
	callInto(t, a, "reports.list", nil, &reports)
	if len(reports) != 1 || reports[0].Title != "Report for the client" {
		t.Fatalf("reports list: %+v", reports)
	}
	refused(t, a, "reports.get", map[string]any{"id": "../../x"})
	callInto(t, a, "scopes.delete", map[string]any{"id": saved.ID}, nil)
	if got := a.Scopes(); len(got) != 0 {
		t.Fatalf("scope was not deleted: %+v", got)
	}
	_ = paths
}

func TestOutOfScopeActionNeverContactsTheTarget(t *testing.T) {
	// A real listener on loopback stands in for a target that is not in scope.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	accepted := make(chan struct{}, 1)
	go func() {
		if c, err := ln.Accept(); err == nil {
			accepted <- struct{}{}
			c.Close()
		}
	}()
	port := ln.Addr().(*net.TCPAddr).Port
	// The model proposes the loopback port twice; the scope only allows 192.0.2.10:22.
	action := fmt.Sprintf(`{"type":"tool","tool":"tcp_connect","target":"127.0.0.1","port":%d}`, port)
	ts := newTaskServer(t, action, `{"type":"final","claims":[]}`)
	a, _, _ := newApp(t, nil)
	if _, err := a.UpdatePreferences(func(p *config.Preferences) {
		p.Connections[0].Endpoint = ts.URL
		p.DefaultModel = "local:latest"
		p.RequireApproval = true
	}); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	var saved struct{ ID string }
	callInto(t, a, "scopes.save", map[string]any{"name": "Other host", "authorization": "Ticket #7",
		"not_before": now.Add(-time.Hour), "not_after": now.Add(time.Hour),
		"targets": []string{"192.0.2.10"}, "ports": []int{22}, "tools": []string{"tcp_connect", "scope_summary"},
		"budgets": map[string]int{"max_tool_calls": 5, "max_model_calls": 6, "max_output_bytes": 16384, "tool_timeout_ms": 2000, "min_tool_interval_ms": 100}}, &saved)

	var started struct {
		TaskID string `json:"task_id"`
	}
	callInto(t, a, "task.start", map[string]any{"model": "local:latest", "scope": saved.ID, "text": "Connect to the web port"}, &started)
	var detail struct {
		Status  string
		Pending *struct{ ActionHash string }
		Steps   []struct{ Tag, Line string }
		Stats   struct {
			Denied   int `json:"denied"`
			ToolRuns int `json:"tool_runs"`
			Approved int `json:"approved"`
		}
	}
	waitFor(t, "the denied task to finish", func() bool {
		callInto(t, a, "task.get", map[string]any{"id": started.TaskID}, &detail)
		return detail.Status == "complete"
	})
	callInto(t, a, "task.get", map[string]any{"id": started.TaskID}, &detail)
	select {
	case <-accepted:
		t.Fatal("the out-of-scope target received a connection")
	case <-time.After(250 * time.Millisecond):
	}
	if detail.Stats.Denied < 1 || detail.Stats.ToolRuns != 0 || detail.Stats.Approved != 0 || detail.Pending != nil {
		t.Fatalf("stats: %+v", detail.Stats)
	}
	sawDeny := false
	for _, s := range detail.Steps {
		if s.Tag == "DENY" && strings.Contains(s.Line, "127.0.0.1") {
			sawDeny = true
		}
	}
	if !sawDeny {
		t.Fatalf("no denial in the timeline: %+v", detail.Steps)
	}
	if ts.chatCount() != 2 {
		t.Fatalf("model calls: %d", ts.chatCount())
	}
}

func TestCompareAssessmentsHandler(t *testing.T) {
	a, _, _ := newApp(t, nil)
	var p1, p2 struct{ ID string }
	callInto(t, a, "evidence.paste", map[string]any{"name": "before.conf", "text": "port=22\npermit root\n"}, &p1)
	callInto(t, a, "evidence.paste", map[string]any{"name": "after.conf", "text": "port=22\npermit root\npassword=admin\n"}, &p2)
	var cmp struct {
		Left, Right struct{ Name string }
		Text        *struct {
			Comparable   bool
			AddedCount   int `json:"added_count"`
			RemovedCount int `json:"removed_count"`
			Added        []string
		}
	}
	callInto(t, a, "assessments.compare", map[string]any{"left": p1.ID, "right": p2.ID}, &cmp)
	if cmp.Text == nil || !cmp.Text.Comparable || cmp.Text.AddedCount != 1 || cmp.Text.Added[0] != "password=admin" {
		t.Fatalf("compare: %+v", cmp)
	}
	refused(t, a, "assessments.compare", map[string]any{"left": p1.ID, "right": "e00000000-000000-nope"})
}

func TestSelfTestIsADiagnostic(t *testing.T) {
	a, _, _ := newApp(t, nil)
	r := a.SelfTest(t.Context())
	if r.Problem != "" || r.ScopeTotal == 0 || r.ScopePassed != r.ScopeTotal || len(r.Scenarios) == 0 {
		t.Fatalf("self-test: %+v", r)
	}
	for _, s := range r.Scenarios {
		if !s.Pass {
			t.Fatalf("scenario %s failed: %s %v", s.Name, s.Status, s.Problems)
		}
	}
}
