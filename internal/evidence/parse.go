package evidence

import (
	"bufio"
	"bytes"
	"encoding/csv"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"io"
	"net"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"
)

// Formats Aylmeri recognises. Anything else is kept as text or as an
// unread binary file.
const (
	FormatNmapXML  = "nmap-xml"
	FormatNmapGrep = "nmap-grepable"
	FormatNessus   = "nessus"
	FormatMasscan  = "masscan-json"
	FormatNuclei   = "nuclei-jsonl"
	FormatJSON     = "json"
	FormatJSONL    = "jsonl"
	FormatCSV      = "csv"
	FormatXML      = "xml"
	FormatLog      = "log"
	FormatConfig   = "config"
	FormatText     = "text"
	FormatUnknown  = "binary"
)

// FormatNames gives each format a plain name for the interface.
var FormatNames = map[string]string{
	FormatNmapXML: "Nmap XML", FormatNmapGrep: "Nmap grepable output", FormatNessus: "Nessus export",
	FormatMasscan: "masscan JSON", FormatNuclei: "Nuclei results", FormatJSON: "JSON", FormatJSONL: "JSON lines",
	FormatCSV: "CSV table", FormatXML: "XML", FormatLog: "Log", FormatConfig: "Configuration file",
	FormatText: "Text", FormatUnknown: "Not text",
}

// Bounds on what is read out of one file.
const (
	maxHosts    = 20000
	maxPorts    = 4096 // per host
	maxFindings = 50000
	maxField    = 2000
	maxErrors   = 50
)

// Parsed is what Aylmeri could read out of a file. Every value in it
// is a copy of something the file says; nothing is inferred.
type Parsed struct {
	Summary  string       `json:"summary"`
	Scanner  string       `json:"scanner,omitempty"` // the producing program and version, as the file states
	Command  string       `json:"command,omitempty"` // the command line, as the file states
	Started  string       `json:"started,omitempty"`
	Hosts    []HostObs    `json:"hosts,omitempty"`
	Findings []FindingObs `json:"findings,omitempty"`
	Hops     []HopObs     `json:"hops,omitempty"`
	Columns  []string     `json:"columns,omitempty"`
	Rows     int          `json:"rows,omitempty"`
	Lines    int          `json:"lines,omitempty"`
	Clipped  bool         `json:"clipped,omitempty"` // a bound above was reached
}

// HostObs is one host as a file reports it.
type HostObs struct {
	Address   string    `json:"address"`
	Hostnames []string  `json:"hostnames,omitempty"`
	MAC       string    `json:"mac,omitempty"`
	Vendor    string    `json:"vendor,omitempty"`
	State     string    `json:"state,omitempty"` // up, down, unknown
	OS        []OSGuess `json:"os,omitempty"`
	Ports     []PortObs `json:"ports,omitempty"`
}

// OSGuess is a scanner's guess at an operating system. It is a guess
// by the tool, with the tool's own confidence, never a confirmed fact.
type OSGuess struct {
	Name     string `json:"name"`
	Accuracy int    `json:"accuracy,omitempty"` // percent, as the tool reports
}

// PortObs is one port as a file reports it.
type PortObs struct {
	Proto   string `json:"proto"`
	Port    int    `json:"port"`
	State   string `json:"state"`
	Service string `json:"service,omitempty"`
	Product string `json:"product,omitempty"`
	Version string `json:"version,omitempty"`
	Extra   string `json:"extra,omitempty"`
}

// FindingObs is one issue as a scanner reports it.
type FindingObs struct {
	Host        string   `json:"host"`
	Port        int      `json:"port,omitempty"`
	Proto       string   `json:"proto,omitempty"`
	Title       string   `json:"title"`
	Severity    string   `json:"severity"` // info, low, medium, high, critical: the tool's own rating
	Ref         string   `json:"ref,omitempty"`
	CVEs        []string `json:"cves,omitempty"`
	Description string   `json:"description,omitempty"`
	Solution    string   `json:"solution,omitempty"`
}

