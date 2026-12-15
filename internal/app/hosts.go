package app

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/montagoc/aylmeri/internal/hosts"
	"github.com/montagoc/aylmeri/internal/record"
)

// tasksSignature changes whenever a task record is added or grows, so
// the inventory knows to rebuild.
func (a *App) tasksSignature() string {
	entries, err := os.ReadDir(a.paths.Tasks())
	if err != nil {
		return ""
	}
	var b strings.Builder
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		if info, err := os.Lstat(filepath.Join(a.paths.Tasks(), e.Name(), "events.jsonl")); err == nil {
			fmt.Fprintf(&b, "%s:%d:%d;", e.Name(), info.Size(), info.ModTime().UnixNano())
		}
	}
	return b.String()
}

// taskRecords reads what recorded tasks observed and concluded.
func (a *App) taskRecords() []hosts.TaskRecord {
	list, err := record.List(a.paths.Tasks(), 0)
	if err != nil {
		return nil
	}
	var out []hosts.TaskRecord
	for i := len(list) - 1; i >= 0; i-- { // oldest first
		sum := list[i]
		if sum.Err != "" {
			continue
		}
		rec, err := record.Open(sum.Dir)
		if err != nil {
			continue
		}
		name := strings.TrimSpace(sum.Task)
		if name == "" {
			name = sum.Name
		}
		name, _ = clipText(name, 80)
		tr := hosts.TaskRecord{ID: sum.Name, Name: name, Model: sum.Model, At: sum.Started, Observations: rec.Observations()}
		for _, c := range rec.Claims() {
			tr.Claims = append(tr.Claims, hosts.TaskClaim{Claim: c, Verified: rec.VerifyClaim(c) == nil})
		}
		out = append(out, tr)
	}
	return out
}

// inventory returns the host inventory, rebuilt only when evidence,
// notes or task records have changed.
func (a *App) inventory() *hosts.Inventory {
	a.ext.invMu.Lock()
	defer a.ext.invMu.Unlock()
	sig := fmt.Sprintf("%d|%s", a.ext.gen, a.tasksSignature())
	if a.ext.inv != nil && a.ext.invSig == sig {
		return a.ext.inv
	}
	items := a.ext.evidence.All()
	inv := hosts.Build(items, a.taskRecords(), a.ext.notes.All())
	a.ext.inv, a.ext.invSig = &inv, sig
	return a.ext.inv
}

// HostList is the inventory as its table shows it.
type HostList struct {
	Rows    []hosts.Row   `json:"rows"`
	Groups  []hosts.Group `json:"groups"`
	Links   []hosts.Link  `json:"links"`
	Sources int           `json:"sources"` // evidence items and tasks that contributed
}

// Hosts returns every host with its summary row.
func (a *App) Hosts() HostList {
	inv := a.inventory()
	seen := map[string]bool{}
	for i := range inv.Hosts {
		for _, s := range inv.Hosts[i].Sources {
			seen[s.Kind+"/"+s.ID] = true
		}
	}
	out := HostList{Rows: inv.Rows(), Groups: inv.Groups, Links: inv.Links, Sources: len(seen)}
	if out.Groups == nil {
		out.Groups = []hosts.Group{}
	}
	return out
}

func (a *App) hostNotesChanged() {
	a.ext.invMu.Lock()
	a.ext.gen++
	a.ext.invMu.Unlock()
}

func (a *App) hostHandlers(h map[string]Handler) {
	type addrArg struct {
		Address string `json:"address"`
		Note    string `json:"note"`
		Text    string `json:"text"`
	}
	get := func(addr string) (any, error) {
		host, ok := a.inventory().Find(addr)
		if !ok {
			return nil, fmt.Errorf("%s is not in the inventory. The evidence that reported it may have been removed", hosts.Key(addr))
		}
		return host, nil
	}
	h["hosts.list"] = handle(func(_ context.Context, _ struct{}) (any, error) { return a.Hosts(), nil })
	h["hosts.get"] = handle(func(_ context.Context, in addrArg) (any, error) { return get(in.Address) })
	h["hosts.note"] = handle(func(_ context.Context, in addrArg) (any, error) {
		if _, ok := a.inventory().Find(in.Address); !ok {
			return nil, fmt.Errorf("%s is not in the inventory", hosts.Key(in.Address))
		}
		if err := a.ext.notes.Add(in.Address, in.Text); err != nil {
			return nil, err
		}
		a.hostNotesChanged()
		return get(in.Address)
	})
	h["hosts.removeNote"] = handle(func(_ context.Context, in addrArg) (any, error) {
		if err := a.ext.notes.Remove(in.Address, in.Note); err != nil {
			return nil, err
		}
		a.hostNotesChanged()
		return get(in.Address)
	})
	h["hosts.attach"] = handle(func(_ context.Context, in struct {
		Addresses []string `json:"addresses"`
	}) (any, error) {
		return a.attachHosts(in.Addresses)
	})
}
