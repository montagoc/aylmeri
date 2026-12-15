// Package catalog lists security tools and says, honestly, what Aylmeri
// can do with each one. It runs none of them. Whether a tool is
// installed is decided by looking for its program on the PATH, and its
// version is read from the package manager's records.
package catalog

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/montagoc/aylmeri/internal/action"
)

// How far Aylmeri's support for a tool goes.
const (
	// BuiltIn is one of Aylmeri's own actions, written in Go. A task
	// can use it, inside the scope and after validation.
	BuiltIn = "built-in"
	// Import means Aylmeri never runs the tool, but reads its output
	// when you import it in Evidence.
	Import = "import"
	// Reference means Aylmeri neither runs the tool nor reads its
	// output for hosts or findings. Output can still be kept as evidence
	// and discussed in a conversation.
	Reference = "reference"
)

// Tool is one entry.
type Tool struct {
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	Category    string   `json:"category"`
	Purpose     string   `json:"purpose"` // one or two plain sentences for someone new
	Inputs      string   `json:"inputs"`
	Outputs     string   `json:"outputs"`
	Integration string   `json:"integration"`
	Imports     string   `json:"imports,omitempty"` // which of its output files Aylmeri reads
	Permissions string   `json:"permissions"`
	Limitations string   `json:"limitations"`
	Binaries    []string `json:"binaries,omitempty"`
	Package     string   `json:"package,omitempty"`

	Installed bool   `json:"installed"`
	Path      string `json:"path,omitempty"`
	Version   string `json:"version,omitempty"`
	Effect    string `json:"effect,omitempty"` // for built-in actions: read or probe
	Custom    bool   `json:"custom,omitempty"` // the path was set by the user in Settings
}

const (
	catDiscovery = "Network discovery"
	catWeb       = "Web applications"
	catPasswords = "Passwords and logins"
	catWindows   = "Windows and Active Directory"
	catTraffic   = "Network traffic"
	catWireless  = "Wireless"
	catExploit   = "Exploitation"
	catRecon     = "Open-source reconnaissance"
	catVuln      = "Vulnerability scanning"
	catReverse   = "Files, firmware and memory"
	catBuiltIn   = "Aylmeri’s own actions"
)

const notRun = "Aylmeri does not run this tool. You run it yourself, within your authorization."

