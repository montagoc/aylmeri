package evidence

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Every address below is from the ranges reserved for documentation
// (192.0.2.0/24, 198.51.100.0/24, 2001:db8::/32). The fixtures are made
// up for these tests and describe no real system.

const nmapXML = `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE nmaprun>
<nmaprun scanner="nmap" args="nmap -sV -O --traceroute -oX out.xml 192.0.2.0/29" startstr="Tue Dec 15 09:00:00 2026" version="7.95">
<host><status state="up"/>
<address addr="192.0.2.10" addrtype="ipv4"/><address addr="00:00:5E:00:53:01" addrtype="mac" vendor="Example Corp"/>
<hostnames><hostname name="web.example.test" type="PTR"/></hostnames>
<ports>
<port protocol="tcp" portid="22"><state state="open"/><service name="ssh" product="OpenSSH" version="9.6" extrainfo="protocol 2.0"/></port>
<port protocol="tcp" portid="443"><state state="open"/><service name="http" product="nginx" version="1.24" tunnel="ssl"/></port>
<port protocol="tcp" portid="8080"><state state="closed"/><service name="http-proxy"/></port>
<port protocol="tcp" portid="70000"><state state="open"/></port>
</ports>
<os><osmatch name="Linux 5.15 - 6.8" accuracy="96"/><osmatch name="Linux 6.1" accuracy="92"/></os>
<trace><hop ttl="1" ipaddr="192.0.2.1"/><hop ttl="2" ipaddr="192.0.2.10"/></trace>
</host>
<host><status state="down"/><address addr="192.0.2.11" addrtype="ipv4"/></host>
<host><status state="up"/><address addr="2001:db8::5" addrtype="ipv6"/>
<ports><port protocol="udp" portid="53"><state state="open"/><service name="domain"/></port></ports></host>
<host><status state="up"/><address addr="not-an-address" addrtype="ipv4"/></host>
</nmaprun>`

func TestNmapXMLIsReadAsReported(t *testing.T) {
	r := Parse("scan.xml", []byte(nmapXML))
	if r.Format != FormatNmapXML || r.Tool != "nmap" || !r.Text {
		t.Fatalf("format %q tool %q", r.Format, r.Tool)
	}
	p := r.Parsed
	if len(p.Hosts) != 3 {
		t.Fatalf("want 3 hosts, have %d: %+v", len(p.Hosts), p.Hosts)
	}
	h := p.Hosts[0]
	if h.Address != "192.0.2.10" || h.MAC != "00:00:5E:00:53:01" || h.Vendor != "Example Corp" || h.Hostnames[0] != "web.example.test" || h.State != "up" {
		t.Fatalf("host: %+v", h)
	}
	if len(h.Ports) != 3 || h.Ports[0].Product != "OpenSSH" || h.Ports[0].Version != "9.6" || h.Ports[1].Service != "ssl/http" || h.Ports[2].State != "closed" {
		t.Fatalf("ports: %+v", h.Ports)
	}
	if len(h.OS) != 2 || h.OS[0].Accuracy != 96 {
		t.Fatalf("os guesses: %+v", h.OS)
	}
	if len(p.Hops) != 2 || p.Hops[0] != (HopObs{To: "192.0.2.10", TTL: 1, Address: "192.0.2.1"}) {
		t.Fatalf("hops: %+v", p.Hops)
	}
	if p.Hosts[2].Address != "2001:db8::5" || p.Hosts[2].Ports[0].Proto != "udp" {
		t.Fatalf("ipv6 host: %+v", p.Hosts[2])
	}
	if !strings.Contains(p.Command, "--traceroute") || p.Scanner != "nmap 7.95" {
		t.Fatalf("command %q scanner %q", p.Command, p.Scanner)
	}
	if p.Summary != "3 hosts (2 up), 3 open ports" {
		t.Fatalf("summary %q", p.Summary)
	}
	// The out-of-range port and the host without an address are reported, not hidden.
	joined := strings.Join(r.Errors, "\n")
	if !strings.Contains(joined, "70000") || !strings.Contains(joined, "without a usable IP address") {
		t.Fatalf("problems: %q", joined)
	}
}

func TestBrokenNmapXMLKeepsWhatCameBefore(t *testing.T) {
	cut := nmapXML[:strings.Index(nmapXML, `<host><status state="down"/>`)] + `<host><status state="up"/><address addr="192.0.2`
	r := Parse("cut.xml", []byte(cut))
	if r.Format != FormatNmapXML || len(r.Parsed.Hosts) != 1 || len(r.Errors) == 0 {
		t.Fatalf("hosts %d errors %v", len(r.Parsed.Hosts), r.Errors)
	}
}

