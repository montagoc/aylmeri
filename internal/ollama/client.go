// Package ollama is a client for the Ollama HTTP API: discovery, model
// details, streaming chat, downloads and removal. It works with a server
// on this machine, a server the user runs elsewhere, and Ollama's cloud.
//
// It never allows or hides a model by name. Where a model runs is read
// from what the server reports.
package ollama

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// Where a model runs.
const (
	LocationDevice  = "on-device"      // a server on this machine, weights on this machine
	LocationPrivate = "private-server" // a server the user runs somewhere else
	LocationCloud   = "ollama-cloud"   // inference happens on Ollama's cloud
)

// The kind of server an endpoint address points at.
const (
	KindLocal  = "local"  // loopback
	KindRemote = "remote" // any other host
	KindCloud  = "cloud"  // ollama.com
)

// CloudEndpoint is Ollama's hosted API.
const CloudEndpoint = "https://ollama.com"

// DefaultEndpoint is where a local Ollama listens unless told otherwise.
const DefaultEndpoint = "http://127.0.0.1:11434"

// Options configure a client.
type Options struct {
	Token   string            // sent as "Authorization: Bearer"; empty for none
	Headers map[string]string // extra headers, for a server behind a proxy
}

// Client talks to one Ollama endpoint.
type Client struct {
	base    string
	kind    string
	host    string
	secure  bool
	token   string
	headers map[string]string
	http    *http.Client
}

// ParseEndpoint validates an endpoint address and returns it in
// canonical form with its kind. It accepts http and https, a host name or
// address, an optional port and an optional path prefix. Credentials,
// queries and fragments in the address are refused.
func ParseEndpoint(endpoint string) (canonical, kind string, err error) {
	endpoint = strings.TrimSpace(endpoint)
	if endpoint == "" {
		return "", "", fmt.Errorf("enter the address of an Ollama server, for example %s", DefaultEndpoint)
	}
	if !strings.Contains(endpoint, "://") {
		endpoint = "http://" + endpoint
	}
	u, perr := url.Parse(endpoint)
	if perr != nil || u.Hostname() == "" {
		return "", "", fmt.Errorf("%q is not a valid server address", endpoint)
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return "", "", fmt.Errorf("the address must start with http:// or https://")
	}
	if u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return "", "", fmt.Errorf("the address must not contain a user name, a query or a fragment")
	}
	host := strings.ToLower(u.Hostname())
	port := u.Port()
	if port == "" && u.Scheme == "http" && isLoopback(host) {
		port = "11434"
	}
	canonical = u.Scheme + "://" + host
	if strings.Contains(host, ":") {
		canonical = u.Scheme + "://[" + host + "]"
	}
	if port != "" {
		canonical += ":" + port
	}
	canonical += strings.TrimRight(u.Path, "/")
	switch {
	case isLoopback(host):
		kind = KindLocal
	case host == "ollama.com" || strings.HasSuffix(host, ".ollama.com"):
		kind = KindCloud
	default:
		kind = KindRemote
	}
	return canonical, kind, nil
}

