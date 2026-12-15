// Package hosts builds the host inventory. It stores nothing of its
// own about a host except the user's notes: every other fact is taken
// from an evidence item or a task record and carries that source.
//
// Three kinds of statement are kept apart and never merged:
//
//   - what a tool reported (a port state, a banner, a version string);
//   - what a tool guessed (an operating system match with the tool's
//     own confidence);
//   - what a model concluded in a task, with whether Aylmeri could
//     match it to recorded evidence.
//
// Nothing here is inferred. A host has no role, operating system or
// neighbour unless a source says so, and the only links between hosts
// are traceroute hops a scanner recorded, labelled as exactly that.
package hosts

import (
	"net"
	"net/netip"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/montagoc/aylmeri/internal/action"
	"github.com/montagoc/aylmeri/internal/evidence"
)

// Source says where a fact came from.
type Source struct {
	Kind string    `json:"kind"` // "evidence" or "task"
	ID   string    `json:"id"`
	Name string    `json:"name"`
	Tool string    `json:"tool,omitempty"`
	At   time.Time `json:"at"`
}

// Fact is a value with every source that reported it.
type Fact struct {
	Value   string   `json:"value"`
	Sources []Source `json:"sources"`
}

// Report is what one source said about one port.
type Report struct {
	Source  Source `json:"source"`
	State   string `json:"state,omitempty"`
	Service string `json:"service,omitempty"`
	Product string `json:"product,omitempty"`
	Version string `json:"version,omitempty"`
	Extra   string `json:"extra,omitempty"`
}

// Service is one port on a host. The top-level values are those of the
// most recent report; Reports holds all of them, and Differs is set
// when sources disagree about the state or the software.
type Service struct {
	Proto   string   `json:"proto"`
	Port    int      `json:"port"`
	State   string   `json:"state"`
	Service string   `json:"service,omitempty"`
	Product string   `json:"product,omitempty"`
	Version string   `json:"version,omitempty"`
	Extra   string   `json:"extra,omitempty"`
	Reports []Report `json:"reports"`
	Differs bool     `json:"differs,omitempty"`
}

// OSGuess is a tool's guess at the operating system.
type OSGuess struct {
	Name     string `json:"name"`
	Accuracy int    `json:"accuracy,omitempty"`
	Source   Source `json:"source"`
}

// Finding is an issue a scanner reported.
type Finding struct {
	Title       string   `json:"title"`
	Severity    string   `json:"severity"`
	Port        int      `json:"port,omitempty"`
	Proto       string   `json:"proto,omitempty"`
	Ref         string   `json:"ref,omitempty"`
	CVEs        []string `json:"cves,omitempty"`
	Description string   `json:"description,omitempty"`
	Solution    string   `json:"solution,omitempty"`
	Source      Source   `json:"source"`
}

// Observation is something one of Aylmeri's own task actions recorded.
type Observation struct {
	Kind     string            `json:"kind"` // tcp, http, tls
	Subject  string            `json:"subject"`
	Fields   map[string]string `json:"fields"`
	Evidence string            `json:"evidence"` // SHA-256 of the raw output in the task record
	Source   Source            `json:"source"`
}

// Conclusion is a statement a model made at the end of a task. It is
// the model's interpretation. Verified says whether Aylmeri matched it
// to an observation the model cited; it does not make it true.
type Conclusion struct {
	Predicate string `json:"predicate"`
	Subject   string `json:"subject"`
	Value     string `json:"value"`
	Verified  bool   `json:"verified"`
	Model     string `json:"model,omitempty"`
	Source    Source `json:"source"`
}

// Note is something the user wrote about a host.
type Note struct {
	ID   string    `json:"id"`
	At   time.Time `json:"at"`
	Text string    `json:"text"`
}

// Host is everything recorded about one address or name.
type Host struct {
	Address string `json:"address"`
	Family  string `json:"family"` // ipv4, ipv6, or name when a source gave only a name
	Group   string `json:"group"`  // the address range it falls in; a grouping for display, not a network

	State        string        `json:"state,omitempty"` // as most recently reported
	Hostnames    []Fact        `json:"hostnames,omitempty"`
	MACs         []Fact        `json:"macs,omitempty"`
	OS           []OSGuess     `json:"os,omitempty"`
	Services     []Service     `json:"services,omitempty"`
	Findings     []Finding     `json:"findings,omitempty"`
	Observations []Observation `json:"observations,omitempty"`
	Conclusions  []Conclusion  `json:"conclusions,omitempty"`
	Sources      []Source      `json:"sources"`
	Notes        []Note        `json:"notes,omitempty"`

	FirstSeen time.Time `json:"first_seen"`
	LastSeen  time.Time `json:"last_seen"`
}

