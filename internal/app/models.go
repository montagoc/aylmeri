package app

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/montagoc/aylmeri/internal/config"
	"github.com/montagoc/aylmeri/internal/ollama"
)

// ModelInfo is one model as the interface shows it.
type ModelInfo struct {
	Name          string    `json:"name"`
	Connection    string    `json:"connection"`
	Location      string    `json:"location"` // on-device, private-server or ollama-cloud
	Size          int64     `json:"size"`
	Family        string    `json:"family,omitempty"`
	ParameterSize string    `json:"parameter_size,omitempty"`
	Quantization  string    `json:"quantization,omitempty"`
	Capabilities  []string  `json:"capabilities"`
	Chat          bool      `json:"chat"` // false for embedding-only models
	Tools         bool      `json:"tools"`
	Vision        bool      `json:"vision"`
	Thinking      bool      `json:"thinking"`
	Loaded        bool      `json:"loaded"`
	LoadedContext int       `json:"loaded_context,omitempty"`
	GPUPercent    int       `json:"gpu_percent,omitempty"`
	Modified      time.Time `json:"modified"`
}

// ModelList is what one connection offers.
type ModelList struct {
	Connection config.Connection `json:"connection"`
	Kind       string            `json:"kind"`
	Encrypted  bool              `json:"encrypted"`
	Version    string            `json:"version,omitempty"`
	Models     []ModelInfo       `json:"models"`
	Problem    *ollama.Problem   `json:"problem,omitempty"`
	CloudOff   bool              `json:"cloud_off"` // cloud models are turned off in Settings
}

type cachedModels struct {
	at   time.Time
	list ModelList
}

// client builds a client for a saved connection, with its token from
// the keyring when it has one.
func (a *App) client(connID string) (*ollama.Client, config.Connection, error) {
	p := a.prefs.Get()
	if connID == "" {
		connID = p.ActiveConnection
	}
	conn, ok := p.Connection(connID)
	if !ok {
		return nil, conn, fmt.Errorf("that Ollama connection no longer exists")
	}
	opt := ollama.Options{Headers: conn.Headers}
	if conn.HasToken {
		token, err := a.secrets.Get(conn.SecretKey())
		if err != nil {
			return nil, conn, fmt.Errorf("the saved token for %q could not be read from the keyring: %w", conn.Name, err)
		}
		opt.Token = token
	}
	c, err := ollama.New(conn.Endpoint, opt)
	return c, conn, err
}

// Models lists what a connection offers. Results are kept for a few
// seconds so that drawing the interface does not hammer the server.
func (a *App) Models(ctx context.Context, connID string, refresh bool) ModelList {
	p := a.prefs.Get()
	if connID == "" {
		connID = p.ActiveConnection
	}
	a.modelMu.Lock()
	if c, ok := a.modelCache[connID]; ok && !refresh && time.Since(c.at) < 5*time.Second {
		a.modelMu.Unlock()
		return c.list
	}
	a.modelMu.Unlock()

	client, conn, err := a.client(connID)
	list := ModelList{Connection: conn, Models: []ModelInfo{}, CloudOff: !p.AllowCloud}
	if err != nil {
		list.Problem = &ollama.Problem{Title: "This connection cannot be used", Detail: err.Error(),
			Fix: "Open Settings, AI and Models, and check the connection's address and token.", Raw: err.Error()}
		return list
	}
	list.Kind, list.Encrypted = client.Kind(), client.Encrypted()
	ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	models, err := client.Models(ctx)
	if err != nil {
		d := client.Diagnose(err)
		list.Problem = &d
		return list
	}
	list.Version, _ = client.Version(ctx)
	loaded := map[string]ollama.Loaded{}
	if running, err := client.Running(ctx); err == nil {
		for _, l := range running {
			loaded[l.Name] = l
		}
	}
	for _, m := range models {
		if len(m.Capabilities) == 0 {
			// An older server does not list capabilities; ask for them.
			if d, err := a.show(ctx, client, connID, m); err == nil {
				m.Capabilities = d.Capabilities
			}
		}
		info := ModelInfo{Name: m.Name, Connection: connID, Location: client.Location(m), Size: m.Size,
			Family: m.Family, ParameterSize: m.ParameterSize, Quantization: m.Quantization,
			Capabilities: append([]string{}, m.Capabilities...), Modified: m.Modified,
			Tools: m.Has("tools"), Vision: m.Has("vision"), Thinking: m.Has("thinking")}
		// A model is offered for chat unless the server says it can only
		// embed. A model that lists nothing is assumed to chat.
		info.Chat = m.Has("completion") || !m.Has("embedding")
		if l, ok := loaded[m.Name]; ok {
			info.Loaded, info.LoadedContext, info.GPUPercent = true, l.ContextLength, l.GPUPercent()
		}
		list.Models = append(list.Models, info)
	}
	sort.SliceStable(list.Models, func(i, j int) bool {
		x, y := list.Models[i], list.Models[j]
		if x.Loaded != y.Loaded {
			return x.Loaded
		}
		return strings.ToLower(x.Name) < strings.ToLower(y.Name)
	})
	a.modelMu.Lock()
	a.modelCache[connID] = cachedModels{at: time.Now(), list: list}
	a.modelMu.Unlock()
	return list
}

