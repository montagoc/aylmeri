package app

import "github.com/montagoc/aylmeri/internal/safeio"

// WindowState is the remembered layout: window size, panel widths, the
// last screen. It is the interface's own data; this only stores it.
func (a *App) WindowState() map[string]any {
	state := map[string]any{}
	_ = safeio.ReadJSON(a.paths.Window(), 1<<20, &state)
	return state
}

// SaveWindowState stores the layout.
func (a *App) SaveWindowState(state map[string]any) error {
	if len(state) > 64 {
		return nil
	}
	return safeio.WriteJSON(a.paths.Window(), state)
}
