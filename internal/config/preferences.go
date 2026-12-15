package config

import (
	"fmt"
	"os"
	"sort"
	"strings"
	"sync"

	"github.com/montagoc/aylmeri/internal/ollama"
	"github.com/montagoc/aylmeri/internal/safeio"
)

// Connection is one Ollama server the user has set up.
type Connection struct {
	ID       string            `json:"id"`
	Name     string            `json:"name"`
	Endpoint string            `json:"endpoint"`
	Headers  map[string]string `json:"headers,omitempty"`
	// HasToken says a token for this connection is stored in the
	// desktop keyring. The token itself is never written to this file.
	HasToken bool `json:"has_token,omitempty"`
}

// Kind is local, remote or cloud, read from the address.
func (c Connection) Kind() string {
	_, kind, err := ollama.ParseEndpoint(c.Endpoint)
	if err != nil {
		return ollama.KindRemote
	}
	return kind
}

// SecretKey is the name the connection's token is stored under.
func (c Connection) SecretKey() string { return "connection/" + c.ID }

// ModelSettings are inference settings. A zero or nil field means "use
// the next default": the model's own, then the server's.
type ModelSettings struct {
	Context     int      `json:"context,omitempty"`
	Temperature *float64 `json:"temperature,omitempty"`
	TopP        *float64 `json:"top_p,omitempty"`
	Seed        *int     `json:"seed,omitempty"`
	MaxTokens   int      `json:"max_tokens,omitempty"`
	Think       string   `json:"think,omitempty"` // "", "on", "off", or a level the model supports
	KeepAlive   string   `json:"keep_alive,omitempty"`
	System      string   `json:"system,omitempty"`
}

// Merge returns s with every unset field taken from base.
func (s ModelSettings) Merge(base ModelSettings) ModelSettings {
	if s.Context == 0 {
		s.Context = base.Context
	}
	if s.Temperature == nil {
		s.Temperature = base.Temperature
	}
	if s.TopP == nil {
		s.TopP = base.TopP
	}
	if s.Seed == nil {
		s.Seed = base.Seed
	}
	if s.MaxTokens == 0 {
		s.MaxTokens = base.MaxTokens
	}
	if s.Think == "" {
		s.Think = base.Think
	}
	if s.KeepAlive == "" {
		s.KeepAlive = base.KeepAlive
	}
	if s.System == "" {
		s.System = base.System
	}
	return s
}

// Validate bounds the settings.
func (s ModelSettings) Validate() error {
	if s.Context != 0 && (s.Context < 512 || s.Context > 2<<20) {
		return fmt.Errorf("context length must be between 512 and 2097152 tokens")
	}
	if s.Temperature != nil && (*s.Temperature < 0 || *s.Temperature > 2) {
		return fmt.Errorf("temperature must be between 0 and 2")
	}
	if s.TopP != nil && (*s.TopP < 0 || *s.TopP > 1) {
		return fmt.Errorf("top-p must be between 0 and 1")
	}
	if s.MaxTokens < 0 || s.MaxTokens > 1<<20 {
		return fmt.Errorf("the output limit must be between 0 and 1048576 tokens")
	}
	if len(s.System) > 64<<10 {
		return fmt.Errorf("the system prompt is limited to 64 KiB")
	}
	return nil
}

// TaskSettings are the inference settings tasks use. They are more
// conservative than chat settings because tasks need exact output.
type TaskSettings struct {
	Context     int     `json:"context"`
	Temperature float64 `json:"temperature"`
	Seed        int     `json:"seed"`
	MaxTokens   int     `json:"max_tokens"`
	Think       string  `json:"think,omitempty"`
}

