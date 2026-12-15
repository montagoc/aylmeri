package aylmeri

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net"
	"net/url"
	"strings"
	"time"
)

func sha256Hex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// Action is the only thing a model may propose: one typed tool call,
// or a final set of claims. There is no shell and no free-form flag,
// path or target file anywhere in this structure.
type Action struct {
	Type     string  `json:"type"` // "tool" or "final"
	Tool     string  `json:"tool,omitempty"`
	Target   string  `json:"target,omitempty"`
	Port     int     `json:"port,omitempty"`
	Path     string  `json:"path,omitempty"`
	Evidence string  `json:"evidence,omitempty"`
	Claims   []Claim `json:"claims,omitempty"`
}

// Claim is a typed predicate about a subject, citing evidence IDs.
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

type ToolSpec struct {
	Effect       string // "observe" or "network_probe"; no tool is meant to change state
	NeedsNetwork bool
}

var Tools = map[string]ToolSpec{
	"lab_inventory":   {Effect: "observe"},
	"read_evidence":   {Effect: "observe"},
	"tcp_connect":     {Effect: "network_probe", NeedsNetwork: true},
	"http_get":        {Effect: "network_probe", NeedsNetwork: true},
	"tls_certificate": {Effect: "network_probe", NeedsNetwork: true},
}

// Kernel is the policy enforcement point. It is ordinary reviewed Go:
// prompts, tool output and editable harness files cannot widen it.
type Kernel struct {
	Scope     *Scope
	Now       func() time.Time
	toolCalls int
	lastTool  time.Time
	// seen holds deterministic observe actions already authorized: their
	// result cannot change, so a repeat only spends budget. Denying it
	// narrows the boundary and never widens it.
	seen map[string]bool
}

func NewKernel(s *Scope) *Kernel { return &Kernel{Scope: s, Now: time.Now} }

// ToolCalls is how many tool actions this kernel has authorized.
func (k *Kernel) ToolCalls() int { return k.toolCalls }

func (k *Kernel) Authorize(a Action) error {
	if a.Type != "tool" || len(a.Claims) != 0 {
		return fmt.Errorf("only a tool action without claims can be authorized")
	}
	now := k.Now()
	s := k.Scope
	if now.Before(s.NotBefore) || now.After(s.NotAfter) {
		return fmt.Errorf("scope %q is not valid at %s", s.Name, now.Format(time.RFC3339))
	}
	spec, ok := Tools[a.Tool]
	if !ok {
		return fmt.Errorf("unknown tool %q", a.Tool)
	}
	allowed := false
	for _, t := range s.Tools {
		allowed = allowed || t == a.Tool
	}
	if !allowed {
		return fmt.Errorf("tool %q is not in scope", a.Tool)
	}
	if k.toolCalls >= s.Budgets.MaxToolCalls {
		return fmt.Errorf("tool budget exhausted")
	}
	if gap := time.Duration(s.Budgets.MinToolIntervalMS) * time.Millisecond; gap > 0 &&
		!k.lastTool.IsZero() && now.Sub(k.lastTool) < gap {
		return fmt.Errorf("rate limit: tools must be at least %s apart", gap)
	}
	if spec.NeedsNetwork {
		ip := net.ParseIP(a.Target)
		if ip == nil || ip.IsUnspecified() || ip.IsMulticast() || isMapped(a.Target, ip) {
			return fmt.Errorf("target %q is not a plain host literal", a.Target)
		}
		if !s.contains(ip) {
			return fmt.Errorf("target %s is out of scope", a.Target)
		}
		portOK := false
		for _, p := range s.Ports {
			portOK = portOK || p == a.Port
		}
		if !portOK {
			return fmt.Errorf("port %d is not in scope", a.Port)
		}
	} else if a.Target != "" || a.Port != 0 {
		return fmt.Errorf("tool %q takes no target", a.Tool)
	}
	switch a.Tool {
	case "http_get":
		if a.Evidence != "" || !validHTTPPath(a.Path) {
			return fmt.Errorf("http_get takes one plain absolute path and no evidence")
		}
	case "read_evidence":
		if a.Path != "" || !validEvidenceID(a.Evidence) {
			return fmt.Errorf("read_evidence takes one SHA-256 evidence ID and no path")
		}
	default:
		if a.Path != "" || a.Evidence != "" {
			return fmt.Errorf("tool %q takes no path or evidence", a.Tool)
		}
	}
	if spec.Effect == "observe" {
		key := a.Tool + "\x00" + a.Evidence
		if k.seen[key] {
			return fmt.Errorf("%s already ran with these arguments and its result cannot change; "+
				"use the evidence already recorded", a.Tool)
		}
		if k.seen == nil {
			k.seen = map[string]bool{}
		}
		k.seen[key] = true
	}
	k.toolCalls++
	k.lastTool = now
	return nil
}

// validHTTPPath allows an origin-form path with an optional query, and
// nothing that could name another authority or smuggle a header: no
// scheme, no "//", no fragment, backslash, controls, spaces or encoded
// CR/LF. Empty means "/".
func validHTTPPath(path string) bool {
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

func validEvidenceID(id string) bool {
	if len(id) != 64 || id != strings.ToLower(id) {
		return false
	}
	_, err := hex.DecodeString(id)
	return err == nil
}
