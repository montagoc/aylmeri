// Package evidence keeps files the user brings in: scan output, logs,
// configuration files, reports and exports. Each is stored exactly as it
// arrived, with its hash and where it came from, beside whatever Aylmeri
// could read out of it.
//
// Everything in an imported file is untrusted data. It is parsed with
// bounded, non-executing parsers; nothing in it is run, followed or
// treated as an instruction.
package evidence

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/montagoc/aylmeri/internal/safeio"
)

// Limits. A file above MaxStore is refused; a file above MaxParse is
// kept and hashed but not read for structure.
const (
	MaxStore = 512 << 20
	MaxParse = 64 << 20
	maxMeta  = 32 << 20
	maxNotes = 200
	maxNote  = 8000
)

// Where an item came from.
const (
	SourceImport = "import" // a file the user chose
	SourcePaste  = "paste"  // text the user pasted
	SourceTask   = "task"   // recorded by a task Aylmeri ran
)

// Item is one piece of evidence.
type Item struct {
	ID       string    `json:"id"`
	Name     string    `json:"name"`
	Imported time.Time `json:"imported"`
	Size     int64     `json:"size"`
	SHA256   string    `json:"sha256"`

	Source     string `json:"source"`
	SourcePath string `json:"source_path,omitempty"` // where the file was when imported
	Modified   string `json:"modified,omitempty"`    // the file's own timestamp, RFC 3339
	TaskID     string `json:"task_id,omitempty"`

	Format  string `json:"format"`             // see the Format constants
	Tool    string `json:"tool,omitempty"`     // the program that produced it, when known
	ToolSet bool   `json:"tool_set,omitempty"` // the user named the tool by hand
	Text    bool   `json:"text"`               // readable as text

	Parsed      *Parsed  `json:"parsed,omitempty"`
	ParseErrors []string `json:"parse_errors,omitempty"`
	Notes       []Note   `json:"notes,omitempty"`
}

// Note is something the user wrote about an item.
type Note struct {
	ID   string    `json:"id"`
	At   time.Time `json:"at"`
	Text string    `json:"text"`
}

// Summary is an item without its parsed detail, for lists.
type Summary struct {
	ID       string    `json:"id"`
	Name     string    `json:"name"`
	Imported time.Time `json:"imported"`
	Size     int64     `json:"size"`
	SHA256   string    `json:"sha256"`
	Source   string    `json:"source"`
	Format   string    `json:"format"`
	Tool     string    `json:"tool,omitempty"`
	Text     bool      `json:"text"`
	Summary  string    `json:"summary,omitempty"`
	Hosts    int       `json:"hosts"`
	Findings int       `json:"findings"`
	Problems int       `json:"problems"`
	Notes    int       `json:"notes"`
	TaskID   string    `json:"task_id,omitempty"`
}

// Summarize reduces an item to its list entry.
func (it *Item) Summarize() Summary {
	s := Summary{ID: it.ID, Name: it.Name, Imported: it.Imported, Size: it.Size, SHA256: it.SHA256, Source: it.Source,
		Format: it.Format, Tool: it.Tool, Text: it.Text, Problems: len(it.ParseErrors), Notes: len(it.Notes), TaskID: it.TaskID}
	if it.Parsed != nil {
		s.Summary, s.Hosts, s.Findings = it.Parsed.Summary, len(it.Parsed.Hosts), len(it.Parsed.Findings)
	}
	return s
}

// HostAddresses lists the hosts an item describes.
func (it *Item) HostAddresses() []string {
	if it.Parsed == nil {
		return nil
	}
	out := make([]string, 0, len(it.Parsed.Hosts))
	for _, h := range it.Parsed.Hosts {
		out = append(out, h.Address)
	}
	return out
}

// ErrNotFound means there is no item with that ID.
var ErrNotFound = errors.New("that evidence item no longer exists")

// Duplicate is returned by an import when the same bytes are already held.
type Duplicate struct{ Existing Item }

