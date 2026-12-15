package app

import (
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"path/filepath"
	"sort"

	"github.com/montagoc/aylmeri/internal/config"
	"github.com/montagoc/aylmeri/internal/ollama"
)

// Handler answers one call from the interface.
type Handler func(ctx context.Context, args json.RawMessage) (any, error)

// handle adapts a typed function to a Handler.
func handle[T any](fn func(ctx context.Context, in T) (any, error)) Handler {
	return func(ctx context.Context, raw json.RawMessage) (any, error) {
		var in T
		if len(raw) > 0 && string(raw) != "null" {
			if err := json.Unmarshal(raw, &in); err != nil {
				return nil, fmt.Errorf("bad arguments: %w", err)
			}
		}
		return fn(ctx, in)
	}
}

// Reply is what every call returns: a result or an explained problem.
type Reply struct {
	OK      bool            `json:"ok"`
	Result  any             `json:"result,omitempty"`
	Problem *ollama.Problem `json:"problem,omitempty"`
}

// Call runs one named call. It never panics into the interface.
func (a *App) Call(ctx context.Context, name string, args json.RawMessage) (reply Reply) {
	defer func() {
		if r := recover(); r != nil {
			reply = Reply{Problem: &ollama.Problem{Title: "Something went wrong inside Aylmeri",
				Detail: "The request could not be completed.", Raw: fmt.Sprint(r)}}
		}
	}()
	h, ok := a.handlers()[name]
	if !ok {
		return Reply{Problem: &ollama.Problem{Title: "Unknown request", Detail: name}}
	}
	result, err := h(ctx, args)
	if err != nil {
		p := a.Explain(err)
		return Reply{Problem: &p}
	}
	return Reply{OK: true, Result: result}
}

// Methods lists every call the interface can make.
func (a *App) Methods() []string {
	var out []string
	for name := range a.handlers() {
		out = append(out, name)
	}
	sort.Strings(out)
	return out
}

type idArg struct {
	ID string `json:"id"`
}

type modelArg struct {
	Connection string `json:"connection"`
	Name       string `json:"name"`
}

