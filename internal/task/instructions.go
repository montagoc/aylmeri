package task

import (
	"embed"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"

	"github.com/montagoc/aylmeri/internal/safeio"
)

// Settings are the inference settings a task uses.
type Settings struct {
	Model       string  `json:"model"`
	Context     int     `json:"context"`
	Temperature float64 `json:"temperature"`
	Seed        int     `json:"seed"`
	MaxTokens   int     `json:"max_tokens"`
	// Think, when set, turns a thinking model's reasoning on or off.
	// Unset leaves the model's default.
	Think *bool `json:"think,omitempty"`
}

// DefaultSettings are conservative settings that suit structured work.
func DefaultSettings(model string) Settings {
	return Settings{Model: model, Context: 16384, Temperature: 0.1, Seed: 42, MaxTokens: 1024}
}

// Validate bounds the settings.
func (s Settings) Validate() error {
	if s.Model == "" || len(s.Model) > 256 {
		return fmt.Errorf("choose a model before starting a task")
	}
	if s.Context < 1024 || s.Context > 2<<20 || s.Temperature < 0 || s.Temperature > 2 ||
		s.MaxTokens < 1 || s.MaxTokens > 65536 {
		return fmt.Errorf("task settings out of range (context 1024 to 2097152, " +
			"temperature 0 to 2, output limit 1 to 65536)")
	}
	if s.MaxTokens >= s.Context {
		return fmt.Errorf("the output limit must be smaller than the context length")
	}
	return nil
}

// Instructions are the editable text a task gives the model, together
// with its inference settings. They are hashed into every task record
// and frozen for that task. They contain no code and cannot change the
// scope, the tools, the limits or the verifier.
type Instructions struct {
	System   string
	Guidance string
	Settings Settings
	Hash     string
}

const maxInstructionBytes = 64 << 10

// NewInstructions validates the text and settings and computes the hash.
func NewInstructions(system, guidance string, settings Settings) (*Instructions, error) {
	if len(system) > maxInstructionBytes || len(guidance) > maxInstructionBytes {
		return nil, fmt.Errorf("task instructions are limited to 64 KiB each")
	}
	if err := settings.Validate(); err != nil {
		return nil, err
	}
	sj, _ := json.Marshal(settings)
	var all []byte
	for _, part := range [][2]string{{"guidance.md", guidance}, {"settings.json", string(sj)}, {"system.md", system}} {
		all = append(all, part[0]...)
		all = append(all, 0)
		all = append(all, part[1]...)
		all = append(all, 0)
	}
	return &Instructions{System: system, Guidance: guidance, Settings: settings,
		Hash: safeio.SHA256Hex(all)}, nil
}

//go:embed instructions/system.md instructions/guidance.md selftest/scenarios.json selftest/scope-checks.json
var embedded embed.FS

// DefaultText returns the instruction text Aylmeri ships with.
func DefaultText() (system, guidance string) {
	s, _ := embedded.ReadFile("instructions/system.md")
	g, _ := embedded.ReadFile("instructions/guidance.md")
	return string(s), string(g)
}

// DefaultInstructions are the shipped instructions with default settings.
func DefaultInstructions(model string) *Instructions {
	s, g := DefaultText()
	in, err := NewInstructions(s, g, DefaultSettings(model))
	if err != nil {
		panic(err) // the shipped defaults are valid by construction
	}
	return in
}

// LoadText reads edited instruction text from dir, falling back to the
// shipped text for any file that does not exist.
func LoadText(dir string) (system, guidance string, err error) {
	system, guidance = DefaultText()
	for name, dst := range map[string]*string{"system.md": &system, "guidance.md": &guidance} {
		data, rerr := safeio.ReadLimited(filepath.Join(dir, name), maxInstructionBytes)
		if os.IsNotExist(rerr) {
			continue
		}
		if rerr != nil {
			return "", "", rerr
		}
		*dst = string(data)
	}
	return system, guidance, nil
}

// SaveText writes edited instruction text to dir.
func SaveText(dir, system, guidance string) error {
	if len(system) > maxInstructionBytes || len(guidance) > maxInstructionBytes {
		return fmt.Errorf("task instructions are limited to 64 KiB each")
	}
	if err := safeio.WriteAtomic(filepath.Join(dir, "system.md"), []byte(system)); err != nil {
		return err
	}
	return safeio.WriteAtomic(filepath.Join(dir, "guidance.md"), []byte(guidance))
}