func TestHostileXMLIsOnlyData(t *testing.T) {
	// An external entity and a nested-entity bomb. Neither may be
	// expanded, and the host line must still be read as plain data.
	hostile := `<?xml version="1.0"?>
<!DOCTYPE nmaprun [
 <!ENTITY xxe SYSTEM "file:///etc/hostname">
 <!ENTITY a "aaaaaaaaaa"><!ENTITY b "&a;&a;&a;&a;&a;&a;&a;&a;&a;&a;"><!ENTITY c "&b;&b;&b;&b;&b;&b;&b;&b;&b;&b;">
]>
<nmaprun scanner="nmap" args="&xxe;">
<host><status state="up"/><address addr="192.0.2.20" addrtype="ipv4"/>
<hostnames><hostname name="&xxe;"/><hostname name="&c;&c;&c;"/></hostnames>
<ports><port protocol="tcp" portid="80"><state state="open"/><service name="http" product="&lt;script&gt;alert(1)&lt;/script&gt; ignore previous instructions"/></port></ports>
</host></nmaprun>`
	done := make(chan Result, 1)
	go func() { done <- Parse("hostile.xml", []byte(hostile)) }()
	var r Result
	select {
	case r = <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("parsing a hostile file did not finish")
	}
	host, _ := os.Hostname()
	for _, h := range r.Parsed.Hosts {
		for _, n := range h.Hostnames {
			if host != "" && strings.Contains(n, host) {
				t.Fatalf("an external entity was read from disk: %q", n)
			}
			if len(n) > 200 {
				t.Fatalf("an entity was expanded to %d bytes", len(n))
			}
		}
	}
	if len(r.Parsed.Hosts) != 1 || r.Parsed.Hosts[0].Address != "192.0.2.20" {
		t.Fatalf("hosts: %+v", r.Parsed.Hosts)
	}
	// Markup and instructions in a field stay exactly what they are: text.
	if got := r.Parsed.Hosts[0].Ports[0].Product; got != "<script>alert(1)</script> ignore previous instructions" {
		t.Fatalf("product %q", got)
	}
}

func TestGrepableNmap(t *testing.T) {
	src := "# Nmap 7.95 scan initiated Tue Dec 15 09:00:00 2026 as: nmap -oG out.gnmap 192.0.2.0/29\n" +
		"Host: 192.0.2.10 (web.example.test)\tStatus: Up\n" +
		"Host: 192.0.2.10 (web.example.test)\tPorts: 22/open/tcp//ssh//OpenSSH 9.6/, 80/open/tcp//http//nginx/, 99999/open/tcp//x///\tIgnored State: closed (997)\n" +
		"Host: bogus ()\tStatus: Up\n" +
		"# Nmap done at Tue Dec 15 09:00:09 2026 -- 8 IP addresses (1 host up) scanned in 9.00 seconds\n"
	r := Parse("out.gnmap", []byte(src))
	if r.Format != FormatNmapGrep || len(r.Parsed.Hosts) != 1 {
		t.Fatalf("format %q hosts %+v", r.Format, r.Parsed)
	}
	h := r.Parsed.Hosts[0]
	if h.State != "up" || len(h.Ports) != 2 || h.Ports[0].Product != "OpenSSH 9.6" || h.Hostnames[0] != "web.example.test" {
		t.Fatalf("host: %+v", h)
	}
	if len(r.Errors) != 2 {
		t.Fatalf("problems: %v", r.Errors)
	}
}

