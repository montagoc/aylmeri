package app

// extensions holds the parts of the application built on top of chat:
// evidence, hosts, tools, tasks and reports.
type extensions struct{}

func (a *App) openExtensions() error { return nil }

func (a *App) taskView(id string) any { return nil }

func (a *App) extensionHandlers(h map[string]Handler) {}