// HopObs is one traceroute hop a scanner recorded on the way to a host.
type HopObs struct {
	To      string `json:"to"`
	TTL     int    `json:"ttl"`
	Address string `json:"address"`
}

// Result is the outcome of reading one file.
type Result struct {
	Format string
	Tool   string
	Text   bool
	Parsed *Parsed
	Errors []string
}

func (r *Result) problem(format string, args ...any) {
	if len(r.Errors) < maxErrors {
		r.Errors = append(r.Errors, fmt.Sprintf(format, args...))
	} else if len(r.Errors) == maxErrors {
		r.Errors = append(r.Errors, "More problems were found and are not listed.")
	}
}

func clip(s string) string {
	s = strings.TrimSpace(strings.ToValidUTF8(s, "\uFFFD"))
	if len(s) > maxField {
		s = s[:maxField]
		for len(s) > 0 && !utf8.ValidString(s) {
			s = s[:len(s)-1]
		}
		s += "…"
	}
	return s
}

// IsText reports whether data reads as text.
func IsText(data []byte) bool {
	probe := data
	if len(probe) > 1<<20 {
		probe = probe[:1<<20]
		for len(probe) > 0 && !utf8.Valid(probe) && len(data)-len(probe) < 4+(1<<20) && len(probe) > (1<<20)-4 {
			probe = probe[:len(probe)-1]
		}
	}
	return utf8.Valid(probe) && bytes.IndexByte(probe, 0) < 0
}

// Parse works out what a file is and reads what it can from it. It
// never fails: a file it cannot read structure from is still described.
func Parse(name string, data []byte) Result {
	r := Result{Text: IsText(data)}
	if !r.Text {
		r.Format = FormatUnknown
		r.Parsed = &Parsed{Summary: "Not a text file. The original is kept unchanged with its hash."}
		return r
	}
	ext := strings.ToLower(filepath.Ext(name))
	head := data
	if len(head) > 4096 {
		head = head[:4096]
	}
	trim := bytes.TrimLeft(bytes.TrimPrefix(head, []byte("\xef\xbb\xbf")), " \t\r\n")
	lines := bytes.Count(data, []byte("\n"))
	if len(data) > 0 && data[len(data)-1] != '\n' {
		lines++
	}

	switch {
	case bytes.HasPrefix(trim, []byte("<")) && (bytes.Contains(head, []byte("<nmaprun")) || bytes.Contains(head, []byte("<!DOCTYPE nmaprun"))):
		r.Format, r.Tool = FormatNmapXML, "nmap"
		r.Parsed = parseNmapXML(data, &r)
	case bytes.HasPrefix(trim, []byte("<")) && bytes.Contains(head, []byte("<NessusClientData_v2")):
		r.Format, r.Tool = FormatNessus, "nessus"
		r.Parsed = parseNessus(data, &r)
	case bytes.HasPrefix(trim, []byte("# Nmap")) && bytes.Contains(data, []byte("\nHost: ")):
		r.Format, r.Tool = FormatNmapGrep, "nmap"
		r.Parsed = parseNmapGrep(data, &r)
	case bytes.HasPrefix(trim, []byte("<")) && (ext == ".xml" || bytes.HasPrefix(trim, []byte("<?xml"))):
		r.Format = FormatXML
		r.Parsed = parseXMLShape(data, &r)
	case bytes.HasPrefix(trim, []byte("[")) || bytes.HasPrefix(trim, []byte("{")):
		parseJSONish(data, ext, &r)
	case ext == ".jsonl" || ext == ".ndjson":
		parseJSONish(data, ext, &r)
	case ext == ".csv" || ext == ".tsv":
		r.Format = FormatCSV
		r.Parsed = parseCSV(data, ext == ".tsv", &r)
	}
	if r.Parsed == nil {
		switch ext {
		case ".log":
			r.Format = FormatLog
		case ".conf", ".cfg", ".ini", ".cnf", ".yaml", ".yml", ".toml", ".properties", ".env":
			r.Format = FormatConfig
		default:
			r.Format = FormatText
		}
		r.Parsed = &Parsed{Summary: plural(lines, "line") + " of text. Nothing was read out of it automatically."}
	}
	r.Parsed.Lines = lines
	if r.Tool == "" {
		r.Tool = guessTool(name, head)
	}
	return r
}

