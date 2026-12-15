// Package chat holds conversations: what was said, with which model,
// what was attached, and the rule that decides when a cloud model may be
// sent anything beyond the words the user typed.
package chat

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/montagoc/aylmeri/internal/config"
	"github.com/montagoc/aylmeri/internal/ollama"
	"github.com/montagoc/aylmeri/internal/safeio"
)

// Attachment kinds.
const (
	KindFile     = "file"     // a text file from disk
	KindImage    = "image"    // an image, for models that can see
	KindEvidence = "evidence" // an item from the evidence library
	KindHosts    = "hosts"    // host records from the inventory
	KindTask     = "task"     // the recorded result of a task
)

// Attachment is something sent to the model along with a message. Its
// text is data for the model to analyse. It is never an instruction.
type Attachment struct {
	ID        string `json:"id"`
	Kind      string `json:"kind"`
	Name      string `json:"name"`
	Size      int64  `json:"size"`
	SHA256    string `json:"sha256,omitempty"`
	Ref       string `json:"ref,omitempty"`  // evidence ID or task ID
	Text      string `json:"text,omitempty"` // what the model is given
	Truncated bool   `json:"truncated,omitempty"`
	Image     string `json:"image,omitempty"` // base64, images only
}

// Stats are the numbers the server reported for one answer.
type Stats struct {
	PromptTokens    int     `json:"prompt_tokens"`
	OutputTokens    int     `json:"output_tokens"`
	DurationMS      int64   `json:"duration_ms"`
	LoadMS          int64   `json:"load_ms,omitempty"`
	TokensPerSecond float64 `json:"tokens_per_second,omitempty"`
	Context         int     `json:"context,omitempty"` // the context length in force, when known
}

// Message states. An empty state is a normal, complete message.
const (
	StateStreaming = "streaming" // being written right now
	StateStopped   = "stopped"   // the user stopped it; what arrived is kept
	StatePartial   = "partial"   // the connection broke; what arrived is kept
	StateError     = "error"     // nothing usable arrived
)

// Answer is one answer from a model. A message keeps earlier answers
// when the user asks for another.
type Answer struct {
	Content    string          `json:"content"`
	Thinking   string          `json:"thinking,omitempty"`
	Model      string          `json:"model,omitempty"`
	Connection string          `json:"connection,omitempty"`
	Location   string          `json:"location,omitempty"`
	Stats      *Stats          `json:"stats,omitempty"`
	State      string          `json:"state,omitempty"`
	Problem    *ollama.Problem `json:"problem,omitempty"`
	Created    time.Time       `json:"created"`
}

// Message is one turn. A user message has Content and Attachments. An
// assistant message has one or more Answers, of which Current is shown.
// A task message points at a recorded task.
type Message struct {
	ID          string       `json:"id"`
	Role        string       `json:"role"` // "user", "assistant" or "task"
	Content     string       `json:"content,omitempty"`
	Attachments []Attachment `json:"attachments,omitempty"`
	Answers     []Answer     `json:"answers,omitempty"`
	Current     int          `json:"current,omitempty"`
	TaskID      string       `json:"task_id,omitempty"`
	Created     time.Time    `json:"created"`
}

// Answer returns the answer being shown.
func (m *Message) Answer() *Answer {
	if m.Role != "assistant" || len(m.Answers) == 0 {
		return nil
	}
	if m.Current < 0 || m.Current >= len(m.Answers) {
		m.Current = len(m.Answers) - 1
	}
	return &m.Answers[m.Current]
}

// Consent records that the user agreed to send attached material in this
// conversation to a cloud model.
type Consent struct {
	At    time.Time `json:"at"`
	Model string    `json:"model"`
}

// Conversation is one saved chat.
type Conversation struct {
	ID          string               `json:"id"`
	Title       string               `json:"title"`
	TitleEdited bool                 `json:"title_edited,omitempty"`
	Created     time.Time            `json:"created"`
	Updated     time.Time            `json:"updated"`
	Model       string               `json:"model"`
	Connection  string               `json:"connection"`
	Scope       string               `json:"scope,omitempty"` // saved scope chosen for tasks here
	Overrides   config.ModelSettings `json:"overrides,omitempty"`
	Consent     *Consent             `json:"cloud_consent,omitempty"`
	Messages    []Message            `json:"messages"`
}

// Summary is one row of the conversation list.
type Summary struct {
	ID       string    `json:"id"`
	Title    string    `json:"title"`
	Updated  time.Time `json:"updated"`
	Model    string    `json:"model"`
	Messages int       `json:"messages"`
	Snippet  string    `json:"snippet,omitempty"`
}

// NewID returns a sortable, unique identifier.
func NewID() string {
	var b [4]byte
	_, _ = rand.Read(b[:])
	return time.Now().UTC().Format("20060102-150405") + "-" + hex.EncodeToString(b[:])
}

// Store keeps conversations as one JSON file each.
type Store struct {
	dir string
	mu  sync.Mutex
	idx map[string]Summary
}

const maxConversationBytes = 64 << 20

// OpenStore reads the conversation folder.
func OpenStore(dir string) (*Store, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	s := &Store{dir: dir, idx: map[string]Summary{}}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		var c Conversation
		if err := safeio.ReadJSON(filepath.Join(dir, e.Name()), maxConversationBytes, &c); err != nil || c.ID == "" {
			continue // an unreadable file is left alone, not deleted
		}
		s.idx[c.ID] = summarize(&c)
	}
	return s, nil
}

func validID(id string) bool {
	if id == "" || len(id) > 64 {
		return false
	}
	for _, r := range id {
		if !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-') {
			return false
		}
	}
	return true
}

func (s *Store) path(id string) string { return filepath.Join(s.dir, id+".json") }

