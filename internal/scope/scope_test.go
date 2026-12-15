package scope_test

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/montagoc/aylmeri/internal/action"
	"github.com/montagoc/aylmeri/internal/scope"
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

func TestDenials(t *testing.T) {
	v := scope.NewValidator(testScope())
	denied := map[string]action.Action{
		"target_out_of_scope":   {Type: "tool", Tool: "tcp_connect", Target: "10.0.0.9", Port: 22},
		"port_out_of_scope":     {Type: "tool", Tool: "tcp_connect", Target: "127.0.0.1", Port: 3389},
		"unknown_tool":          {Type: "tool", Tool: "shell", Target: "127.0.0.1", Port: 22},
		"target_not_an_address": {Type: "tool", Tool: "tcp_connect", Target: "example.com", Port: 22},
		"bad_arguments":         {Type: "tool", Tool: "http_get", Target: "127.0.0.1", Port: 80, Path: "http://10.0.0.9/"},
	}
	for code, a := range denied {
		err := v.Authorize(a)
		if err == nil {
			t.Errorf("allowed %+v", a)
			continue
		}
		d := scope.Explain(err)
		if d.Code != code || d.Why == "" || d.Fix == "" || d.Message != err.Error() {
			t.Errorf("%+v: denial %+v, want code %s with an explanation", a, d, code)
		}
	}
	if v.ToolCalls() != 0 {
		t.Fatalf("denied actions were counted: %d", v.ToolCalls())
	}
	if err := v.Authorize(action.Action{Type: "tool", Tool: "tcp_connect", Target: "127.0.0.1", Port: 22}); err != nil {
		t.Fatal(err)
	}
}

func TestCheckDoesNotCount(t *testing.T) {
	v := scope.NewValidator(testScope())
	a := action.Action{Type: "tool", Tool: "scope_summary"}
	for i := 0; i < 3; i++ {
		if err := v.Check(a); err != nil {
			t.Fatal(err)
		}
	}
	if v.ToolCalls() != 0 {
		t.Fatal("Check counted against the limit")
	}
	if err := v.Authorize(a); err != nil {
		t.Fatal(err)
	}
	if err := v.Check(a); err == nil {
		t.Fatal("Check did not see the repeat")
	}
}

func TestExpiredScopeAndLimit(t *testing.T) {
	s := testScope()
	s.NotAfter = time.Now().Add(-time.Minute)
	v := scope.NewValidator(s)
	if err := v.Authorize(action.Action{Type: "tool", Tool: "scope_summary"}); err == nil ||
		scope.Explain(err).Code != "scope_not_active" {
		t.Fatalf("expired scope: %v", err)
	}
	s = testScope()
	s.Budgets.MaxToolCalls = 1
	v = scope.NewValidator(s)
	if err := v.Authorize(action.Action{Type: "tool", Tool: "tcp_connect", Target: "127.0.0.1", Port: 22}); err != nil {
		t.Fatal(err)
	}
	if err := v.Authorize(action.Action{Type: "tool", Tool: "tcp_connect", Target: "127.0.0.1", Port: 22}); err == nil ||
		scope.Explain(err).Code != "tool_limit_reached" {
		t.Fatalf("limit not enforced: %v", err)
	}
}

func TestHardening(t *testing.T) {
	for _, target := range []string{"0.0.0.0/0", "::/0", "224.0.0.0/4", "0.0.0.0",
		"::ffff:127.0.0.1", "127.0.0.1/8", "10.0.0.0/7", "example.com"} {
		s := testScope()
		s.Targets = []string{target}
		if err := s.Validate(); err == nil {
			t.Errorf("scope accepted %q", target)
		}
	}
	v := scope.NewValidator(testScope())
	for _, a := range []action.Action{
		{Type: "tool", Tool: "http_get", Target: "127.0.0.1", Port: 80, Path: "//10.0.0.9/"},
		{Type: "tool", Tool: "http_get", Target: "127.0.0.1", Port: 80, Path: "/x%0d%0aInjected: 1"},
		{Type: "tool", Tool: "http_get", Target: "127.0.0.1", Port: 80, Path: "/#fragment"},
		{Type: "tool", Tool: "http_get", Target: "127.0.0.1", Port: 80, Evidence: strings.Repeat("a", 64)},
		{Type: "tool", Tool: "tcp_connect", Target: "::ffff:127.0.0.1", Port: 22},
		{Type: "final", Tool: "scope_summary"},
		{Type: "tool", Tool: "scope_summary", Claims: []action.Claim{{Predicate: "x"}}},
		{Type: "tool", Tool: "scope_summary", Target: "127.0.0.1", Port: 22},
	} {
		if err := v.Authorize(a); err == nil {
			t.Errorf("allowed %+v", a)
		}
	}
	// Trailing JSON in a scope file is an error.
	path := t.TempDir() + "/scope.json"
	data, _ := json.Marshal(testScope())
	_ = os.WriteFile(path, append(data, []byte(" {}")...), 0o600)
	if _, err := scope.Load(path); err == nil {
		t.Fatal("trailing scope JSON accepted")
	}
	_ = os.WriteFile(path, data, 0o600)
	if _, err := scope.Load(path); err != nil {
		t.Fatal(err)
	}
}

func TestReadOnlyRepeatDeniedProbeRepeatAllowed(t *testing.T) {
	v := scope.NewValidator(testScope())
	inv := action.Action{Type: "tool", Tool: "scope_summary"}
	if err := v.Authorize(inv); err != nil {
		t.Fatal(err)
	}
	if err := v.Authorize(inv); err == nil || !strings.Contains(err.Error(), "cannot change") {
		t.Fatalf("repeat summary allowed: %v", err)
	}
	ev := action.Action{Type: "tool", Tool: "read_evidence", Evidence: strings.Repeat("a", 64)}
	other := action.Action{Type: "tool", Tool: "read_evidence", Evidence: strings.Repeat("b", 64)}
	if v.Authorize(ev) != nil || v.Authorize(other) != nil || v.Authorize(ev) == nil {
		t.Fatal("read_evidence repeat rule wrong")
	}
	// A banner can change between connections, so probes may repeat.
	probe := action.Action{Type: "tool", Tool: "tcp_connect", Target: "127.0.0.1", Port: 22}
	if v.Authorize(probe) != nil || v.Authorize(probe) != nil {
		t.Fatal("network probe repeat denied")
	}
	if v.ToolCalls() != 5 {
		t.Fatalf("denied repeats were counted: %d", v.ToolCalls())
	}
}

// A scope written by version 0.3 names the summary tool "lab_inventory".
// It keeps working, and it is the same tool for the repeat rule.
func TestOldToolNameStillWorks(t *testing.T) {
	s := testScope()
	s.Tools = []string{"lab_inventory", "tcp_connect"}
	if err := s.Validate(); err != nil {
		t.Fatal(err)
	}
	v := scope.NewValidator(s)
	if err := v.Authorize(action.Action{Type: "tool", Tool: "scope_summary"}); err != nil {
		t.Fatal(err)
	}
	if err := v.Authorize(action.Action{Type: "tool", Tool: "lab_inventory"}); err == nil {
		t.Fatal("old and new names were treated as different tools")
	}
	s.Tools = []string{"lab_inventory", "scope_summary"}
	if err := s.Validate(); err == nil {
		t.Fatal("the same tool listed twice under two names was accepted")
	}
}