func isLoopback(host string) bool {
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// New returns a client for an endpoint.
func New(endpoint string, opt Options) (*Client, error) {
	base, kind, err := ParseEndpoint(endpoint)
	if err != nil {
		return nil, err
	}
	u, _ := url.Parse(base)
	tr := &http.Transport{
		// A loopback server is never reached through a proxy. Other
		// servers follow the system's proxy settings like any client.
		Proxy:                 nil,
		DialContext:           (&net.Dialer{Timeout: 5 * time.Second}).DialContext,
		TLSHandshakeTimeout:   10 * time.Second,
		ResponseHeaderTimeout: 0, // a model can take minutes to load
		MaxIdleConns:          4,
		IdleConnTimeout:       60 * time.Second,
	}
	if kind != KindLocal {
		tr.Proxy = http.ProxyFromEnvironment
	}
	return &Client{base: base, kind: kind, host: u.Hostname(), secure: u.Scheme == "https",
		token: opt.Token, headers: opt.Headers,
		http: &http.Client{Transport: tr,
			// A redirect could carry a conversation to a host nobody chose.
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}, nil
}

// Endpoint is the canonical address of the server.
func (c *Client) Endpoint() string { return c.base }

// Kind is KindLocal, KindRemote or KindCloud.
func (c *Client) Kind() string { return c.kind }

// Encrypted reports whether traffic to a non-local server is protected.
// A local server is always considered private.
func (c *Client) Encrypted() bool { return c.secure || c.kind == KindLocal }

// Location says where a model on this server runs.
func (c *Client) Location(m Model) string {
	switch {
	case c.kind == KindCloud || m.Cloud():
		return LocationCloud
	case c.kind == KindLocal:
		return LocationDevice
	}
	return LocationPrivate
}

// APIError is an error response from the server.
type APIError struct {
	Status  int
	Message string
}

func (e *APIError) Error() string {
	if e.Message == "" {
		return fmt.Sprintf("the Ollama server answered %d %s", e.Status, http.StatusText(e.Status))
	}
	return fmt.Sprintf("the Ollama server answered %d: %s", e.Status, e.Message)
}

// ErrIncomplete means a streamed answer ended before the server said it
// was done. Whatever arrived is returned alongside this error.
var ErrIncomplete = errors.New("the answer was cut off before the model finished")

// StreamError is an error the server reported in the middle of an answer.
type StreamError struct{ Message string }

func (e *StreamError) Error() string { return "the model stopped with an error: " + e.Message }

// Retryable reports whether trying the same request again could help:
// the server could not be reached, or it answered with a 5xx.
func Retryable(err error) bool {
	if err == nil || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return false
	}
	var api *APIError
	if errors.As(err, &api) {
		return api.Status >= 500
	}
	var se *StreamError
	if errors.As(err, &se) || errors.Is(err, ErrIncomplete) {
		return false
	}
	return true // transport failure
}

func (c *Client) request(ctx context.Context, method, path string, body any) (*http.Response, error) {
	var rd io.Reader
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		rd = bytes.NewReader(data)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.base+path, rd)
	if err != nil {
		return nil, err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	for k, v := range c.headers {
		req.Header.Set(k, v)
	}
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		defer resp.Body.Close()
		data, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		var e struct {
			Error string `json:"error"`
		}
		msg := strings.TrimSpace(string(data))
		if json.Unmarshal(data, &e) == nil && e.Error != "" {
			msg = e.Error
		}
		if resp.StatusCode >= 300 && resp.StatusCode < 400 {
			msg = "the server tried to redirect to " + resp.Header.Get("Location") + "; redirects are not followed"
		}
		return nil, &APIError{Status: resp.StatusCode, Message: msg}
	}
	return resp, nil
}

func (c *Client) getJSON(ctx context.Context, method, path string, body, out any, limit int64) error {
	resp, err := c.request(ctx, method, path, body)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return err
	}
	if int64(len(data)) > limit {
		return fmt.Errorf("the server's answer was larger than expected")
	}
	if out == nil {
		return nil
	}
	if err := json.Unmarshal(data, out); err != nil {
		return fmt.Errorf("the server's answer was not understood: %w", err)
	}
	return nil
}

// Version returns the server's version.
func (c *Client) Version(ctx context.Context) (string, error) {
	var v struct {
		Version string `json:"version"`
	}
	if err := c.getJSON(ctx, http.MethodGet, "/api/version", nil, &v, 64<<10); err != nil {
		return "", err
	}
	return v.Version, nil
}

// Model is one model a server lists.
type Model struct {
	Name          string    `json:"name"`
	Size          int64     `json:"size"`
	Modified      time.Time `json:"modified"`
	Digest        string    `json:"digest,omitempty"`
	Family        string    `json:"family,omitempty"`
	ParameterSize string    `json:"parameter_size,omitempty"`
	Quantization  string    `json:"quantization,omitempty"`
	Format        string    `json:"format,omitempty"`
	RemoteHost    string    `json:"remote_host,omitempty"`
	RemoteModel   string    `json:"remote_model,omitempty"`
	Capabilities  []string  `json:"capabilities,omitempty"`
	ContextLength int       `json:"context_length,omitempty"`
}

// Cloud reports whether the server would forward requests for this model
// to another host. It is decided from what the server reports, never
// from the model's name.
func (m Model) Cloud() bool { return m.RemoteHost != "" || m.RemoteModel != "" }

