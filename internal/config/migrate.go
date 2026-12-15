package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"time"

	"github.com/montagoc/aylmeri/internal/safeio"
)

// The instruction files version 0.3 shipped. If the user's copies are
// byte-identical they were never edited, and today's text replaces them.
const (
	v03SystemSHA   = "e38f05db7f1f212c3627c239d6052e1311cf652d9c557dc642700a010e5577db"
	v03GuidanceSHA = "30200086804268b7f0c58c9d24d435b6c7904c7af7d9a78506d811716fe1188d"
	v03Placeholder = "replace-with-your-local-model"
)

// Migration is the note left behind after moving a 0.3 workspace to
// today's layout. Nothing is ever deleted.
type Migration struct {
	When    time.Time `json:"when"`
	From    string    `json:"from"`
	Actions []string  `json:"actions"`
}

// Migrate brings a version 0.3 workspace (harness/, scopes/, runs/ and
// benchmarks/ in one data folder) to today's layout. It runs once: when
// a migration note exists it does nothing. It moves and copies; it
// never deletes or overwrites.
func Migrate(p Paths, prefs *Store) (*Migration, error) {
	if _, err := os.Lstat(p.MigrationNote()); err == nil {
		var m Migration
		_ = safeio.ReadJSON(p.MigrationNote(), 1<<20, &m)
		return &m, nil
	}
	old := p.Data
	m := &Migration{When: time.Now().UTC(), From: "0.3"}
	found := false

	// runs/ becomes tasks/: same records, today's name.
	if isDir(filepath.Join(old, "runs")) {
		found = true
		entries, _ := os.ReadDir(filepath.Join(old, "runs"))
		moved := 0
		for _, e := range entries {
			src := filepath.Join(old, "runs", e.Name())
			dst := filepath.Join(p.Tasks(), e.Name())
			if _, err := os.Lstat(dst); err == nil {
				continue // never overwrite
			}
			if err := os.MkdirAll(p.Tasks(), 0o700); err != nil {
				return nil, err
			}
			if err := os.Rename(src, dst); err == nil {
				moved++
			}
		}
		if moved > 0 {
			where := " It appears in History."
			if moved > 1 {
				where = " They appear in History."
			}
			m.Actions = append(m.Actions, plural(moved, "recorded task")+" moved from runs/ to tasks/."+where)
		}
		_ = os.Remove(filepath.Join(old, "runs")) // only succeeds when empty
	}

	// harness/ becomes edited instructions and task settings.
	harness := filepath.Join(old, "harness")
	if isDir(harness) {
		found = true
		sys, serr := safeio.ReadLimited(filepath.Join(harness, "system.md"), 64<<10)
		gui, gerr := safeio.ReadLimited(filepath.Join(harness, "guidance.md"), 64<<10)
		edited := (serr == nil && safeio.SHA256Hex(sys) != v03SystemSHA) ||
			(gerr == nil && safeio.SHA256Hex(gui) != v03GuidanceSHA)
		if edited {
			for name, data := range map[string][]byte{"system.md": sys, "guidance.md": gui} {
				dst := filepath.Join(p.Instructions(), name)
				if _, err := os.Lstat(dst); err != nil && data != nil {
					if err := safeio.WriteAtomic(dst, data); err != nil {
						return nil, err
					}
				}
			}
			m.Actions = append(m.Actions, "Your edited task instructions were copied to Settings, Advanced, Task instructions.")
		} else {
			m.Actions = append(m.Actions, "The task instructions were never edited, so the current text is used.")
		}
		var st struct {
			Model       string  `json:"model"`
			Context     int     `json:"context"`
			Temperature float64 `json:"temperature"`
			Seed        int     `json:"seed"`
			MaxTokens   int     `json:"max_tokens"`
		}
		if data, err := safeio.ReadLimited(filepath.Join(harness, "settings.json"), 64<<10); err == nil &&
			json.Unmarshal(data, &st) == nil && prefs != nil {
			_, err := prefs.Update(func(pr *Preferences) {
				if st.Model != "" && st.Model != v03Placeholder && pr.DefaultModel == "" {
					pr.DefaultModel = st.Model
				}
				if st.Context >= 1024 && st.MaxTokens >= 1 && st.MaxTokens < st.Context {
					pr.Task = TaskSettings{Context: st.Context, Temperature: st.Temperature,
						Seed: st.Seed, MaxTokens: st.MaxTokens}
				}
			})
			if err == nil {
				m.Actions = append(m.Actions, "Model settings were carried over to Settings, AI and Models.")
			}
		}
	}

	// benchmarks/ is no longer used: the self-test suites are built in.
	if isDir(filepath.Join(old, "benchmarks")) {
		found = true
		m.Actions = append(m.Actions, "The benchmarks folder is no longer used and was left untouched; the self-tests are now built in.")
	}
	// scopes/ is already where scopes live, so there is nothing to do,
	// and on its own it does not mean a 0.3 workspace was here.
	if entries, _ := os.ReadDir(filepath.Join(old, "scopes")); found && len(entries) > 0 {
		m.Actions = append(m.Actions, "Saved scopes were kept where they are.")
	}
	if !found {
		return nil, nil // a fresh install: nothing to migrate, nothing to note
	}
	if err := safeio.WriteJSON(p.MigrationNote(), m); err != nil {
		return nil, err
	}
	return m, nil
}

func isDir(path string) bool {
	info, err := os.Lstat(path)
	return err == nil && info.IsDir()
}

func plural(n int, noun string) string {
	if n == 1 {
		return "1 " + noun
	}
	return itoa(n) + " " + noun + "s"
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