// Row is a host reduced to what the table shows.
type Row struct {
	Address   string    `json:"address"`
	Family    string    `json:"family"`
	Group     string    `json:"group"`
	State     string    `json:"state,omitempty"`
	Name      string    `json:"name,omitempty"`
	Names     int       `json:"names"`
	Open      int       `json:"open"`
	Ports     []int     `json:"ports,omitempty"` // open ports, at most 12
	OS        string    `json:"os,omitempty"`    // the top guess, shown as a guess
	OSSure    int       `json:"os_accuracy,omitempty"`
	Findings  int       `json:"findings"`
	Worst     string    `json:"worst,omitempty"` // highest severity a scanner reported
	Sources   int       `json:"sources"`
	SourceIDs []string  `json:"source_ids"`
	Notes     int       `json:"notes"`
	Differs   bool      `json:"differs,omitempty"`
	FirstSeen time.Time `json:"first_seen"`
	LastSeen  time.Time `json:"last_seen"`
}

// Link is a traceroute hop a scanner recorded: on the way to To, the
// reply at TTL came from From's successor. It shows the path one scan's
// packets took, at that moment, from the scanning machine. It is not a
// statement about how the hosts are wired together.
type Link struct {
	From   string `json:"from"` // "" is the scanning machine
	To     string `json:"to"`
	TTL    int    `json:"ttl"`
	Dest   string `json:"dest"`
	Source Source `json:"source"`
}

// Group is a set of hosts whose addresses share a range.
type Group struct {
	Label string `json:"label"`
	Hosts int    `json:"hosts"`
}

// Inventory is the whole picture at one moment.
type Inventory struct {
	Hosts  []Host  `json:"hosts"`
	Links  []Link  `json:"links"`
	Groups []Group `json:"groups"`
}

// TaskRecord is what the inventory needs from one recorded task.
type TaskRecord struct {
	ID           string
	Name         string
	Model        string
	At           time.Time
	Observations []action.Observation
	Claims       []TaskClaim
}

// TaskClaim is a model's claim and whether it was matched to evidence.
type TaskClaim struct {
	Claim    action.Claim
	Verified bool
}

// Key normalises an address or name so the same host is always found
// under the same key. It resolves nothing.
func Key(s string) string {
	s = strings.TrimSpace(strings.Trim(strings.TrimSpace(s), "[]"))
	if a, err := netip.ParseAddr(s); err == nil {
		return a.Unmap().WithZone("").String()
	}
	return strings.ToLower(strings.TrimSuffix(s, "."))
}

func family(key string) string {
	a, err := netip.ParseAddr(key)
	switch {
	case err != nil:
		return "name"
	case a.Is4():
		return "ipv4"
	default:
		return "ipv6"
	}
}

// groupOf names the /24 (IPv4) or /64 (IPv6) an address falls in.
func groupOf(key string) string {
	a, err := netip.ParseAddr(key)
	if err != nil {
		return "Names without an address"
	}
	bits := 24
	if a.Is6() {
		bits = 64
	}
	p, err := a.Prefix(bits)
	if err != nil {
		return key
	}
	return p.String()
}

type builder struct {
	hosts map[string]*Host
	links []Link
	seen  map[string]bool
}

func (b *builder) host(addr string, src Source) *Host {
	key := Key(addr)
	if key == "" {
		return nil
	}
	h, ok := b.hosts[key]
	if !ok {
		h = &Host{Address: key, Family: family(key), Group: groupOf(key), FirstSeen: src.At, LastSeen: src.At}
		b.hosts[key] = h
	}
	if src.At.Before(h.FirstSeen) {
		h.FirstSeen = src.At
	}
	if src.At.After(h.LastSeen) {
		h.LastSeen = src.At
	}
	for _, s := range h.Sources {
		if s.Kind == src.Kind && s.ID == src.ID {
			return h
		}
	}
	h.Sources = append(h.Sources, src)
	return h
}

func addFact(list []Fact, value string, src Source) []Fact {
	value = strings.TrimSpace(value)
	if value == "" {
		return list
	}
	for i := range list {
		if strings.EqualFold(list[i].Value, value) {
			for _, s := range list[i].Sources {
				if s.Kind == src.Kind && s.ID == src.ID {
					return list
				}
			}
			list[i].Sources = append(list[i].Sources, src)
			return list
		}
	}
	return append(list, Fact{Value: value, Sources: []Source{src}})
}