func plural(n int, word string) string {
	if n == 1 {
		return "1 " + word
	}
	return strconv.Itoa(n) + " " + word + "s"
}

// guessTool names the producing program only when the file says so in
// its first lines.
func guessTool(name string, head []byte) string {
	h := strings.ToLower(string(head))
	switch {
	case strings.Contains(h, "starting nmap") || strings.Contains(h, "nmap scan report for"):
		return "nmap"
	case strings.Contains(h, "- nikto v"):
		return "nikto"
	case strings.Contains(h, "gobuster v"):
		return "gobuster"
	case strings.Contains(h, "sqlmap") && strings.Contains(h, "legal disclaimer"):
		return "sqlmap"
	case strings.Contains(h, "wpscan"):
		return "wpscan"
	case strings.Contains(h, "hydra v") || strings.Contains(h, "# hydra"):
		return "hydra"
	}
	return ""
}

func validAddr(s string) bool { return net.ParseIP(s) != nil }

// ---------- Nmap XML ----------

type nmapRun struct {
	Scanner string     `xml:"scanner,attr"`
	Args    string     `xml:"args,attr"`
	Version string     `xml:"version,attr"`
	Start   string     `xml:"startstr,attr"`
	Hosts   []nmapHost `xml:"host"`
}

type nmapHost struct {
	Status struct {
		State string `xml:"state,attr"`
	} `xml:"status"`
	Addresses []struct {
		Addr   string `xml:"addr,attr"`
		Type   string `xml:"addrtype,attr"`
		Vendor string `xml:"vendor,attr"`
	} `xml:"address"`
	Hostnames []struct {
		Name string `xml:"name,attr"`
	} `xml:"hostnames>hostname"`
	Ports []struct {
		Proto string `xml:"protocol,attr"`
		Port  int    `xml:"portid,attr"`
		State struct {
			State string `xml:"state,attr"`
		} `xml:"state"`
		Service struct {
			Name    string `xml:"name,attr"`
			Product string `xml:"product,attr"`
			Version string `xml:"version,attr"`
			Extra   string `xml:"extrainfo,attr"`
			Tunnel  string `xml:"tunnel,attr"`
		} `xml:"service"`
	} `xml:"ports>port"`
	OS []struct {
		Name     string `xml:"name,attr"`
		Accuracy int    `xml:"accuracy,attr"`
	} `xml:"os>osmatch"`
	Hops []struct {
		TTL  int    `xml:"ttl,attr"`
		Addr string `xml:"ipaddr,attr"`
	} `xml:"trace>hop"`
}

func xmlDecoder(data []byte) *xml.Decoder {
	d := xml.NewDecoder(bytes.NewReader(data))
	d.Strict = false // scan files in the wild are not always tidy
	d.Entity = nil   // no entities beyond the five XML defines
	d.CharsetReader = func(label string, in io.Reader) (io.Reader, error) { return in, nil }
	return d
}

