package viewmodel

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/montagoc/aylmeri"
)

// writeRun records a real run through the core store: one proposal
// followed by an observation, one denial, one supported and one
// unsupported claim. No network and no model are involved.
func writeRun(t *testing.T) (runDir, scopePath string, scope *aylmeri.Scope) {
	t.Helper()
	dir := t.TempDir()
	now := time.Now().UTC().Truncate(time.Second)
	scope = &aylmeri.Scope{
		Version: 1, Name: "test-lab", Authorization: "test authorization",
		NotBefore: now.Add(-time.Hour), NotAfter: now.Add(time.Hour),
		Targets: []string{"192.0.2.0/28", "198.51.100.7"},
		Ports:   []int{22, 80},
		Tools:   []string{"tcp_connect", "http_get"},
		Budgets: aylmeri.Budgets{MaxToolCalls: 20, MaxModelCalls: 24,
			MaxOutputBytes: 4096, ToolTimeoutMS: 2000},
	}
	if err := scope.Validate(); err != nil {
		t.Fatal(err)
	}
	scopePath = filepath.Join(dir, "scope.json")
	data, _ := json.Marshal(scope)
	if err := os.WriteFile(scopePath, data, 0o600); err != nil {
		t.Fatal(err)
	}
	runDir = filepath.Join(dir, "run")
	store, err := aylmeri.CreateStore(runDir)
	if err != nil {
		t.Fatal(err)
	}
	record := func(typ, actor string, payload any) {
		if _, err := store.Append(typ, actor, payload); err != nil {
			t.Fatal(err)
		}
	}
	record("run_started", "human", map[string]any{
		"scope": scope.Name, "scope_hash": scope.Hash(),
		"authorization": scope.Authorization, "harness_hash": "h",
		"model": "test-model", "settings": aylmeri.Settings{},
		"task": "identify services"})
	evidence, err := store.PutArtifact([]byte("SSH-2.0-OpenSSH_9.6\r\n"))
	if err != nil {
		t.Fatal(err)
	}
	ssh := aylmeri.Action{Type: "tool", Tool: "tcp_connect", Target: "192.0.2.10", Port: 22}
	record("model_action", "model", ssh)
	record("observation", "tool", aylmeri.Observation{
		Evidence: evidence, Kind: "tcp", Subject: "192.0.2.10:22",
		Fields: map[string]string{"state": "open", "banner": "SSH-2.0-OpenSSH_9.6"}})
	bad := aylmeri.Action{Type: "tool", Tool: "tcp_connect", Target: "192.0.2.13", Port: 8080}
	record("model_action", "model", bad)
	record("policy_denied", "kernel", map[string]any{
		"action": bad, "error": "port 8080 is not in scope"})
	claims := []aylmeri.Claim{
		{Predicate: "banner", Subject: "192.0.2.10:22",
			Value: "SSH-2.0-OpenSSH_9.6", Evidence: []string{evidence}},
		{Predicate: "vulnerable", Subject: "192.0.2.10:22",
			Value: "true", Evidence: []string{evidence}},
	}
	record("model_action", "model", aylmeri.Action{Type: "final", Claims: claims})
	record("claims", "model", claims)
	record("verification_failed", "verifier",
		map[string]string{"error": "unsupported claim"})
	return runDir, scopePath, scope
}

