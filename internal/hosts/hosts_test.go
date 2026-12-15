package hosts

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/montagoc/aylmeri/internal/action"
	"github.com/montagoc/aylmeri/internal/evidence"
)

// All addresses are from documentation ranges; the data is made up.

func item(id, name, tool string, at time.Time, p evidence.Parsed) evidence.Item {
	return evidence.Item{ID: id, Name: name, Tool: tool, Imported: at, Parsed: &p}
}

func TestInventoryComesOnlyFromSources(t *testing.T) {
	t0 := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	first := item("e1", "monday.xml", "nmap", t0, evidence.Parsed{
		Hosts: []evidence.HostObs{
			{Address: "192.0.2.10", State: "up", Hostnames: []string{"web.example.test"}, MAC: "00:00:5E:00:53:01", Vendor: "Example",
				OS:    []evidence.OSGuess{{Name: "Linux 6.1", Accuracy: 92}, {Name: "Linux 5.15 - 6.8", Accuracy: 96}},
				Ports: []evidence.PortObs{{Proto: "tcp", Port: 80, State: "open", Service: "http", Product: "nginx", Version: "1.22"}, {Proto: "tcp", Port: 22, State: "open", Service: "ssh"}}},
			{Address: "192.0.2.9", State: "up"},
			{Address: "2001:DB8::5", State: "up"},
		},
		Hops: []evidence.HopObs{{To: "192.0.2.10", TTL: 2, Address: "192.0.2.10"}, {To: "192.0.2.10", TTL: 1, Address: "192.0.2.1"}},
	})
	second := item("e2", "friday.xml", "nmap", t0.Add(96*time.Hour), evidence.Parsed{
		Hosts: []evidence.HostObs{{Address: "192.0.2.10", State: "up", Hostnames: []string{"WEB.example.test"},
			Ports: []evidence.PortObs{{Proto: "tcp", Port: 80, State: "open", Service: "http", Product: "nginx", Version: "1.24"}, {Proto: "tcp", Port: 22, State: "closed"}}}},
		Findings: []evidence.FindingObs{
			{Host: "192.0.2.10", Port: 80, Title: "Fixture low", Severity: "low"},
			{Host: "192.0.2.10", Port: 80, Title: "Fixture high", Severity: "high", CVEs: []string{"CVE-2099-0001"}},
			{Host: "app.example.test", Title: "Fixture by name", Severity: "medium"},
		},
	})
	task := TaskRecord{ID: "t1", Name: "Check the web server", Model: "local-model", At: t0.Add(120 * time.Hour),
		Observations: []action.Observation{
			{Kind: "http", Subject: "192.0.2.10:8080/admin", Evidence: strings.Repeat("a", 64), Fields: map[string]string{"status": "200", "server": "Fixture/1.0"}},
			{Kind: "tcp", Subject: "[2001:db8::5]:22", Evidence: strings.Repeat("b", 64), Fields: map[string]string{"state": "open", "banner": "SSH-2.0-Fixture\r\nmore"}},
			{Kind: "inventory", Subject: "scope", Fields: map[string]string{}},
		},
		Claims: []TaskClaim{
			{Claim: action.Claim{Predicate: "server", Subject: "192.0.2.10:8080/admin", Value: "Fixture/1.0"}, Verified: true},
			{Claim: action.Claim{Predicate: "role", Subject: "192.0.2.10:8080", Value: "domain controller"}, Verified: false},
			{Claim: action.Claim{Predicate: "state", Subject: "203.0.113.99:80", Value: "open"}, Verified: false},
		}}
	notes := map[string][]Note{"192.0.2.10": {{ID: "n1", Text: "owner confirmed the patch window"}}}

	inv := Build([]evidence.Item{first, second}, []TaskRecord{task}, notes)

	var order []string
	for _, h := range inv.Hosts {
		order = append(order, h.Address)
	}
	if got := strings.Join(order, " "); got != "192.0.2.9 192.0.2.10 2001:db8::5 app.example.test" {
		t.Fatalf("hosts, in numeric order then names: %s", got)
	}
	h, ok := inv.Find(" 192.0.2.10 ")
	if !ok {
		t.Fatal("host not found")
	}
	if len(h.Hostnames) != 1 || len(h.Hostnames[0].Sources) != 2 {
		t.Fatalf("the same name from two files is one name with two sources: %+v", h.Hostnames)
	}
	if h.MACs[0].Value != "00:00:5E:00:53:01 (Example)" || len(h.Sources) != 3 || !h.FirstSeen.Equal(t0) || !h.LastSeen.Equal(task.At) {
		t.Fatalf("host: %+v", h)
	}
	// Operating system stays a list of guesses, best first, each with its source.
	if len(h.OS) != 2 || h.OS[0].Accuracy != 96 || h.OS[0].Source.ID != "e1" {
		t.Fatalf("os: %+v", h.OS)
	}
	// Port 80: the latest report is shown, both are kept, and the change is flagged.
	var p80, p22, p8080 *Service
	for i := range h.Services {
		switch h.Services[i].Port {
		case 80:
			p80 = &h.Services[i]
		case 22:
			p22 = &h.Services[i]
		case 8080:
			p8080 = &h.Services[i]
		}
	}
	if p80 == nil || p80.Version != "1.24" || len(p80.Reports) != 2 || !p80.Differs {
		t.Fatalf("port 80: %+v", p80)
	}
	if p22 == nil || p22.State != "closed" || p22.Service != "ssh" || !p22.Differs {
		t.Fatalf("port 22 keeps the earlier service name and the later state: %+v", p22)
	}
	if p8080 == nil || p8080.State != "open" || p8080.Product != "Fixture/1.0" || p8080.Reports[0].Source.Kind != "task" {
		t.Fatalf("port 8080 from the task: %+v", p8080)
	}
	if h.Services[0].Port != 22 || h.Services[2].Port != 8080 {
		t.Fatalf("services are in port order: %+v", h.Services)
	}
	if len(h.Findings) != 2 || h.Findings[0].Severity != "high" {
		t.Fatalf("findings, worst first: %+v", h.Findings)
	}
	// Model conclusions are kept apart from observations, with their status.
	if len(h.Conclusions) != 2 || !h.Conclusions[0].Verified || h.Conclusions[1].Verified || h.Conclusions[1].Value != "domain controller" {
		t.Fatalf("conclusions: %+v", h.Conclusions)
	}
	if len(h.Observations) != 1 || h.Observations[0].Evidence == "" {
		t.Fatalf("observations: %+v", h.Observations)
	}
	if len(h.Notes) != 1 {
		t.Fatalf("notes: %+v", h.Notes)
	}
	// A conclusion about an address no tool ever reported creates no host.
	if _, ok := inv.Find("203.0.113.99"); ok {
		t.Fatal("a model's claim alone created a host")
	}
	// A host with nothing but an address has nothing invented for it.
	bare, _ := inv.Find("192.0.2.9")
	if bare.OS != nil || bare.Services != nil || bare.Hostnames != nil || bare.Conclusions != nil || bare.Findings != nil {
		t.Fatalf("bare host: %+v", bare)
	}
	six, _ := inv.Find("2001:0db8::5")
	if six.Family != "ipv6" || six.Group != "2001:db8::/64" || six.Services[0].Extra != "SSH-2.0-Fixture" {
		t.Fatalf("ipv6 host: %+v", six)
	}
	named, _ := inv.Find("APP.example.test.")
	if named.Family != "name" || len(named.Findings) != 1 {
		t.Fatalf("a host known only by name is kept under the name, unresolved: %+v", named)
	}

	// Links are traceroute hops only, in TTL order, starting at the scanner.
	if len(inv.Links) != 2 || inv.Links[0] != (Link{From: "", To: "192.0.2.1", TTL: 1, Dest: "192.0.2.10", Source: inv.Links[0].Source}) ||
		inv.Links[1].From != "192.0.2.1" || inv.Links[1].To != "192.0.2.10" || inv.Links[0].Source.ID != "e1" {
		t.Fatalf("links: %+v", inv.Links)
	}
	if _, ok := inv.Find("192.0.2.1"); ok {
		t.Fatal("a traceroute hop became a host without any host record")
	}
	if len(inv.Groups) != 3 || inv.Groups[0] != (Group{Label: "192.0.2.0/24", Hosts: 2}) {
		t.Fatalf("groups: %+v", inv.Groups)
	}

	row := h.Summarize()
	if row.Open != 2 || row.Worst != "high" || row.OS != "Linux 5.15 - 6.8" || row.OSSure != 96 || !row.Differs || row.Name != "web.example.test" || row.Sources != 3 {
		t.Fatalf("row: %+v", row)
	}
	text := h.Text()
	for _, want := range []string{"Operating system guess by nmap: Linux 5.15 - 6.8 (96% by the tool's own estimate)", "80/tcp open http nginx 1.24  (sources disagree)",
		"interpretation, not observation", "= domain controller (not matched to evidence)", "[monday.xml; friday.xml]", "Note by the user"} {
		if !strings.Contains(text, want) {
			t.Fatalf("host text lacks %q:\n%s", want, text)
		}
	}
}

