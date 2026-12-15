package config_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/montagoc/aylmeri/internal/config"
)

func TestPathsFollowXDG(t *testing.T) {
	t.Setenv("AYLMERI_HOME", "")
	t.Setenv("XDG_CONFIG_HOME", "/x/cfg")
	t.Setenv("XDG_DATA_HOME", "/x/data")
	t.Setenv("XDG_STATE_HOME", "relative-is-ignored")
	t.Setenv("XDG_CACHE_HOME", "")
	t.Setenv("HOME", "/home/u")
	p := config.DefaultPaths()
	if p.Config != "/x/cfg/aylmeri" || p.Data != "/x/data/aylmeri" ||
		p.State != "/home/u/.local/state/aylmeri" || p.Cache != "/home/u/.cache/aylmeri" {
		t.Fatalf("paths: %+v", p)
	}
	t.Setenv("AYLMERI_HOME", "/portable")
	if p := config.DefaultPaths(); p.Data != "/portable/data" || p.Config != "/portable/config" {
		t.Fatalf("portable paths: %+v", p)
	}
}

func TestPreferencesPersistAndRejectBadValues(t *testing.T) {
	path := filepath.Join(t.TempDir(), "cfg", "preferences.json")
	s, err := config.OpenStore(path)
	if err != nil {
		t.Fatal(err)
	}
	d := s.Get()
	if d.Theme != "system" || !d.RequireApproval || !d.AllowCloud || d.OnboardingDone ||
		len(d.Connections) != 1 || d.Connections[0].Kind() != "local" {
		t.Fatalf("defaults: %+v", d)
	}
	temp := 0.4
	if _, err := s.Update(func(p *config.Preferences) {
		p.Theme = "dark"
		p.DefaultModel = "qwen:latest"
		p.Chat.Temperature = &temp
		p.PerModel = map[string]config.ModelSettings{"qwen:latest": {Context: 8192}}
		p.Connections = append(p.Connections, config.Connection{ID: "gpu", Name: "GPU box", Endpoint: "gpu-box.lan:11434", HasToken: true})
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Update(func(p *config.Preferences) { p.Theme = "neon" }); err == nil {
		t.Fatal("invalid theme saved")
	}
	if _, err := s.Update(func(p *config.Preferences) {
		p.Connections[1].Headers = map[string]string{"Authorization": "Bearer x"}
	}); err == nil {
		t.Fatal("a token in a plain header was accepted")
	}
	again, err := config.OpenStore(path)
	if err != nil {
		t.Fatal(err)
	}
	got := again.Get()
	cs := got.ChatSettings("qwen:latest")
	if got.Theme != "dark" || cs.Context != 8192 || cs.Temperature == nil || *cs.Temperature != 0.4 ||
		got.Connections[1].Endpoint != "http://gpu-box.lan:11434" || got.Connections[1].Kind() != "remote" {
		t.Fatalf("reloaded: %+v / %+v", got, cs)
	}
	// The token itself is never in the file.
	raw, _ := os.ReadFile(path)
	if strings.Contains(strings.ToLower(string(raw)), "bearer") || !strings.Contains(string(raw), `"has_token": true`) {
		t.Fatalf("preferences file:\n%s", raw)
	}
	if info, _ := os.Stat(path); info.Mode().Perm() != 0o600 {
		t.Fatalf("preferences mode %v", info.Mode())
	}
	// A broken file is reported, not replaced.
	_ = os.WriteFile(path, []byte("{not json"), 0o600)
	if _, err := config.OpenStore(path); err == nil {
		t.Fatal("a broken preferences file was accepted")
	}
}

func TestMigrationFrom03MovesNothingAway(t *testing.T) {
	p := config.PathsUnder(t.TempDir())
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	write := func(rel, content string) {
		t.Helper()
		full := filepath.Join(p.Data, rel)
		must(os.MkdirAll(filepath.Dir(full), 0o700))
		must(os.WriteFile(full, []byte(content), 0o600))
	}
	write("runs/20261215-095335-example/events.jsonl", `{"seq":1}`+"\n")
	write("harness/system.md", "my own system prompt")
	write("harness/guidance.md", "my own guidance")
	write("harness/settings.json", `{"model":"qwen-local","context":8192,"temperature":0.2,"seed":7,"max_tokens":512}`)
	write("scopes/mine.json", "{}")
	write("benchmarks/tasks.json", "{}")
	must(p.Ensure())
	prefs, err := config.OpenStore(p.Preferences())
	must(err)
	m, err := config.Migrate(p, prefs)
	must(err)
	if m == nil || len(m.Actions) < 4 {
		t.Fatalf("migration: %+v", m)
	}
	for _, want := range []string{
		filepath.Join(p.Tasks(), "20261215-095335-example", "events.jsonl"),
		filepath.Join(p.Instructions(), "system.md"),
		filepath.Join(p.Scopes(), "mine.json"),
		filepath.Join(p.Data, "harness", "system.md"), // the original stays
		filepath.Join(p.Data, "benchmarks", "tasks.json"),
	} {
		if _, err := os.Stat(want); err != nil {
			t.Errorf("missing after migration: %s", want)
		}
	}
	got := prefs.Get()
	if got.DefaultModel != "qwen-local" || got.Task.Context != 8192 || got.Task.MaxTokens != 512 {
		t.Fatalf("settings not carried over: %+v", got.Task)
	}
	// It runs once.
	write("runs/later/events.jsonl", "x")
	again, err := config.Migrate(p, prefs)
	must(err)
	if again == nil || !again.When.Equal(m.When) {
		t.Fatal("migration ran twice")
	}
	if _, err := os.Stat(filepath.Join(p.Data, "runs", "later", "events.jsonl")); err != nil {
		t.Fatal("second run moved files")
	}
	// A fresh install has nothing to migrate and leaves no note.
	fresh := config.PathsUnder(t.TempDir())
	must(fresh.Ensure())
	if m, err := config.Migrate(fresh, nil); err != nil || m != nil {
		t.Fatalf("fresh install: %+v %v", m, err)
	}
	if _, err := os.Stat(fresh.MigrationNote()); !os.IsNotExist(err) {
		t.Fatal("a fresh install left a migration note")
	}
}