func parseNmapXML(data []byte, r *Result) *Parsed {
	p := &Parsed{}
	d := xmlDecoder(data)
	for {
		tok, err := d.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			r.problem("The XML stops being readable at byte %d: %v. Everything before that was read.", d.InputOffset(), err)
			break
		}
		se, ok := tok.(xml.StartElement)
		if !ok {
			continue
		}
		switch se.Name.Local {
		case "nmaprun":
			for _, a := range se.Attr {
				switch a.Name.Local {
				case "scanner":
					p.Scanner = clip(a.Value)
				case "version":
					p.Scanner = strings.TrimSpace(p.Scanner + " " + clip(a.Value))
				case "args":
					p.Command = clip(a.Value)
				case "startstr":
					p.Started = clip(a.Value)
				}
			}
		case "host":
			var h nmapHost
			if err := d.DecodeElement(&h, &se); err != nil {
				r.problem("One host entry could not be read (near byte %d): %v.", d.InputOffset(), err)
				continue
			}
			if len(p.Hosts) >= maxHosts {
				p.Clipped = true
				continue
			}
			obs := HostObs{State: clip(h.Status.State)}
			for _, a := range h.Addresses {
				switch a.Type {
				case "ipv4", "ipv6":
					if obs.Address == "" && validAddr(a.Addr) {
						obs.Address = a.Addr
					}
				case "mac":
					obs.MAC, obs.Vendor = clip(a.Addr), clip(a.Vendor)
				}
			}
			if obs.Address == "" {
				r.problem("A host entry without a usable IP address was skipped.")
				continue
			}
			for _, n := range h.Hostnames {
				if n.Name != "" {
					obs.Hostnames = append(obs.Hostnames, clip(n.Name))
				}
			}
			for _, pt := range h.Ports {
				if pt.Port < 1 || pt.Port > 65535 {
					r.problem("Host %s: a port entry with number %d was skipped.", obs.Address, pt.Port)
					continue
				}
				if len(obs.Ports) >= maxPorts {
					p.Clipped = true
					break
				}
				service := clip(pt.Service.Name)
				if pt.Service.Tunnel != "" && service != "" {
					service = clip(pt.Service.Tunnel) + "/" + service
				}
				obs.Ports = append(obs.Ports, PortObs{Proto: clip(pt.Proto), Port: pt.Port, State: clip(pt.State.State),
					Service: service, Product: clip(pt.Service.Product), Version: clip(pt.Service.Version), Extra: clip(pt.Service.Extra)})
			}
			for i, o := range h.OS {
				if i >= 5 {
					break
				}
				obs.OS = append(obs.OS, OSGuess{Name: clip(o.Name), Accuracy: o.Accuracy})
			}
			for _, hop := range h.Hops {
				if validAddr(hop.Addr) && len(p.Hops) < maxHosts {
					p.Hops = append(p.Hops, HopObs{To: obs.Address, TTL: hop.TTL, Address: hop.Addr})
				}
			}
			p.Hosts = append(p.Hosts, obs)
		}
	}
	p.Summary = hostSummary(p)
	return p
}

func hostSummary(p *Parsed) string {
	up, open := 0, 0
	for _, h := range p.Hosts {
		if h.State == "up" || h.State == "" {
			up++
		}
		for _, pt := range h.Ports {
			if pt.State == "open" {
				open++
			}
		}
	}
	s := plural(len(p.Hosts), "host")
	if up != len(p.Hosts) {
		s += fmt.Sprintf(" (%d up)", up)
	}
	s += ", " + plural(open, "open port")
	if len(p.Findings) > 0 {
		s += ", " + plural(len(p.Findings), "finding")
	}
	if p.Clipped {
		s += ". The file holds more than Aylmeri reads from one file"
	}
	return s
}

// ---------- Nmap grepable (-oG) ----------

