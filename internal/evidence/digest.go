package evidence

import (
	"fmt"
	"strconv"
	"strings"
)

// HasDigest reports whether Aylmeri read hosts or findings out of the
// item, so that a compact description of them can stand in for the
// original when the original is large.
func (it *Item) HasDigest() bool {
	return it.Parsed != nil && (len(it.Parsed.Hosts) > 0 || len(it.Parsed.Findings) > 0)
}

// Digest describes what was read out of the item, in plain text, for a
// model to analyse. It repeats what the file says and adds nothing. It
// stops at max bytes and reports whether it had to.
func (it *Item) Digest(max int) (text string, truncated bool) {
	var b strings.Builder
	line := func(format string, args ...any) bool {
		s := fmt.Sprintf(format, args...)
		if b.Len()+len(s)+1 > max {
			truncated = true
			return false
		}
		b.WriteString(s)
		b.WriteByte('\n')
		return true
	}
	p := it.Parsed
	line("What Aylmeri read out of %s (%s). Original: %d bytes, SHA-256 %s.", it.Name, FormatNames[it.Format], it.Size, it.SHA256)
	if p == nil {
		return b.String(), false
	}
	if p.Scanner != "" {
		line("Produced by: %s", p.Scanner)
	}
	if p.Command != "" {
		line("Command, as the file records it: %s", p.Command)
	}
	if p.Started != "" {
		line("Started: %s", p.Started)
	}
	line("Summary: %s", p.Summary)
	for _, e := range it.ParseErrors {
		if !line("Not read: %s", e) {
			return b.String(), true
		}
	}
	for _, h := range p.Hosts {
		head := "Host " + h.Address
		if len(h.Hostnames) > 0 {
			head += " (" + strings.Join(h.Hostnames, ", ") + ")"
		}
		if h.State != "" {
			head += " " + h.State
		}
		if h.MAC != "" {
			head += " MAC " + h.MAC
			if h.Vendor != "" {
				head += " (" + h.Vendor + ")"
			}
		}
		if !line("%s", head) {
			return b.String(), true
		}
		for _, g := range h.OS {
			acc := ""
			if g.Accuracy > 0 {
				acc = ", " + strconv.Itoa(g.Accuracy) + "% by the tool's own estimate"
			}
			if !line("  operating system guess by the tool%s: %s", acc, g.Name) {
				return b.String(), true
			}
		}
		for _, pt := range h.Ports {
			s := "  " + strconv.Itoa(pt.Port) + "/" + pt.Proto + " " + pt.State
			for _, part := range []string{pt.Service, pt.Product, pt.Version} {
				if part != "" {
					s += " " + part
				}
			}
			if pt.Extra != "" {
				s += " (" + pt.Extra + ")"
			}
			if !line("%s", s) {
				return b.String(), true
			}
		}
	}
	if len(p.Hops) > 0 {
		if !line("Traceroute hops recorded by the scanner (the path its packets took, not a network map):") {
			return b.String(), true
		}
		for _, hop := range p.Hops {
			if !line("  to %s, hop %d: %s", hop.To, hop.TTL, hop.Address) {
				return b.String(), true
			}
		}
	}
	if len(p.Findings) > 0 {
		if !line("Issues the scanner reported, with the scanner's own rating:") {
			return b.String(), true
		}
	}
	for _, f := range p.Findings {
		s := "  " + f.Severity + ": " + f.Title + " on " + f.Host
		if f.Port > 0 {
			s += ":" + strconv.Itoa(f.Port)
		}
		if len(f.CVEs) > 0 {
			s += " [" + strings.Join(f.CVEs, ", ") + "]"
		}
		if f.Ref != "" {
			s += " (" + f.Ref + ")"
		}
		if !line("%s", s) {
			return b.String(), true
		}
	}
	if p.Clipped {
		line("The file holds more hosts or findings than Aylmeri reads from one file.")
	}
	return b.String(), truncated
}
