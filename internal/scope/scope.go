// Package scope holds the boundary a person sets for a task (which
// hosts, which ports, which tools, for how long) and the deterministic
// check that every proposed action must pass before it can run.
//
// Nothing a model writes, and nothing a tool returns, can change the
// outcome of that check. It is ordinary Go.
package scope

import (
	"encoding/json"
	"fmt"
	"net"
	"strings"
	"time"

	"github.com/montagoc/aylmeri/internal/action"
	"github.com/montagoc/aylmeri/internal/safeio"
	"github.com/montagoc/aylmeri/internal/tools"
)

// Scope is the boundary for a task, written by a person. It accepts IP
// addresses and CIDR ranges only: no hostnames, so there is no DNS
// answer that could move a name to a different machine.
type Scope struct {
	Version       int       `json:"version"`
	Name          string    `json:"name"`
	Authorization string    `json:"authorization"`
	NotBefore     time.Time `json:"not_before"`
	NotAfter      time.Time `json:"not_after"`
	Targets       []string  `json:"targets"`
	Ports         []int     `json:"ports"`
	Tools         []string  `json:"tools"`
	Budgets       Budgets   `json:"budgets"`

	nets []*net.IPNet
	ips  []net.IP
}

// Budgets are the limits of one task.
type Budgets struct {
	MaxToolCalls      int   `json:"max_tool_calls"`
	MaxModelCalls     int   `json:"max_model_calls"`
	MaxOutputBytes    int64 `json:"max_output_bytes"`
	ToolTimeoutMS     int   `json:"tool_timeout_ms"`
	MinToolIntervalMS int   `json:"min_tool_interval_ms"`
}

// DefaultBudgets are sensible limits for a new scope.
func DefaultBudgets() Budgets {
	return Budgets{MaxToolCalls: 20, MaxModelCalls: 24, MaxOutputBytes: 16384,
		ToolTimeoutMS: 3000, MinToolIntervalMS: 250}
}

const maxScopeBytes = 64 << 10

// Load reads and validates a scope file.
func Load(path string) (*Scope, error) {
	data, err := safeio.ReadLimited(path, maxScopeBytes)
	if err != nil {
		return nil, err
	}
	return Parse(data)
}

// Parse validates scope JSON.
func Parse(data []byte) (*Scope, error) {
	var s Scope
	if err := safeio.DecodeStrict(data, maxScopeBytes, &s); err != nil {
		return nil, fmt.Errorf("scope: %w", err)
	}
	if err := s.Validate(); err != nil {
		return nil, err
	}
	return &s, nil
}