func (h *Host) report(proto string, port int, r Report) {
	proto = strings.ToLower(strings.TrimSpace(proto))
	if proto == "" {
		proto = "tcp"
	}
	var svc *Service
	for i := range h.Services {
		if h.Services[i].Port == port && h.Services[i].Proto == proto {
			svc = &h.Services[i]
		}
	}
	if svc == nil {
		h.Services = append(h.Services, Service{Proto: proto, Port: port})
		svc = &h.Services[len(h.Services)-1]
	}
	for _, prev := range svc.Reports {
		if prev.State != "" && r.State != "" && prev.State != r.State {
			svc.Differs = true
		}
		if prev.Product != "" && r.Product != "" && (prev.Product != r.Product || prev.Version != "" && r.Version != "" && prev.Version != r.Version) {
			svc.Differs = true
		}
	}
	svc.Reports = append(svc.Reports, r)
	// Sources arrive oldest first, so the latest non-empty value wins.
	if r.State != "" {
		svc.State = r.State
	}
	if r.Service != "" {
		svc.Service = r.Service
	}
	if r.Product != "" {
		svc.Product, svc.Version = r.Product, r.Version
	}
	if r.Extra != "" {
		svc.Extra = r.Extra
	}
}

// splitSubject takes "host:port" or "host:port/path" apart.
func splitSubject(subject string) (host string, port int, ok bool) {
	hostport := subject
	if !strings.HasPrefix(subject, "[") {
		if i := strings.IndexByte(subject, '/'); i >= 0 {
			hostport = subject[:i]
		}
	} else if i := strings.Index(subject, "]"); i >= 0 {
		if j := strings.IndexByte(subject[i:], '/'); j >= 0 {
			hostport = subject[:i+j]
		}
	}
	h, p, err := net.SplitHostPort(hostport)
	if err != nil {
		return "", 0, false
	}
	n, err := strconv.Atoi(p)
	if err != nil || n < 1 || n > 65535 || h == "" {
		return "", 0, false
	}
	return h, n, true
}

