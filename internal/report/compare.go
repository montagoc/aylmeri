package report

import (
	"fmt"
	"sort"
	"strings"

	"github.com/montagoc/aylmeri/internal/evidence"
)

// Side names one of the two evidence items being compared.
type Side struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Tool     string `json:"tool,omitempty"`
	Imported string `json:"imported"`
	SHA256   string `json:"sha256"`
	Format   string `json:"format"`
}

// PortChange is one open port that differs between the two assessments.
// Change is "new", "closed" or "changed".
type PortChange struct {
	Change  string `json:"change"`
	Host    string `json:"host"`
	Proto   string `json:"proto"`
	Port    int    `json:"port"`
	Before  string `json:"before,omitempty"`
	After   string `json:"after,omitempty"`
	Service string `json:"service,omitempty"`
}

// FindingChange is a finding that appears on only one side.
type FindingChange struct {
	Host     string   `json:"host,omitempty"`
	Title    string   `json:"title"`
	Severity string   `json:"severity,omitempty"`
	Port     int      `json:"port,omitempty"`
	Ref      string   `json:"ref,omitempty"`
	CVEs     []string `json:"cves,omitempty"`
}

// TextDiff lists the lines that differ when both items are text and at
// least one has no structured parse. Every line is shown at most once.
type TextDiff struct {
	Comparable   bool     `json:"comparable"`
	Identical    bool     `json:"identical"`
	Added        []string `json:"added,omitempty"`
	Removed      []string `json:"removed,omitempty"`
	AddedCount   int      `json:"added_count"`
	RemovedCount int      `json:"removed_count"`
	Truncated    bool     `json:"truncated,omitempty"`
}

// Comparison is the deterministic difference between two imported
// assessments. Nothing in it is inferred beyond what the parsers read.
type Comparison struct {
	Left              Side            `json:"left"`
	Right             Side            `json:"right"`
	NewHosts          []string        `json:"new_hosts"`
	RemovedHosts      []string        `json:"removed_hosts"`
	UnchangedHosts    int             `json:"unchanged_hosts"`
	NewPorts          []PortChange    `json:"new_ports"`
	ClosedPorts       []PortChange    `json:"closed_ports"`
	ChangedServices   []PortChange    `json:"changed_services"`
	NewFindings       []FindingChange `json:"new_findings"`
	ResolvedFindings  []FindingChange `json:"resolved_findings"`
	UnchangedFindings int             `json:"unchanged_findings"`
	Text              *TextDiff       `json:"text,omitempty"`
	Notes             []string        `json:"notes"`
}

func side(it evidence.Item) Side {
	return Side{ID: it.ID, Name: it.Name, Tool: it.Tool, Imported: it.Imported.Format("2006-01-02 15:04 UTC"),
		SHA256: it.SHA256, Format: evidence.FormatNames[it.Format]}
}

type portKey struct {
	host  string
	proto string
	port  int
}

func describePort(p evidence.PortObs) string {
	parts := []string{p.State}
	if p.Service != "" {
		parts = append(parts, p.Service)
	}
	if p.Product != "" || p.Version != "" {
		parts = append(parts, strings.TrimSpace(p.Product+" "+p.Version))
	}
	return strings.Join(parts, " ")
}

func findingKey(f evidence.FindingObs) string {
	return strings.ToLower(strings.TrimSpace(f.Host + "|" + f.Title + "|" + f.Severity))
}

// TextReader returns the stored text of an evidence item, bounded. It
// may be nil when only parsed scan output needs comparing.
type TextReader func(id string, max int) (string, error)

// Compare lists the differences between two evidence items. For parsed
// scan output it compares hosts, open ports, observed services and
// findings. For plain text and configuration files it compares lines.
func Compare(left, right evidence.Item, readText TextReader) Comparison {
	c := Comparison{Left: side(left), Right: side(right),
		NewHosts: []string{}, RemovedHosts: []string{},
		NewPorts: []PortChange{}, ClosedPorts: []PortChange{}, ChangedServices: []PortChange{},
		NewFindings: []FindingChange{}, ResolvedFindings: []FindingChange{}, Notes: []string{}}
	if left.SHA256 != "" && left.SHA256 == right.SHA256 {
		c.Notes = append(c.Notes, "The two files are byte-for-byte identical.")
	}
	if structured(left) && structured(right) {
		compareParsed(&c, left, right)
		return c
	}
	if structured(left) || structured(right) {
		c.Notes = append(c.Notes, fmt.Sprintf("Only one of the two items has structured scan data (%s). Hosts, ports and findings cannot be compared item by item; the line comparison below is shown instead.", orNone(left, right)))
	}
	c.Text = compareText(left, right, readText)
	return c
}

func structured(it evidence.Item) bool {
	return it.Parsed != nil && (len(it.Parsed.Hosts) > 0 || len(it.Parsed.Findings) > 0 || len(it.Parsed.Hops) > 0)
}

func orNone(left, right evidence.Item) string {
	if !structured(left) {
		return "left: " + left.Name
	}
	return "right: " + right.Name
}