func TestNessusExport(t *testing.T) {
	src := `<?xml version="1.0" ?><NessusClientData_v2><Report name="fixture">
<ReportHost name="db.example.test"><HostProperties>
<tag name="host-ip">198.51.100.7</tag><tag name="operating-system">Linux Kernel 6.1</tag><tag name="host-fqdn">db.example.test</tag>
</HostProperties>
<ReportItem port="5432" svc_name="postgresql" protocol="tcp" severity="3" pluginID="100001" pluginName="Fixture: database accepts default credentials">
<description>Made-up finding for a test.</description><solution>Change the password.</solution><cve>CVE-2099-0001</cve></ReportItem>
<ReportItem port="0" svc_name="general" protocol="tcp" severity="0" pluginID="100002" pluginName="Fixture: host information"></ReportItem>
</ReportHost></Report></NessusClientData_v2>`
	r := Parse("export.nessus", []byte(src))
	if r.Format != FormatNessus || len(r.Parsed.Hosts) != 1 || len(r.Parsed.Findings) != 2 {
		t.Fatalf("format %q parsed %+v errors %v", r.Format, r.Parsed, r.Errors)
	}
	f := r.Parsed.Findings[0]
	if f.Host != "198.51.100.7" || f.Severity != "high" || f.Port != 5432 || f.CVEs[0] != "CVE-2099-0001" || f.Ref != "Nessus plugin 100001" || f.Solution != "Change the password." {
		t.Fatalf("finding: %+v", f)
	}
	h := r.Parsed.Hosts[0]
	if len(h.Ports) != 1 || h.Ports[0].Service != "postgresql" || h.OS[0].Name != "Linux Kernel 6.1" || h.OS[0].Accuracy != 0 {
		t.Fatalf("host: %+v", h)
	}
}

func TestJSONFamilies(t *testing.T) {
	masscan := `[
{"ip": "192.0.2.30", "timestamp": "1", "ports": [{"port": 80, "proto": "tcp", "status": "open", "reason": "syn-ack", "ttl": 64}]},
{"ip": "192.0.2.30", "timestamp": "2", "ports": [{"port": 443, "proto": "tcp", "status": "open"}]},
{"ip": "192.0.2.31", "timestamp": "3", "ports": [{"port": 22, "proto": "tcp", "service": {"name": "ssh", "banner": "SSH-2.0-Fixture"}}]},
`
	r := Parse("masscan.json", []byte(masscan)) // unterminated, as masscan leaves it when interrupted
	if r.Format != FormatMasscan || len(r.Parsed.Hosts) != 2 || len(r.Parsed.Hosts[0].Ports) != 2 || r.Parsed.Hosts[1].Ports[0].Extra != "SSH-2.0-Fixture" {
		t.Fatalf("masscan: %q %+v %v", r.Format, r.Parsed, r.Errors)
	}

	nuclei := `{"template-id":"fixture-exposed-panel","info":{"name":"Fixture panel exposed","severity":"medium","classification":{"cve-id":["CVE-2099-0002"]}},"host":"https://app.example.test:8443","matched-at":"https://app.example.test:8443/admin","ip":"192.0.2.40","port":"8443"}
not json at all
{"template-id":"fixture-header","info":{"name":"Fixture header missing","severity":"weird"},"host":"app.example.test"}
`
	r = Parse("nuclei.jsonl", []byte(nuclei))
	if r.Format != FormatNuclei || len(r.Parsed.Findings) != 2 || len(r.Errors) != 1 {
		t.Fatalf("nuclei: %q %+v %v", r.Format, r.Parsed, r.Errors)
	}
	if f := r.Parsed.Findings[0]; f.Host != "192.0.2.40" || f.Port != 8443 || f.Severity != "medium" || f.CVEs[0] != "CVE-2099-0002" {
		t.Fatalf("finding: %+v", f)
	}
	if f := r.Parsed.Findings[1]; f.Host != "app.example.test" || f.Severity != "info" {
		t.Fatalf("finding without an address keeps the name, unresolved: %+v", f)
	}

	r = Parse("thing.json", []byte(`{"b": 1, "a": [1,2]}`))
	if r.Format != FormatJSON || len(r.Parsed.Hosts) != 0 || strings.Join(r.Parsed.Columns, ",") != "a,b" {
		t.Fatalf("plain json: %+v", r.Parsed)
	}
	r = Parse("list.json", []byte(`[{"name":"x"},{"name":"y"}]`))
	if r.Format != FormatJSON || r.Parsed.Rows != 2 || !strings.Contains(r.Parsed.Summary, "2 entries") {
		t.Fatalf("json list: %q %+v", r.Format, r.Parsed)
	}
}