func (d *Duplicate) Error() string {
	return fmt.Sprintf("this file is already in Evidence as “%s” (same SHA-256)", d.Existing.Name)
}

var idPattern = regexp.MustCompile(`^e[0-9]{8}-[0-9]{6}-[0-9a-f]{8}$`)

// ValidID reports whether id has the shape of an evidence ID. It is
// checked before an ID is ever joined to a path.
func ValidID(id string) bool { return idPattern.MatchString(id) }

func newID(now time.Time) string {
	var b [4]byte
	_, _ = rand.Read(b[:])
	return "e" + now.UTC().Format("20060102-150405") + "-" + hex.EncodeToString(b[:])
}

// Store keeps evidence under one directory: a folder per item holding
// the original bytes and a description.
type Store struct {
	dir string
	now func() time.Time

	mu    sync.Mutex
	items map[string]*Item
}

// Open loads the store, creating its directory if needed. An item whose
// description cannot be read is skipped, not deleted.
func Open(dir string) (*Store, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	s := &Store{dir: dir, now: time.Now, items: map[string]*Item{}}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	for _, e := range entries {
		if !e.IsDir() || !ValidID(e.Name()) {
			continue
		}
		var it Item
		if err := safeio.ReadJSON(filepath.Join(dir, e.Name(), "meta.json"), maxMeta, &it); err != nil || it.ID != e.Name() {
			continue
		}
		s.items[it.ID] = &it
	}
	return s, nil
}

func (s *Store) itemDir(id string) string  { return filepath.Join(s.dir, id) }
func (s *Store) original(id string) string { return filepath.Join(s.dir, id, "original") }

// OriginalPath is where an item's untouched bytes are kept.
func (s *Store) OriginalPath(id string) (string, error) {
	if !ValidID(id) {
		return "", ErrNotFound
	}
	s.mu.Lock()
	_, ok := s.items[id]
	s.mu.Unlock()
	if !ok {
		return "", ErrNotFound
	}
	return s.original(id), nil
}

func (s *Store) save(it *Item) error {
	return safeio.WriteJSON(filepath.Join(s.itemDir(it.ID), "meta.json"), it)
}

// Import copies a file into the store, hashes it and reads what it can
// from it. The file itself is never changed. If the same bytes are
// already held, the existing item is returned inside a *Duplicate.
func (s *Store) Import(path string) (Item, error) {
	info, err := os.Stat(path)
	if err != nil {
		return Item{}, fmt.Errorf("it could not be opened")
	}
	if !info.Mode().IsRegular() {
		return Item{}, fmt.Errorf("it is not a regular file")
	}
	if info.Size() > MaxStore {
		return Item{}, fmt.Errorf("it is larger than %d MB", MaxStore>>20)
	}
	f, err := os.Open(path)
	if err != nil {
		return Item{}, fmt.Errorf("it could not be opened")
	}
	defer f.Close()
	abs, _ := filepath.Abs(path)
	return s.add(f, Item{Name: filepath.Base(path), Source: SourceImport, SourcePath: abs,
		Modified: info.ModTime().UTC().Format(time.RFC3339)})
}

// ImportBytes stores data that did not come from a file: pasted text,
// or output recorded by a task.
func (s *Store) ImportBytes(name string, data []byte, source, taskID string) (Item, error) {
	if len(data) == 0 {
		return Item{}, fmt.Errorf("there is nothing to keep")
	}
	if int64(len(data)) > MaxStore {
		return Item{}, fmt.Errorf("it is larger than %d MB", MaxStore>>20)
	}
	name = cleanName(name)
	if name == "" {
		name = "pasted text"
	}
	return s.add(strings.NewReader(string(data)), Item{Name: name, Source: source, TaskID: taskID})
}

func cleanName(name string) string {
	name = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f || r == '/' || r == '\\' {
			return -1
		}
		return r
	}, name)
	name = strings.TrimSpace(name)
	if len(name) > 200 {
		name = name[:200]
	}
	return name
}