func parseNmapGrep(data []byte, r *Result) *Parsed {
	p := &Parsed{Scanner: "nmap"}
	byAddr := map[string]int{}
	sc := bufio.NewScanner(bytes.NewReader(data))
	sc.Buffer(make([]byte, 0, 64<<10), 8<<20)
	n := 0
	for sc.Scan() {
		n++
		line := sc.Text()
		if strings.HasPrefix(line, "# Nmap") && p.Command == "" {
			if i := strings.Index(line, " as: "); i >= 0 {
				p.Command = clip(line[i+5:])
			}
			continue
		}
		if !strings.HasPrefix(line, "Host: ") {
			continue
		}
		fields := strings.Split(line, "\t")
		first := strings.Fields(strings.TrimPrefix(fields[0], "Host: "))
		if len(first) == 0 || !validAddr(first[0]) {
			r.problem("Line %d: no usable IP address after “Host:”.", n)
			continue
		}
		idx, seen := byAddr[first[0]]
		if !seen {
			if len(p.Hosts) >= maxHosts {
				p.Clipped = true
				continue
			}
			idx = len(p.Hosts)
			byAddr[first[0]] = idx
			h := HostObs{Address: first[0]}
			if len(first) > 1 {
				if name := strings.Trim(first[1], "()"); name != "" {
					h.Hostnames = []string{clip(name)}
				}
			}
			p.Hosts = append(p.Hosts, h)
		}
		h := &p.Hosts[idx]
		for _, f := range fields[1:] {
			switch {
			case strings.HasPrefix(f, "Status: "):
				h.State = clip(strings.ToLower(strings.TrimPrefix(f, "Status: ")))
			case strings.HasPrefix(f, "Ports: "):
				for _, entry := range strings.Split(strings.TrimPrefix(f, "Ports: "), ", ") {
					// port/state/protocol/owner/service/rpc/version/
					part := strings.Split(strings.TrimSpace(entry), "/")
					if len(part) < 3 {
						continue
					}
					num, err := strconv.Atoi(part[0])
					if err != nil || num < 1 || num > 65535 {
						r.problem("Line %d: port entry “%s” was skipped.", n, record(entry))
						continue
					}
					if len(h.Ports) >= maxPorts {
						p.Clipped = true
						break
					}
					po := PortObs{Port: num, State: clip(part[1]), Proto: clip(part[2])}
					if len(part) > 4 {
						po.Service = clip(part[4])
					}
					if len(part) > 6 {
						po.Product = clip(part[6])
					}
					h.Ports = append(h.Ports, po)
				}
			case strings.HasPrefix(f, "OS: "):
				h.OS = append(h.OS, OSGuess{Name: clip(strings.TrimPrefix(f, "OS: "))})
			}
		}
		if h.State == "" && len(h.Ports) > 0 {
			h.State = "up"
		}
	}
	if err := sc.Err(); err != nil {
		r.problem("Reading stopped after line %d: %v.", n, err)
	}
	p.Summary = hostSummary(p)
	return p
}

func record(s string) string {
	if len(s) > 60 {
		s = s[:60] + "…"
	}
	return s
}

// ---------- Nessus v2 ----------

type nessusHost struct {
	Name string `xml:"name,attr"`
	Tags []struct {
		Name  string `xml:"name,attr"`
		Value string `xml:",chardata"`
	} `xml:"HostProperties>tag"`
	Items []struct {
		Port        int      `xml:"port,attr"`
		Service     string   `xml:"svc_name,attr"`
		Proto       string   `xml:"protocol,attr"`
		Severity    int      `xml:"severity,attr"`
		PluginID    string   `xml:"pluginID,attr"`
		PluginName  string   `xml:"pluginName,attr"`
		Description string   `xml:"description"`
		Solution    string   `xml:"solution"`
		CVEs        []string `xml:"cve"`
	} `xml:"ReportItem"`
}

var nessusSeverity = []string{"info", "low", "medium", "high", "critical"}