// Preferences is everything the user can set. It is one JSON file.
type Preferences struct {
	Version int `json:"version"`

	// General
	OnboardingDone bool   `json:"onboarding_done"`
	StartIn        string `json:"start_in"` // "new" or "last"
	ConfirmDelete  bool   `json:"confirm_delete"`

	// AI and Models
	Connections      []Connection             `json:"connections"`
	ActiveConnection string                   `json:"active_connection"`
	DefaultModel     string                   `json:"default_model"`
	Chat             ModelSettings            `json:"chat"`
	PerModel         map[string]ModelSettings `json:"per_model,omitempty"`
	Task             TaskSettings             `json:"task"`
	GenerateTitles   bool                     `json:"generate_titles"`

	// Appearance
	Theme     string  `json:"theme"`   // "system", "light" or "dark"
	Density   string  `json:"density"` // "comfortable" or "compact"
	FontScale float64 `json:"font_scale"`
	CodeWrap  bool    `json:"code_wrap"`

	// Tools
	ToolPaths map[string]string `json:"tool_paths,omitempty"`

	// Scope and Approvals
	RequireApproval    bool `json:"require_approval"`
	ScopeValidityHours int  `json:"scope_validity_hours"`
	TaskMaxToolCalls   int  `json:"task_max_tool_calls"`
	TaskMaxModelCalls  int  `json:"task_max_model_calls"`

	// Privacy and Storage
	AllowCloud bool `json:"allow_cloud"`

	// Advanced
	ShowAdvanced bool `json:"show_advanced"`
	DebugLog     bool `json:"debug_log"`
}

const prefsVersion = 1

// Defaults are the preferences of a fresh install.
func Defaults() Preferences {
	return Preferences{
		Version: prefsVersion, StartIn: "new", ConfirmDelete: true,
		Connections:      []Connection{{ID: "local", Name: "This computer", Endpoint: ollama.DefaultEndpoint}},
		ActiveConnection: "local",
		Task:             TaskSettings{Context: 16384, Temperature: 0.1, Seed: 42, MaxTokens: 1024},
		GenerateTitles:   true,
		Theme:            "system", Density: "comfortable", FontScale: 1, CodeWrap: false,
		RequireApproval: true, ScopeValidityHours: 24, TaskMaxToolCalls: 20, TaskMaxModelCalls: 24,
		AllowCloud: true,
	}
}

// Validate checks and normalizes preferences.
func (p *Preferences) Validate() error {
	if p.Theme != "system" && p.Theme != "light" && p.Theme != "dark" {
		return fmt.Errorf("theme must be system, light or dark")
	}
	if p.Density != "comfortable" && p.Density != "compact" {
		return fmt.Errorf("density must be comfortable or compact")
	}
	if p.FontScale < 0.8 || p.FontScale > 1.5 {
		return fmt.Errorf("text size must be between 80%% and 150%%")
	}
	if p.StartIn != "new" && p.StartIn != "last" {
		return fmt.Errorf("start-in must be new or last")
	}
	if len(p.Connections) == 0 {
		return fmt.Errorf("at least one Ollama connection is needed")
	}
	seen := map[string]bool{}
	for i := range p.Connections {
		c := &p.Connections[i]
		canonical, _, err := ollama.ParseEndpoint(c.Endpoint)
		if err != nil {
			return fmt.Errorf("connection %q: %w", c.Name, err)
		}
		c.Endpoint = canonical
		c.Name = strings.TrimSpace(c.Name)
		if c.ID == "" || seen[c.ID] || c.Name == "" || len(c.Name) > 64 {
			return fmt.Errorf("every connection needs a unique id and a short name")
		}
		seen[c.ID] = true
		for k, v := range c.Headers {
			if strings.ContainsAny(k+v, "\r\n") || strings.EqualFold(k, "authorization") {
				return fmt.Errorf("connection %q: header %q is not allowed here; put a token in the token field", c.Name, k)
			}
		}
	}
	if !seen[p.ActiveConnection] {
		p.ActiveConnection = p.Connections[0].ID
	}
	if p.ScopeValidityHours < 1 || p.ScopeValidityHours > 720 {
		return fmt.Errorf("the default scope validity window must be between 1 and 720 hours")
	}
	if p.TaskMaxToolCalls < 1 || p.TaskMaxToolCalls > 1000 || p.TaskMaxModelCalls < 1 || p.TaskMaxModelCalls > 1000 {
		return fmt.Errorf("the task limits must be between 1 and 1000")
	}
	if err := p.Chat.Validate(); err != nil {
		return err
	}
	for name, s := range p.PerModel {
		if err := s.Validate(); err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
	}
	t := p.Task
	if t.Context < 1024 || t.Context > 2<<20 || t.Temperature < 0 || t.Temperature > 2 ||
		t.MaxTokens < 1 || t.MaxTokens > 65536 || t.MaxTokens >= t.Context {
		return fmt.Errorf("task settings out of range (context 1024 to 2097152, temperature 0 to 2, " +
			"output limit 1 to 65536 and below the context length)")
	}
	return nil
}

