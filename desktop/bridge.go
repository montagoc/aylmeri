package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/wailsapp/wails/v2/pkg/runtime"

	"github.com/montagoc/aylmeri/internal/app"
	"github.com/montagoc/aylmeri/internal/config"
	"github.com/montagoc/aylmeri/internal/ollama"
	"github.com/montagoc/aylmeri/internal/safeio"
)

// Bridge is the only object the interface can reach. It has one method.
// Everything the interface asks for goes through Call by name, and
// everything it is told arrives as an event.
type Bridge struct {
	ctx     context.Context
	paths   config.Paths
	app     *app.App
	bootErr error
	secrets *keyringSecrets
	window  map[string]any
	theme   string

	mu      sync.Mutex
	ready   bool
	pending []event
	logMu   sync.Mutex
}

type event struct {
	name string
	data any
}

func newBridge(paths config.Paths) *Bridge {
	b := &Bridge{paths: paths, window: map[string]any{}, secrets: newSecrets()}
	a, err := app.New(app.Options{Paths: paths, Secrets: b.secrets, Emit: b.emit})
	if err != nil {
		b.bootErr = err
		return b
	}
	b.app = a
	b.window = a.WindowState()
	b.theme = a.Preferences().Theme
	return b
}

func (b *Bridge) startup(ctx context.Context) {
	b.ctx = ctx
	runtime.OnFileDrop(ctx, func(_, _ int, paths []string) {
		if len(paths) > 0 {
			b.emit("files.dropped", paths)
		}
	})
}

func (b *Bridge) domReady(ctx context.Context) {
	b.mu.Lock()
	b.ready = true
	pending := b.pending
	b.pending = nil
	b.mu.Unlock()
	for _, e := range pending {
		runtime.EventsEmit(ctx, e.name, e.data)
	}
	startUITest(b)
}

// emit delivers an event to the interface, holding it until the
// interface exists.
func (b *Bridge) emit(name string, data any) {
	b.mu.Lock()
	if !b.ready {
		if len(b.pending) < 256 {
			b.pending = append(b.pending, event{name, data})
		}
		b.mu.Unlock()
		return
	}
	ctx := b.ctx
	b.mu.Unlock()
	runtime.EventsEmit(ctx, name, data)
}

func (b *Bridge) beforeClose(ctx context.Context) bool {
	if b.app != nil {
		state := b.app.WindowState()
		if runtime.WindowIsMaximised(ctx) {
			state["maximised"] = true
		} else {
			w, h := runtime.WindowGetSize(ctx)
			state["width"], state["height"], state["maximised"] = w, h, false
		}
		_ = b.app.SaveWindowState(state)
	}
	return false
}

func (b *Bridge) shutdown(context.Context) {
	if b.app != nil {
		b.app.Close()
	}
}

func (b *Bridge) raise() {
	if b.ctx != nil {
		runtime.WindowUnminimise(b.ctx)
		runtime.WindowShow(b.ctx)
	}
}

// Call answers one request from the interface with a JSON reply.
func (b *Bridge) Call(name string, args string) string {
	started := time.Now()
	reply := b.call(name, json.RawMessage(args))
	b.debug(name, started, reply)
	out, err := json.Marshal(reply)
	if err != nil {
		out, _ = json.Marshal(app.Reply{Problem: &ollama.Problem{Title: "The answer could not be encoded", Raw: err.Error()}})
	}
	return string(out)
}

func (b *Bridge) call(name string, args json.RawMessage) (reply app.Reply) {
	defer func() {
		if r := recover(); r != nil {
			reply = app.Reply{Problem: &ollama.Problem{Title: "Something went wrong inside Aylmeri", Raw: fmt.Sprint(r)}}
		}
	}()
	if b.app == nil {
		return app.Reply{Problem: &ollama.Problem{Title: "Aylmeri could not open its files",
			Detail: b.bootErr.Error(), Fix: "Check that the file named above is readable and valid, or move it aside, then start Aylmeri again.",
			Raw: b.bootErr.Error()}}
	}
	if h, ok := b.local()[name]; ok {
		result, err := h(args)
		if err != nil {
			p := b.app.Explain(err)
			return app.Reply{Problem: &p}
		}
		return app.Reply{OK: true, Result: result}
	}
	return b.app.Call(b.ctx, name, args)
}

