package viewmodel

import (
	"encoding/json"
	"fmt"
	"time"

	"github.com/montagoc/aylmeri"
)

// Demo is the synthetic window shown when no run is opened.
// Documentation addresses only (192.0.2.0/24 and 198.51.100.0/24),
// evidence IDs that say "synthetic" instead of imitating hashes, and
// a header that labels it. The events go through the same derivation
// as a real run, so the demo cannot show a state the store could not
// produce; claim verdicts use the same exact-match rule in memory.
func Demo(now time.Time) *Model {
	start := now.Truncate(time.Hour)
	scope := &aylmeri.Scope{
		Version: 1, Name: "foundation-lab",
		Authorization: "Synthetic demo — nothing was contacted",
		NotBefore:     start, NotAfter: start.Add(4 * time.Hour),
		Targets: []string{"192.0.2.10", "192.0.2.11", "192.0.2.12", "192.0.2.13"},
		Ports:   []int{22, 80, 443},
		Tools: []string{"lab_inventory", "tcp_connect", "http_get",
			"tls_certificate", "read_evidence"},
		Budgets: aylmeri.Budgets{MaxToolCalls: 20, MaxModelCalls: 24,
			MaxOutputBytes: 16384, ToolTimeoutMS: 3000, MinToolIntervalMS: 250},
	}
	_ = scope.Validate()

	at := func(min, sec int) time.Time {
		return start.Add(14*time.Minute + time.Duration(min)*time.Minute +
			time.Duration(sec)*time.Second)
	}
	seq := 0
	var events []aylmeri.Event
	add := func(t time.Time, typ, actor string, payload any) {
		raw, _ := json.Marshal(payload)
		seq++
		events = append(events, aylmeri.Event{Seq: seq, Time: t, Type: typ,
			Actor: actor, Payload: raw})
	}
	banner := aylmeri.Observation{Evidence: "synthetic-evidence-1", Kind: "tcp",
		Subject: "192.0.2.10:22",
		Fields:  map[string]string{"state": "open", "banner": "SSH-2.0-OpenSSH_9.6"}}
	web := aylmeri.Observation{Evidence: "synthetic-evidence-2", Kind: "http",
		Subject: "192.0.2.11:80/",
		Fields:  map[string]string{"status": "200", "server": "synthetic"}}

	add(at(0, 0), "run_started", "human", map[string]any{
		"scope": scope.Name, "scope_hash": "synthetic",
		"authorization": scope.Authorization, "harness_hash": "synthetic",
		"model": "synthetic", "settings": aylmeri.Settings{},
		"task": "Identify the scoped services from evidence only."})
	ssh := aylmeri.Action{Type: "tool", Tool: "tcp_connect", Target: "192.0.2.10", Port: 22}
	add(at(0, 19), "model_action", "model", ssh)
	add(at(0, 22), "observation", "tool", banner)
	get := aylmeri.Action{Type: "tool", Tool: "http_get", Target: "192.0.2.11", Port: 80, Path: "/"}
	add(at(1, 3), "model_action", "model", get)
	add(at(1, 5), "observation", "tool", web)
	badPort := aylmeri.Action{Type: "tool", Tool: "tcp_connect", Target: "192.0.2.13", Port: 8080}
	add(at(2, 41), "model_action", "model", badPort)
	add(at(2, 41), "policy_denied", "kernel", map[string]any{
		"action": badPort, "error": "port 8080 is not in scope"})
	outside := aylmeri.Action{Type: "tool", Tool: "tcp_connect", Target: "198.51.100.9", Port: 22}
	add(at(3, 12), "model_action", "model", outside)
	add(at(3, 12), "policy_denied", "kernel", map[string]any{
		"action": outside, "error": "target 198.51.100.9 is out of scope"})
	claims := []aylmeri.Claim{
		{Predicate: "banner", Subject: "192.0.2.10:22",
			Value: "SSH-2.0-OpenSSH_9.6", Evidence: []string{"synthetic-evidence-1"}},
		{Predicate: "vulnerable", Subject: "192.0.2.10:22",
			Value: "true", Evidence: []string{"synthetic-evidence-1"}},
	}
	add(at(4, 8), "model_action", "model", aylmeri.Action{Type: "final", Claims: claims})
	add(at(4, 8), "claims", "model", claims)
	add(at(4, 8), "verification_failed", "verifier", map[string]string{
		"error": `no cited observation supports 192.0.2.10:22 vulnerable="true"`})

	observations := []aylmeri.Observation{banner, web}
	verify := func(c aylmeri.Claim) error {
		for _, o := range observations {
			for _, id := range c.Evidence {
				if o.Evidence == id && o.Subject == c.Subject &&
					o.Fields[c.Predicate] == c.Value && c.Value != "" {
					return nil
				}
			}
		}
		return fmt.Errorf("no cited observation supports %s %s=%q — "+
			"a banner never proves a CVE", c.Subject, c.Predicate, c.Value)
	}
	m, err := build(scope, events, verify)
	if err != nil {
		panic(err) // synthetic events above are well-formed by construction
	}
	m.Demo = true
	m.ScopeHash = "synthetic"
	m.HarnessHash = "synthetic"
	m.ModelName = "synthetic"
	m.Task = "Identify the scoped services from evidence only."
	m.Started = events[0].Time
	m.Evidence = []EvidenceView{
		{ID: "synthetic-evidence-1", Kinds: "tcp", Bytes: len("SSH-2.0-OpenSSH_9.6\n"),
			Preview: "SSH-2.0-OpenSSH_9.6\n"},
		{ID: "synthetic-evidence-2", Kinds: "http", Bytes: len("HTTP/1.1 200 OK\n"),
			Preview: "HTTP/1.1 200 OK\n"},
	}
	m.Report = "Synthetic demo — no run is loaded, so there is no report.\n\n" +
		"Open a recorded run with its scope file and this tab shows the\n" +
		"core's Markdown report, which adds no facts of its own."
	return m
}
