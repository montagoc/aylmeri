package aylmeri

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"os"
	"strings"
	"time"
)

// decodeStrict decodes one JSON value and nothing else: unknown fields,
// trailing data and oversized input are all errors.
func decodeStrict(data []byte, max int, v any) error {
	if len(data) > max {
		return fmt.Errorf("input is %d bytes, limit %d", len(data), max)
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return err
	}
	if _, err := dec.Token(); err != io.EOF {
		return fmt.Errorf("trailing data after JSON value")
	}
	return nil
}

func readLimited(path string, max int64) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, max+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > max {
		return nil, fmt.Errorf("%s exceeds %d bytes", path, max)
	}
	return data, nil
}

// Scope is the human-authored boundary (a JSON file with an
// authorization note, not a cryptographic signature) for a run. The MVP accepts IP
// literals and CIDRs only: no hostnames, so there is no DNS to rebind.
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

type Budgets struct {
	MaxToolCalls      int   `json:"max_tool_calls"`
	MaxModelCalls     int   `json:"max_model_calls"`
	MaxOutputBytes    int64 `json:"max_output_bytes"`
	ToolTimeoutMS     int   `json:"tool_timeout_ms"`
	MinToolIntervalMS int   `json:"min_tool_interval_ms"`
}

func LoadScope(path string) (*Scope, error) {
	data, err := readLimited(path, 64<<10)
	if err != nil {
		return nil, err
	}
	var s Scope
	if err := decodeStrict(data, 64<<10, &s); err != nil {
		return nil, fmt.Errorf("scope: %w", err)
	}
	if err := s.Validate(); err != nil {
		return nil, err
	}
	return &s, nil
}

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
				return fmt.Errorf("scope: target %q is not a plain host literal", target)
			}
			s.ips = append(s.ips, ip)
			continue
		}
		addr, n, err := net.ParseCIDR(target)
		if err != nil {
			return fmt.Errorf("scope: target %q is not an IP literal or CIDR", target)
		}
		ones, bits := n.Mask.Size()
		if ones == 0 || !addr.Equal(n.IP) || isMapped(target, addr) ||
			n.Contains(net.IPv4zero) || n.Contains(net.IPv6unspecified) ||
			n.Contains(net.ParseIP("224.0.0.1")) || n.Contains(net.ParseIP("ff02::1")) ||
			(bits == 32 && ones < 8) || (bits == 128 && ones < 16) {
			return fmt.Errorf("scope: CIDR %q is non-canonical or too broad for a lab", target)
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
		if _, ok := Tools[tool]; !ok || seenTools[tool] {
			return fmt.Errorf("scope: unknown or duplicate tool %q", tool)
		}
		seenTools[tool] = true
	}
	b := s.Budgets
	if b.MaxToolCalls < 1 || b.MaxToolCalls > 1000 || b.MaxModelCalls < 1 ||
		b.MaxModelCalls > 1000 || b.MaxOutputBytes < 1 ||
		b.MaxOutputBytes > 1<<20 || b.ToolTimeoutMS < 1 || b.ToolTimeoutMS > 30000 ||
		b.MinToolIntervalMS < 0 || b.MinToolIntervalMS > 60000 {
		return fmt.Errorf("scope: budgets out of range")
	}
	return nil
}

// isMapped rejects IPv4-mapped IPv6 spellings (::ffff:127.0.0.1), so one
// host has one spelling in scope files, actions and evidence.
func isMapped(text string, ip net.IP) bool {
	return strings.Contains(text, ":") && ip.To4() != nil
}

func (s *Scope) contains(ip net.IP) bool {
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

func (s *Scope) Hash() string {
	data, _ := json.Marshal(s)
	return sha256Hex(data)
}