// Has reports whether the model lists a capability.
func (m Model) Has(capability string) bool { return hasCap(m.Capabilities, capability) }

func hasCap(caps []string, want string) bool {
	for _, c := range caps {
		if c == want {
			return true
		}
	}
	return false
}

type apiDetails struct {
	Format            string `json:"format"`
	Family            string `json:"family"`
	ParameterSize     string `json:"parameter_size"`
	QuantizationLevel string `json:"quantization_level"`
	ContextLength     int    `json:"context_length"`
}

// Models lists every model the server has, in the server's order.
func (c *Client) Models(ctx context.Context) ([]Model, error) {
	var out struct {
		Models []struct {
			Name         string     `json:"name"`
			Model        string     `json:"model"`
			Size         int64      `json:"size"`
			Digest       string     `json:"digest"`
			ModifiedAt   time.Time  `json:"modified_at"`
			RemoteModel  string     `json:"remote_model"`
			RemoteHost   string     `json:"remote_host"`
			Details      apiDetails `json:"details"`
			Capabilities []string   `json:"capabilities"`
		} `json:"models"`
	}
	if err := c.getJSON(ctx, http.MethodGet, "/api/tags", nil, &out, 8<<20); err != nil {
		return nil, err
	}
	models := make([]Model, 0, len(out.Models))
	for _, m := range out.Models {
		name := m.Name
		if name == "" {
			name = m.Model
		}
		models = append(models, Model{Name: name, Size: m.Size, Modified: m.ModifiedAt, Digest: m.Digest,
			Family: m.Details.Family, ParameterSize: m.Details.ParameterSize,
			Quantization: m.Details.QuantizationLevel, Format: m.Details.Format,
			RemoteHost: m.RemoteHost, RemoteModel: m.RemoteModel,
			Capabilities: m.Capabilities, ContextLength: m.Details.ContextLength})
	}
	return models, nil
}

// Details is what the server knows about one model.
type Details struct {
	Model
	MaxContext int    `json:"max_context"` // the architecture's limit
	NumCtx     int    `json:"num_ctx"`     // a context length set in the model's own parameters, if any
	Parameters string `json:"parameters,omitempty"`
	Template   string `json:"template,omitempty"`
	System     string `json:"system,omitempty"`
	License    string `json:"license,omitempty"`
}

// Show returns a model's details, including its capabilities and the
// largest context its architecture supports.
func (c *Client) Show(ctx context.Context, name string) (Details, error) {
	var out struct {
		License      string         `json:"license"`
		Parameters   string         `json:"parameters"`
		Template     string         `json:"template"`
		System       string         `json:"system"`
		Details      apiDetails     `json:"details"`
		ModelInfo    map[string]any `json:"model_info"`
		Capabilities []string       `json:"capabilities"`
		ModifiedAt   time.Time      `json:"modified_at"`
		RemoteModel  string         `json:"remote_model"`
		RemoteHost   string         `json:"remote_host"`
	}
	if err := c.getJSON(ctx, http.MethodPost, "/api/show", map[string]any{"model": name}, &out, 32<<20); err != nil {
		return Details{}, err
	}
	d := Details{Model: Model{Name: name, Modified: out.ModifiedAt, Family: out.Details.Family,
		ParameterSize: out.Details.ParameterSize, Quantization: out.Details.QuantizationLevel,
		Format: out.Details.Format, RemoteHost: out.RemoteHost, RemoteModel: out.RemoteModel,
		Capabilities: out.Capabilities, ContextLength: out.Details.ContextLength},
		Parameters: out.Parameters, Template: out.Template, System: out.System, License: out.License}
	for key, v := range out.ModelInfo {
		if strings.HasSuffix(key, ".context_length") {
			if f, ok := v.(float64); ok && int(f) > d.MaxContext {
				d.MaxContext = int(f)
			}
		}
	}
	if d.MaxContext == 0 {
		d.MaxContext = d.ContextLength
	}
	for _, line := range strings.Split(out.Parameters, "\n") {
		f := strings.Fields(line)
		if len(f) == 2 && f[0] == "num_ctx" {
			fmt.Sscanf(f[1], "%d", &d.NumCtx)
		}
	}
	if len(d.License) > 16<<10 {
		d.License = d.License[:16<<10] + "\n…"
	}
	return d, nil
}