func (a *App) show(ctx context.Context, client *ollama.Client, connID string, m ollama.Model) (ollama.Details, error) {
	key := connID + "\x00" + m.Name + "\x00" + m.Digest
	a.modelMu.Lock()
	d, ok := a.showCache[key]
	a.modelMu.Unlock()
	if ok {
		return d, nil
	}
	d, err := client.Show(ctx, m.Name)
	if err != nil {
		return d, err
	}
	a.modelMu.Lock()
	a.showCache[key] = d
	a.modelMu.Unlock()
	return d, nil
}

func (a *App) forgetModels(connID string) {
	a.modelMu.Lock()
	delete(a.modelCache, connID)
	a.modelMu.Unlock()
}

// findModel looks a model up by name on a connection.
func (a *App) findModel(ctx context.Context, connID, name string) (ModelInfo, *ollama.Client, error) {
	client, conn, err := a.client(connID)
	if err != nil {
		return ModelInfo{}, nil, err
	}
	list := a.Models(ctx, conn.ID, false)
	if list.Problem != nil {
		return ModelInfo{}, client, &ProblemError{*list.Problem}
	}
	for _, m := range list.Models {
		if m.Name == name || m.Name == name+":latest" || m.Name+":latest" == name {
			return m, client, nil
		}
	}
	return ModelInfo{}, client, &ProblemError{ollama.Problem{
		Title:  "That model is not on this server",
		Detail: fmt.Sprintf("%s does not have a model named %s.", conn.Name, name),
		Fix:    "Pick another model from the list at the top, or download this one in Settings, AI and Models."}}
}

// ProblemError is an error that comes with an explanation and a fix.
type ProblemError struct{ Problem ollama.Problem }

func (e *ProblemError) Error() string { return e.Problem.Title + ". " + e.Problem.Detail }

// Explain turns any error into an explanation for the interface.
func (a *App) Explain(err error) ollama.Problem {
	var pe *ProblemError
	if errors.As(err, &pe) {
		return pe.Problem
	}
	return ollama.Problem{Title: "That did not work", Detail: err.Error(), Raw: err.Error()}
}

// ModelDetails is everything known about one model.
type ModelDetails struct {
	ModelInfo
	MaxContext int                  `json:"max_context"`
	NumCtx     int                  `json:"num_ctx"`
	Parameters string               `json:"parameters,omitempty"`
	System     string               `json:"system,omitempty"`
	License    string               `json:"license,omitempty"`
	Settings   config.ModelSettings `json:"settings"` // this model's own overrides
}