func (s *Store) add(r io.Reader, it Item) (Item, error) {
	now := s.now()
	it.ID, it.Imported, it.Name = newID(now), now.UTC(), cleanName(it.Name)
	dir := s.itemDir(it.ID)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return Item{}, err
	}
	fail := func(err error) (Item, error) {
		_ = os.RemoveAll(dir)
		return Item{}, err
	}
	out, err := os.OpenFile(s.original(it.ID), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o400)
	if err != nil {
		return fail(err)
	}
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(out, h), io.LimitReader(r, MaxStore+1))
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return fail(fmt.Errorf("it could not be copied: %w", err))
	}
	if n > MaxStore {
		return fail(fmt.Errorf("it is larger than %d MB", MaxStore>>20))
	}
	if n == 0 {
		return fail(fmt.Errorf("the file is empty"))
	}
	it.Size, it.SHA256 = n, hex.EncodeToString(h.Sum(nil))

	s.mu.Lock()
	for _, have := range s.items {
		if have.SHA256 == it.SHA256 {
			dup := *have
			s.mu.Unlock()
			_ = os.RemoveAll(dir)
			return dup, &Duplicate{Existing: dup}
		}
	}
	s.mu.Unlock()

	s.read(&it)
	if err := s.save(&it); err != nil {
		return fail(err)
	}
	s.mu.Lock()
	s.items[it.ID] = &it
	s.mu.Unlock()
	return it, nil
}

// read fills in the format, tool and parsed detail from the stored bytes.
func (s *Store) read(it *Item) {
	it.Parsed, it.ParseErrors = nil, nil
	if it.Size > MaxParse {
		it.Format, it.Text = FormatUnknown, false
		it.ParseErrors = []string{fmt.Sprintf("The file is larger than %d MB, so it was stored and hashed but not read for hosts or findings.", MaxParse>>20)}
		return
	}
	data, err := safeio.ReadLimited(s.original(it.ID), MaxParse)
	if err != nil {
		it.Format = FormatUnknown
		it.ParseErrors = []string{"The stored copy could not be read back: " + err.Error()}
		return
	}
	res := Parse(it.Name, data)
	it.Format, it.Text, it.Parsed, it.ParseErrors = res.Format, res.Text, res.Parsed, res.Errors
	if !it.ToolSet {
		it.Tool = res.Tool
	}
}

// Reparse reads an item's stored bytes again, for example after Aylmeri
// learns a new format. Notes and the user's choice of tool are kept.
func (s *Store) Reparse(id string) (Item, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	it, ok := s.items[id]
	if !ok || !ValidID(id) {
		return Item{}, ErrNotFound
	}
	next := *it
	s.read(&next)
	if err := s.save(&next); err != nil {
		return Item{}, err
	}
	s.items[id] = &next
	return next, nil
}

// List returns every item, newest first.
func (s *Store) List() []Summary {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]Summary, 0, len(s.items))
	for _, it := range s.items {
		out = append(out, it.Summarize())
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].Imported.Equal(out[j].Imported) {
			return out[i].Imported.After(out[j].Imported)
		}
		return out[i].ID > out[j].ID
	})
	return out
}

// All returns every item in full, oldest first, for building the host
// inventory.
func (s *Store) All() []Item {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]Item, 0, len(s.items))
	for _, it := range s.items {
		out = append(out, *it)
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].Imported.Equal(out[j].Imported) {
			return out[i].Imported.Before(out[j].Imported)
		}
		return out[i].ID < out[j].ID
	})
	return out
}

// Get returns one item in full.
func (s *Store) Get(id string) (Item, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	it, ok := s.items[id]
	if !ok || !ValidID(id) {
		return Item{}, ErrNotFound
	}
	return *it, nil
}