// Loaded is a model currently held in memory by the server.
type Loaded struct {
	Name          string    `json:"name"`
	Size          int64     `json:"size"`
	SizeVRAM      int64     `json:"size_vram"`
	ContextLength int       `json:"context_length"`
	ExpiresAt     time.Time `json:"expires_at"`
}

// GPUPercent is how much of the loaded model sits in GPU memory.
func (l Loaded) GPUPercent() int {
	if l.Size <= 0 {
		return 0
	}
	return int(l.SizeVRAM * 100 / l.Size)
}

// Running lists the models the server has loaded.
func (c *Client) Running(ctx context.Context) ([]Loaded, error) {
	var out struct {
		Models []struct {
			Name          string    `json:"name"`
			Model         string    `json:"model"`
			Size          int64     `json:"size"`
			SizeVRAM      int64     `json:"size_vram"`
			ContextLength int       `json:"context_length"`
			ExpiresAt     time.Time `json:"expires_at"`
		} `json:"models"`
	}
	if err := c.getJSON(ctx, http.MethodGet, "/api/ps", nil, &out, 1<<20); err != nil {
		return nil, err
	}
	loaded := make([]Loaded, 0, len(out.Models))
	for _, m := range out.Models {
		name := m.Name
		if name == "" {
			name = m.Model
		}
		loaded = append(loaded, Loaded{Name: name, Size: m.Size, SizeVRAM: m.SizeVRAM,
			ContextLength: m.ContextLength, ExpiresAt: m.ExpiresAt})
	}
	return loaded, nil
}

// Message is one turn of a chat.
type Message struct {
	Role      string     `json:"role"`
	Content   string     `json:"content"`
	Thinking  string     `json:"thinking,omitempty"`
	Images    []string   `json:"images,omitempty"` // base64
	ToolCalls []ToolCall `json:"tool_calls,omitempty"`
	ToolName  string     `json:"tool_name,omitempty"`
}

// ToolCall is a function call a model asked for.
type ToolCall struct {
	Function struct {
		Name      string          `json:"name"`
		Arguments json.RawMessage `json:"arguments"`
	} `json:"function"`
}

// Tool describes a function a model may call.
type Tool struct {
	Type     string       `json:"type"`
	Function ToolFunction `json:"function"`
}

// ToolFunction is the callable part of a Tool.
type ToolFunction struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Parameters  any    `json:"parameters"`
}

// ChatRequest is one request to /api/chat.
type ChatRequest struct {
	Model     string         `json:"model"`
	Messages  []Message      `json:"messages"`
	Tools     []Tool         `json:"tools,omitempty"`
	Format    any            `json:"format,omitempty"`
	Think     any            `json:"think,omitempty"` // bool, or a level such as "low"
	Options   map[string]any `json:"options,omitempty"`
	KeepAlive string         `json:"keep_alive,omitempty"`
	Stream    bool           `json:"stream"`
}

// Chunk is one piece of a streamed answer.
type Chunk struct {
	Content   string
	Thinking  string
	ToolCalls []ToolCall
}

// ChatResult is a finished (or interrupted) answer.
type ChatResult struct {
	Message      Message
	Model        string
	Done         bool
	DoneReason   string
	PromptTokens int
	OutputTokens int
	Total        time.Duration
	Load         time.Duration
	PromptEval   time.Duration
	Eval         time.Duration
}

// TokensPerSecond is the generation speed the server measured.
func (r ChatResult) TokensPerSecond() float64 {
	if r.Eval <= 0 {
		return 0
	}
	return float64(r.OutputTokens) / r.Eval.Seconds()
}

type chatLine struct {
	Model              string  `json:"model"`
	Message            Message `json:"message"`
	Done               bool    `json:"done"`
	DoneReason         string  `json:"done_reason"`
	Error              string  `json:"error"`
	PromptEvalCount    int     `json:"prompt_eval_count"`
	EvalCount          int     `json:"eval_count"`
	TotalDuration      int64   `json:"total_duration"`
	LoadDuration       int64   `json:"load_duration"`
	PromptEvalDuration int64   `json:"prompt_eval_duration"`
	EvalDuration       int64   `json:"eval_duration"`
}