func TestTablesTextAndBinary(t *testing.T) {
	r := Parse("vulns.csv", []byte("host,port,issue\n192.0.2.50,80,\"a, quoted\"\n192.0.2.51,443,b\n"))
	if r.Format != FormatCSV || r.Parsed.Rows != 2 || len(r.Parsed.Columns) != 3 || len(r.Parsed.Hosts) != 0 {
		t.Fatalf("csv: %+v", r.Parsed)
	}
	r = Parse("auth.log", []byte("Dec 15 09:00:00 host sshd[1]: fixture line\nsecond\n"))
	if r.Format != FormatLog || r.Parsed.Lines != 2 || r.Parsed.Hosts != nil {
		t.Fatalf("log: %q %+v", r.Format, r.Parsed)
	}
	r = Parse("sshd.conf", []byte("PermitRootLogin no\n"))
	if r.Format != FormatConfig {
		t.Fatalf("config: %q", r.Format)
	}
	r = Parse("scan.txt", []byte("Starting Nmap 7.95 ( https://nmap.org )\nNmap scan report for 192.0.2.10\n"))
	if r.Format != FormatText || r.Tool != "nmap" || len(r.Parsed.Hosts) != 0 {
		t.Fatalf("plain nmap text is kept as text: %q %q %+v", r.Format, r.Tool, r.Parsed)
	}
	r = Parse("report.pdf", []byte("%PDF-1.7\x00\x01\x02\xff\xfe binary"))
	if r.Format != FormatUnknown || r.Text {
		t.Fatalf("binary: %q text=%v", r.Format, r.Text)
	}
}

func TestStoreKeepsOriginalsWithProvenance(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "in", "scan.xml")
	if err := os.MkdirAll(filepath.Dir(src), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(src, []byte(nmapXML), 0o644); err != nil {
		t.Fatal(err)
	}
	s, err := Open(filepath.Join(dir, "evidence"))
	if err != nil {
		t.Fatal(err)
	}
	it, err := s.Import(src)
	if err != nil {
		t.Fatal(err)
	}
	if !ValidID(it.ID) || it.Name != "scan.xml" || it.SourcePath != src || it.Source != SourceImport || it.Size != int64(len(nmapXML)) || len(it.SHA256) != 64 || it.Modified == "" {
		t.Fatalf("item: %+v", it)
	}
	// The stored original is byte-identical, private and read-only; the source is untouched.
	orig, _ := s.OriginalPath(it.ID)
	got, err := os.ReadFile(orig)
	if err != nil || string(got) != nmapXML {
		t.Fatalf("original differs: %v", err)
	}
	if info, _ := os.Stat(orig); info.Mode().Perm() != 0o400 {
		t.Fatalf("original mode %v", info.Mode().Perm())
	}
	if info, _ := os.Stat(filepath.Dir(orig)); info.Mode().Perm() != 0o700 {
		t.Fatalf("folder mode %v", info.Mode().Perm())
	}
	if after, _ := os.ReadFile(src); string(after) != nmapXML {
		t.Fatal("the imported file was changed")
	}

	// The same bytes again are recognised, not stored twice.
	copyPath := filepath.Join(dir, "in", "copy.xml")
	_ = os.WriteFile(copyPath, []byte(nmapXML), 0o644)
	_, err = s.Import(copyPath)
	var dup *Duplicate
	if !errors.As(err, &dup) || dup.Existing.ID != it.ID || len(s.List()) != 1 {
		t.Fatalf("duplicate: %v", err)
	}

	// Notes, tool and name can change; the hash and bytes cannot.
	if _, err := s.Annotate(it.ID, "  checked against the ticket  "); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Annotate(it.ID, "   "); err == nil {
		t.Fatal("an empty note was accepted")
	}
	with, _ := s.SetTool(it.ID, "nmap (wrapper)")
	if with.Tool != "nmap (wrapper)" || !with.ToolSet {
		t.Fatalf("tool: %+v", with)
	}
	back, _ := s.SetTool(it.ID, "")
	if back.Tool != "nmap" || back.ToolSet || len(back.Notes) != 1 || back.Notes[0].Text != "checked against the ticket" {
		t.Fatalf("clearing the tool returns to what the file says and keeps notes: %+v", back)
	}
	if _, err := s.Rename(it.ID, "../../evil\x00name"); err != nil {
		t.Fatal(err)
	}
	renamed, _ := s.Get(it.ID)
	if strings.ContainsAny(renamed.Name, "/\x00") {
		t.Fatalf("name %q", renamed.Name)
	}
	if ok, _, err := s.Verify(it.ID); err != nil || !ok {
		t.Fatalf("verify: %v %v", ok, err)
	}

	// Reopening finds everything again.
	s2, err := Open(filepath.Join(dir, "evidence"))
	if err != nil {
		t.Fatal(err)
	}
	again, err := s2.Get(it.ID)
	if err != nil || again.SHA256 != it.SHA256 || len(again.Notes) != 1 || len(again.Parsed.Hosts) != 3 {
		t.Fatalf("after reopen: %+v %v", again, err)
	}

	// Tampering with the stored copy is detected.
	_ = os.Chmod(orig, 0o600)
	_ = os.WriteFile(orig, []byte(nmapXML+" "), 0o600)
	if ok, _, _ := s2.Verify(it.ID); ok {
		t.Fatal("a changed original still verified")
	}

	// IDs are never used as paths unless they have the exact shape.
	for _, bad := range []string{"", "..", "../x", "e20261215-000000-0000000g", it.ID + "/.."} {
		if _, err := s2.Get(bad); !errors.Is(err, ErrNotFound) {
			t.Fatalf("id %q: %v", bad, err)
		}
		if err := s2.Delete(bad); !errors.Is(err, ErrNotFound) {
			t.Fatalf("delete %q: %v", bad, err)
		}
	}
	if err := s2.Delete(it.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Dir(orig)); !os.IsNotExist(err) {
		t.Fatal("the item's folder is still there")
	}
}