// ModelDetails asks the server about one model.
func (a *App) ModelDetails(ctx context.Context, connID, name string) (ModelDetails, error) {
	info, client, err := a.findModel(ctx, connID, name)
	if err != nil {
		return ModelDetails{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	d, err := client.Show(ctx, info.Name)
	if err != nil {
		return ModelDetails{}, &ProblemError{client.Diagnose(err)}
	}
	license := d.License
	if len(license) > 4000 {
		license = license[:4000] + "\n…"
	}
	return ModelDetails{ModelInfo: info, MaxContext: d.MaxContext, NumCtx: d.NumCtx, Parameters: d.Parameters,
		System: d.System, License: license, Settings: a.prefs.Get().PerModel[info.Name]}, nil
}

// ConnectionTest is the result of trying a connection.
type ConnectionTest struct {
	OK        bool            `json:"ok"`
	Endpoint  string          `json:"endpoint"`
	Kind      string          `json:"kind"`
	Encrypted bool            `json:"encrypted"`
	Version   string          `json:"version,omitempty"`
	Models    int             `json:"models"`
	ChatReady int             `json:"chat_ready"`
	Problem   *ollama.Problem `json:"problem,omitempty"`
}

// TestConnection tries an address without saving anything. An empty
// token with an existing connection id uses that connection's saved one.
func (a *App) TestConnection(ctx context.Context, endpoint, token, existingID string, headers map[string]string) ConnectionTest {
	canonical, kind, err := ollama.ParseEndpoint(endpoint)
	if err != nil {
		return ConnectionTest{Endpoint: endpoint, Problem: &ollama.Problem{Title: "That address is not valid",
			Detail: err.Error(), Fix: "An address looks like http://127.0.0.1:11434 or https://ollama.com."}}
	}
	if token == "" && existingID != "" {
		if c, ok := a.prefs.Get().Connection(existingID); ok && c.HasToken {
			token, _ = a.secrets.Get(c.SecretKey())
		}
	}
	client, err := ollama.New(canonical, ollama.Options{Token: token, Headers: headers})
	if err != nil {
		return ConnectionTest{Endpoint: canonical, Kind: kind, Problem: &ollama.Problem{Title: "That address is not valid", Detail: err.Error()}}
	}
	out := ConnectionTest{Endpoint: canonical, Kind: kind, Encrypted: client.Encrypted()}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	models, err := client.Models(ctx)
	if err != nil {
		d := client.Diagnose(err)
		out.Problem = &d
		return out
	}
	out.OK, out.Models = true, len(models)
	out.Version, _ = client.Version(ctx)
	for _, m := range models {
		if m.Has("completion") || !m.Has("embedding") {
			out.ChatReady++
		}
	}
	return out
}

// SaveConnection adds or changes a connection. A non-empty token is put
// in the keyring; clearToken removes a stored one.
func (a *App) SaveConnection(c config.Connection, token string, clearToken bool) (config.Preferences, error) {
	if c.ID == "" {
		c.ID = "c" + newID()
	}
	if token != "" {
		if err := a.secrets.Set(c.SecretKey(), token); err != nil {
			return a.prefs.Get(), fmt.Errorf("the token could not be saved to the keyring, so nothing was changed: %w", err)
		}
		c.HasToken = true
	} else if clearToken {
		_ = a.secrets.Delete(c.SecretKey())
		c.HasToken = false
	}
	p, err := a.UpdatePreferences(func(p *config.Preferences) {
		for i := range p.Connections {
			if p.Connections[i].ID == c.ID {
				if token == "" && !clearToken {
					c.HasToken = p.Connections[i].HasToken
				}
				p.Connections[i] = c
				return
			}
		}
		p.Connections = append(p.Connections, c)
	})
	a.forgetModels(c.ID)
	return p, err
}

// DeleteConnection removes a connection and its token.
func (a *App) DeleteConnection(id string) (config.Preferences, error) {
	cur := a.prefs.Get()
	if len(cur.Connections) <= 1 {
		return cur, fmt.Errorf("the last connection cannot be removed; change its address instead")
	}
	if c, ok := cur.Connection(id); ok && c.HasToken {
		_ = a.secrets.Delete(c.SecretKey())
	}
	a.forgetModels(id)
	return a.UpdatePreferences(func(p *config.Preferences) {
		kept := p.Connections[:0]
		for _, c := range p.Connections {
			if c.ID != id {
				kept = append(kept, c)
			}
		}
		p.Connections = kept
	})
}

// PullProgress is one step of a download.
type PullProgress struct {
	Connection string          `json:"connection"`
	Model      string          `json:"model"`
	Status     string          `json:"status"`
	Total      int64           `json:"total"`
	Completed  int64           `json:"completed"`
	Done       bool            `json:"done"`
	Cancelled  bool            `json:"cancelled,omitempty"`
	Problem    *ollama.Problem `json:"problem,omitempty"`
}

// PullModel downloads a model in the background and reports progress
// as "models.pull" events.
func (a *App) PullModel(connID, name string) error {
	name = strings.TrimSpace(name)
	if name == "" || strings.ContainsAny(name, " \t\r\n") {
		return fmt.Errorf("enter a model name such as llama3.2 or qwen3:8b")
	}
	client, conn, err := a.client(connID)
	if err != nil {
		return err
	}
	key := conn.ID + "\x00" + name
	a.pullMu.Lock()
	if _, busy := a.pulls[key]; busy {
		a.pullMu.Unlock()
		return fmt.Errorf("%s is already downloading", name)
	}
	ctx, cancel := context.WithCancel(a.ctx)
	a.pulls[key] = cancel
	a.pullMu.Unlock()
	a.wg.Add(1)
	go func() {
		defer a.wg.Done()
		defer func() {
			a.pullMu.Lock()
			delete(a.pulls, key)
			a.pullMu.Unlock()
			cancel()
		}()
		var last time.Time
		totals, done := map[string]int64{}, map[string]int64{}
		err := client.Pull(ctx, name, func(p ollama.Progress) {
			if p.Digest != "" {
				totals[p.Digest], done[p.Digest] = p.Total, p.Completed
			}
			if time.Since(last) < 150*time.Millisecond {
				return
			}
			last = time.Now()
			ev := PullProgress{Connection: conn.ID, Model: name, Status: p.Status}
			for d := range totals {
				ev.Total += totals[d]
				ev.Completed += done[d]
			}
			a.emit("models.pull", ev)
		})
		ev := PullProgress{Connection: conn.ID, Model: name, Done: true, Status: "success"}
		if err != nil {
			if ctx.Err() != nil {
				ev.Cancelled, ev.Status = true, "cancelled"
			} else {
				d := client.Diagnose(err)
				ev.Problem, ev.Status = &d, "failed"
			}
		}
		a.forgetModels(conn.ID)
		a.emit("models.pull", ev)
	}()
	return nil
}

// CancelPull stops a download. What was fetched stays on the server and
// a later download resumes from it.
func (a *App) CancelPull(connID, name string) {
	if connID == "" {
		connID = a.prefs.Get().ActiveConnection
	}
	a.pullMu.Lock()
	if cancel, ok := a.pulls[connID+"\x00"+name]; ok {
		cancel()
	}
	a.pullMu.Unlock()
}

// DeleteModel removes a model from the server.
func (a *App) DeleteModel(ctx context.Context, connID, name string) error {
	client, conn, err := a.client(connID)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	if err := client.Delete(ctx, name); err != nil {
		return &ProblemError{client.Diagnose(err)}
	}
	a.forgetModels(conn.ID)
	return nil
}

// UnloadModel asks the server to free a model's memory.
func (a *App) UnloadModel(ctx context.Context, connID, name string) error {
	client, conn, err := a.client(connID)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	if err := client.Unload(ctx, name); err != nil {
		return &ProblemError{client.Diagnose(err)}
	}
	a.forgetModels(conn.ID)
	return nil
}