// Chat sends a conversation and returns the answer. When req.Stream is
// set, onChunk is called for every piece as it arrives. If the stream
// breaks, the pieces received so far are returned with the error, so an
// interface can show a partial answer as partial.
func (c *Client) Chat(ctx context.Context, req ChatRequest, onChunk func(Chunk)) (ChatResult, error) {
	if req.Messages == nil {
		req.Messages = []Message{}
	}
	start := time.Now()
	res := ChatResult{Model: req.Model, Message: Message{Role: "assistant"}}
	resp, err := c.request(ctx, http.MethodPost, "/api/chat", req)
	if err != nil {
		res.Total = time.Since(start)
		return res, err
	}
	defer resp.Body.Close()
	rd := bufio.NewReaderSize(resp.Body, 64<<10)
	for {
		line, rerr := readLine(rd, 16<<20)
		if len(bytes.TrimSpace(line)) > 0 {
			var l chatLine
			if jerr := json.Unmarshal(line, &l); jerr != nil {
				res.Total = time.Since(start)
				return res, fmt.Errorf("the server's answer was not understood: %w", jerr)
			}
			if l.Error != "" {
				res.Total = time.Since(start)
				return res, &StreamError{Message: l.Error}
			}
			res.Message.Content += l.Message.Content
			res.Message.Thinking += l.Message.Thinking
			res.Message.ToolCalls = append(res.Message.ToolCalls, l.Message.ToolCalls...)
			if onChunk != nil && (l.Message.Content != "" || l.Message.Thinking != "" || len(l.Message.ToolCalls) > 0) {
				onChunk(Chunk{Content: l.Message.Content, Thinking: l.Message.Thinking, ToolCalls: l.Message.ToolCalls})
			}
			if l.Done {
				res.Done, res.DoneReason = true, l.DoneReason
				res.PromptTokens, res.OutputTokens = l.PromptEvalCount, l.EvalCount
				res.Total, res.Load = time.Duration(l.TotalDuration), time.Duration(l.LoadDuration)
				res.PromptEval, res.Eval = time.Duration(l.PromptEvalDuration), time.Duration(l.EvalDuration)
				if res.Total <= 0 {
					res.Total = time.Since(start)
				}
				return res, nil
			}
		}
		if rerr != nil {
			res.Total = time.Since(start)
			if ctx.Err() != nil {
				return res, ctx.Err()
			}
			if rerr == io.EOF {
				if !req.Stream && res.Message.Content != "" {
					// Some servers omit "done" on a single-object answer.
					res.Done = true
					return res, nil
				}
				return res, ErrIncomplete
			}
			return res, fmt.Errorf("the connection to the model was lost: %w", rerr)
		}
	}
}

// readLine reads one line of any length up to max.
func readLine(rd *bufio.Reader, max int) ([]byte, error) {
	var out []byte
	for {
		part, err := rd.ReadSlice('\n')
		out = append(out, part...)
		if len(out) > max {
			return nil, fmt.Errorf("one line of the answer was larger than %d bytes", max)
		}
		if err == bufio.ErrBufferFull {
			continue
		}
		return out, err
	}
}

// Progress is one update while a model downloads.
type Progress struct {
	Status    string `json:"status"`
	Digest    string `json:"digest,omitempty"`
	Total     int64  `json:"total,omitempty"`
	Completed int64  `json:"completed,omitempty"`
}

// Pull downloads a model, reporting progress until it is done.
func (c *Client) Pull(ctx context.Context, name string, onProgress func(Progress)) error {
	resp, err := c.request(ctx, http.MethodPost, "/api/pull", map[string]any{"model": name, "stream": true})
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	rd := bufio.NewReaderSize(resp.Body, 64<<10)
	last := ""
	for {
		line, rerr := readLine(rd, 1<<20)
		if len(bytes.TrimSpace(line)) > 0 {
			var p struct {
				Progress
				Error string `json:"error"`
			}
			if json.Unmarshal(line, &p) == nil {
				if p.Error != "" {
					return &StreamError{Message: p.Error}
				}
				last = p.Status
				if onProgress != nil {
					onProgress(p.Progress)
				}
			}
		}
		if rerr != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if rerr == io.EOF {
				if last == "success" {
					return nil
				}
				return fmt.Errorf("the download stopped before it finished (last status: %s)", last)
			}
			return rerr
		}
	}
}

