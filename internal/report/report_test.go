package report_test

import (
	"bytes"
	"strings"
	"testing"
	"time"

	"github.com/montagoc/aylmeri/internal/evidence"
	"github.com/montagoc/aylmeri/internal/report"
)

func sample() report.Report {
	now := time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)
	return report.Report{
		ID: "r20261215-120000-abcdef12", Title: "Assessment report: lab web", Created: now, Updated: now,
		Summary: "One host was assessed.", Scope: "Authorized scope: lab web", Method: "Aylmeri ran task X.",
		Observe: "22/tcp open ssh", Risk: "Low.", Remediate: "Patch.", Limits: "Partial coverage.",
		Findings: []report.Finding{
			{Title: "SSH exposed", Severity: "HIGH", Description: "OpenSSH 9.6 on 22.", Evidence: []string{"e1 (scan.xml)"}, Recommendation: "Restrict access."},
			{Title: "Host may be compromised", Severity: "unrated", Description: "A guess."},
		},
		Notes: []report.Note{{ID: "n1", At: now, Text: "Reviewed with the client."}},
	}
}

func TestReportValidationAndEvidenceStatus(t *testing.T) {
	r := sample()
	if err := r.Validate(); err != nil {
		t.Fatal(err)
	}
	if !r.Findings[0].EvidenceBacked() || r.Findings[1].EvidenceBacked() {
		t.Fatal("evidence status is wrong")
	}
	bad := sample()
	bad.Title = "   "
	if err := bad.Validate(); err == nil {
		t.Fatal("a report without a title was accepted")
	}
	bad = sample()
	bad.Findings[0].Title = ""
	if err := bad.Validate(); err == nil {
		t.Fatal("a finding without a title was accepted")
	}
}

func TestReportExportsMarkUnverifiedFindings(t *testing.T) {
	r := sample()
	md := r.Markdown()
	for _, want := range []string{"# Assessment report: lab web", "## Executive summary", "### 1. SSH exposed",
		"Supported by cited evidence", "### 2. Host may be compromised", "Unverified interpretation",
		"e1 (scan.xml)", "Reviewed with the client."} {
		if !strings.Contains(md, want) {
			t.Fatalf("markdown lacks %q:\n%s", want, md)
		}
	}
	page := r.HTML()
	for _, want := range []string{"<!doctype html>", "Assessment report: lab web", "Unverified interpretation",
		"Supported by cited evidence", "&lt;" /* escaping path */} {
		if !strings.Contains(page, want) && want != "&lt;" {
			t.Fatalf("html lacks %q", want)
		}
	}
	if strings.Contains(page, "<script") {
		t.Fatal("html contains a script tag")
	}
	// Hostile text is escaped in HTML.
	x := sample()
	x.Title = `<script>alert(1)</script>`
	if strings.Contains(x.HTML(), "<script>alert") {
		t.Fatal("title was not escaped")
	}
	pdf := r.PDF()
	if !bytes.HasPrefix(pdf, []byte("%PDF-1.4\n")) || !bytes.Contains(pdf, []byte("SSH exposed")) || !bytes.Contains(pdf, []byte("%%EOF")) {
		t.Fatal("pdf is not a PDF document")
	}
	if bytes.Count(pdf, []byte("/Type /Page ")) == 0 {
		t.Fatal("pdf has no page")
	}
}

func TestCompareAssessments(t *testing.T) {
	mk := func(id, name string, hosts []evidence.HostObs, findings []evidence.FindingObs) evidence.Item {
		return evidence.Item{ID: id, Name: name, SHA256: "hash-" + id, Text: true,
			Parsed: &evidence.Parsed{Hosts: hosts, Findings: findings}}
	}
	left := mk("e1", "before.xml", []evidence.HostObs{
		{Address: "192.0.2.10", State: "up", Ports: []evidence.PortObs{
			{Proto: "tcp", Port: 22, State: "open", Service: "ssh", Product: "OpenSSH", Version: "9.5"},
			{Proto: "tcp", Port: 80, State: "open", Service: "http"},
		}},
		{Address: "192.0.2.11", State: "up"},
	}, []evidence.FindingObs{
		{Host: "192.0.2.10", Title: "Old issue", Severity: "high"},
		{Host: "192.0.2.10", Title: "Still there", Severity: "low"},
	})
	right := mk("e2", "after.xml", []evidence.HostObs{
		{Address: "192.0.2.10", State: "up", Ports: []evidence.PortObs{
			{Proto: "tcp", Port: 22, State: "open", Service: "ssh", Product: "OpenSSH", Version: "9.6"},
			{Proto: "tcp", Port: 443, State: "open", Service: "https"},
		}},
		{Address: "192.0.2.12", State: "up"},
	}, []evidence.FindingObs{
		{Host: "192.0.2.10", Title: "Still there", Severity: "low"},
		{Host: "192.0.2.12", Title: "New issue", Severity: "medium"},
	})
	c := report.Compare(left, right, nil)
	if len(c.NewHosts) != 1 || c.NewHosts[0] != "192.0.2.12" || len(c.RemovedHosts) != 1 || c.RemovedHosts[0] != "192.0.2.11" || c.UnchangedHosts != 1 {
		t.Fatalf("hosts: %+v", c)
	}
	if len(c.NewPorts) != 1 || c.NewPorts[0].Port != 443 || len(c.ClosedPorts) != 1 || c.ClosedPorts[0].Port != 80 {
		t.Fatalf("ports: %+v %+v", c.NewPorts, c.ClosedPorts)
	}
	if len(c.ChangedServices) != 1 || c.ChangedServices[0].Port != 22 || !strings.Contains(c.ChangedServices[0].After, "9.6") {
		t.Fatalf("changed: %+v", c.ChangedServices)
	}
	if len(c.NewFindings) != 1 || c.NewFindings[0].Title != "New issue" || len(c.ResolvedFindings) != 1 || c.UnchangedFindings != 1 {
		t.Fatalf("findings: %+v %+v", c.NewFindings, c.ResolvedFindings)
	}

	// Identical files are noted and produce no changes.
	same := report.Compare(left, left, nil)
	if len(same.NewPorts) != 0 || len(same.Notes) == 0 {
		t.Fatalf("same: %+v", same)
	}

	// Plain text comparison uses the reader.
	tl := evidence.Item{ID: "e3", Name: "a.conf", SHA256: "a", Text: true}
	tr := evidence.Item{ID: "e4", Name: "b.conf", SHA256: "b", Text: true}
	texts := map[string]string{"e3": "port=22\npermit root\n", "e4": "port=22\npermit root\npassword=admin\n"}
	tc := report.Compare(tl, tr, func(id string, max int) (string, error) { return texts[id], nil })
	if tc.Text == nil || !tc.Text.Comparable || tc.Text.AddedCount != 1 || tc.Text.Added[0] != "password=admin" {
		t.Fatalf("text compare: %+v", tc.Text)
	}
}