func TestLoadRealRun(t *testing.T) {
	runDir, scopePath, _ := writeRun(t)
	m, err := Load(runDir, scopePath)
	if err != nil {
		t.Fatal(err)
	}
	if m.Demo || m.ModelName != "test-model" || m.Task != "identify services" {
		t.Fatalf("header fields wrong: %+v", m)
	}
	if len(m.Proposals) != 3 {
		t.Fatalf("proposals = %d, want 3", len(m.Proposals))
	}
	// The store records no allow decision, so neither do we.
	if m.Proposals[0].Status != "Observation recorded" {
		t.Errorf("first proposal status %q", m.Proposals[0].Status)
	}
	if m.Proposals[1].Status != "Denied" ||
		m.Proposals[1].Detail != "port 8080 is not in scope" {
		t.Errorf("denial wrong: %+v", m.Proposals[1])
	}
	if m.Proposals[2].Status != "Claims recorded" {
		t.Errorf("final proposal status %q", m.Proposals[2].Status)
	}
	for _, p := range m.Proposals {
		if strings.Contains(p.Status, "Allowed") {
			t.Errorf("fabricated allow status %q", p.Status)
		}
	}
	if len(m.Claims) != 2 || !m.Claims[0].Supported || m.Claims[1].Supported {
		t.Fatalf("claim verdicts wrong: %+v", m.Claims)
	}
	// A CIDR stays one node; the concrete subject lands on it.
	if len(m.Targets) != 2 || !m.Targets[0].CIDR ||
		m.Targets[0].State != "Evidence recorded" ||
		len(m.Targets[0].Observations) != 1 || len(m.Targets[0].Denied) != 1 {
		t.Fatalf("CIDR target wrong: %+v", m.Targets[0])
	}
	if m.Targets[1].State != "Not contacted" {
		t.Errorf("untouched target state %q", m.Targets[1].State)
	}
	if len(m.Evidence) != 1 || m.Evidence[0].Bytes == 0 ||
		!strings.Contains(m.Evidence[0].Preview, "OpenSSH") {
		t.Fatalf("evidence wrong: %+v", m.Evidence)
	}
	c := m.Counts()
	if c.Proposals != 3 || c.Denied != 1 || c.Observations != 1 ||
		c.Claims != 2 || c.Supported != 1 {
		t.Errorf("counts wrong: %+v", c)
	}
	if !strings.Contains(m.Report, "UNSUPPORTED") {
		t.Error("report should carry the core verifier's verdict")
	}
	// Tools: all five typed tools, only the scoped two in scope.
	inScope := 0
	for _, tool := range m.Tools {
		if tool.InScope {
			inScope++
		}
	}
	if len(m.Tools) != 5 || inScope != 2 {
		t.Errorf("tools = %d in scope %d", len(m.Tools), inScope)
	}
}

func TestLoadRunUsesVerifiedScopeCopy(t *testing.T) {
	ctx := context.Background()
	h, err := aylmeri.LoadHarness("../../../harness")
	if err != nil {
		t.Fatal(err)
	}
	runDir := filepath.Join(t.TempDir(), "demo")
	approve := aylmeri.ApproverFunc(func(context.Context, aylmeri.ApprovalRequest) (aylmeri.Decision, error) {
		return aylmeri.AllowedOnce, nil
	})
	if _, err := aylmeri.DemoWith(ctx, aylmeri.RunConfig{OutDir: runDir, Harness: h, Approver: approve}); err != nil {
		t.Fatal(err)
	}
	m, err := LoadRun(runDir)
	if err != nil {
		t.Fatal(err)
	}
	if m.Status != aylmeri.StatusComplete || m.Approval != "operator" || m.Stats.ModelCalls != 2 ||
		!strings.Contains(m.Trajectory, "[DECIDED] allowed-once") {
		t.Fatalf("live-run model wrong: status=%q approval=%q stats=%+v", m.Status, m.Approval, m.Stats)
	}
	if m.Proposals[0].Status != "Observation recorded" {
		t.Fatalf("approved proposal status %q", m.Proposals[0].Status)
	}
	// A widened copy is refused, never shown as the boundary.
	path := filepath.Join(runDir, "scope.json")
	data, _ := os.ReadFile(path)
	_ = os.WriteFile(path, []byte(strings.Replace(string(data), `"ports":[`, `"ports":[1,`, 1)), 0o600)
	if _, err := LoadRun(runDir); err == nil {
		t.Fatal("tampered scope copy accepted")
	}
}