// ReadText returns up to max bytes of an item's original content, and
// whether more was left out. Items that are not text return an error.
func (s *Store) ReadText(id string, max int) (string, bool, error) {
	it, err := s.Get(id)
	if err != nil {
		return "", false, err
	}
	if !it.Text {
		return "", false, fmt.Errorf("“%s” is not a text file, so it cannot be shown or attached. Its original is kept unchanged", it.Name)
	}
	f, err := os.Open(s.original(id))
	if err != nil {
		return "", false, err
	}
	defer f.Close()
	buf := make([]byte, max+1)
	n, _ := io.ReadFull(f, buf)
	buf = buf[:n]
	if n > max {
		// Cut at a line where one is near, so a record is not split.
		buf = buf[:max]
		if i := strings.LastIndexByte(string(buf), '\n'); i > max/2 {
			buf = buf[:i+1]
		}
	}
	return strings.ToValidUTF8(string(buf), "\uFFFD"), int64(len(buf)) < it.Size, nil
}

// Verify hashes the stored original again and reports whether it still
// matches the hash taken at import.
func (s *Store) Verify(id string) (ok bool, got string, err error) {
	it, err := s.Get(id)
	if err != nil {
		return false, "", err
	}
	f, err := os.Open(s.original(id))
	if err != nil {
		return false, "", fmt.Errorf("the stored original is missing")
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return false, "", err
	}
	got = hex.EncodeToString(h.Sum(nil))
	return got == it.SHA256, got, nil
}

// Delete removes an item and its stored original.
func (s *Store) Delete(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.items[id]; !ok || !ValidID(id) {
		return ErrNotFound
	}
	dir := s.itemDir(id)
	_ = os.Chmod(filepath.Join(dir, "original"), 0o600)
	if err := os.RemoveAll(dir); err != nil {
		return err
	}
	delete(s.items, id)
	return nil
}

func (s *Store) update(id string, change func(*Item) error) (Item, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	it, ok := s.items[id]
	if !ok || !ValidID(id) {
		return Item{}, ErrNotFound
	}
	next := *it
	next.Notes = append([]Note(nil), it.Notes...)
	if err := change(&next); err != nil {
		return Item{}, err
	}
	if err := s.save(&next); err != nil {
		return Item{}, err
	}
	s.items[id] = &next
	return next, nil
}

// Annotate adds a note to an item.
func (s *Store) Annotate(id, text string) (Item, error) {
	text = strings.TrimSpace(text)
	if text == "" {
		return Item{}, fmt.Errorf("the note is empty")
	}
	if len(text) > maxNote {
		return Item{}, fmt.Errorf("a note can be at most %d characters", maxNote)
	}
	return s.update(id, func(it *Item) error {
		if len(it.Notes) >= maxNotes {
			return fmt.Errorf("this item already has %d notes", maxNotes)
		}
		var b [4]byte
		_, _ = rand.Read(b[:])
		it.Notes = append(it.Notes, Note{ID: "n" + hex.EncodeToString(b[:]), At: s.now().UTC(), Text: text})
		return nil
	})
}

// RemoveNote deletes one note.
func (s *Store) RemoveNote(id, noteID string) (Item, error) {
	return s.update(id, func(it *Item) error {
		for i, n := range it.Notes {
			if n.ID == noteID {
				it.Notes = append(it.Notes[:i], it.Notes[i+1:]...)
				return nil
			}
		}
		return fmt.Errorf("that note no longer exists")
	})
}

// Rename changes the name an item is shown under. The stored bytes and
// the recorded original path are unaffected.
func (s *Store) Rename(id, name string) (Item, error) {
	name = cleanName(name)
	if name == "" {
		return Item{}, fmt.Errorf("the name is empty")
	}
	return s.update(id, func(it *Item) error { it.Name = name; return nil })
}

// SetTool records which program produced an item, when Aylmeri could
// not tell or guessed wrong. An empty name returns to the guess.
func (s *Store) SetTool(id, tool string) (Item, error) {
	tool = cleanName(tool)
	if len(tool) > 60 {
		return Item{}, fmt.Errorf("the tool name is too long")
	}
	it, err := s.update(id, func(it *Item) error { it.Tool, it.ToolSet = tool, tool != ""; return nil })
	if err != nil || tool != "" {
		return it, err
	}
	return s.Reparse(id)
}