// Validate checks the scope and prepares it for use.
func (s *Scope) Validate() error {
	if s.Version != 1 {
		return fmt.Errorf("scope: version must be 1")
	}
	if strings.TrimSpace(s.Name) == "" || strings.TrimSpace(s.Authorization) == "" ||
		len(s.Name) > 128 || len(s.Authorization) > 1024 {
		return fmt.Errorf("scope: name and authorization are required and bounded")
	}
	if s.NotBefore.IsZero() || s.NotAfter.IsZero() || !s.NotAfter.After(s.NotBefore) {
		return fmt.Errorf("scope: invalid validity window")
	}
	if len(s.Targets) == 0 || len(s.Ports) == 0 || len(s.Tools) == 0 ||
		len(s.Targets) > 256 || len(s.Ports) > 256 {
		return fmt.Errorf("scope: targets, ports and tools are required and bounded")
	}
	s.nets, s.ips = nil, nil
	seenTargets := map[string]bool{}
	for _, target := range s.Targets {
		if seenTargets[target] {
			return fmt.Errorf("scope: duplicate target %q", target)
		}
		seenTargets[target] = true
		if ip := net.ParseIP(target); ip != nil {
			if ip.IsUnspecified() || ip.IsMulticast() || isMapped(target, ip) {
				return fmt.Errorf("scope: target %q is not a plain host address", target)
			}
			s.ips = append(s.ips, ip)
			continue
		}
		addr, n, err := net.ParseCIDR(target)
		if err != nil {
			return fmt.Errorf("scope: target %q is not an IP address or CIDR range", target)
		}
		ones, bits := n.Mask.Size()
		if ones == 0 || !addr.Equal(n.IP) || isMapped(target, addr) ||
			n.Contains(net.IPv4zero) || n.Contains(net.IPv6unspecified) ||
			n.Contains(net.ParseIP("224.0.0.1")) || n.Contains(net.ParseIP("ff02::1")) ||
			(bits == 32 && ones < 8) || (bits == 128 && ones < 16) {
			return fmt.Errorf("scope: range %q is not written in canonical form or is too broad", target)
		}
		s.nets = append(s.nets, n)
	}
	seen := map[int]bool{}
	for _, p := range s.Ports {
		if p < 1 || p > 65535 || seen[p] {
			return fmt.Errorf("scope: invalid or duplicate port %d", p)
		}
		seen[p] = true
	}
	seenTools := map[string]bool{}
	for _, tool := range s.Tools {
		canon := action.Canonical(tool)
		if _, ok := action.Lookup(tool); !ok || seenTools[canon] {
			return fmt.Errorf("scope: unknown or duplicate tool %q", tool)
		}
		seenTools[canon] = true
	}
	b := s.Budgets
	if b.MaxToolCalls < 1 || b.MaxToolCalls > 1000 || b.MaxModelCalls < 1 ||
		b.MaxModelCalls > 1000 || b.MaxOutputBytes < 1 ||
		b.MaxOutputBytes > 1<<20 || b.ToolTimeoutMS < 1 || b.ToolTimeoutMS > 30000 ||
		b.MinToolIntervalMS < 0 || b.MinToolIntervalMS > 60000 {
		return fmt.Errorf("scope: limits out of range")
	}
	return nil
}

// isMapped rejects IPv4-mapped IPv6 spellings (::ffff:127.0.0.1), so one
// host has one spelling in scope files, actions and evidence.
func isMapped(text string, ip net.IP) bool {
	return strings.Contains(text, ":") && ip.To4() != nil
}

// Contains reports whether an address is inside the scope's targets.
func (s *Scope) Contains(ip net.IP) bool {
	for _, allowed := range s.ips {
		if allowed.Equal(ip) {
			return true
		}
	}
	for _, n := range s.nets {
		if n.Contains(ip) {
			return true
		}
	}
	return false
}

// ContainsAddress is Contains for an address in text form.
func (s *Scope) ContainsAddress(addr string) bool {
	ip := net.ParseIP(addr)
	return ip != nil && s.Contains(ip)
}

// AllowsPort reports whether a port is listed.
func (s *Scope) AllowsPort(port int) bool {
	for _, p := range s.Ports {
		if p == port {
			return true
		}
	}
	return false
}

// AllowsTool reports whether a tool is listed, under any of its names.
func (s *Scope) AllowsTool(name string) bool {
	canon := action.Canonical(name)
	for _, t := range s.Tools {
		if action.Canonical(t) == canon {
			return true
		}
	}
	return false
}

// OnlyLiteralTargets reports whether every target is a single address.
func (s *Scope) OnlyLiteralTargets() bool { return len(s.nets) == 0 }

// ActiveAt reports whether the validity window covers t.
func (s *Scope) ActiveAt(t time.Time) bool {
	return !t.Before(s.NotBefore) && !t.After(s.NotAfter)
}

// Hash identifies the exact scope a task ran under.
func (s *Scope) Hash() string {
	data, _ := json.Marshal(s)
	return safeio.SHA256Hex(data)
}

// ToolEnv is the read-only view of the scope that tools may see.
func (s *Scope) ToolEnv(readEvidence func(string) ([]byte, error)) tools.Env {
	return tools.Env{
		Timeout:        time.Duration(s.Budgets.ToolTimeoutMS) * time.Millisecond,
		MaxOutputBytes: s.Budgets.MaxOutputBytes,
		ScopeName:      s.Name, Targets: s.Targets, Ports: s.Ports, Tools: s.Tools,
		ReadEvidence: readEvidence,
	}
}