var known = []Tool{
	{ID: "nmap", Name: "Nmap", Category: catDiscovery, Binaries: []string{"nmap"}, Package: "nmap",
		Purpose: "Finds which hosts are up and which ports are open on them, and can identify the software behind a port.",
		Inputs:  "Addresses, ranges or names; port lists; scan options.", Outputs: "Text, XML (-oX), grepable (-oG).",
		Integration: Import, Imports: "XML (-oX) and grepable (-oG) output: hosts, ports, service versions, operating system guesses and traceroute hops.",
		Permissions: "Many scan types need root for raw packets; a plain connect scan (-sT) does not.",
		Limitations: notRun + " Plain text output (-oN) is kept as text and not read for hosts."},
	{ID: "masscan", Name: "masscan", Category: catDiscovery, Binaries: []string{"masscan"}, Package: "masscan",
		Purpose: "Scans very large address ranges for open ports, much faster and less carefully than Nmap.",
		Inputs:  "Address ranges, port lists, a packet rate.", Outputs: "JSON (-oJ), XML, list, binary.",
		Integration: Import, Imports: "JSON (-oJ) output: hosts, open ports and banners.",
		Permissions: "Needs root for raw packets.", Limitations: notRun + " Only the JSON output is read."},
	{ID: "nuclei", Name: "Nuclei", Category: catVuln, Binaries: []string{"nuclei"}, Package: "nuclei",
		Purpose: "Checks targets against a large library of templates for known weaknesses and misconfigurations.",
		Inputs:  "URLs or hosts, and a choice of templates.", Outputs: "Text, JSON lines (-jsonl).",
		Integration: Import, Imports: "JSON lines (-jsonl) output: findings with the template’s own severity.",
		Permissions: "No special privileges.", Limitations: notRun + " A template match is a lead to confirm, not proof."},
	{ID: "nessus", Name: "Nessus", Category: catVuln, Binaries: []string{"nessuscli", "nessusd"},
		Purpose: "A commercial vulnerability scanner that checks hosts for thousands of known issues.",
		Inputs:  "Targets and a scan policy, set in its own interface.", Outputs: ".nessus (XML), PDF, CSV, HTML.",
		Integration: Import, Imports: ".nessus exports: hosts, ports and findings with Nessus’s own severity.",
		Permissions: "Runs as a system service.", Limitations: notRun + " CSV exports are kept as tables and not read for findings."},
	{ID: "openvas", Name: "OpenVAS (Greenbone)", Category: catVuln, Binaries: []string{"gvm-cli", "gvmd", "openvas"}, Package: "gvm",
		Purpose: "A free vulnerability scanner that checks hosts for known issues, similar in purpose to Nessus.",
		Inputs:  "Targets and a scan configuration.", Outputs: "XML, PDF, CSV reports.",
		Integration: Reference, Permissions: "Runs as system services.", Limitations: notRun + " Its report layout is not read yet; reports are kept as files."},
	{ID: "nikto", Name: "Nikto", Category: catWeb, Binaries: []string{"nikto"}, Package: "nikto",
		Purpose: "Checks a web server for outdated software, dangerous files and common misconfigurations.",
		Inputs:  "A web address.", Outputs: "Text, CSV, XML, JSON.", Integration: Reference,
		Permissions: "No special privileges.", Limitations: notRun + " Output is kept as text; it is noisy and easily noticed by the target."},
	{ID: "gobuster", Name: "Gobuster", Category: catWeb, Binaries: []string{"gobuster"}, Package: "gobuster",
		Purpose: "Guesses hidden folders, files and subdomains on a web server by trying names from a wordlist.",
		Inputs:  "A web address and a wordlist.", Outputs: "Text.", Integration: Reference,
		Permissions: "No special privileges.", Limitations: notRun + " Output is kept as text."},
	{ID: "ffuf", Name: "ffuf", Category: catWeb, Binaries: []string{"ffuf"}, Package: "ffuf",
		Purpose: "A fast tool for trying many values in any part of a web request: paths, parameters, headers.",
		Inputs:  "A request with a FUZZ marker and a wordlist.", Outputs: "Text, JSON, CSV, HTML.", Integration: Reference,
		Permissions: "No special privileges.", Limitations: notRun + " Output is kept as a file."},
	{ID: "sqlmap", Name: "sqlmap", Category: catWeb, Binaries: []string{"sqlmap"}, Package: "sqlmap",
		Purpose: "Tests whether a web page’s database queries can be manipulated (SQL injection) and can extract data when they can.",
		Inputs:  "A web address or saved request.", Outputs: "Text log and extracted data files.", Integration: Reference,
		Permissions: "No special privileges.", Limitations: notRun + " It changes and reads data on the target; use only with explicit permission."},
	{ID: "wpscan", Name: "WPScan", Category: catWeb, Binaries: []string{"wpscan"}, Package: "wpscan",
		Purpose: "Examines WordPress sites for outdated plugins, themes and weak settings.",
		Inputs:  "A WordPress site address.", Outputs: "Text, JSON.", Integration: Reference,
		Permissions: "No special privileges.", Limitations: notRun + " Output is kept as a file."},
	{ID: "whatweb", Name: "WhatWeb", Category: catWeb, Binaries: []string{"whatweb"}, Package: "whatweb",
		Purpose: "Identifies the software a website is built with.", Inputs: "Web addresses.", Outputs: "Text, JSON, XML.",
		Integration: Reference, Permissions: "No special privileges.", Limitations: notRun + " Output is kept as a file."},
	{ID: "burpsuite", Name: "Burp Suite", Category: catWeb, Binaries: []string{"burpsuite"}, Package: "burpsuite",
		Purpose: "Sits between your browser and a website so you can inspect and change the requests by hand.",
		Inputs:  "Your own browsing through its proxy.", Outputs: "Project files, XML and HTML reports.", Integration: Reference,
		Permissions: "No special privileges.", Limitations: notRun + " Its reports are kept as files."},
	{ID: "sslscan", Name: "sslscan", Category: catWeb, Binaries: []string{"sslscan"}, Package: "sslscan",
		Purpose: "Lists the TLS versions and ciphers a server accepts, to spot outdated encryption.",
		Inputs:  "A host and port.", Outputs: "Text, XML.", Integration: Reference,
		Permissions: "No special privileges.", Limitations: notRun + " Aylmeri’s own TLS certificate action records a certificate but does not test ciphers."},
	{ID: "testssl", Name: "testssl.sh", Category: catWeb, Binaries: []string{"testssl.sh", "testssl"}, Package: "testssl.sh",
		Purpose: "A thorough check of a server’s TLS setup against known weaknesses.", Inputs: "A host and port.", Outputs: "Text, JSON, CSV, HTML.",
		Integration: Reference, Permissions: "No special privileges.", Limitations: notRun + " Output is kept as a file."},
	{ID: "hydra", Name: "Hydra", Category: catPasswords, Binaries: []string{"hydra"}, Package: "hydra",
		Purpose: "Tries many username and password combinations against a login service.",
		Inputs:  "A service, user list and password list.", Outputs: "Text, JSON.", Integration: Reference,
		Permissions: "No special privileges.", Limitations: notRun + " It can lock accounts; use only with explicit permission."},
	{ID: "john", Name: "John the Ripper", Category: catPasswords, Binaries: []string{"john"}, Package: "john",
		Purpose: "Recovers passwords from password hashes by guessing, on your own machine.", Inputs: "A file of hashes.", Outputs: "Recovered passwords.",
		Integration: Reference, Permissions: "No special privileges.", Limitations: notRun + " Recovered passwords are secrets; think before importing them anywhere."},
	{ID: "hashcat", Name: "hashcat", Category: catPasswords, Binaries: []string{"hashcat"}, Package: "hashcat",
		Purpose: "Recovers passwords from hashes using the graphics card, much faster than a processor alone.",
		Inputs:  "A file of hashes and an attack mode.", Outputs: "Recovered passwords.", Integration: Reference,
		Permissions: "Needs a working GPU driver.", Limitations: notRun + " Recovered passwords are secrets; think before importing them anywhere."},
	{ID: "netexec", Name: "NetExec", Category: catWindows, Binaries: []string{"nxc", "netexec", "crackmapexec"}, Package: "netexec",
		Purpose: "Checks Windows networks: which machines accept a login, what shares and users exist.",
		Inputs:  "Targets and optional credentials.", Outputs: "Text and its own database.", Integration: Reference,
		Permissions: "No special privileges.", Limitations: notRun + " Output is kept as text."},
	{ID: "impacket", Name: "Impacket", Category: catWindows, Binaries: []string{"impacket-secretsdump", "secretsdump.py", "impacket-psexec"}, Package: "impacket",
		Purpose: "A collection of scripts that speak Windows network protocols, used to query and operate Windows machines.",
		Inputs:  "Targets and credentials.", Outputs: "Text.", Integration: Reference,
		Permissions: "No special privileges.", Limitations: notRun + " Several scripts run commands on the target."},
	{ID: "enum4linux", Name: "enum4linux", Category: catWindows, Binaries: []string{"enum4linux", "enum4linux-ng"}, Package: "enum4linux",
		Purpose: "Lists users, shares and policies that a Windows or Samba machine reveals.", Inputs: "A target address.", Outputs: "Text, JSON (ng).",
		Integration: Reference, Permissions: "No special privileges.", Limitations: notRun + " Output is kept as text."},
	{ID: "responder", Name: "Responder", Category: catWindows, Binaries: []string{"responder", "Responder.py"}, Package: "responder",
		Purpose: "Answers name lookups on a local network to capture login attempts from other machines.",
		Inputs:  "A network interface.", Outputs: "Captured hashes and logs.", Integration: Reference,
		Permissions: "Needs root.", Limitations: notRun + " It actively interferes with a network; use only with explicit permission."},
	{ID: "bloodhound", Name: "BloodHound", Category: catWindows, Binaries: []string{"bloodhound", "bloodhound-python"}, Package: "bloodhound",
		Purpose: "Maps relationships in Active Directory to show how one account could reach another.",
		Inputs:  "Data collected from a domain.", Outputs: "JSON collections and its own graph.", Integration: Reference,
		Permissions: "No special privileges.", Limitations: notRun + " Its collections are kept as files and not read."},
	{ID: "wireshark", Name: "Wireshark / tshark", Category: catTraffic, Binaries: []string{"wireshark", "tshark"}, Package: "wireshark-qt",
		Purpose: "Captures network traffic and shows each packet in detail.", Inputs: "A network interface or a capture file.", Outputs: "pcap files, text, JSON.",
		Integration: Reference, Permissions: "Capturing needs root or membership of the wireshark group.", Limitations: notRun + " Capture files are binary: kept with their hash, not read."},
	{ID: "tcpdump", Name: "tcpdump", Category: catTraffic, Binaries: []string{"tcpdump"}, Package: "tcpdump",
		Purpose: "Captures network traffic from the command line.", Inputs: "A network interface and a filter.", Outputs: "pcap files, text.",
		Integration: Reference, Permissions: "Needs root.", Limitations: notRun + " Capture files are binary: kept with their hash, not read."},
	{ID: "netcat", Name: "Netcat", Category: catTraffic, Binaries: []string{"ncat", "nc", "netcat"}, Package: "nmap",
		Purpose: "Opens a raw connection to a port so you can read and type to a service by hand.", Inputs: "A host and port.", Outputs: "Whatever the service sends.",
		Integration: Reference, Permissions: "No special privileges.", Limitations: notRun + " Aylmeri’s own TCP connect action does the reading half of this, inside a scope."},
	{ID: "aircrack-ng", Name: "Aircrack-ng", Category: catWireless, Binaries: []string{"aircrack-ng", "airodump-ng"}, Package: "aircrack-ng",
		Purpose: "Captures Wi-Fi traffic and tests the strength of Wi-Fi passwords.", Inputs: "A wireless card in monitor mode.", Outputs: "Capture files, CSV, text.",
		Integration: Reference, Permissions: "Needs root and a compatible wireless card.", Limitations: notRun + " Output is kept as files."},
	{ID: "metasploit", Name: "Metasploit Framework", Category: catExploit, Binaries: []string{"msfconsole"}, Package: "metasploit",
		Purpose: "A large framework of exploits and helper modules for demonstrating that a weakness is real.",
		Inputs:  "A module, a target and options.", Outputs: "Sessions, loot files, its own database, XML exports.", Integration: Reference,
		Permissions: "Some modules need root.", Limitations: notRun + " Aylmeri has no exploit actions of any kind."},
	{ID: "searchsploit", Name: "SearchSploit", Category: catExploit, Binaries: []string{"searchsploit"}, Package: "exploitdb",
		Purpose: "Searches a local copy of a public exploit archive by product and version.", Inputs: "Search words.", Outputs: "Text, JSON.",
		Integration: Reference, Permissions: "No special privileges.", Limitations: notRun + " A match by version string is a lead, not proof."},
	{ID: "amass", Name: "Amass", Category: catRecon, Binaries: []string{"amass"}, Package: "amass",
		Purpose: "Finds the subdomains and addresses an organisation exposes, from public sources.", Inputs: "A domain.", Outputs: "Text, JSON.",
		Integration: Reference, Permissions: "No special privileges.", Limitations: notRun + " Output is kept as a file."},
	{ID: "subfinder", Name: "subfinder", Category: catRecon, Binaries: []string{"subfinder"}, Package: "subfinder",
		Purpose: "Lists subdomains of a domain from public sources, without touching the target.", Inputs: "A domain.", Outputs: "Text, JSON.",
		Integration: Reference, Permissions: "No special privileges.", Limitations: notRun + " Output is kept as a file."},
	{ID: "theharvester", Name: "theHarvester", Category: catRecon, Binaries: []string{"theHarvester", "theharvester"}, Package: "theharvester",
		Purpose: "Collects email addresses, names and hosts linked to a domain from public sources.", Inputs: "A domain and sources.", Outputs: "Text, JSON, XML.",
		Integration: Reference, Permissions: "No special privileges.", Limitations: notRun + " Results contain personal data; handle them accordingly."},
	{ID: "binwalk", Name: "Binwalk", Category: catReverse, Binaries: []string{"binwalk"}, Package: "binwalk",
		Purpose: "Looks inside firmware images for the files and file systems packed into them.", Inputs: "A firmware file.", Outputs: "Text and extracted files.",
		Integration: Reference, Permissions: "No special privileges.", Limitations: notRun + " Output is kept as text."},
	{ID: "radare2", Name: "radare2", Category: catReverse, Binaries: []string{"r2", "radare2"}, Package: "radare2",
		Purpose: "Takes programs apart to show their machine instructions and structure.", Inputs: "A program file.", Outputs: "Text.",
		Integration: Reference, Permissions: "No special privileges.", Limitations: notRun},
	{ID: "ghidra", Name: "Ghidra", Category: catReverse, Binaries: []string{"ghidra", "ghidraRun"}, Package: "ghidra",
		Purpose: "Takes programs apart and turns machine instructions back into readable code.", Inputs: "A program file.", Outputs: "Its own project files.",
		Integration: Reference, Permissions: "No special privileges.", Limitations: notRun},
	{ID: "volatility", Name: "Volatility 3", Category: catReverse, Binaries: []string{"vol", "vol3", "volatility3"}, Package: "volatility3",
		Purpose: "Examines a copy of a computer’s memory to see what was running.", Inputs: "A memory image.", Outputs: "Text, JSON, CSV.",
		Integration: Reference, Permissions: "No special privileges.", Limitations: notRun + " Output is kept as a file."},
}

