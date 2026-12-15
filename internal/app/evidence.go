package app

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"sort"
	"strings"

	"github.com/montagoc/aylmeri/internal/chat"
	"github.com/montagoc/aylmeri/internal/evidence"
	"github.com/montagoc/aylmeri/internal/hosts"
)

// How much of an item the interface is given at once. The stored item
// is never cut; these only bound what one screen draws.
const (
	evidenceRows    = 500
	evidencePreview = 256 << 10
)

// EvidenceHost is one host an item describes, reduced to a table row.
type EvidenceHost struct {
	Address string `json:"address"`
	Name    string `json:"name,omitempty"`
	State   string `json:"state,omitempty"`
	Open    int    `json:"open"`
	Ports   []int  `json:"ports,omitempty"`
	OS      string `json:"os,omitempty"`
}

// EvidenceView is one item as its screen shows it.
type EvidenceView struct {
	evidence.Summary
	FormatName  string                `json:"format_name"`
	SourcePath  string                `json:"source_path,omitempty"`
	Modified    string                `json:"modified,omitempty"`
	ToolSet     bool                  `json:"tool_set,omitempty"`
	Stored      string                `json:"stored"` // where the unchanged original is kept
	Scanner     string                `json:"scanner,omitempty"`
	Command     string                `json:"command,omitempty"`
	Started     string                `json:"started,omitempty"`
	Columns     []string              `json:"columns,omitempty"`
	Rows        int                   `json:"rows,omitempty"`
	Lines       int                   `json:"lines,omitempty"`
	Clipped     bool                  `json:"clipped,omitempty"`
	HostRows    []EvidenceHost        `json:"host_rows"`
	FindingRows []evidence.FindingObs `json:"finding_rows"`
	Hops        int                   `json:"hops"`
	ParseErrors []string              `json:"parse_errors"`
	Notes       []evidence.Note       `json:"notes"`
	HasDigest   bool                  `json:"has_digest"`
}

func (a *App) viewEvidence(it evidence.Item) EvidenceView {
	v := EvidenceView{Summary: it.Summarize(), FormatName: evidence.FormatNames[it.Format], SourcePath: it.SourcePath, Modified: it.Modified,
		ToolSet: it.ToolSet, HostRows: []EvidenceHost{}, FindingRows: []evidence.FindingObs{}, ParseErrors: it.ParseErrors, Notes: it.Notes,
		HasDigest: it.HasDigest()}
	if v.ParseErrors == nil {
		v.ParseErrors = []string{}
	}
	if v.Notes == nil {
		v.Notes = []evidence.Note{}
	}
	if path, err := a.ext.evidence.OriginalPath(it.ID); err == nil {
		v.Stored = path
	}
	p := it.Parsed
	if p == nil {
		return v
	}
	v.Scanner, v.Command, v.Started, v.Columns, v.Rows, v.Lines, v.Clipped, v.Hops = p.Scanner, p.Command, p.Started, p.Columns, p.Rows, p.Lines, p.Clipped, len(p.Hops)
	for i, h := range p.Hosts {
		if i >= evidenceRows {
			break
		}
		row := EvidenceHost{Address: h.Address, State: h.State}
		if len(h.Hostnames) > 0 {
			row.Name = h.Hostnames[0]
		}
		if len(h.OS) > 0 {
			row.OS = h.OS[0].Name
		}
		for _, pt := range h.Ports {
			if pt.State == "open" {
				row.Open++
				if len(row.Ports) < 12 {
					row.Ports = append(row.Ports, pt.Port)
				}
			}
		}
		v.HostRows = append(v.HostRows, row)
	}
	for i, f := range p.Findings {
		if i >= evidenceRows {
			break
		}
		f.Description, _ = clipText(f.Description, 600)
		f.Solution, _ = clipText(f.Solution, 600)
		v.FindingRows = append(v.FindingRows, f)
	}
	return v
}

// evidenceChanged tells the interface, and makes the host inventory
// rebuild the next time it is asked for.
func (a *App) evidenceChanged() {
	a.ext.invMu.Lock()
	a.ext.gen++
	a.ext.invMu.Unlock()
	a.emit("evidence.changed", nil)
}