// debug writes the name and duration of each call, never its content,
// when the user has turned the debug log on.
func (b *Bridge) debug(name string, started time.Time, reply app.Reply) {
	if b.app == nil || !b.app.Preferences().DebugLog {
		return
	}
	b.logMu.Lock()
	defer b.logMu.Unlock()
	f, err := os.OpenFile(b.paths.Log(), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	defer f.Close()
	if info, err := f.Stat(); err == nil && info.Size() > 8<<20 {
		_ = f.Truncate(0)
	}
	status := "ok"
	if !reply.OK && reply.Problem != nil {
		status = "problem: " + reply.Problem.Title
	}
	fmt.Fprintf(f, "%s %-24s %6d ms  %s\n", started.Format(time.RFC3339), name, time.Since(started).Milliseconds(), status)
}

func decode[T any](raw json.RawMessage) (T, error) {
	var in T
	if len(raw) == 0 || string(raw) == "null" {
		return in, nil
	}
	err := json.Unmarshal(raw, &in)
	return in, err
}

// local are the requests that need the desktop: dialogs, the clipboard,
// the file manager.
func (b *Bridge) local() map[string]func(json.RawMessage) (any, error) {
	return map[string]func(json.RawMessage) (any, error){
		"clipboard.write": func(raw json.RawMessage) (any, error) {
			in, err := decode[struct {
				Text string `json:"text"`
			}](raw)
			if err != nil {
				return nil, err
			}
			return nil, runtime.ClipboardSetText(b.ctx, in.Text)
		},
		"clipboard.read": func(json.RawMessage) (any, error) { return runtime.ClipboardGetText(b.ctx) },
		"app.quit": func(json.RawMessage) (any, error) {
			go runtime.Quit(b.ctx)
			return nil, nil
		},
		"app.reveal": func(raw json.RawMessage) (any, error) {
			in, err := decode[struct {
				Area string `json:"area"`
			}](raw)
			if err != nil {
				return nil, err
			}
			// Only Aylmeri's own folders can be opened, by name.
			for _, area := range b.app.Storage().Areas {
				if area.Name == in.Area {
					return nil, exec.Command("xdg-open", area.Path).Start()
				}
			}
			return nil, fmt.Errorf("unknown folder %q", in.Area)
		},
		"secrets.status": func(json.RawMessage) (any, error) { return b.secrets.Status(), nil },
		"dialog.attach": func(json.RawMessage) (any, error) {
			paths, err := runtime.OpenMultipleFilesDialog(b.ctx, runtime.OpenDialogOptions{Title: "Attach files"})
			if err != nil || len(paths) == 0 {
				return nil, err
			}
			views, problems := b.app.AttachFiles(paths)
			return map[string]any{"attachments": views, "problems": problems}, nil
		},
		"dialog.importEvidence": func(json.RawMessage) (any, error) {
			paths, err := runtime.OpenMultipleFilesDialog(b.ctx, runtime.OpenDialogOptions{Title: "Import evidence"})
			if err != nil || len(paths) == 0 {
				return nil, err
			}
			return b.app.ImportEvidence(paths), nil
		},
		"evidence.saveCopy": func(raw json.RawMessage) (any, error) {
			in, err := decode[struct {
				ID string `json:"id"`
			}](raw)
			if err != nil {
				return nil, err
			}
			name, src, err := b.app.EvidenceOriginal(in.ID)
			if err != nil {
				return nil, err
			}
			dst, err := runtime.SaveFileDialog(b.ctx, runtime.SaveDialogOptions{Title: "Save a copy of the original", DefaultFilename: name, CanCreateDirectories: true})
			if err != nil || dst == "" {
				return "", err
			}
			return dst, copyFile(src, dst)
		},
		"dialog.toolPath": func(raw json.RawMessage) (any, error) {
			in, err := decode[struct {
				ID string `json:"id"`
			}](raw)
			if err != nil {
				return nil, err
			}
			path, err := runtime.OpenFileDialog(b.ctx, runtime.OpenDialogOptions{Title: "Choose the program"})
			if err != nil || path == "" {
				return nil, err
			}
			return b.app.SetToolPath(in.ID, path)
		},
		"reports.export": func(raw json.RawMessage) (any, error) {
			in, err := decode[struct {
				ID     string `json:"id"`
				Format string `json:"format"`
			}](raw)
			if err != nil {
				return nil, err
			}
			name, data, err := b.app.ExportReport(in.ID, in.Format)
			if err != nil {
				return nil, err
			}
			return b.saveAs("Export report", name, data)
		},
		"task.reveal": func(raw json.RawMessage) (any, error) {
			in, err := decode[struct {
				ID string `json:"id"`
			}](raw)
			if err != nil {
				return nil, err
			}
			dir, err := b.app.TaskDir(in.ID)
			if err != nil {
				return nil, err
			}
			return nil, exec.Command("xdg-open", dir).Start()
		},
		"settings.export": func(json.RawMessage) (any, error) {
			data, err := safeio.ReadLimited(b.paths.Preferences(), 1<<20)
			if err != nil {
				return nil, err
			}
			return b.saveAs("Save a copy of settings", "aylmeri-settings.json", data)
		},
		"dialog.scopeFile": func(json.RawMessage) (any, error) {
			path, err := runtime.OpenFileDialog(b.ctx, runtime.OpenDialogOptions{Title: "Open a scope file",
				Filters: []runtime.FileFilter{{DisplayName: "Scope JSON", Pattern: "*.json"}}})
			if err != nil || path == "" {
				return nil, err
			}
			return b.app.ScopeFromFile(path)
		},
		"chat.export": func(raw json.RawMessage) (any, error) {
			in, err := decode[struct {
				ID     string `json:"id"`
				Format string `json:"format"`
			}](raw)
			if err != nil {
				return nil, err
			}
			name, data, err := b.app.ExportConversation(in.ID, in.Format)
			if err != nil {
				return nil, err
			}
			return b.saveAs("Export conversation", name, data)
		},
	}
}

// saveAs asks where to save and writes the file, private to the user.
// It returns the path, or "" when the user cancelled.
func (b *Bridge) saveAs(title, name string, data []byte) (string, error) {
	filter := runtime.FileFilter{DisplayName: strings.ToUpper(strings.TrimPrefix(filepath.Ext(name), ".")) + " file", Pattern: "*" + filepath.Ext(name)}
	path, err := runtime.SaveFileDialog(b.ctx, runtime.SaveDialogOptions{Title: title, DefaultFilename: name,
		Filters: []runtime.FileFilter{filter}, CanCreateDirectories: true})
	if err != nil || path == "" {
		return "", err
	}
	if err := safeio.WriteAtomic(path, data); err != nil {
		return "", fmt.Errorf("the file could not be saved: %w", err)
	}
	return path, nil
}

// copyFile writes a private copy of src at dst through a temporary
// file, so a failed copy leaves nothing half-written behind.
func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return fmt.Errorf("the original could not be opened: %w", err)
	}
	defer in.Close()
	tmp, err := os.CreateTemp(filepath.Dir(dst), ".aylmeri-copy-*")
	if err != nil {
		return fmt.Errorf("the copy could not be created: %w", err)
	}
	defer os.Remove(tmp.Name())
	if _, err := io.Copy(tmp, in); err != nil {
		tmp.Close()
		return fmt.Errorf("the copy could not be written: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Chmod(tmp.Name(), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), dst)
}
