package aylmeri

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// Event is one hash-chained line of events.jsonl. The chain detects
// casual alteration; it is not a signature and not a backup.
type Event struct {
	Seq     int             `json:"seq"`
	Time    time.Time       `json:"time"`
	Type    string          `json:"type"`
	Actor   string          `json:"actor"`
	Payload json.RawMessage `json:"payload"`
	Prev    string          `json:"prev"`
	Hash    string          `json:"hash"`
}

func (e Event) computeHash() string {
	e.Hash = ""
	data, _ := json.Marshal(e)
	return sha256Hex(data)
}

// Store is a run directory: events.jsonl plus content-addressed
// raw artifacts under artifacts/<sha256>.
type Store struct {
	Dir    string
	mu     sync.Mutex
	events []Event
}

func CreateStore(dir string) (*Store, error) {
	if parent := filepath.Dir(dir); parent != "." {
		if err := os.MkdirAll(parent, 0o700); err != nil {
			return nil, err
		}
	}
	// Mkdir, not MkdirAll: an existing directory (or symlink) is refused,
	// so a run never inherits someone else's files.
	if err := os.Mkdir(dir, 0o700); err != nil {
		return nil, fmt.Errorf("run directory: %w", err)
	}
	if err := os.Mkdir(filepath.Join(dir, "artifacts"), 0o700); err != nil {
		return nil, err
	}
	return &Store{Dir: dir}, nil
}

func OpenStore(dir string) (*Store, error) {
	f, err := os.Open(filepath.Join(dir, "events.jsonl"))
	if err != nil {
		return nil, err
	}
	defer f.Close()
	s := &Store{Dir: dir}
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64*1024), 4<<20)
	for sc.Scan() {
		if len(bytes.TrimSpace(sc.Bytes())) == 0 {
			continue
		}
		var e Event
		if err := decodeStrict(sc.Bytes(), 4<<20, &e); err != nil {
			return nil, fmt.Errorf("events.jsonl: %w", err)
		}
		s.events = append(s.events, e)
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}
	if len(s.events) == 0 {
		return nil, fmt.Errorf("events.jsonl is empty")
	}
	return s, nil
}

func (s *Store) Events() []Event { return s.events }

func (s *Store) Append(typ, actor string, payload any) (Event, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	raw, err := json.Marshal(payload)
	if err != nil {
		return Event{}, err
	}
	e := Event{Seq: len(s.events) + 1, Time: time.Now().UTC(), Type: typ,
		Actor: actor, Payload: raw}
	if len(s.events) > 0 {
		e.Prev = s.events[len(s.events)-1].Hash
	}
	e.Hash = e.computeHash()
	line, _ := json.Marshal(e)
	f, err := os.OpenFile(filepath.Join(s.Dir, "events.jsonl"),
		os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return Event{}, err
	}
	defer f.Close()
	if _, err := f.Write(append(line, '\n')); err != nil {
		return Event{}, err
	}
	if err := f.Sync(); err != nil {
		return Event{}, err
	}
	s.events = append(s.events, e)
	return e, nil
}

// PutArtifact stores raw bytes once, addressed by their SHA-256.
// That hash is the evidence ID claims cite.
func (s *Store) PutArtifact(data []byte) (string, error) {
	id := sha256Hex(data)
	path := filepath.Join(s.Dir, "artifacts", id)
	// O_EXCL: never follow a pre-planted symlink or overwrite in place.
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if os.IsExist(err) {
		_, err := s.ReadArtifact(id) // existing bytes must match the hash
		return id, err
	}
	if err != nil {
		return "", err
	}
	defer f.Close()
	if _, err := f.Write(data); err != nil {
		return "", err
	}
	return id, f.Sync()
}

func (s *Store) ReadArtifact(id string) ([]byte, error) {
	if !validEvidenceID(id) {
		return nil, fmt.Errorf("bad evidence ID")
	}
	path := filepath.Join(s.Dir, "artifacts", id)
	if info, err := os.Lstat(path); err != nil || !info.Mode().IsRegular() {
		return nil, fmt.Errorf("artifact %s is not a regular file", id)
	}
	data, err := readLimited(path, 1<<20)
	if err != nil {
		return nil, err
	}
	if sha256Hex(data) != id {
		return nil, fmt.Errorf("artifact %s does not match its hash", id)
	}
	return data, nil
}

func (s *Store) VerifyChain() error {
	prev := ""
	for i, e := range s.events {
		if e.Seq != i+1 || e.Prev != prev || e.Hash != e.computeHash() {
			return fmt.Errorf("event chain broken at sequence %d", e.Seq)
		}
		prev = e.Hash
	}
	return nil
}