// ImportResult says what happened to each file of an import.
type ImportResult struct {
	Imported   []evidence.Summary `json:"imported"`
	Duplicates []evidence.Summary `json:"duplicates"`
	Problems   []string           `json:"problems"`
}

// ImportEvidence brings files into the evidence library. The files
// themselves are read, never changed.
func (a *App) ImportEvidence(paths []string) ImportResult {
	res := ImportResult{Imported: []evidence.Summary{}, Duplicates: []evidence.Summary{}, Problems: []string{}}
	if len(paths) > 200 {
		res.Problems = append(res.Problems, fmt.Sprintf("Only the first 200 of %d files were imported.", len(paths)))
		paths = paths[:200]
	}
	for _, path := range paths {
		it, err := a.ext.evidence.Import(path)
		var dup *evidence.Duplicate
		switch {
		case errors.As(err, &dup):
			res.Duplicates = append(res.Duplicates, dup.Existing.Summarize())
		case err != nil:
			res.Problems = append(res.Problems, filepath.Base(path)+": "+err.Error())
		default:
			res.Imported = append(res.Imported, it.Summarize())
		}
	}
	if len(res.Imported) > 0 {
		a.evidenceChanged()
	}
	return res
}

// EvidenceList is the library as its list shows it.
type EvidenceList struct {
	Items []evidence.Summary `json:"items"`
	Bytes int64              `json:"bytes"`
}

// Evidence lists the library, newest first, optionally filtered.
func (a *App) Evidence(query string) EvidenceList {
	out := EvidenceList{Items: []evidence.Summary{}}
	q := strings.ToLower(strings.TrimSpace(query))
	for _, s := range a.ext.evidence.List() {
		out.Bytes += s.Size
		if q != "" && !strings.Contains(strings.ToLower(s.Name+" "+s.Tool+" "+evidence.FormatNames[s.Format]+" "+s.Summary+" "+s.SHA256), q) {
			continue
		}
		out.Items = append(out.Items, s)
	}
	sort.SliceStable(out.Items, func(i, j int) bool { return out.Items[i].Imported.After(out.Items[j].Imported) })
	return out
}

// attachEvidence stages an item for the next message. With digest it
// sends what Aylmeri read out of the file; otherwise the file's text.
func (a *App) attachEvidence(id string, original bool) (AttachmentView, error) {
	it, err := a.ext.evidence.Get(id)
	if err != nil {
		return AttachmentView{}, err
	}
	at := chat.Attachment{Kind: chat.KindEvidence, Name: it.Name, SHA256: it.SHA256, Ref: it.ID, Size: it.Size}
	switch {
	case it.HasDigest() && !original:
		at.Name = it.Name + " (as read by Aylmeri)"
		at.Text, at.Truncated = it.Digest(maxAttachText)
	case it.Text:
		at.Text, at.Truncated, err = a.ext.evidence.ReadText(id, maxAttachText)
		if err != nil {
			return AttachmentView{}, err
		}
	default:
		return AttachmentView{}, fmt.Errorf("“%s” is not text, so a model cannot read it. It stays in Evidence with its hash", it.Name)
	}
	return a.stage(at)
}

// attachHosts stages host records for the next message.
func (a *App) attachHosts(addresses []string) (AttachmentView, error) {
	if len(addresses) == 0 {
		return AttachmentView{}, fmt.Errorf("no host was chosen")
	}
	inv := a.inventory()
	var b strings.Builder
	n, cut := 0, false
	for _, addr := range addresses {
		h, ok := inv.Find(addr)
		if !ok {
			continue
		}
		text := h.Text()
		if b.Len()+len(text) > maxAttachText {
			cut = true
			break
		}
		b.WriteString(text)
		b.WriteByte('\n')
		n++
	}
	if n == 0 {
		return AttachmentView{}, fmt.Errorf("those hosts are no longer in the inventory")
	}
	name := "Host " + hosts.Key(addresses[0])
	if n > 1 {
		name = fmt.Sprintf("%d host records", n)
	}
	return a.stage(chat.Attachment{Kind: chat.KindHosts, Name: name, Size: int64(b.Len()), Text: b.String(), Truncated: cut || n < len(addresses)})
}

