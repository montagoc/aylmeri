package aylmeri

import (
	"fmt"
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
}

func LoadHarness(dir string) (*Harness, error) {
	files := []string{"system.md", "guidance.md", "settings.json"}
	contents := map[string][]byte{}
	for _, name := range files {
		data, err := readLimited(filepath.Join(dir, name), 64<<10)
		if err != nil {
			return nil, err
		}
		contents[name] = data
	}
	var settings Settings
	if err := decodeStrict(contents["settings.json"], 64<<10, &settings); err != nil {
		return nil, fmt.Errorf("settings.json: %w", err)
	}
	if settings.Model == "" || len(settings.Model) > 256 || settings.Context < 1024 || settings.Context > 131072 ||
		settings.Temperature < 0 || settings.Temperature > 1 ||
		settings.MaxTokens < 1 || settings.MaxTokens > 8192 {
		return nil, fmt.Errorf("settings.json: values out of range")
	}
	sort.Strings(files)
	var all []byte
	for _, name := range files {
		all = append(all, name...)
		all = append(all, 0)
		all = append(all, contents[name]...)
		all = append(all, 0)
	}
	return &Harness{
		System:   string(contents["system.md"]),
		Guidance: string(contents["guidance.md"]),
		Settings: settings,
		Hash:     sha256Hex(all),
	}, nil
}