func TestLoadRefusesScopeMismatch(t *testing.T) {
	runDir, scopePath, scope := writeRun(t)
	scope.Ports = []int{22, 80, 443} // a wider scope than the run recorded
	data, _ := json.Marshal(scope)
	if err := os.WriteFile(scopePath, data, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(runDir, scopePath); err == nil ||
		!strings.Contains(err.Error(), "does not match") {
		t.Fatalf("mismatched scope accepted: %v", err)
	}
}

func TestDemoIsSyntheticAndConsistent(t *testing.T) {
	m := Demo(time.Now())
	if !m.Demo || !strings.Contains(m.Scope.Authorization, "Synthetic") {
		t.Fatal("demo must label itself synthetic")
	}
	for _, e := range m.Evidence {
		if !strings.HasPrefix(e.ID, "synthetic-") {
			t.Errorf("demo evidence ID imitates a hash: %q", e.ID)
		}
	}
	for _, target := range m.Targets {
		if !strings.HasPrefix(target.Address, "192.0.2.") {
			t.Errorf("demo target is not a documentation address: %q", target.Address)
		}
	}
	states := map[string]bool{}
	for _, target := range m.Targets {
		states[target.State] = true
	}
	for _, want := range []string{"Evidence recorded", "Proposal denied", "Not contacted"} {
		if !states[want] {
			t.Errorf("demo lacks state %q (%v)", want, states)
		}
	}
	c := m.Counts()
	if c.Denied != 2 || c.Observations != 2 || c.Supported != 1 || c.Claims != 2 {
		t.Errorf("demo counts wrong: %+v", c)
	}
}

func TestSubjectHost(t *testing.T) {
	for subject, want := range map[string]string{
		"192.0.2.10:22": "192.0.2.10", "192.0.2.11:80/": "192.0.2.11",
		"[2001:db8::1]:443": "2001:db8::1",
	} {
		if got := subjectHost(subject); got == nil || got.String() != want {
			t.Errorf("subjectHost(%q) = %v, want %s", subject, got, want)
		}
	}
	for _, subject := range []string{"test-lab", strings.Repeat("a", 64)} {
		if got := subjectHost(subject); got != nil {
			t.Errorf("subjectHost(%q) = %v, want nil", subject, got)
		}
	}
}

func TestCleanUntrustedText(t *testing.T) {
	got := clean("SSH\x1b[31m\u202eevil\u2066\xff"+strings.Repeat("a", 100), 20)
	for _, bad := range []string{"\x1b", "\u202e", "\u2066", "\xff"} {
		if strings.Contains(got, bad) {
			t.Errorf("clean kept %q in %q", bad, got)
		}
	}
	if !strings.Contains(got, "truncated") || len([]rune(got)) > 60 {
		t.Errorf("clean did not bound length: %q", got)
	}
	if p := PreviewText([]byte("a\u202eb\nc")); strings.Contains(p, "\u202e") || !strings.Contains(p, "\n") {
		t.Errorf("preview wrong: %q", p)
	}
}

func TestLoadRefusesSymlinkedEvents(t *testing.T) {
	runDir, scopePath, _ := writeRun(t)
	events := filepath.Join(runDir, "events.jsonl")
	data, _ := os.ReadFile(events)
	outside := filepath.Join(t.TempDir(), "events.jsonl")
	if err := os.WriteFile(outside, data, 0o600); err != nil {
		t.Fatal(err)
	}
	_ = os.Remove(events)
	if err := os.Symlink(outside, events); err != nil {
		t.Skip(err)
	}
	if _, err := Load(runDir, scopePath); err == nil {
		t.Fatal("symlinked events.jsonl accepted")
	}
}

func TestBuildCaps(t *testing.T) {
	_, _, scope := writeRun(t)
	verify := func(aylmeri.Claim) error { return nil }
	many := make([]aylmeri.Event, maxEvents+1)
	if _, err := build(scope, many, verify); err == nil {
		t.Fatal("event cap not enforced")
	}
	claims := make([]aylmeri.Claim, maxClaims+1)
	raw, _ := json.Marshal(claims)
	if _, err := build(scope, []aylmeri.Event{{Seq: 1, Type: "claims", Payload: raw}}, verify); err == nil {
		t.Fatal("claim cap not enforced")
	}
	fields := map[string]string{}
	for i := 0; i <= maxFields; i++ {
		fields[strings.Repeat("k", i+1)] = "v"
	}
	raw, _ = json.Marshal(aylmeri.Observation{Kind: "tcp", Subject: "192.0.2.10:22", Fields: fields})
	if _, err := build(scope, []aylmeri.Event{{Seq: 1, Type: "observation", Payload: raw}}, verify); err == nil {
		t.Fatal("field cap not enforced")
	}
}