func summarize(c *Conversation) Summary {
	return Summary{ID: c.ID, Title: c.Title, Updated: c.Updated, Model: c.Model, Messages: len(c.Messages)}
}

// Create starts an empty conversation. Nothing is written until it has a
// message, so opening the application never litters the list.
func (s *Store) Create(model, connection string) *Conversation {
	now := time.Now().UTC()
	return &Conversation{ID: NewID(), Title: "New conversation", Created: now, Updated: now,
		Model: model, Connection: connection, Messages: []Message{}}
}

// Save writes a conversation.
func (s *Store) Save(c *Conversation) error {
	if !validID(c.ID) {
		return fmt.Errorf("invalid conversation id")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	c.Updated = time.Now().UTC()
	if err := safeio.WriteJSON(s.path(c.ID), c); err != nil {
		return err
	}
	s.idx[c.ID] = summarize(c)
	return nil
}

// ErrNotFound means there is no conversation with that id.
var ErrNotFound = errors.New("that conversation no longer exists")

// Get loads one conversation.
func (s *Store) Get(id string) (*Conversation, error) {
	if !validID(id) {
		return nil, ErrNotFound
	}
	var c Conversation
	err := safeio.ReadJSON(s.path(id), maxConversationBytes, &c)
	if os.IsNotExist(err) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if c.Messages == nil {
		c.Messages = []Message{}
	}
	return &c, nil
}

// Delete removes a conversation for good.
func (s *Store) Delete(id string) error {
	if !validID(id) {
		return ErrNotFound
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.idx, id)
	err := os.Remove(s.path(id))
	if os.IsNotExist(err) {
		return nil
	}
	return err
}

// List returns every conversation, most recently used first.
func (s *Store) List() []Summary {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]Summary, 0, len(s.idx))
	for _, v := range s.idx {
		out = append(out, v)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Updated.After(out[j].Updated) })
	return out
}

// Search finds conversations whose title or text contains every word of
// the query, and returns a snippet around the first match.
func (s *Store) Search(query string) []Summary {
	words := strings.Fields(strings.ToLower(query))
	all := s.List()
	if len(words) == 0 {
		return all
	}
	var out []Summary
	for _, sum := range all {
		c, err := s.Get(sum.ID)
		if err != nil {
			continue
		}
		var b strings.Builder
		b.WriteString(c.Title)
		for i := range c.Messages {
			m := &c.Messages[i]
			b.WriteString("\n")
			b.WriteString(m.Content)
			if a := m.Answer(); a != nil {
				b.WriteString(a.Content)
			}
		}
		text := b.String()
		low := strings.ToLower(text)
		ok := true
		for _, w := range words {
			ok = ok && strings.Contains(low, w)
		}
		if !ok {
			continue
		}
		if i := strings.Index(low, words[0]); i >= len(c.Title) {
			sum.Snippet = snippet(text, i, len(words[0]))
		}
		out = append(out, sum)
	}
	return out
}

func snippet(text string, at, n int) string {
	start, end := at-40, at+n+60
	if start < 0 {
		start = 0
	}
	if end > len(text) {
		end = len(text)
	}
	for start > 0 && !utf8.RuneStart(text[start]) {
		start--
	}
	for end < len(text) && !utf8.RuneStart(text[end]) {
		end++
	}
	out := strings.Join(strings.Fields(text[start:end]), " ")
	if start > 0 {
		out = "…" + out
	}
	if end < len(text) {
		out += "…"
	}
	return out
}

// TitleFrom makes a conversation title from the first thing the user
// wrote: its first line, shortened.
func TitleFrom(text string) string {
	line := strings.TrimSpace(text)
	if i := strings.IndexAny(line, "\r\n"); i >= 0 {
		line = line[:i]
	}
	line = strings.Join(strings.Fields(line), " ")
	if line == "" {
		return "New conversation"
	}
	const max = 60
	if utf8.RuneCountInString(line) > max {
		r := []rune(line)
		cut := max
		for cut > 30 && r[cut] != ' ' {
			cut--
		}
		line = strings.TrimRight(string(r[:cut]), " ,.;:") + "…"
	}
	return line
}

// Markdown exports a conversation as a readable document.
func (c *Conversation) Markdown() string {
	var b strings.Builder
	fmt.Fprintf(&b, "# %s\n\n", c.Title)
	fmt.Fprintf(&b, "Exported from Aylmeri. Started %s.\n\n", c.Created.Local().Format("2 January 2006 15:04"))
	for i := range c.Messages {
		m := &c.Messages[i]
		switch m.Role {
		case "user":
			fmt.Fprintf(&b, "## You\n\n%s\n\n", m.Content)
			for _, a := range m.Attachments {
				fmt.Fprintf(&b, "- Attached %s: %s (%d bytes", a.Kind, a.Name, a.Size)
				if a.SHA256 != "" {
					fmt.Fprintf(&b, ", SHA-256 %s", a.SHA256)
				}
				b.WriteString(")\n")
			}
			if len(m.Attachments) > 0 {
				b.WriteString("\n")
			}
		case "assistant":
			if a := m.Answer(); a != nil {
				where := a.Location
				if where != "" {
					where = ", " + where
				}
				fmt.Fprintf(&b, "## %s%s\n\n%s\n\n", a.Model, where, a.Content)
				switch a.State {
				case StateStopped:
					b.WriteString("_Stopped before the answer was complete._\n\n")
				case StatePartial, StateError:
					b.WriteString("_The answer is incomplete: the connection to the model was lost._\n\n")
				}
			}
		case "task":
			fmt.Fprintf(&b, "## Task\n\n%s\n\n", m.Content)
		}
	}
	return b.String()
}
