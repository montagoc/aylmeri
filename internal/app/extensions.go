package app

import (
	"sync"

	"github.com/montagoc/aylmeri/internal/evidence"
	"github.com/montagoc/aylmeri/internal/hosts"
)

// extensions holds the parts of the application built on top of chat:
// evidence, hosts, tools, tasks and reports.
type extensions struct {
	evidence *evidence.Store
	notes    *hosts.Notes

	invMu  sync.Mutex
	inv    *hosts.Inventory
	invSig string
	gen    int // bumped whenever evidence or notes change
}

func (a *App) openExtensions() error {
	ev, err := evidence.Open(a.paths.Evidence())
	if err != nil {
		return err
	}
	notes, err := hosts.OpenNotes(a.paths.HostNotes())
	if err != nil {
		return err
	}
	a.ext.evidence, a.ext.notes = ev, notes
	return nil
}

func (a *App) extensionHandlers(h map[string]Handler) {
	a.evidenceHandlers(h)
	a.hostHandlers(h)
	a.toolHandlers(h)
	a.scopeHandlers(h)
	a.taskHandlers(h)
	a.reportHandlers(h)
	a.selftestHandlers(h)
}