// builtIn describes Aylmeri's own actions as catalogue entries.
func builtIn() []Tool {
	var out []Tool
	for _, s := range action.Specs() {
		t := Tool{ID: "aylmeri:" + s.Name, Name: s.Title, Category: catBuiltIn, Purpose: s.Summary, Integration: BuiltIn,
			Installed: true, Effect: s.Effect, Version: "built in"}
		switch {
		case s.Path:
			t.Inputs = "A host, a port and a path, all of which must be inside the scope."
		case s.Target:
			t.Inputs = "A host and a port, both of which must be inside the scope."
		case s.Evidence:
			t.Inputs = "The ID of evidence already recorded in the same task."
		default:
			t.Inputs = "Nothing."
		}
		if s.Network() {
			t.Outputs = "The raw reply, stored as evidence with its hash, and the facts read from it."
			t.Permissions = "No elevated privileges. One connection per use, only to a host and port the scope allows, and only after you approve it when approvals are on."
			t.Limitations = "One connection, one reply. It does not scan ranges, guess passwords, send payloads or follow redirects."
		} else {
			t.Outputs = "Text for the model to read."
			t.Permissions = "None. It reads what Aylmeri already holds and contacts nothing."
			t.Limitations = "Read-only."
		}
		out = append(out, t)
	}
	return out
}