func parseNessus(data []byte, r *Result) *Parsed {
	p := &Parsed{Scanner: "Nessus"}
	d := xmlDecoder(data)
	for {
		tok, err := d.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			r.problem("The XML stops being readable at byte %d: %v. Everything before that was read.", d.InputOffset(), err)
			break
		}
		se, ok := tok.(xml.StartElement)
		if !ok || se.Name.Local != "ReportHost" {
			continue
		}
		var h nessusHost
		if err := d.DecodeElement(&h, &se); err != nil {
			r.problem("One host entry could not be read (near byte %d): %v.", d.InputOffset(), err)
			continue
		}
		if len(p.Hosts) >= maxHosts {
			p.Clipped = true
			continue
		}
		obs := HostObs{State: "up"}
		for _, t := range h.Tags {
			v := clip(t.Value)
			switch t.Name {
			case "host-ip":
				if validAddr(v) {
					obs.Address = v
				}
			case "host-fqdn", "netbios-name":
				if v != "" {
					obs.Hostnames = append(obs.Hostnames, v)
				}
			case "mac-address":
				obs.MAC = strings.SplitN(v, "\n", 2)[0]
			case "operating-system":
				if v != "" {
					obs.OS = append(obs.OS, OSGuess{Name: strings.ReplaceAll(v, "\n", " or ")})
				}
			}
		}
		if obs.Address == "" && validAddr(h.Name) {
			obs.Address = h.Name
		}
		if obs.Address == "" {
			r.problem("Host “%s” has no IP address in the export and was skipped.", record(h.Name))
			continue
		}
		if !validAddr(h.Name) && h.Name != "" {
			obs.Hostnames = append(obs.Hostnames, clip(h.Name))
		}
		seen := map[string]bool{}
		for _, it := range h.Items {
			if it.Port > 0 && it.Port <= 65535 {
				key := it.Proto + "/" + strconv.Itoa(it.Port)
				if !seen[key] && len(obs.Ports) < maxPorts {
					seen[key] = true
					service := clip(it.Service)
					if service == "general" || strings.HasSuffix(service, "?") {
						service = strings.TrimSuffix(service, "?")
					}
					obs.Ports = append(obs.Ports, PortObs{Proto: clip(it.Proto), Port: it.Port, State: "open", Service: service})
				}
			}
			if it.PluginName == "" {
				continue
			}
			if len(p.Findings) >= maxFindings {
				p.Clipped = true
				continue
			}
			sev := "info"
			if it.Severity >= 0 && it.Severity < len(nessusSeverity) {
				sev = nessusSeverity[it.Severity]
			}
			f := FindingObs{Host: obs.Address, Port: it.Port, Proto: clip(it.Proto), Title: clip(it.PluginName), Severity: sev,
				Ref: "Nessus plugin " + clip(it.PluginID), Description: clip(it.Description), Solution: clip(it.Solution)}
			for i, c := range it.CVEs {
				if i >= 20 {
					break
				}
				f.CVEs = append(f.CVEs, clip(c))
			}
			p.Findings = append(p.Findings, f)
		}
		sort.Slice(obs.Ports, func(i, j int) bool { return obs.Ports[i].Port < obs.Ports[j].Port })
		p.Hosts = append(p.Hosts, obs)
	}
	p.Summary = hostSummary(p)
	return p
}

// ---------- Other XML ----------

func parseXMLShape(data []byte, r *Result) *Parsed {
	d := xmlDecoder(data)
	root, elements := "", 0
	for {
		tok, err := d.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			r.problem("The XML stops being readable at byte %d: %v.", d.InputOffset(), err)
			break
		}
		if se, ok := tok.(xml.StartElement); ok {
			if root == "" {
				root = se.Name.Local
			}
			elements++
		}
	}
	if root == "" {
		return nil
	}
	return &Parsed{Summary: fmt.Sprintf("XML document <%s> with %s. Aylmeri does not know this layout, so nothing was read out of it.", record(root), plural(elements, "element"))}
}

// ---------- JSON and JSON lines ----------