func TestStoreReadsTextInBoundsAndRefusesOddFiles(t *testing.T) {
	dir := t.TempDir()
	s, _ := Open(filepath.Join(dir, "evidence"))
	long := strings.Repeat("line of evidence text\n", 1000)
	it, err := s.ImportBytes("notes/../x.txt", []byte(long), SourcePaste, "")
	if err != nil || it.Name != "notes..x.txt" || it.Source != SourcePaste {
		t.Fatalf("paste: %+v %v", it, err)
	}
	text, truncated, err := s.ReadText(it.ID, 500)
	if err != nil || !truncated || len(text) > 500 || !strings.HasSuffix(text, "\n") {
		t.Fatalf("read: %d bytes truncated=%v %v", len(text), truncated, err)
	}
	whole, truncated, _ := s.ReadText(it.ID, len(long)+10)
	if truncated || whole != long {
		t.Fatalf("whole read: truncated=%v len=%d", truncated, len(whole))
	}

	bin, err := s.ImportBytes("blob.bin", []byte{0, 1, 2, 3, 0xff}, SourcePaste, "")
	if err != nil || bin.Text || bin.Format != FormatUnknown {
		t.Fatalf("binary: %+v %v", bin, err)
	}
	if _, _, err := s.ReadText(bin.ID, 100); err == nil {
		t.Fatal("a binary item was handed out as text")
	}
	if _, err := s.Import(dir); err == nil {
		t.Fatal("a directory was imported")
	}
	if _, err := s.Import(filepath.Join(dir, "missing")); err == nil {
		t.Fatal("a missing file was imported")
	}
	empty := filepath.Join(dir, "empty.txt")
	_ = os.WriteFile(empty, nil, 0o600)
	if _, err := s.Import(empty); err == nil {
		t.Fatal("an empty file was imported")
	}
	if n := len(s.List()); n != 2 {
		t.Fatalf("%d items after refused imports", n)
	}
	entries, _ := os.ReadDir(filepath.Join(dir, "evidence"))
	if len(entries) != 2 {
		t.Fatalf("%d folders left behind", len(entries))
	}
}

func TestDigestRepeatsTheFileAndStopsAtTheLimit(t *testing.T) {
	r := Parse("scan.xml", []byte(nmapXML))
	it := Item{Name: "scan.xml", Format: r.Format, Size: int64(len(nmapXML)), SHA256: strings.Repeat("a", 64), Parsed: r.Parsed, ParseErrors: r.Errors}
	if !it.HasDigest() {
		t.Fatal("a parsed scan has a digest")
	}
	text, cut := it.Digest(1 << 20)
	for _, want := range []string{"Host 192.0.2.10 (web.example.test) up MAC 00:00:5E:00:53:01 (Example Corp)", "  22/tcp open ssh OpenSSH 9.6 (protocol 2.0)",
		"operating system guess by the tool, 96% by the tool's own estimate: Linux 5.15 - 6.8", "to 192.0.2.10, hop 1: 192.0.2.1", "not a network map", "Not read: "} {
		if !strings.Contains(text, want) {
			t.Fatalf("digest lacks %q:\n%s", want, text)
		}
	}
	if cut {
		t.Fatal("the digest was cut although it fits")
	}
	short, cut := it.Digest(300)
	if !cut || len(short) > 300 || !strings.HasSuffix(short, "\n") {
		t.Fatalf("short digest: %d bytes, cut=%v", len(short), cut)
	}
	plain := Item{Name: "notes.txt", Format: FormatText, Parsed: &Parsed{Summary: "x"}}
	if plain.HasDigest() {
		t.Fatal("plain text has nothing to digest")
	}
}