// Delete removes a model from the server.
func (c *Client) Delete(ctx context.Context, name string) error {
	return c.getJSON(ctx, http.MethodDelete, "/api/delete", map[string]any{"model": name}, nil, 64<<10)
}

// Unload asks the server to release a model from memory.
func (c *Client) Unload(ctx context.Context, name string) error {
	_, err := c.Chat(ctx, ChatRequest{Model: name, KeepAlive: "0", Messages: []Message{}}, nil)
	if errors.Is(err, ErrIncomplete) {
		return nil
	}
	return err
}

// Problem is a failure explained for the person at the keyboard.
type Problem struct {
	Title  string `json:"title"`
	Detail string `json:"detail"`
	Fix    string `json:"fix"`
	Raw    string `json:"raw"`
}

// Diagnose turns an error from this package into plain language.
func (c *Client) Diagnose(err error) Problem {
	if err == nil {
		return Problem{}
	}
	p := Problem{Raw: err.Error()}
	var api *APIError
	var se *StreamError
	var nerr net.Error
	low := strings.ToLower(err.Error())
	switch {
	case errors.Is(err, context.Canceled):
		p.Title, p.Detail = "Stopped", "The request was stopped before it finished."
	case errors.As(err, &api) && (api.Status == 401 || api.Status == 403):
		p.Title = "The server refused the sign-in"
		p.Detail = "Ollama at " + c.base + " did not accept the credentials."
		if c.kind == KindCloud || strings.Contains(low, "signin") || strings.Contains(low, "sign in") {
			p.Fix = "For cloud models through your local Ollama, run “ollama signin” in a terminal. For a direct cloud connection, check the API key in Settings."
		} else {
			p.Fix = "Check the token for this connection in Settings."
		}
	case errors.As(err, &api) && api.Status == 404:
		p.Title = "The model was not found"
		p.Detail = "The server does not have that model, or it was removed."
		p.Fix = "Download it from Settings, or pick another model."
	case errors.As(err, &api) && api.Status == 429:
		p.Title = "Too many requests"
		p.Detail = "The server is limiting how often you can ask."
		p.Fix = "Wait a moment and try again."
	case errors.As(err, &api) && api.Status >= 500:
		p.Title = "The server had a problem"
		p.Detail = api.Message
		p.Fix = "It often means the model could not be loaded. Check free memory, or try a smaller model."
	case errors.As(err, &api):
		p.Title, p.Detail = "The server rejected the request", api.Message
	case errors.As(err, &se):
		p.Title, p.Detail = "The model stopped with an error", se.Message
		p.Fix = "Try again. If it repeats, the model may not fit in memory with this context length."
	case errors.Is(err, ErrIncomplete):
		p.Title = "The answer was cut off"
		p.Detail = "The connection closed before the model finished. What arrived is kept."
		p.Fix = "Use Regenerate to try again."
	case strings.Contains(low, "connection refused"):
		p.Title = "Ollama is not answering"
		p.Detail = "Nothing is listening at " + c.base + "."
		if c.kind == KindLocal {
			p.Fix = "Start Ollama (for example “systemctl start ollama”, or “ollama serve” in a terminal), then try again."
		} else {
			p.Fix = "Check that the server is running and that the address in Settings is right."
		}
	case strings.Contains(low, "no such host"):
		p.Title = "The server name could not be found"
		p.Detail = "The name in " + c.base + " does not resolve."
		p.Fix = "Check the address in Settings and your network connection."
	case errors.As(err, &nerr) && nerr.Timeout():
		p.Title = "The server did not answer in time"
		p.Detail = "No reply from " + c.base + "."
		p.Fix = "Check the network and that the server is running."
	case strings.Contains(low, "certificate"):
		p.Title = "The server's certificate was not accepted"
		p.Detail = err.Error()
		p.Fix = "Check the address, or use a certificate your system trusts."
	default:
		p.Title, p.Detail = "Something went wrong talking to Ollama", err.Error()
	}
	return p
}