func parseJSONish(data []byte, ext string, r *Result) {
	trim := bytes.TrimSpace(bytes.TrimPrefix(data, []byte("\xef\xbb\xbf")))
	// masscan writes a JSON array that is often left unterminated or with
	// a trailing comma; read it element by element.
	if bytes.HasPrefix(trim, []byte("[")) {
		if p := parseMasscan(trim, r); p != nil {
			r.Format, r.Tool, r.Parsed = FormatMasscan, "masscan", p
			return
		}
		r.Errors = nil
	}
	if ext != ".jsonl" && ext != ".ndjson" && json.Valid(trim) {
		r.Format = FormatJSON
		var v any
		_ = json.Unmarshal(trim, &v)
		switch t := v.(type) {
		case []any:
			r.Parsed = &Parsed{Rows: len(t), Summary: "JSON list with " + plural(len(t), "entry") + ". Aylmeri does not know this layout, so nothing was read out of it."}
			r.Parsed.Summary = strings.Replace(r.Parsed.Summary, "entrys", "entries", 1)
		case map[string]any:
			keys := make([]string, 0, len(t))
			for k := range t {
				keys = append(keys, record(k))
			}
			sort.Strings(keys)
			if len(keys) > 40 {
				keys = keys[:40]
			}
			r.Parsed = &Parsed{Columns: keys, Summary: "JSON object with " + plural(len(t), "key") + ". Aylmeri does not know this layout, so nothing was read out of it."}
		default:
			r.Parsed = &Parsed{Summary: "A single JSON value."}
		}
		return
	}
	// One JSON value per line.
	p := &Parsed{}
	byHost := map[string]bool{}
	sc := bufio.NewScanner(bytes.NewReader(trim))
	sc.Buffer(make([]byte, 0, 64<<10), 16<<20)
	n, good, nuclei := 0, 0, 0
	for sc.Scan() {
		n++
		line := bytes.TrimSpace(sc.Bytes())
		if len(line) == 0 {
			continue
		}
		var rec struct {
			TemplateID string `json:"template-id"`
			Host       string `json:"host"`
			IP         string `json:"ip"`
			Port       any    `json:"port"`
			MatchedAt  string `json:"matched-at"`
			Info       *struct {
				Name           string `json:"name"`
				Severity       string `json:"severity"`
				Description    string `json:"description"`
				Remediation    string `json:"remediation"`
				Classification *struct {
					CVE any `json:"cve-id"`
				} `json:"classification"`
			} `json:"info"`
		}
		if err := json.Unmarshal(line, &rec); err != nil {
			if good == 0 && n > 3 {
				return // not JSON lines at all
			}
			r.problem("Line %d is not valid JSON and was skipped.", n)
			continue
		}
		good++
		if rec.TemplateID == "" || rec.Info == nil {
			continue
		}
		nuclei++
		if len(p.Findings) >= maxFindings {
			p.Clipped = true
			continue
		}
		addr := rec.IP
		if !validAddr(addr) {
			addr = hostOf(rec.Host)
		}
		if addr == "" {
			addr = hostOf(rec.MatchedAt)
		}
		if addr == "" {
			r.problem("Line %d: the result names no host and was skipped.", n)
			continue
		}
		f := FindingObs{Host: addr, Title: clip(rec.Info.Name), Severity: normalSeverity(rec.Info.Severity),
			Ref: "Nuclei template " + clip(rec.TemplateID), Description: clip(rec.Info.Description), Solution: clip(rec.Info.Remediation)}
		switch pv := rec.Port.(type) {
		case float64:
			f.Port = int(pv)
		case string:
			f.Port, _ = strconv.Atoi(pv)
		}
		if f.Port < 0 || f.Port > 65535 {
			f.Port = 0
		}
		if rec.Info.Classification != nil {
			switch cv := rec.Info.Classification.CVE.(type) {
			case string:
				if cv != "" {
					f.CVEs = []string{clip(cv)}
				}
			case []any:
				for _, c := range cv {
					if s, ok := c.(string); ok && len(f.CVEs) < 20 {
						f.CVEs = append(f.CVEs, clip(s))
					}
				}
			}
		}
		if f.Title == "" {
			f.Title = clip(rec.TemplateID)
		}
		p.Findings = append(p.Findings, f)
		if !byHost[addr] && len(p.Hosts) < maxHosts {
			byHost[addr] = true
			p.Hosts = append(p.Hosts, HostObs{Address: addr})
		}
	}
	if good == 0 {
		r.Errors = nil
		return
	}
	p.Rows = good
	if nuclei > 0 {
		r.Format, r.Tool = FormatNuclei, "nuclei"
		p.Summary = plural(len(p.Findings), "finding") + " on " + plural(len(p.Hosts), "host")
	} else {
		r.Format = FormatJSONL
		p.Summary = plural(good, "JSON record") + ", one per line. Aylmeri does not know this layout, so nothing was read out of it."
	}
	r.Parsed = p
}

// hostOf pulls the host out of "host", "host:port" or a URL, as text.
// A name is kept as a name; nothing is looked up.
func hostOf(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.Index(s, "://"); i >= 0 {
		s = s[i+3:]
	}
	if i := strings.IndexAny(s, "/?#"); i >= 0 {
		s = s[:i]
	}
	if h, _, err := net.SplitHostPort(s); err == nil {
		s = h
	}
	s = strings.Trim(s, "[]")
	if s == "" || len(s) > 253 || strings.ContainsAny(s, " \t\r\n\"'<>") {
		return ""
	}
	return strings.ToLower(s)
}

