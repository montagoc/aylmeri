package catalog

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/montagoc/aylmeri/internal/action"
)

func TestCatalogueIsHonestAndComplete(t *testing.T) {
	dir := t.TempDir()
	fake := filepath.Join(dir, "gobuster")
	if err := os.WriteFile(fake, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	notExec := filepath.Join(dir, "ffuf")
	_ = os.WriteFile(notExec, []byte("x"), 0o644)
	t.Setenv("PATH", t.TempDir()) // nothing installed, no pacman

	tools := List(context.Background(), map[string]string{"gobuster": fake, "ffuf": notExec, "nikto": "relative/nikto"})
	seen := map[string]Tool{}
	builtIn := 0
	for i, tool := range tools {
		if _, dup := seen[tool.ID]; dup {
			t.Fatalf("%s listed twice", tool.ID)
		}
		seen[tool.ID] = tool
		for field, v := range map[string]string{"name": tool.Name, "category": tool.Category, "purpose": tool.Purpose, "inputs": tool.Inputs,
			"outputs": tool.Outputs, "permissions": tool.Permissions, "limitations": tool.Limitations} {
			if strings.TrimSpace(v) == "" {
				t.Fatalf("%s has no %s", tool.ID, field)
			}
		}
		switch tool.Integration {
		case BuiltIn:
			builtIn++
			if !tool.Installed || i >= len(action.Specs()) {
				t.Fatalf("built-in %s: installed=%v position=%d", tool.ID, tool.Installed, i)
			}
		case Import:
			if tool.Imports == "" || !strings.Contains(tool.Limitations, "does not run this tool") {
				t.Fatalf("%s claims import support without saying what is read, or hides that it is not run", tool.ID)
			}
		case Reference:
			if tool.Imports != "" || !strings.Contains(tool.Limitations, "does not run this tool") {
				t.Fatalf("%s: a reference entry must not claim anything is read: %+v", tool.ID, tool)
			}
		default:
			t.Fatalf("%s has integration %q", tool.ID, tool.Integration)
		}
	}
	if builtIn != len(action.Specs()) {
		t.Fatalf("%d built-in entries for %d actions", builtIn, len(action.Specs()))
	}
	// Only a real executable the user pointed at counts as installed.
	if g := seen["gobuster"]; !g.Installed || !g.Custom || g.Path != fake || g.Version != "" {
		t.Fatalf("gobuster: %+v", g)
	}
	if seen["ffuf"].Installed || seen["nmap"].Installed || seen["nikto"].Installed {
		t.Fatalf("tools reported installed that are not: ffuf=%v nmap=%v nikto=%v", seen["ffuf"].Installed, seen["nmap"].Installed, seen["nikto"].Installed)
	}
	// What Aylmeri says it reads matches what the parsers read.
	for _, id := range []string{"nmap", "masscan", "nuclei", "nessus"} {
		if seen[id].Integration != Import {
			t.Fatalf("%s should be an import entry", id)
		}
	}
	if !Known("nmap") || Known("aylmeri:tcp_connect") || Known("nope") {
		t.Fatal("Known should name outside tools only")
	}
	// No entry lets Aylmeri run an outside program.
	for _, tool := range tools {
		if tool.Integration != BuiltIn && tool.Effect != "" {
			t.Fatalf("%s has an effect, as if Aylmeri ran it", tool.ID)
		}
	}
}