func (s *Store) Observations() []Observation {
	var out []Observation
	for _, e := range s.events {
		if e.Type == "observation" {
			var o Observation
			if json.Unmarshal(e.Payload, &o) == nil {
				out = append(out, o)
			}
		}
	}
	return out
}

func (s *Store) Claims() []Claim {
	var out []Claim
	for _, e := range s.events {
		if e.Type == "claims" {
			var claims []Claim
			if json.Unmarshal(e.Payload, &claims) == nil {
				out = append(out, claims...)
			}
		}
	}
	return out
}

// VerifyClaim is deterministic and narrow on purpose: a claim is
// supported only when a cited artifact exists and an observation
// extracted from it has exactly this subject, field and value.
// Citation existence alone is not truth, and a banner never proves
// a CVE; there is no CVE predicate in the MVP.
func (s *Store) VerifyClaim(c Claim) error {
	if c.Predicate == "" || c.Subject == "" || len(c.Evidence) == 0 ||
		len(c.Evidence) > 16 || len(c.Predicate) > 64 || len(c.Subject) > 512 ||
		len(c.Value) > 4096 {
		return fmt.Errorf("claim needs bounded predicate, subject, value and evidence")
	}
	cited := map[string]bool{}
	for _, id := range c.Evidence {
		if _, err := s.ReadArtifact(id); err != nil {
			return fmt.Errorf("evidence %s: %w", id, err)
		}
		cited[id] = true
	}
	for _, o := range s.Observations() {
		value, present := o.Fields[c.Predicate]
		if cited[o.Evidence] && o.Subject == c.Subject && present && value == c.Value {
			return nil
		}
	}
	return fmt.Errorf("no cited observation supports %s %s=%q",
		c.Subject, c.Predicate, c.Value)
}

func (s *Store) Verify() error {
	if len(s.events) == 0 || s.events[0].Type != "run_started" {
		return fmt.Errorf("run does not start with run_started")
	}
	if err := s.VerifyChain(); err != nil {
		return err
	}
	for _, e := range s.events { // malformed payloads are errors, not skips
		var err error
		switch e.Type {
		case "observation":
			var o Observation
			err = decodeStrict(e.Payload, 4<<20, &o)
		case "claims":
			var c []Claim
			err = decodeStrict(e.Payload, 4<<20, &c)
		}
		if err != nil {
			return fmt.Errorf("event %d (%s): %w", e.Seq, e.Type, err)
		}
	}
	for _, o := range s.Observations() {
		if _, err := s.ReadArtifact(o.Evidence); err != nil {
			return err
		}
	}
	for _, c := range s.Claims() {
		if err := s.VerifyClaim(c); err != nil {
			return err
		}
	}
	return nil
}

// Report renders only recorded events, observations and claims.
// It adds no facts of its own.
func (s *Store) Report() string {
	var b strings.Builder
	b.WriteString("# Aylmeri run report\n\n")
	for _, e := range s.events {
		if e.Type == "run_started" {
			fmt.Fprintf(&b, "Run started %s\n\n```json\n%s\n```\n\n",
				e.Time.Format(time.RFC3339), mdSafe(string(e.Payload)))
		}
		if e.Type == "policy_denied" {
			fmt.Fprintf(&b, "- Policy denied: %q\n", string(e.Payload))
		}
	}
	b.WriteString("\n## Observations\n\n")
	for _, o := range s.Observations() {
		keys := make([]string, 0, len(o.Fields))
		for k := range o.Fields {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		fmt.Fprintf(&b, "- %s %q (evidence `%s`)", o.Kind, o.Subject, o.Evidence)
		for _, k := range keys {
			fmt.Fprintf(&b, " %s=%q", k, o.Fields[k])
		}
		b.WriteString("\n")
	}
	b.WriteString("\n## Claims\n\n")
	for _, c := range s.Claims() {
		status := "supported"
		if err := s.VerifyClaim(c); err != nil {
			status = "UNSUPPORTED: " + err.Error()
		}
		fmt.Fprintf(&b, "- %q %s=%q [%s] evidence %s\n",
			c.Subject, c.Predicate, c.Value, status, strings.Join(c.Evidence, ", "))
	}
	return b.String()
}

// mdSafe keeps recorded JSON from closing the report's code fence.
func mdSafe(s string) string { return strings.ReplaceAll(s, "```", "` ` `") }
