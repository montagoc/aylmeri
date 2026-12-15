package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/montagoc/aylmeri/internal/action"
	"github.com/montagoc/aylmeri/internal/safeio"
	"github.com/montagoc/aylmeri/internal/scope"
)

// ScopeView is one saved scope as the interface shows it.
type ScopeView struct {
	ID            string        `json:"id"`
	Name          string        `json:"name"`
	Authorization string        `json:"authorization"`
	NotBefore     time.Time     `json:"not_before"`
	NotAfter      time.Time     `json:"not_after"`
	Targets       []string      `json:"targets"`
	Ports         []int         `json:"ports"`
	Tools         []string      `json:"tools"`
	Budgets       scope.Budgets `json:"budgets"`
	Hash          string        `json:"hash"`
	Active        bool          `json:"active"`
	Error         string        `json:"error,omitempty"`
}

var scopeIDPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,63}$`)

func viewScope(id string, s *scope.Scope) ScopeView {
	return ScopeView{ID: id, Name: s.Name, Authorization: s.Authorization, NotBefore: s.NotBefore, NotAfter: s.NotAfter,
		Targets: s.Targets, Ports: s.Ports, Tools: s.Tools, Budgets: s.Budgets, Hash: s.Hash(), Active: s.ActiveAt(time.Now())}
}

func scopeSlug(name string) string {
	var b strings.Builder
	lastDash := true
	for _, r := range strings.ToLower(strings.TrimSpace(name)) {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			b.WriteRune(r)
			lastDash = false
		default:
			if !lastDash && b.Len() > 0 {
				b.WriteByte('-')
				lastDash = true
			}
		}
		if b.Len() >= 48 {
			break
		}
	}
	out := strings.Trim(b.String(), "-")
	if out == "" {
		out = "scope"
	}
	return out
}

func (a *App) scopePath(id string) (string, error) {
	if !scopeIDPattern.MatchString(id) {
		return "", fmt.Errorf("that scope name is not valid")
	}
	return filepath.Join(a.paths.Scopes(), id+".json"), nil
}

// Scopes lists every saved scope, newest validity window first.
func (a *App) Scopes() []ScopeView {
	entries, err := os.ReadDir(a.paths.Scopes())
	out := []ScopeView{}
	if err != nil {
		return out
	}
	for _, e := range entries {
		if e.IsDir() || filepath.Ext(e.Name()) != ".json" {
			continue
		}
		id := strings.TrimSuffix(e.Name(), ".json")
		s, err := scope.Load(filepath.Join(a.paths.Scopes(), e.Name()))
		if err != nil {
			out = append(out, ScopeView{ID: id, Name: id, Error: err.Error()})
			continue
		}
		out = append(out, viewScope(id, s))
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Error != "" || out[j].Error != "" {
			return out[i].Error != ""
		}
		if !out[i].NotAfter.Equal(out[j].NotAfter) {
			return out[i].NotAfter.After(out[j].NotAfter)
		}
		return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name)
	})
	return out
}

// Scope returns one saved scope.
func (a *App) Scope(id string) (ScopeView, error) {
	path, err := a.scopePath(id)
	if err != nil {
		return ScopeView{}, err
	}
	s, err := scope.Load(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return ScopeView{}, fmt.Errorf("that scope no longer exists")
		}
		return ScopeView{}, err
	}
	return viewScope(id, s), nil
}

// ScopeInput is what the scope editor sends.
type ScopeInput struct {
	ID            string        `json:"id"`
	Name          string        `json:"name"`
	Authorization string        `json:"authorization"`
	NotBefore     time.Time     `json:"not_before"`
	NotAfter      time.Time     `json:"not_after"`
	Targets       []string      `json:"targets"`
	Ports         []int         `json:"ports"`
	Tools         []string      `json:"tools"`
	Budgets       scope.Budgets `json:"budgets"`
}

func (in ScopeInput) scope() *scope.Scope {
	s := &scope.Scope{Version: 1, Name: strings.TrimSpace(in.Name), Authorization: strings.TrimSpace(in.Authorization),
		NotBefore: in.NotBefore, NotAfter: in.NotAfter, Targets: cleanList(in.Targets), Ports: in.Ports, Tools: cleanList(in.Tools), Budgets: in.Budgets}
	return s
}

func cleanList(in []string) []string {
	out := make([]string, 0, len(in))
	for _, v := range in {
		v = strings.TrimSpace(v)
		if v != "" {
			out = append(out, v)
		}
	}
	return out
}

// SaveScope validates and stores a scope. A new scope gets an id from
// its name; an existing id is replaced in place.
func (a *App) SaveScope(in ScopeInput) (ScopeView, error) {
	s := in.scope()
	if err := s.Validate(); err != nil {
		return ScopeView{}, fmt.Errorf("%s", strings.TrimPrefix(err.Error(), "scope: "))
	}
	id := in.ID
	if id == "" {
		base := scopeSlug(s.Name)
		id = base
		for i := 2; i < 1000; i++ {
			if _, err := os.Stat(filepath.Join(a.paths.Scopes(), id+".json")); os.IsNotExist(err) {
				break
			}
			id = fmt.Sprintf("%s-%d", base, i)
		}
	}
	path, err := a.scopePath(id)
	if err != nil {
		return ScopeView{}, err
	}
	if err := safeio.WriteJSON(path, s); err != nil {
		return ScopeView{}, fmt.Errorf("the scope could not be saved: %w", err)
	}
	return viewScope(id, s), nil
}

// DeleteScope removes a saved scope. Tasks that used it keep their own
// recorded copy, so recorded history is unaffected.
func (a *App) DeleteScope(id string) error {
	path, err := a.scopePath(id)
	if err != nil {
		return err
	}
	if err := os.Remove(path); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("that scope no longer exists")
		}
		return err
	}
	return nil
}

// ScopeFromFile loads a scope file from disk without saving it, so the
// editor can bring an existing file in.
func (a *App) ScopeFromFile(path string) (ScopeView, error) {
	s, err := scope.Load(path)
	if err != nil {
		return ScopeView{}, err
	}
	return viewScope("", s), nil
}

// setConversationScope checks the scope exists before recording it.
func (a *App) setConversationScope(id, scopeID string) (*ConversationView, error) {
	if scopeID != "" {
		if _, err := a.Scope(scopeID); err != nil {
			return nil, err
		}
	}
	return a.SetConversationScope(id, scopeID)
}

func (a *App) scopeHandlers(h map[string]Handler) {
	h["scopes.list"] = handle(func(_ context.Context, _ struct{}) (any, error) { return a.Scopes(), nil })
	h["scopes.get"] = handle(func(_ context.Context, in idArg) (any, error) { return a.Scope(in.ID) })
	h["scopes.save"] = handle(func(_ context.Context, in ScopeInput) (any, error) { return a.SaveScope(in) })
	h["scopes.delete"] = handle(func(_ context.Context, in idArg) (any, error) { return nil, a.DeleteScope(in.ID) })
	h["chat.setScope"] = handle(func(_ context.Context, in struct {
		ID    string `json:"id"`
		Scope string `json:"scope"`
	}) (any, error) {
		return a.setConversationScope(in.ID, in.Scope)
	})
	h["actions.list"] = handle(func(_ context.Context, _ struct{}) (any, error) { return actionViews(), nil })
}

// ActionView is one built-in action as the scope editor lists it.
type ActionView struct {
	Name    string `json:"name"`
	Title   string `json:"title"`
	Summary string `json:"summary"`
	Effect  string `json:"effect"`
}

func actionViews() []ActionView {
	specs := action.Specs()
	out := make([]ActionView, 0, len(specs))
	for _, s := range specs {
		out = append(out, ActionView{Name: s.Name, Title: s.Title, Summary: s.Summary, Effect: s.Effect})
	}
	return out
}
