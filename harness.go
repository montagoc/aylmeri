package aylmeri

import (
	"embed"
	"fmt"
	"os"
	"path/filepath"
	"sort"
)

// Harness is the editable layer: prompt, tool guidance and bounded
// model settings, as versioned files. It is loaded once, hashed into
// the run, and frozen for that run. It contains no code and cannot
// change scope, tools, budgets or the verifier.
type Harness struct {
	System   string
	Guidance string
	Settings Settings
	Hash     string
}

type Settings struct {
	Model       string  `json:"model"`
	Context     int     `json:"context"`
	Temperature float64 `json:"temperature"`
	Seed        int     `json:"seed"`
	MaxTokens   int     `json:"max_tokens"`
	// Think, when set, is passed to Ollama to turn a thinking model's
	// reasoning on or off. Unset leaves the model's default.
	Think *bool `json:"think,omitempty"`
}

// Validate bounds the settings a human may put in the editable layer.
func (s Settings) Validate() error {
	if s.Model == "" || len(s.Model) > 256 || s.Context < 1024 || s.Context > 131072 ||
		s.Temperature < 0 || s.Temperature > 1 ||
		s.MaxTokens < 1 || s.MaxTokens > 8192 {
		return fmt.Errorf("settings.json: values out of range (model 1-256 chars, " +
			"context 1024-131072, temperature 0-1, max_tokens 1-8192)")
	}
	if s.MaxTokens >= s.Context {
		return fmt.Errorf("settings.json: max_tokens must be below context")
	}
	return nil
}

var harnessFiles = []string{"guidance.md", "settings.json", "system.md"}

func hashHarness(contents map[string][]byte) string {
	names := append([]string(nil), harnessFiles...)
	sort.Strings(names)
	var all []byte
	for _, name := range names {
		all = append(all, name...)
		all = append(all, 0)
		all = append(all, contents[name]...)
		all = append(all, 0)
	}
	return sha256Hex(all)
}

func LoadHarness(dir string) (*Harness, error) {
	contents := map[string][]byte{}
	for _, name := range harnessFiles {
		data, err := readLimited(filepath.Join(dir, name), 64<<10)
		if err != nil {
			return nil, err
		}
		contents[name] = data
	}
	return parseHarness(contents)
}

func parseHarness(contents map[string][]byte) (*Harness, error) {
	var settings Settings
	if err := decodeStrict(contents["settings.json"], 64<<10, &settings); err != nil {
		return nil, fmt.Errorf("settings.json: %w", err)
	}
	if err := settings.Validate(); err != nil {
		return nil, err
	}
	return &Harness{
		System:   string(contents["system.md"]),
		Guidance: string(contents["guidance.md"]),
		Settings: settings,
		Hash:     hashHarness(contents),
	}, nil
}

// ParseHarnessFiles validates harness text exactly as LoadHarness
// would, without touching disk, so an editor can show the hash a
// save would produce.
func ParseHarnessFiles(system, guidance string, settingsJSON []byte) (*Harness, error) {
	if len(system) > 64<<10 || len(guidance) > 64<<10 {
		return nil, fmt.Errorf("system.md and guidance.md are limited to 64 KiB each")
	}
	return parseHarness(map[string][]byte{"system.md": []byte(system),
		"guidance.md": []byte(guidance), "settings.json": settingsJSON})
}

// SaveHarness validates, then writes the three files through a temp
// file and rename each, so a half-written strap is never loaded.
func SaveHarness(dir, system, guidance string, settingsJSON []byte) (*Harness, error) {
	h, err := ParseHarnessFiles(system, guidance, settingsJSON)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	for name, data := range map[string][]byte{"system.md": []byte(system),
		"guidance.md": []byte(guidance), "settings.json": settingsJSON} {
		if err := writeAtomic(filepath.Join(dir, name), data); err != nil {
			return nil, err
		}
	}
	return h, nil
}

func writeAtomic(path string, data []byte) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".tmp-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Chmod(tmp.Name(), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

//go:embed harness/system.md harness/guidance.md harness/settings.json benchmarks/tasks.json benchmarks/scenarios.json examples/scope.json
var defaults embed.FS

// DefaultFile returns one shipped default (for example
// "benchmarks/scenarios.json") so tools work with no checkout.
func DefaultFile(name string) ([]byte, error) { return defaults.ReadFile(name) }

// Workspace is the folder a console works in: harness/, scopes/,
// runs/ and benchmarks/. InitWorkspace fills in shipped defaults for
// anything missing and never overwrites a file that exists.
type Workspace struct{ Root string }

func (w Workspace) HarnessDir() string { return filepath.Join(w.Root, "harness") }
func (w Workspace) ScopesDir() string  { return filepath.Join(w.Root, "scopes") }
func (w Workspace) RunsDir() string    { return filepath.Join(w.Root, "runs") }
func (w Workspace) BenchDir() string   { return filepath.Join(w.Root, "benchmarks") }

func InitWorkspace(root string) (Workspace, error) {
	w := Workspace{Root: root}
	for _, d := range []string{w.Root, w.HarnessDir(), w.ScopesDir(), w.RunsDir(), w.BenchDir()} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			return w, err
		}
	}
	seed := map[string]string{
		"harness/system.md":         filepath.Join(w.HarnessDir(), "system.md"),
		"harness/guidance.md":       filepath.Join(w.HarnessDir(), "guidance.md"),
		"harness/settings.json":     filepath.Join(w.HarnessDir(), "settings.json"),
		"benchmarks/tasks.json":     filepath.Join(w.BenchDir(), "tasks.json"),
		"benchmarks/scenarios.json": filepath.Join(w.BenchDir(), "scenarios.json"),
		"examples/scope.json":       filepath.Join(w.ScopesDir(), "example-loopback.json"),
	}
	for src, dst := range seed {
		if _, err := os.Lstat(dst); err == nil {
			continue
		}
		data, err := defaults.ReadFile(src)
		if err != nil {
			return w, err
		}
		f, err := os.OpenFile(dst, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if err != nil {
			return w, err
		}
		_, werr := f.Write(data)
		cerr := f.Close()
		if werr != nil {
			return w, werr
		}
		if cerr != nil {
			return w, cerr
		}
	}
	return w, nil
}