func compareParsed(c *Comparison, left, right evidence.Item) {
	lHosts := map[string]evidence.HostObs{}
	rHosts := map[string]evidence.HostObs{}
	for _, h := range left.Parsed.Hosts {
		lHosts[h.Address] = h
	}
	for _, h := range right.Parsed.Hosts {
		rHosts[h.Address] = h
	}
	for addr := range rHosts {
		if _, ok := lHosts[addr]; !ok {
			c.NewHosts = append(c.NewHosts, addr)
		} else {
			c.UnchangedHosts++
		}
	}
	for addr := range lHosts {
		if _, ok := rHosts[addr]; !ok {
			c.RemovedHosts = append(c.RemovedHosts, addr)
		}
	}
	sort.Strings(c.NewHosts)
	sort.Strings(c.RemovedHosts)

	portsOf := func(h evidence.HostObs) map[portKey]evidence.PortObs {
		m := map[portKey]evidence.PortObs{}
		for _, p := range h.Ports {
			k := portKey{host: h.Address, proto: p.Proto, port: p.Port}
			// A later observation of the same port replaces an earlier one.
			m[k] = p
		}
		return m
	}
	allHosts := map[string]bool{}
	for a := range lHosts {
		allHosts[a] = true
	}
	for a := range rHosts {
		allHosts[a] = true
	}
	addrs := make([]string, 0, len(allHosts))
	for a := range allHosts {
		addrs = append(addrs, a)
	}
	sort.Strings(addrs)
	for _, addr := range addrs {
		lp := portsOf(lHosts[addr])
		rp := portsOf(rHosts[addr])
		keys := map[portKey]bool{}
		for k := range lp {
			keys[k] = true
		}
		for k := range rp {
			keys[k] = true
		}
		ks := make([]portKey, 0, len(keys))
		for k := range keys {
			ks = append(ks, k)
		}
		sort.Slice(ks, func(i, j int) bool {
			if ks[i].host != ks[j].host {
				return ks[i].host < ks[j].host
			}
			if ks[i].port != ks[j].port {
				return ks[i].port < ks[j].port
			}
			return ks[i].proto < ks[j].proto
		})
		for _, k := range ks {
			l, lok := lp[k]
			r, rok := rp[k]
			lopen, ropen := lok && l.State == "open", rok && r.State == "open"
			switch {
			case ropen && !lopen:
				c.NewPorts = append(c.NewPorts, PortChange{Change: "new", Host: k.host, Proto: k.proto, Port: k.port,
					After: describePort(r), Service: r.Service})
			case lopen && !ropen && lok:
				c.ClosedPorts = append(c.ClosedPorts, PortChange{Change: "closed", Host: k.host, Proto: k.proto, Port: k.port,
					Before: describePort(l), Service: l.Service})
			case lopen && ropen:
				if l.Service != r.Service || l.Product != r.Product || l.Version != r.Version {
					c.ChangedServices = append(c.ChangedServices, PortChange{Change: "changed", Host: k.host, Proto: k.proto, Port: k.port,
						Before: describePort(l), After: describePort(r), Service: r.Service})
				}
			}
		}
	}

	lFind := map[string]evidence.FindingObs{}
	rFind := map[string]evidence.FindingObs{}
	for _, f := range left.Parsed.Findings {
		lFind[findingKey(f)] = f
	}
	for _, f := range right.Parsed.Findings {
		rFind[findingKey(f)] = f
	}
	for k, f := range rFind {
		if _, ok := lFind[k]; !ok {
			c.NewFindings = append(c.NewFindings, toFindingChange(f))
		} else {
			c.UnchangedFindings++
		}
	}
	for k, f := range lFind {
		if _, ok := rFind[k]; !ok {
			c.ResolvedFindings = append(c.ResolvedFindings, toFindingChange(f))
		}
	}
	sortFindings(c.NewFindings)
	sortFindings(c.ResolvedFindings)
}

func toFindingChange(f evidence.FindingObs) FindingChange {
	return FindingChange{Host: f.Host, Title: f.Title, Severity: f.Severity, Port: f.Port, Ref: f.Ref, CVEs: f.CVEs}
}

func sortFindings(list []FindingChange) {
	sort.Slice(list, func(i, j int) bool {
		if list[i].Host != list[j].Host {
			return list[i].Host < list[j].Host
		}
		if list[i].Title != list[j].Title {
			return list[i].Title < list[j].Title
		}
		return list[i].Severity < list[j].Severity
	})
}

func compareText(left, right evidence.Item, readText TextReader) *TextDiff {
	d := &TextDiff{Comparable: left.Text && right.Text}
	if !d.Comparable {
		return d
	}
	if left.SHA256 != "" && left.SHA256 == right.SHA256 {
		d.Identical = true
		return d
	}
	// The parsers bound what they read; so does this.
	const maxBytes = 8 << 20
	if readText != nil {
		l, _ := readText(left.ID, maxBytes)
		r, _ := readText(right.ID, maxBytes)
		lCount, rCount := map[string]int{}, map[string]int{}
		for _, ln := range strings.Split(strings.ReplaceAll(l, "\r\n", "\n"), "\n") {
			lCount[ln]++
		}
		for _, ln := range strings.Split(strings.ReplaceAll(r, "\r\n", "\n"), "\n") {
			rCount[ln]++
		}
		const maxLines = 200
		counts := map[string]int{}
		for ln, n := range rCount {
			if n > lCount[ln] {
				counts[ln] = n - lCount[ln]
			}
		}
		lines := keysSorted(counts)
		for _, ln := range lines {
			if d.AddedCount >= maxLines {
				d.Truncated = true
				break
			}
			if strings.TrimSpace(ln) == "" {
				continue
			}
			d.Added = append(d.Added, ln)
			d.AddedCount++
		}
		counts = map[string]int{}
		for ln, n := range lCount {
			if n > rCount[ln] {
				counts[ln] = n - rCount[ln]
			}
		}
		for _, ln := range keysSorted(counts) {
			if d.RemovedCount >= maxLines {
				d.Truncated = true
				break
			}
			if strings.TrimSpace(ln) == "" {
				continue
			}
			d.Removed = append(d.Removed, ln)
			d.RemovedCount++
		}
	}
	return d
}

func keysSorted(m map[string]int) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