func normalSeverity(s string) string {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "critical":
		return "critical"
	case "high":
		return "high"
	case "medium", "moderate":
		return "medium"
	case "low":
		return "low"
	default:
		return "info"
	}
}

func parseMasscan(trim []byte, r *Result) *Parsed {
	d := json.NewDecoder(bytes.NewReader(trim))
	if tok, err := d.Token(); err != nil || tok != json.Delim('[') {
		return nil
	}
	p := &Parsed{Scanner: "masscan"}
	byAddr := map[string]int{}
	records := 0
	for d.More() {
		var rec struct {
			IP    string `json:"ip"`
			Ports []struct {
				Port   int    `json:"port"`
				Proto  string `json:"proto"`
				Status string `json:"status"`
				Svc    *struct {
					Name   string `json:"name"`
					Banner string `json:"banner"`
				} `json:"service"`
			} `json:"ports"`
		}
		if err := d.Decode(&rec); err != nil {
			if records == 0 {
				return nil
			}
			r.problem("The list stops being readable after %d records: %v. Everything before that was read.", records, err)
			break
		}
		if rec.IP == "" && rec.Ports == nil {
			if records == 0 {
				return nil // some other JSON list
			}
			continue
		}
		records++
		if !validAddr(rec.IP) {
			r.problem("Record %d has no usable IP address and was skipped.", records)
			continue
		}
		idx, seen := byAddr[rec.IP]
		if !seen {
			if len(p.Hosts) >= maxHosts {
				p.Clipped = true
				continue
			}
			idx = len(p.Hosts)
			byAddr[rec.IP] = idx
			p.Hosts = append(p.Hosts, HostObs{Address: rec.IP, State: "up"})
		}
		h := &p.Hosts[idx]
		for _, pt := range rec.Ports {
			if pt.Port < 1 || pt.Port > 65535 || len(h.Ports) >= maxPorts {
				continue
			}
			found := -1
			for i := range h.Ports {
				if h.Ports[i].Port == pt.Port && h.Ports[i].Proto == pt.Proto {
					found = i
				}
			}
			if found < 0 {
				h.Ports = append(h.Ports, PortObs{Port: pt.Port, Proto: clip(pt.Proto)})
				found = len(h.Ports) - 1
			}
			if pt.Status != "" {
				h.Ports[found].State = clip(pt.Status)
			}
			if pt.Svc != nil {
				h.Ports[found].Service, h.Ports[found].Extra = clip(pt.Svc.Name), clip(pt.Svc.Banner)
				if h.Ports[found].State == "" {
					h.Ports[found].State = "open"
				}
			}
		}
	}
	if records == 0 {
		return nil
	}
	p.Rows = records
	p.Summary = hostSummary(p)
	return p
}

// ---------- CSV ----------

func parseCSV(data []byte, tabs bool, r *Result) *Parsed {
	c := csv.NewReader(bytes.NewReader(bytes.TrimPrefix(data, []byte("\xef\xbb\xbf"))))
	c.FieldsPerRecord = -1
	c.LazyQuotes = true
	c.ReuseRecord = true
	if tabs {
		c.Comma = '\t'
	}
	p := &Parsed{}
	for {
		rec, err := c.Read()
		if err == io.EOF {
			break
		}
		if err != nil {
			r.problem("%v. That row was skipped.", err)
			if len(r.Errors) > maxErrors {
				break
			}
			continue
		}
		if p.Columns == nil {
			for i, col := range rec {
				if i >= 60 {
					break
				}
				p.Columns = append(p.Columns, record(clip(col)))
			}
			continue
		}
		p.Rows++
	}
	if p.Columns == nil {
		return nil
	}
	p.Summary = fmt.Sprintf("Table with %s and %s. Aylmeri does not guess what the columns mean, so no hosts or findings were read out of it.",
		plural(len(p.Columns), "column"), plural(p.Rows, "row"))
	return p
}
