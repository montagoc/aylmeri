package record_test

import (
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/montagoc/aylmeri/internal/action"
	"github.com/montagoc/aylmeri/internal/record"
)

func TestVerifierAndChain(t *testing.T) {
	dir := t.TempDir() + "/task"
	rec, err := record.Create(dir)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = rec.Append("task_started", "user", map[string]string{"scope": "test"})
	id, _ := rec.PutArtifact([]byte("SSH-2.0-OpenSSH_9.6\r\n"))
	_, _ = rec.Append("observation", "tool", action.Observation{
		Evidence: id, Kind: "tcp", Subject: "127.0.0.1:22",
		Fields: map[string]string{"state": "open", "banner": "SSH-2.0-OpenSSH_9.6"}})
	good := action.Claim{Predicate: "banner", Subject: "127.0.0.1:22",
		Value: "SSH-2.0-OpenSSH_9.6", Evidence: []string{id}}
	if err := rec.VerifyClaim(good); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []action.Claim{
		{Predicate: "banner", Subject: "127.0.0.1:22", Value: "SSH-2.0-OpenSSH_9.6", Evidence: []string{strings.Repeat("0", 64)}},
		{Predicate: "cve", Subject: "127.0.0.1:22", Value: "CVE-2024-6387", Evidence: []string{id}},
		{Predicate: "state", Subject: "127.0.0.1:3389", Value: "open", Evidence: []string{id}},
		{Predicate: "cve", Subject: "127.0.0.1:22", Value: "", Evidence: []string{id}}, // a missing field is not an empty value
	} {
		if err := rec.VerifyClaim(bad); err == nil {
			t.Errorf("fabricated claim supported: %+v", bad)
		}
	}
	_, _ = rec.Append("claims", "model", []action.Claim{good})
	if err := rec.Verify(); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(rec.Markdown(), "supported") {
		t.Fatalf("markdown:\n%s", rec.Markdown())
	}
	// Tamper with history; the chain must notice.
	path := filepath.Join(dir, "events.jsonl")
	data, _ := os.ReadFile(path)
	data = []byte(strings.Replace(string(data), "OpenSSH_9.6", "OpenSSH_9.7", 1))
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	reopened, err := record.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := reopened.VerifyChain(); err == nil {
		t.Fatal("tampered chain verified")
	}
}

func TestDirectoryAndArtifactSafety(t *testing.T) {
	dir := t.TempDir() + "/task"
	rec, _ := record.Create(dir)
	if _, err := record.Create(dir); err == nil {
		t.Fatal("existing task directory reused")
	}
	// A pre-planted symlink must not redirect an artifact write.
	outside := t.TempDir() + "/outside"
	raw := []byte("new artifact")
	sum := fmt.Sprintf("%x", sha256.Sum256(raw))
	if err := os.Symlink(outside, filepath.Join(dir, "artifacts", sum)); err != nil {
		t.Fatal(err)
	}
	if _, err := rec.PutArtifact(raw); err == nil {
		t.Fatal("symlinked artifact accepted")
	}
	if _, err := os.Stat(outside); !os.IsNotExist(err) {
		t.Fatal("artifact write followed a symlink")
	}
}

// A log written by version 0.3 uses the old event names. It still reads
// as a complete task, and its hashes still verify.
func TestOldEventNamesAreUnderstood(t *testing.T) {
	dir := t.TempDir() + "/old"
	rec, _ := record.Create(dir)
	_, _ = rec.Append("run_started", "human", map[string]string{"scope": "s", "harness_hash": "abc", "task": "t"})
	_, _ = rec.Append("policy_denied", "kernel", map[string]string{"error": "target 10.0.0.9 is out of scope"})
	_, _ = rec.Append("policy_allowed", "kernel", map[string]int{"tool_calls": 1, "max_tool_calls": 4})
	_, _ = rec.Append("claims", "model", []action.Claim{})
	_, _ = rec.Append("run_complete", "verifier", map[string]int{"claims": 0})
	old, err := record.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := old.Verify(); err != nil {
		t.Fatal(err)
	}
	if st, _ := old.Status(); st != record.StatusComplete {
		t.Fatalf("status %q", st)
	}
	stats := old.Stats()
	if stats.Denied != 1 || stats.Allowed != 1 {
		t.Fatalf("stats %+v", stats)
	}
	if old.StartedField("instructions_hash") != "abc" {
		t.Fatal("old instructions hash not found")
	}
	tl := old.Timeline()
	for _, want := range []string{"[START]", "[DENY]", "[ALLOW]", "[COMPLETE]"} {
		if !strings.Contains(tl, want) {
			t.Errorf("timeline lacks %s:\n%s", want, tl)
		}
	}
}