func TestEmptyInventoryAndManyHosts(t *testing.T) {
	inv := Build(nil, nil, nil)
	if len(inv.Hosts) != 0 || inv.Links == nil || len(inv.Rows()) != 0 {
		t.Fatalf("empty: %+v", inv)
	}
	var obs []evidence.HostObs
	for i := 0; i < 2000; i++ {
		obs = append(obs, evidence.HostObs{Address: "198.51." + itoa(100+i/250) + "." + itoa(i%250+1), State: "up",
			Ports: []evidence.PortObs{{Proto: "tcp", Port: 22, State: "open"}, {Proto: "tcp", Port: 443, State: "open"}}})
	}
	start := time.Now()
	inv = Build([]evidence.Item{item("e1", "big.xml", "nmap", time.Now(), evidence.Parsed{Hosts: obs})}, nil, nil)
	if len(inv.Hosts) != 2000 || len(inv.Groups) != 8 || time.Since(start) > 3*time.Second {
		t.Fatalf("%d hosts, %d groups in %v", len(inv.Hosts), len(inv.Groups), time.Since(start))
	}
	if _, ok := inv.Find("198.51.107.250"); !ok {
		t.Fatal("last host not found")
	}
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b []byte
	for n > 0 {
		b = append([]byte{byte('0' + n%10)}, b...)
		n /= 10
	}
	return string(b)
}

func TestNotesPersist(t *testing.T) {
	path := filepath.Join(t.TempDir(), "notes.json")
	n, err := OpenNotes(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := n.Add("[2001:DB8::5]", " first "); err != nil {
		t.Fatal(err)
	}
	if err := n.Add("2001:db8::5", ""); err == nil {
		t.Fatal("empty note accepted")
	}
	again, err := OpenNotes(path)
	if err != nil {
		t.Fatal(err)
	}
	all := again.All()
	if len(all["2001:db8::5"]) != 1 || all["2001:db8::5"][0].Text != "first" {
		t.Fatalf("notes: %+v", all)
	}
	if err := again.Remove("2001:db8::5", all["2001:db8::5"][0].ID); err != nil {
		t.Fatal(err)
	}
	if err := again.Remove("2001:db8::5", "nope"); err == nil {
		t.Fatal("removing a missing note succeeded")
	}
	if len(again.All()) != 0 {
		t.Fatal("note still there")
	}
}