// Build assembles the inventory from evidence (oldest first) and task
// records, then attaches the user's notes.
func Build(items []evidence.Item, tasks []TaskRecord, notes map[string][]Note) Inventory {
	b := &builder{hosts: map[string]*Host{}, seen: map[string]bool{}}

	for _, it := range items {
		if it.Parsed == nil {
			continue
		}
		src := Source{Kind: "evidence", ID: it.ID, Name: it.Name, Tool: it.Tool, At: it.Imported}
		for _, o := range it.Parsed.Hosts {
			h := b.host(o.Address, src)
			if h == nil {
				continue
			}
			if o.State != "" {
				h.State = o.State
			}
			for _, n := range o.Hostnames {
				h.Hostnames = addFact(h.Hostnames, n, src)
			}
			if o.MAC != "" {
				mac := o.MAC
				if o.Vendor != "" {
					mac += " (" + o.Vendor + ")"
				}
				h.MACs = addFact(h.MACs, mac, src)
			}
			for _, g := range o.OS {
				if g.Name != "" {
					h.OS = append(h.OS, OSGuess{Name: g.Name, Accuracy: g.Accuracy, Source: src})
				}
			}
			for _, p := range o.Ports {
				h.report(p.Proto, p.Port, Report{Source: src, State: p.State, Service: p.Service, Product: p.Product, Version: p.Version, Extra: p.Extra})
			}
		}
		for _, f := range it.Parsed.Findings {
			h := b.host(f.Host, src)
			if h == nil {
				continue
			}
			h.Findings = append(h.Findings, Finding{Title: f.Title, Severity: f.Severity, Port: f.Port, Proto: f.Proto, Ref: f.Ref,
				CVEs: f.CVEs, Description: f.Description, Solution: f.Solution, Source: src})
		}
		// Traceroute: hops sorted by TTL for each destination.
		byDest := map[string][]evidence.HopObs{}
		var order []string
		for _, hop := range it.Parsed.Hops {
			d := Key(hop.To)
			if _, ok := byDest[d]; !ok {
				order = append(order, d)
			}
			byDest[d] = append(byDest[d], hop)
		}
		for _, dest := range order {
			hops := byDest[dest]
			sort.SliceStable(hops, func(i, j int) bool { return hops[i].TTL < hops[j].TTL })
			prev := ""
			for _, hop := range hops {
				to := Key(hop.Address)
				key := src.ID + "|" + prev + "|" + to
				if to != prev && !b.seen[key] {
					b.seen[key] = true
					b.links = append(b.links, Link{From: prev, To: to, TTL: hop.TTL, Dest: dest, Source: src})
				}
				prev = to
			}
		}
	}

	for _, t := range tasks {
		src := Source{Kind: "task", ID: t.ID, Name: t.Name, Tool: "Aylmeri task", At: t.At}
		for _, o := range t.Observations {
			if o.Kind != "tcp" && o.Kind != "http" && o.Kind != "tls" {
				continue
			}
			host, port, ok := splitSubject(o.Subject)
			if !ok {
				continue
			}
			h := b.host(host, src)
			if h == nil {
				continue
			}
			h.Observations = append(h.Observations, Observation{Kind: o.Kind, Subject: o.Subject, Fields: o.Fields, Evidence: o.Evidence, Source: src})
			// An answer on a TCP port is an observed open port. What the
			// service is stays whatever the recorded fields say.
			r := Report{Source: src, State: "open"}
			switch o.Kind {
			case "http":
				r.Service, r.Product = "http", o.Fields["server"]
			case "tls":
				r.Service = "tls"
				r.Extra = o.Fields["tls_subject"]
			case "tcp":
				r.Extra = firstLine(o.Fields["banner"])
			}
			h.report("tcp", port, r)
			h.State = "up"
		}
		for _, c := range t.Claims {
			host, _, ok := splitSubject(c.Claim.Subject)
			if !ok {
				host = c.Claim.Subject
			}
			key := Key(host)
			h, known := b.hosts[key]
			if !known {
				continue // a conclusion alone never creates a host
			}
			h.Conclusions = append(h.Conclusions, Conclusion{Predicate: c.Claim.Predicate, Subject: c.Claim.Subject, Value: c.Claim.Value,
				Verified: c.Verified, Model: t.Model, Source: src})
		}
	}

	inv := Inventory{Hosts: make([]Host, 0, len(b.hosts)), Links: b.links}
	if inv.Links == nil {
		inv.Links = []Link{}
	}
	groups := map[string]int{}
	for key, h := range b.hosts {
		sort.Slice(h.Services, func(i, j int) bool {
			if h.Services[i].Port != h.Services[j].Port {
				return h.Services[i].Port < h.Services[j].Port
			}
			return h.Services[i].Proto < h.Services[j].Proto
		})
		sort.SliceStable(h.OS, func(i, j int) bool { return h.OS[i].Accuracy > h.OS[j].Accuracy })
		sort.SliceStable(h.Findings, func(i, j int) bool {
			return severityRank(h.Findings[i].Severity) > severityRank(h.Findings[j].Severity)
		})
		h.Notes = notes[key]
		groups[h.Group]++
		inv.Hosts = append(inv.Hosts, *h)
	}
	sort.Slice(inv.Hosts, func(i, j int) bool { return Less(inv.Hosts[i].Address, inv.Hosts[j].Address) })
	for label, n := range groups {
		inv.Groups = append(inv.Groups, Group{Label: label, Hosts: n})
	}
	sort.Slice(inv.Groups, func(i, j int) bool { return Less(prefixAddr(inv.Groups[i].Label), prefixAddr(inv.Groups[j].Label)) })
	return inv
}

func firstLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexAny(s, "\r\n"); i >= 0 {
		s = s[:i]
	}
	if len(s) > 200 {
		s = s[:200] + "…"
	}
	return s
}

func prefixAddr(label string) string {
	if i := strings.IndexByte(label, '/'); i >= 0 {
		return label[:i]
	}
	return label
}

// Less orders addresses numerically (IPv4, then IPv6), then names.
func Less(a, b string) bool {
	pa, ea := netip.ParseAddr(a)
	pb, eb := netip.ParseAddr(b)
	switch {
	case ea == nil && eb == nil:
		if pa.Is4() != pb.Is4() {
			return pa.Is4()
		}
		return pa.Less(pb)
	case ea == nil:
		return true
	case eb == nil:
		return false
	}
	return a < b
}

func severityRank(s string) int {
	switch s {
	case "critical":
		return 4
	case "high":
		return 3
	case "medium":
		return 2
	case "low":
		return 1
	}
	return 0
}