// Connection finds a connection by id.
func (p Preferences) Connection(id string) (Connection, bool) {
	for _, c := range p.Connections {
		if c.ID == id {
			return c, true
		}
	}
	return Connection{}, false
}

// ChatSettings are the settings a chat with a model uses: that model's
// own overrides on top of the general chat settings.
func (p Preferences) ChatSettings(model string) ModelSettings {
	return p.PerModel[model].Merge(p.Chat)
}

// ModelsWithOverrides lists models that have their own settings.
func (p Preferences) ModelsWithOverrides() []string {
	out := make([]string, 0, len(p.PerModel))
	for name := range p.PerModel {
		out = append(out, name)
	}
	sort.Strings(out)
	return out
}

// Store loads and saves preferences.
type Store struct {
	path string
	mu   sync.Mutex
	cur  Preferences
}

// OpenStore loads preferences, or the defaults when there is no file
// yet. A file that cannot be read is an error; it is never overwritten
// silently.
func OpenStore(path string) (*Store, error) {
	s := &Store{path: path, cur: Defaults()}
	err := safeio.ReadJSON(path, 1<<20, &s.cur)
	if os.IsNotExist(err) {
		return s, nil
	}
	if err != nil {
		return nil, fmt.Errorf("preferences file %s could not be read: %w", path, err)
	}
	if err := s.cur.Validate(); err != nil {
		return nil, fmt.Errorf("preferences file %s: %w", path, err)
	}
	return s, nil
}

// Get returns a copy of the current preferences.
func (s *Store) Get() Preferences {
	s.mu.Lock()
	defer s.mu.Unlock()
	return clonePrefs(s.cur)
}

// Update applies a change, validates the result and saves it. If the
// result is invalid nothing changes.
func (s *Store) Update(change func(*Preferences)) (Preferences, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	next := clonePrefs(s.cur)
	change(&next)
	next.Version = prefsVersion
	if err := next.Validate(); err != nil {
		return clonePrefs(s.cur), err
	}
	if err := safeio.WriteJSON(s.path, next); err != nil {
		return clonePrefs(s.cur), err
	}
	s.cur = next
	return clonePrefs(next), nil
}

func clonePrefs(p Preferences) Preferences {
	p.Connections = append([]Connection(nil), p.Connections...)
	for i, c := range p.Connections {
		if c.Headers != nil {
			h := map[string]string{}
			for k, v := range c.Headers {
				h[k] = v
			}
			p.Connections[i].Headers = h
		}
	}
	if p.PerModel != nil {
		m := map[string]ModelSettings{}
		for k, v := range p.PerModel {
			m[k] = v
		}
		p.PerModel = m
	}
	if p.ToolPaths != nil {
		m := map[string]string{}
		for k, v := range p.ToolPaths {
			m[k] = v
		}
		p.ToolPaths = m
	}
	return p
}

// Secrets stores tokens outside the preferences file. The desktop
// application backs it with the system keyring.
type Secrets interface {
	Get(key string) (string, error)
	Set(key, value string) error
	Delete(key string) error
}

// MemorySecrets keeps secrets for the life of the process only. It is
// used by tests and by the command line, which reads tokens from the
// environment.
type MemorySecrets struct {
	mu sync.Mutex
	m  map[string]string
}

func (s *MemorySecrets) Get(key string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.m[key], nil
}

func (s *MemorySecrets) Set(key, value string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.m == nil {
		s.m = map[string]string{}
	}
	s.m[key] = value
	return nil
}

func (s *MemorySecrets) Delete(key string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.m, key)
	return nil
}