func (a *App) evidenceHandlers(h map[string]Handler) {
	ev := a.ext.evidence
	type noteArg struct {
		ID   string `json:"id"`
		Note string `json:"note"`
		Text string `json:"text"`
	}
	view := func(it evidence.Item, err error) (any, error) {
		if err != nil {
			return nil, err
		}
		return a.viewEvidence(it), nil
	}
	h["evidence.list"] = handle(func(_ context.Context, in struct {
		Query string `json:"query"`
	}) (any, error) {
		return a.Evidence(in.Query), nil
	})
	h["evidence.get"] = handle(func(_ context.Context, in idArg) (any, error) { return view(ev.Get(in.ID)) })
	h["evidence.import"] = handle(func(_ context.Context, in struct {
		Paths []string `json:"paths"`
	}) (any, error) {
		return a.ImportEvidence(in.Paths), nil
	})
	h["evidence.paste"] = handle(func(_ context.Context, in struct {
		Name string `json:"name"`
		Text string `json:"text"`
	}) (any, error) {
		if strings.TrimSpace(in.Text) == "" {
			return nil, fmt.Errorf("there is nothing to keep")
		}
		it, err := ev.ImportBytes(in.Name, []byte(in.Text), evidence.SourcePaste, "")
		if err != nil {
			return nil, err
		}
		a.evidenceChanged()
		return a.viewEvidence(it), nil
	})
	h["evidence.read"] = handle(func(_ context.Context, in idArg) (any, error) {
		text, truncated, err := ev.ReadText(in.ID, evidencePreview)
		if err != nil {
			return nil, err
		}
		return map[string]any{"text": text, "truncated": truncated}, nil
	})
	h["evidence.verify"] = handle(func(_ context.Context, in idArg) (any, error) {
		ok, got, err := ev.Verify(in.ID)
		if err != nil {
			return nil, err
		}
		return map[string]any{"ok": ok, "sha256": got}, nil
	})
	h["evidence.reparse"] = handle(func(_ context.Context, in idArg) (any, error) {
		it, err := ev.Reparse(in.ID)
		if err == nil {
			a.evidenceChanged()
		}
		return view(it, err)
	})
	h["evidence.delete"] = handle(func(_ context.Context, in idArg) (any, error) {
		err := ev.Delete(in.ID)
		if err == nil {
			a.evidenceChanged()
		}
		return nil, err
	})
	h["evidence.rename"] = handle(func(_ context.Context, in struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	}) (any, error) {
		it, err := ev.Rename(in.ID, in.Name)
		if err == nil {
			a.evidenceChanged()
		}
		return view(it, err)
	})
	h["evidence.setTool"] = handle(func(_ context.Context, in struct {
		ID   string `json:"id"`
		Tool string `json:"tool"`
	}) (any, error) {
		it, err := ev.SetTool(in.ID, in.Tool)
		if err == nil {
			a.evidenceChanged()
		}
		return view(it, err)
	})
	h["evidence.annotate"] = handle(func(_ context.Context, in noteArg) (any, error) { return view(ev.Annotate(in.ID, in.Text)) })
	h["evidence.removeNote"] = handle(func(_ context.Context, in noteArg) (any, error) { return view(ev.RemoveNote(in.ID, in.Note)) })
	h["evidence.attach"] = handle(func(_ context.Context, in struct {
		ID       string `json:"id"`
		Original bool   `json:"original"`
	}) (any, error) {
		return a.attachEvidence(in.ID, in.Original)
	})
}

// EvidenceOriginal returns an item's name and where its unchanged
// original is stored, for saving a copy elsewhere.
func (a *App) EvidenceOriginal(id string) (name, path string, err error) {
	it, err := a.ext.evidence.Get(id)
	if err != nil {
		return "", "", err
	}
	path, err = a.ext.evidence.OriginalPath(id)
	return it.Name, path, err
}