// Summarize reduces a host to its table row.
func (h *Host) Summarize() Row {
	r := Row{Address: h.Address, Family: h.Family, Group: h.Group, State: h.State, Names: len(h.Hostnames), Findings: len(h.Findings),
		Sources: len(h.Sources), Notes: len(h.Notes), FirstSeen: h.FirstSeen, LastSeen: h.LastSeen}
	if len(h.Hostnames) > 0 {
		r.Name = h.Hostnames[0].Value
	}
	r.SourceIDs = make([]string, 0, len(h.Sources))
	for _, src := range h.Sources {
		r.SourceIDs = append(r.SourceIDs, src.ID)
	}
	for _, s := range h.Services {
		if s.Differs {
			r.Differs = true
		}
		if s.State == "open" {
			r.Open++
			if len(r.Ports) < 12 {
				r.Ports = append(r.Ports, s.Port)
			}
		}
	}
	if len(h.OS) > 0 {
		r.OS, r.OSSure = h.OS[0].Name, h.OS[0].Accuracy
	}
	for _, f := range h.Findings {
		if severityRank(f.Severity) > severityRank(r.Worst) || r.Worst == "" {
			r.Worst = f.Severity
		}
	}
	return r
}

// Rows summarises every host.
func (inv *Inventory) Rows() []Row {
	out := make([]Row, 0, len(inv.Hosts))
	for i := range inv.Hosts {
		out = append(out, inv.Hosts[i].Summarize())
	}
	return out
}

// Find returns one host by address or name.
func (inv *Inventory) Find(addr string) (Host, bool) {
	key := Key(addr)
	i := sort.Search(len(inv.Hosts), func(i int) bool { return !Less(inv.Hosts[i].Address, key) })
	if i < len(inv.Hosts) && inv.Hosts[i].Address == key {
		return inv.Hosts[i], true
	}
	return Host{}, false
}

// Text describes a host in plain text for attaching to a conversation.
// It says where each line came from and labels guesses and model
// conclusions as what they are.
func (h *Host) Text() string {
	var b strings.Builder
	w := func(format string, args ...string) {
		b.WriteString(format)
		for _, a := range args {
			b.WriteString(a)
		}
		b.WriteByte('\n')
	}
	w("Host ", h.Address)
	if h.State != "" {
		w("State as last reported: ", h.State)
	}
	for _, n := range h.Hostnames {
		w("Name: ", n.Value, "  [", sourceNames(n.Sources), "]")
	}
	for _, m := range h.MACs {
		w("MAC: ", m.Value, "  [", sourceNames(m.Sources), "]")
	}
	for _, g := range h.OS {
		acc := ""
		if g.Accuracy > 0 {
			acc = " (" + strconv.Itoa(g.Accuracy) + "% by the tool's own estimate)"
		}
		w("Operating system guess by ", toolOr(g.Source), ": ", g.Name, acc, "  [", g.Source.Name, "]")
	}
	if len(h.Services) > 0 {
		w("Ports reported:")
	}
	for _, s := range h.Services {
		line := "  " + strconv.Itoa(s.Port) + "/" + s.Proto + " " + s.State
		for _, part := range []string{s.Service, s.Product, s.Version, s.Extra} {
			if part != "" {
				line += " " + part
			}
		}
		var names []string
		for _, r := range s.Reports {
			names = append(names, r.Source.Name)
		}
		if s.Differs {
			line += "  (sources disagree)"
		}
		w(line, "  [", strings.Join(uniq(names), "; "), "]")
	}
	if len(h.Findings) > 0 {
		w("Issues reported by scanners (the scanner's own rating):")
	}
	for _, f := range h.Findings {
		line := "  " + f.Severity + ": " + f.Title
		if f.Port > 0 {
			line += " (port " + strconv.Itoa(f.Port) + ")"
		}
		if len(f.CVEs) > 0 {
			line += " " + strings.Join(f.CVEs, ", ")
		}
		w(line, "  [", f.Source.Name, "]")
	}
	if len(h.Conclusions) > 0 {
		w("Conclusions a model reached in tasks (interpretation, not observation):")
	}
	for _, c := range h.Conclusions {
		status := "not matched to evidence"
		if c.Verified {
			status = "matched to recorded evidence"
		}
		w("  ", c.Subject, " ", c.Predicate, " = ", c.Value, " (", status, ")  [", c.Source.Name, "]")
	}
	for _, n := range h.Notes {
		w("Note by the user: ", n.Text)
	}
	return b.String()
}

func toolOr(s Source) string {
	if s.Tool != "" {
		return s.Tool
	}
	return "the tool"
}

func sourceNames(src []Source) string {
	names := make([]string, 0, len(src))
	for _, s := range src {
		names = append(names, s.Name)
	}
	return strings.Join(uniq(names), "; ")
}

func uniq(in []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, s := range in {
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out
}
