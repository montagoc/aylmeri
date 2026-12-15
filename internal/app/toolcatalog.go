package app

import (
	"context"
	"fmt"
	"os"
	"path/filepath"

	"github.com/montagoc/aylmeri/internal/catalog"
	"github.com/montagoc/aylmeri/internal/config"
)

// Tools lists the tool catalogue with what is installed here.
func (a *App) Tools(ctx context.Context) []catalog.Tool {
	return catalog.List(ctx, a.prefs.Get().ToolPaths)
}

// SetToolPath records where an outside tool's program is, for a tool
// that is not on the PATH. An empty path clears it. Aylmeri only uses
// the path to say whether the tool is installed; it never runs it.
func (a *App) SetToolPath(id, path string) (config.Preferences, error) {
	if !catalog.Known(id) {
		return config.Preferences{}, fmt.Errorf("there is no tool called %q in the catalogue", id)
	}
	if path != "" {
		if !filepath.IsAbs(path) {
			return config.Preferences{}, fmt.Errorf("give the full path to the program, starting with /")
		}
		info, err := os.Stat(path)
		if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0o111 == 0 {
			return config.Preferences{}, fmt.Errorf("%s is not a program that can be run", path)
		}
	}
	return a.UpdatePreferences(func(p *config.Preferences) {
		if p.ToolPaths == nil {
			p.ToolPaths = map[string]string{}
		}
		if path == "" {
			delete(p.ToolPaths, id)
		} else {
			p.ToolPaths[id] = filepath.Clean(path)
		}
	})
}

func (a *App) toolHandlers(h map[string]Handler) {
	h["tools.list"] = handle(func(ctx context.Context, _ struct{}) (any, error) { return a.Tools(ctx), nil })
	h["tools.setPath"] = handle(func(_ context.Context, in struct {
		ID   string `json:"id"`
		Path string `json:"path"`
	}) (any, error) {
		return a.SetToolPath(in.ID, in.Path)
	})
}