// List returns the catalogue with install status filled in. paths maps
// a tool's ID to a program the user pointed at in Settings, for tools
// that are not on the PATH. A path is only checked for being an
// executable file; it is never run.
func List(ctx context.Context, paths map[string]string) []Tool {
	tools := append(builtIn(), known...)
	out := make([]Tool, len(tools))
	copy(out, tools)
	var pkgs []string
	for i := range out {
		if out[i].Integration == BuiltIn {
			continue
		}
		if p := paths[out[i].ID]; p != "" && executable(p) {
			out[i].Installed, out[i].Path, out[i].Custom = true, p, true
			continue
		}
		for _, bin := range out[i].Binaries {
			if p, err := exec.LookPath(bin); err == nil {
				out[i].Installed, out[i].Path = true, p
				break
			}
		}
		if out[i].Installed && out[i].Package != "" {
			pkgs = append(pkgs, out[i].Package)
		}
	}
	versions := packageVersions(ctx, pkgs)
	for i := range out {
		if out[i].Installed && !out[i].Custom && out[i].Integration != BuiltIn {
			out[i].Version = versions[out[i].Package]
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return rank(out[i]) < rank(out[j]) })
	return out
}

// Known reports whether id names a catalogue entry that is an outside tool.
func Known(id string) bool {
	for _, t := range known {
		if t.ID == id {
			return true
		}
	}
	return false
}

func rank(t Tool) int {
	switch t.Integration {
	case BuiltIn:
		return 0
	case Import:
		return 1
	}
	return 2
}

func executable(path string) bool {
	if !filepath.IsAbs(path) {
		return false
	}
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular() && info.Mode().Perm()&0o111 != 0
}

// packageVersions asks pacman what version of each package is
// installed. It reads the package database; it runs none of the tools.
// On a system without pacman, versions are simply left empty.
func packageVersions(ctx context.Context, pkgs []string) map[string]string {
	out := map[string]string{}
	if len(pkgs) == 0 {
		return out
	}
	pacman, err := exec.LookPath("pacman")
	if err != nil {
		return out
	}
	ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, pacman, append([]string{"-Q", "--"}, pkgs...)...)
	cmd.Env = []string{"LC_ALL=C", "PATH=/usr/bin:/bin"}
	data, _ := cmd.Output() // a missing package makes it exit 1 and still list the others
	for _, line := range strings.Split(string(data), "\n") {
		f := strings.Fields(line)
		if len(f) == 2 && len(f[1]) <= 64 {
			out[f[0]] = f[1]
		}
	}
	return out
}
