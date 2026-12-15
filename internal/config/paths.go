// Package config is where Aylmeri keeps its files, the user's
// preferences, and the one-time migration from version 0.3.
package config

import (
	"os"
	"path/filepath"
)

// Paths are the four directories Aylmeri uses, following the XDG Base
// Directory specification.
type Paths struct {
	Config string // preferences, edited instructions
	Data   string // conversations, evidence, tasks, scopes, reports
	State  string // window layout, logs
	Cache  string // anything that can be rebuilt
}

func xdg(env, fallback string) string {
	if v := os.Getenv(env); filepath.IsAbs(v) {
		return v
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, fallback)
}

// DefaultPaths resolves the directories. AYLMERI_HOME, when set, puts
// all four under one folder, which is how tests and portable setups
// keep everything in one place.
func DefaultPaths() Paths {
	if root := os.Getenv("AYLMERI_HOME"); filepath.IsAbs(root) {
		return PathsUnder(root)
	}
	return Paths{
		Config: filepath.Join(xdg("XDG_CONFIG_HOME", ".config"), "aylmeri"),
		Data:   filepath.Join(xdg("XDG_DATA_HOME", ".local/share"), "aylmeri"),
		State:  filepath.Join(xdg("XDG_STATE_HOME", ".local/state"), "aylmeri"),
		Cache:  filepath.Join(xdg("XDG_CACHE_HOME", ".cache"), "aylmeri"),
	}
}

// PathsUnder puts all four directories under one root.
func PathsUnder(root string) Paths {
	return Paths{Config: filepath.Join(root, "config"), Data: filepath.Join(root, "data"),
		State: filepath.Join(root, "state"), Cache: filepath.Join(root, "cache")}
}

// Ensure creates every directory, private to the user.
func (p Paths) Ensure() error {
	for _, d := range []string{p.Config, p.Data, p.State, p.Cache, p.Conversations(), p.Evidence(),
		p.Tasks(), p.Scopes(), p.Reports(), p.Instructions()} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			return err
		}
	}
	return nil
}

func (p Paths) Preferences() string   { return filepath.Join(p.Config, "preferences.json") }
func (p Paths) Instructions() string  { return filepath.Join(p.Config, "instructions") }
func (p Paths) Conversations() string { return filepath.Join(p.Data, "conversations") }
func (p Paths) Evidence() string      { return filepath.Join(p.Data, "evidence") }
func (p Paths) HostNotes() string     { return filepath.Join(p.Data, "hosts", "notes.json") }
func (p Paths) Tasks() string         { return filepath.Join(p.Data, "tasks") }
func (p Paths) Scopes() string        { return filepath.Join(p.Data, "scopes") }
func (p Paths) Reports() string       { return filepath.Join(p.Data, "reports") }
func (p Paths) Window() string        { return filepath.Join(p.State, "window.json") }
func (p Paths) Log() string           { return filepath.Join(p.State, "aylmeri.log") }
func (p Paths) MigrationNote() string { return filepath.Join(p.State, "migration.json") }