func (a *App) handlers() map[string]Handler {
	h := map[string]Handler{
		"boot": handle(func(_ context.Context, _ struct{}) (any, error) { return a.Boot(), nil }),

		"prefs.set": handle(func(_ context.Context, in config.Preferences) (any, error) {
			return a.UpdatePreferences(func(p *config.Preferences) {
				connections, active := p.Connections, in.ActiveConnection
				*p = in
				p.Connections = connections // connections change through their own calls
				p.ActiveConnection = active
			})
		}),
		"window.save": handle(func(_ context.Context, in map[string]any) (any, error) {
			return nil, a.SaveWindowState(in)
		}),
		"render": handle(func(_ context.Context, in struct {
			Markdown string `json:"markdown"`
		}) (any, error) {
			return Render(in.Markdown), nil
		}),
		"storage.info": handle(func(_ context.Context, _ struct{}) (any, error) { return a.Storage(), nil }),

		"connections.test": handle(func(ctx context.Context, in struct {
			Endpoint string            `json:"endpoint"`
			Token    string            `json:"token"`
			ID       string            `json:"id"`
			Headers  map[string]string `json:"headers"`
		}) (any, error) {
			return a.TestConnection(ctx, in.Endpoint, in.Token, in.ID, in.Headers), nil
		}),
		"connections.save": handle(func(_ context.Context, in struct {
			Connection config.Connection `json:"connection"`
			Token      string            `json:"token"`
			ClearToken bool              `json:"clear_token"`
		}) (any, error) {
			return a.SaveConnection(in.Connection, in.Token, in.ClearToken)
		}),
		"connections.delete": handle(func(_ context.Context, in idArg) (any, error) { return a.DeleteConnection(in.ID) }),
		"connections.use": handle(func(_ context.Context, in idArg) (any, error) {
			return a.UpdatePreferences(func(p *config.Preferences) { p.ActiveConnection = in.ID })
		}),

		"models.list": handle(func(ctx context.Context, in struct {
			Connection string `json:"connection"`
			Refresh    bool   `json:"refresh"`
		}) (any, error) {
			return a.Models(ctx, in.Connection, in.Refresh), nil
		}),
		"models.details": handle(func(ctx context.Context, in modelArg) (any, error) {
			return a.ModelDetails(ctx, in.Connection, in.Name)
		}),
		"models.pull": handle(func(_ context.Context, in modelArg) (any, error) { return nil, a.PullModel(in.Connection, in.Name) }),
		"models.cancelPull": handle(func(_ context.Context, in modelArg) (any, error) {
			a.CancelPull(in.Connection, in.Name)
			return nil, nil
		}),
		"models.delete": handle(func(ctx context.Context, in modelArg) (any, error) {
			return nil, a.DeleteModel(ctx, in.Connection, in.Name)
		}),
		"models.unload": handle(func(ctx context.Context, in modelArg) (any, error) {
			return nil, a.UnloadModel(ctx, in.Connection, in.Name)
		}),
		"models.setSettings": handle(func(_ context.Context, in struct {
			Name     string               `json:"name"`
			Settings config.ModelSettings `json:"settings"`
		}) (any, error) {
			return a.UpdatePreferences(func(p *config.Preferences) {
				if in.Settings == (config.ModelSettings{}) {
					delete(p.PerModel, in.Name)
					return
				}
				if p.PerModel == nil {
					p.PerModel = map[string]config.ModelSettings{}
				}
				p.PerModel[in.Name] = in.Settings
			})
		}),

		"chat.list": handle(func(_ context.Context, in struct {
			Query string `json:"query"`
		}) (any, error) {
			return a.Conversations(in.Query), nil
		}),
		"chat.get":  handle(func(_ context.Context, in idArg) (any, error) { return a.Conversation(in.ID) }),
		"chat.send": handle(func(_ context.Context, in SendRequest) (any, error) { return a.Send(in) }),
		"chat.stop": handle(func(_ context.Context, in idArg) (any, error) { a.StopAnswer(in.ID, false); return nil, nil }),
		"chat.regenerate": handle(func(_ context.Context, in struct {
			ID         string `json:"id"`
			Connection string `json:"connection"`
			Model      string `json:"model"`
			Consent    bool   `json:"consent"`
		}) (any, error) {
			return a.Regenerate(in.ID, in.Connection, in.Model, in.Consent)
		}),
		"chat.showAnswer": handle(func(_ context.Context, in struct {
			ID      string `json:"id"`
			Message string `json:"message"`
			Index   int    `json:"index"`
		}) (any, error) {
			return a.ShowAnswer(in.ID, in.Message, in.Index)
		}),
		"chat.rename": handle(func(_ context.Context, in struct {
			ID    string `json:"id"`
			Title string `json:"title"`
		}) (any, error) {
			return a.RenameConversation(in.ID, in.Title)
		}),
		"chat.delete":    handle(func(_ context.Context, in idArg) (any, error) { return nil, a.DeleteConversation(in.ID) }),
		"chat.deleteAll": handle(func(_ context.Context, _ struct{}) (any, error) { return a.DeleteAllConversations() }),
		"chat.setModel": handle(func(_ context.Context, in struct {
			ID         string `json:"id"`
			Connection string `json:"connection"`
			Model      string `json:"model"`
		}) (any, error) {
			return a.SetConversationModel(in.ID, in.Connection, in.Model)
		}),
		"chat.setOverrides": handle(func(_ context.Context, in struct {
			ID       string               `json:"id"`
			Settings config.ModelSettings `json:"settings"`
		}) (any, error) {
			return a.SetConversationOverrides(in.ID, in.Settings)
		}),
		"chat.withdrawConsent": handle(func(_ context.Context, in idArg) (any, error) { return a.WithdrawConsent(in.ID) }),
		"chat.unstage":         handle(func(_ context.Context, in idArg) (any, error) { a.Unstage(in.ID); return nil, nil }),
		"chat.attachFiles": handle(func(_ context.Context, in struct {
			Paths []string `json:"paths"`
		}) (any, error) {
			views, problems := a.AttachFiles(in.Paths)
			return map[string]any{"attachments": views, "problems": problems}, nil
		}),
	}
	a.extensionHandlers(h)
	return h
}

// StorageInfo says where data lives and how much there is.
type StorageInfo struct {
	Paths config.Paths `json:"paths"`
	Areas []StorageUse `json:"areas"`
}

// StorageUse is the size of one kind of data.
type StorageUse struct {
	Name  string `json:"name"`
	Path  string `json:"path"`
	Files int    `json:"files"`
	Bytes int64  `json:"bytes"`
}

// Storage measures what is stored.
func (a *App) Storage() StorageInfo {
	info := StorageInfo{Paths: a.paths}
	for _, area := range []struct{ name, path string }{
		{"Conversations", a.paths.Conversations()}, {"Evidence", a.paths.Evidence()},
		{"Tasks", a.paths.Tasks()}, {"Scopes", a.paths.Scopes()}, {"Reports", a.paths.Reports()}} {
		use := StorageUse{Name: area.name, Path: area.path}
		_ = filepath.WalkDir(area.path, func(_ string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return nil
			}
			if fi, err := d.Info(); err == nil && fi.Mode().IsRegular() {
				use.Files++
				use.Bytes += fi.Size()
			}
			return nil
		})
		info.Areas = append(info.Areas, use)
	}
	return info
}
