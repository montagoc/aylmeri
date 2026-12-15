// Package action defines the only things a model may propose during a
// task: one typed tool call, or a final set of claims. There is no
// shell, no free-form flag and no file path anywhere in these types.
package action

import (
	"encoding/hex"
	"fmt"
	"net/url"
	"sort"
	"strings"
)

// Action is one proposal from a model.
type Action struct {
	Type     string  `json:"type"` // "tool" or "final"
	Tool     string  `json:"tool,omitempty"`
	Target   string  `json:"target,omitempty"`
	Port     int     `json:"port,omitempty"`
	Path     string  `json:"path,omitempty"`
	Evidence string  `json:"evidence,omitempty"`
	Claims   []Claim `json:"claims,omitempty"`
}

// Claim is a typed statement about a subject that cites evidence IDs.
// A claim that the verifier supports is shown to the user as a finding.
// Free prose is never a claim.
type Claim struct {
	Predicate string   `json:"predicate"`
	Subject   string   `json:"subject"`
	Value     string   `json:"value"`
	Evidence  []string `json:"evidence"`
}

// Observation is a fact extracted deterministically from one artifact.
type Observation struct {
	Evidence string            `json:"evidence"`
	Kind     string            `json:"kind"`
	Subject  string            `json:"subject"`
	Fields   map[string]string `json:"fields"`
}

// Effect says what a tool does to the world.
const (
	EffectRead  = "read"  // reads what Aylmeri already holds; touches nothing
	EffectProbe = "probe" // connects to a target; never meant to change it
)

// Spec describes one built-in tool: what it needs and what it does.
type Spec struct {
	Name    string
	Title   string // short human name
	Summary string // one plain sentence for someone new to the tool
	Effect  string
	// Which arguments the tool takes. Anything else must be empty.
	Target   bool // a target address and a port
	Path     bool // an HTTP path
	Evidence bool // one evidence ID
}

// Network reports whether the tool contacts a target.
func (s Spec) Network() bool { return s.Effect == EffectProbe }

var specs = map[string]Spec{
	"scope_summary": {Name: "scope_summary", Title: "Scope summary", Effect: EffectRead,
		Summary: "Lists the targets, ports and tools the current scope allows. Contacts nothing."},
	"read_evidence": {Name: "read_evidence", Title: "Read evidence", Effect: EffectRead, Evidence: true,
		Summary: "Re-reads one piece of evidence already recorded in this task. Contacts nothing."},
	"tcp_connect": {Name: "tcp_connect", Title: "TCP connect", Effect: EffectProbe, Target: true,
		Summary: "Opens one TCP connection to a host and port and records whatever the service says first."},
	"http_get": {Name: "http_get", Title: "HTTP GET", Effect: EffectProbe, Target: true, Path: true,
		Summary: "Requests one page over plain HTTP and records the status, the Server header and the body. Redirects are not followed."},
	"tls_certificate": {Name: "tls_certificate", Title: "TLS certificate", Effect: EffectProbe, Target: true,
		Summary: "Connects with TLS and records the certificate the server presents. The certificate is recorded, never trusted."},
}

// aliases maps names recorded by earlier versions to today's names.
var aliases = map[string]string{"lab_inventory": "scope_summary"}

// Canonical returns today's name for a tool name, resolving old names.
func Canonical(name string) string {
	if c, ok := aliases[name]; ok {
		return c
	}
	return name
}

// Lookup finds a tool by its current or an earlier name.
func Lookup(name string) (Spec, bool) {
	s, ok := specs[Canonical(name)]
	return s, ok
}

// Names lists every built-in tool, sorted.
func Names() []string {
	out := make([]string, 0, len(specs))
	for name := range specs {
		out = append(out, name)
	}
	sort.Strings(out)
	return out
}

// Specs lists every built-in tool, sorted by name.
func Specs() []Spec {
	out := make([]Spec, 0, len(specs))
	for _, name := range Names() {
		out = append(out, specs[name])
	}
	return out
}

// CheckArgs verifies that a tool action carries exactly the arguments
// its tool takes. It says nothing about whether the target is allowed;
// that is the scope's decision.
func CheckArgs(a Action) error {
	spec, ok := Lookup(a.Tool)
	if !ok {
		return fmt.Errorf("unknown tool %q", a.Tool)
	}
	if !spec.Target && (a.Target != "" || a.Port != 0) {
		return fmt.Errorf("tool %q takes no target", a.Tool)
	}
	switch {
	case spec.Path:
		if a.Evidence != "" || !ValidHTTPPath(a.Path) {
			return fmt.Errorf("%s takes one plain absolute path and no evidence", a.Tool)
		}
	case spec.Evidence:
		if a.Path != "" || !ValidEvidenceID(a.Evidence) {
			return fmt.Errorf("%s takes one SHA-256 evidence ID and no path", a.Tool)
		}
	default:
		if a.Path != "" || a.Evidence != "" {
			return fmt.Errorf("tool %q takes no path or evidence", a.Tool)
		}
	}
	return nil
}

// ValidHTTPPath allows an origin-form path with an optional query, and
// nothing that could name another authority or smuggle a header: no
// scheme, no "//", no fragment, backslash, controls, spaces or encoded
// CR/LF. Empty means "/".
func ValidHTTPPath(path string) bool {
	if path == "" {
		return true
	}
	if len(path) > 2048 || !strings.HasPrefix(path, "/") || strings.HasPrefix(path, "//") ||
		strings.ContainsAny(path, " \t\r\n\\#") {
		return false
	}
	lower := strings.ToLower(path)
	if strings.Contains(lower, "%0d") || strings.Contains(lower, "%0a") || strings.Contains(lower, "%00") {
		return false
	}
	for _, r := range path {
		if r < 0x21 || r > 0x7e {
			return false
		}
	}
	u, err := url.ParseRequestURI(path)
	return err == nil && u.Scheme == "" && u.Host == "" && u.Fragment == ""
}

// ValidEvidenceID reports whether id is a lower-case hex SHA-256.
func ValidEvidenceID(id string) bool {
	if len(id) != 64 || id != strings.ToLower(id) {
		return false
	}
	_, err := hex.DecodeString(id)
	return err == nil
}

// HostPort joins a host and port, bracketing IPv6.
func HostPort(host string, port int) string {
	if strings.Contains(host, ":") {
		return fmt.Sprintf("[%s]:%d", host, port)
	}
	return fmt.Sprintf("%s:%d", host, port)
}

// Describe renders one proposal in a line.
func Describe(a Action) string {
	if a.Type == "final" {
		return fmt.Sprintf("finish with %d claim(s)", len(a.Claims))
	}
	s := a.Tool
	if a.Target != "" {
		s += " " + HostPort(a.Target, a.Port)
	}
	if a.Path != "" {
		s += " " + a.Path
	}
	if a.Evidence != "" {
		id := a.Evidence
		if len(id) == 64 {
			id = id[:12] + "…"
		}
		s += " " + id
	}
	return s
}
