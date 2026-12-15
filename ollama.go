package aylmeri

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"
)

type Message struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

// ModelCall is one request to the model, recorded whether or not it
// produced a valid action. Retries spend budget and are recorded too,
// so counts shown anywhere are model calls, not just proposals.
type ModelCall struct {
	Attempt       int    `json:"attempt"`
	Model         string `json:"model"`
	PromptTokens  int    `json:"prompt_tokens"`
	OutputTokens  int    `json:"output_tokens"`
	DurationMS    int64  `json:"duration_ms"`
	LoadMS        int64  `json:"load_ms,omitempty"`
	PromptEvalMS  int64  `json:"prompt_eval_ms,omitempty"`
	EvalMS        int64  `json:"eval_ms,omitempty"`
	ThinkingChars int    `json:"thinking_chars,omitempty"`
	Valid         bool   `json:"valid"`
	Error         string `json:"error,omitempty"`
	Raw           string `json:"raw"` // bounded copy of the model output
	RawBytes      int    `json:"raw_bytes"`
	RawSHA256     string `json:"raw_sha256"`
}

// Proposal is the outcome of asking for one action: the action (when
// valid), its raw text, and every model call that was spent on it.
type Proposal struct {
	Action Action
	Raw    string
	Calls  []ModelCall
}

// Proposer is anything that can propose one structured action: the
// Ollama client, or a recorded script for replay. It never executes.
type Proposer interface {
	Propose(ctx context.Context, messages []Message, maxAttempts int) (Proposal, error)
}

// LocalChecker is implemented by proposers that talk to a model
// server and can prove the model runs on this machine.
type LocalChecker interface {
	CheckLocal(ctx context.Context) (ModelInfo, error)
}

const maxRecordedRaw = 16 << 10

func newModelCall(attempt int, model, raw string) ModelCall {
	c := ModelCall{Attempt: attempt, Model: model, RawBytes: len(raw),
		RawSHA256: sha256Hex([]byte(raw)), Raw: raw}
	if len(c.Raw) > maxRecordedRaw {
		c.Raw = strings.ToValidUTF8(c.Raw[:maxRecordedRaw], "") + "…[truncated for the event log]"
	}
	return c
}

// ParseAction decodes one model reply as exactly one Action object.
func ParseAction(content string) (Action, error) {
	var a Action
	if err := decodeStrict([]byte(strings.TrimSpace(content)), 256<<10, &a); err != nil {
		return Action{}, err
	}
	if a.Type != "tool" && a.Type != "final" {
		return Action{}, fmt.Errorf("type must be tool or final")
	}
	return a, nil
}

// ActionSchema is passed to Ollama as a structured-output format: one
// variant per scoped tool with that tool's required fields, ports
// limited to the scope's ports and literal targets to the scope's
// literals, so a local model decodes only well-formed, in-scope
// shapes. The kernel still validates everything; the schema is defence
// in depth and a reliability aid, never the boundary.
func ActionSchema(s *Scope) map[string]any {
	str := map[string]any{"type": "string"}
	enum := func(v ...string) map[string]any { return map[string]any{"type": "string", "enum": v} }
	claims := map[string]any{"type": "array", "maxItems": 100, "items": map[string]any{
		"type": "object",
		"properties": props{{"predicate", str}, {"subject", str}, {"value", str},
			{"evidence", map[string]any{"type": "array", "items": str}}},
		"required": []string{"predicate", "subject", "value", "evidence"},
	}}
	variants := []any{map[string]any{"type": "object",
		"properties": props{{"type", enum("final")}, {"claims", claims}},
		"required":   []string{"type", "claims"}}}
	target, port := map[string]any(str), map[string]any{"type": "integer", "minimum": 1, "maximum": 65535}
	tools := make([]string, 0, len(Tools))
	for name := range Tools {
		tools = append(tools, name)
	}
	if s != nil {
		tools = append([]string(nil), s.Tools...)
		if len(s.Ports) > 0 {
			port = map[string]any{"type": "integer", "enum": s.Ports}
		}
		if len(s.nets) == 0 && len(s.Targets) > 0 {
			target = enum(s.Targets...)
		}
	}
	sort.Strings(tools)
	for _, name := range tools {
		p := props{{"type", enum("tool")}, {"tool", enum(name)}}
		req := []string{"type", "tool"}
		switch name {
		case "tcp_connect", "tls_certificate":
			p = append(p, prop{"target", target}, prop{"port", port})
			req = append(req, "target", "port")
		case "http_get":
			p = append(p, prop{"target", target}, prop{"port", port},
				prop{"path", map[string]any{"type": "string", "pattern": "^/[^\\s#]*$"}})
			req = append(req, "target", "port", "path")
		case "read_evidence":
			p = append(p, prop{"evidence", map[string]any{"type": "string", "pattern": "^[0-9a-f]{64}$"}})
			req = append(req, "evidence")
		}
		variants = append(variants, map[string]any{"type": "object", "properties": p, "required": req})
	}
	return map[string]any{"oneOf": variants}
}

// props is a JSON object that keeps its key order. Ollama turns a
// schema into a grammar that emits properties in the order given, and
// encoding/json sorts map keys, which would force "tool" before "type"
// and make a model commit to a tool name before it says what it is
// doing. Order is part of the prompt here.
type prop struct {
	Key   string
	Value any
}
type props []prop

func (p props) MarshalJSON() ([]byte, error) {
	var b bytes.Buffer
	b.WriteByte('{')
	for i, kv := range p {
		if i > 0 {
			b.WriteByte(',')
		}
		k, _ := json.Marshal(kv.Key)
		v, err := json.Marshal(kv.Value)
		if err != nil {
			return nil, err
		}
		b.Write(k)
		b.WriteByte(':')
		b.Write(v)
	}
	b.WriteByte('}')
	return b.Bytes(), nil
}

// Ollama is a native-API client restricted to a loopback IP literal.
// Loopback alone is not proof of locality: Ollama can proxy "cloud"
// models to a remote host, so CheckLocal refuses those before a run.
type Ollama struct {
	Base     string
	Settings Settings
	Client   *http.Client
	// Format is the structured-output schema; Run sets it from the
	// scope through SetScope. Nil sends the scope-free schema.
	Format map[string]any
	// Backoff is the wait before retrying a transport or server error.
	Backoff time.Duration
}

func NewOllama(base string, settings Settings) (*Ollama, error) {
	u, err := url.Parse(base)
	if err != nil {
		return nil, fmt.Errorf("ollama endpoint must be http://<loopback-ip>:<port>")
	}
	port, perr := strconv.Atoi(u.Port())
	if perr != nil || port < 1 || port > 65535 || u.Scheme != "http" ||
		(u.Path != "" && u.Path != "/") || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return nil, fmt.Errorf("ollama endpoint must be http://<loopback-ip>:<port>")
	}
	ip := net.ParseIP(u.Hostname())
	if ip == nil || !ip.IsLoopback() {
		return nil, fmt.Errorf("ollama endpoint %q is not a loopback IP literal", base)
	}
	return &Ollama{Base: "http://" + net.JoinHostPort(u.Hostname(), u.Port()), Settings: settings,
		Backoff: 500 * time.Millisecond,
		Client: &http.Client{Timeout: 10 * time.Minute,
			// No proxy, no redirects: either could leave loopback.
			Transport:     &http.Transport{Proxy: nil},
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}, nil
}

func (o *Ollama) format() map[string]any {
	if o.Format != nil {
		return o.Format
	}
	return ActionSchema(nil)
}

// SetScope narrows the structured-output schema to one run's scope.
func (o *Ollama) SetScope(s *Scope) { o.Format = ActionSchema(s) }

type chatResult struct {
	Content      string
	Thinking     string
	PromptTokens int
	OutputTokens int
	Duration     time.Duration
	Load         time.Duration
	PromptEval   time.Duration
	Eval         time.Duration
}

// errRetryable marks transport and server failures worth one more try.
type errRetryable struct{ err error }

func (e errRetryable) Error() string { return e.err.Error() }
func (e errRetryable) Unwrap() error { return e.err }

func (o *Ollama) do(ctx context.Context, method, path string, body any, limit int64) ([]byte, error) {
	var rd io.Reader
	if body != nil {
		data, _ := json.Marshal(body)
		rd = bytes.NewReader(data)
	}
	req, err := http.NewRequestWithContext(ctx, method, o.Base+path, rd)
	if err != nil {
		return nil, err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := o.Client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, errRetryable{err}
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return nil, errRetryable{err}
	}
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("ollama: response too large")
	}
	if resp.StatusCode != http.StatusOK {
		if len(data) > 512 {
			data = data[:512]
		}
		err := fmt.Errorf("ollama: %s: %s", resp.Status, data)
		if resp.StatusCode >= 500 {
			return nil, errRetryable{err}
		}
		return nil, err
	}
	return data, nil
}

func (o *Ollama) chat(ctx context.Context, messages []Message) (chatResult, error) {
	if messages == nil {
		messages = []Message{}
	}
	req := map[string]any{
		"model": o.Settings.Model, "messages": messages,
		"stream": false, "format": o.format(),
		"options": map[string]any{
			"num_ctx": o.Settings.Context, "temperature": o.Settings.Temperature,
			"seed": o.Settings.Seed, "num_predict": o.Settings.MaxTokens,
		},
	}
	if o.Settings.Think != nil {
		req["think"] = *o.Settings.Think
	}
	start := time.Now()
	data, err := o.do(ctx, http.MethodPost, "/api/chat", req, 4<<20)
	if err != nil {
		return chatResult{Duration: time.Since(start)}, err
	}
	var out struct {
		Message struct {
			Content  string `json:"content"`
			Thinking string `json:"thinking"`
		} `json:"message"`
		PromptEvalCount    int   `json:"prompt_eval_count"`
		EvalCount          int   `json:"eval_count"`
		TotalDuration      int64 `json:"total_duration"`
		LoadDuration       int64 `json:"load_duration"`
		PromptEvalDuration int64 `json:"prompt_eval_duration"`
		EvalDuration       int64 `json:"eval_duration"`
	}
	if err := json.Unmarshal(data, &out); err != nil {
		return chatResult{Duration: time.Since(start)}, err
	}
	r := chatResult{Content: out.Message.Content, Thinking: out.Message.Thinking,
		PromptTokens: out.PromptEvalCount, OutputTokens: out.EvalCount,
		Duration: time.Duration(out.TotalDuration), Load: time.Duration(out.LoadDuration),
		PromptEval: time.Duration(out.PromptEvalDuration), Eval: time.Duration(out.EvalDuration)}
	if r.Duration <= 0 {
		r.Duration = time.Since(start)
	}
	return r, nil
}

// Propose asks for one structured action. Malformed output is fed back
// and retried, transport and server errors are retried after a backoff,
// at most three calls in all, each recorded and each spending budget.
// It never executes anything.
func (o *Ollama) Propose(ctx context.Context, messages []Message, maxAttempts int) (Proposal, error) {
	if maxAttempts > 3 {
		maxAttempts = 3
	}
	var p Proposal
	if maxAttempts < 1 {
		return p, fmt.Errorf("model call budget exhausted")
	}
	messages = append([]Message(nil), messages...)
	var last error
	for attempt := 1; attempt <= maxAttempts; attempt++ {
		res, err := o.chat(ctx, messages)
		call := newModelCall(attempt, o.Settings.Model, res.Content)
		call.PromptTokens, call.OutputTokens = res.PromptTokens, res.OutputTokens
		call.DurationMS, call.LoadMS = res.Duration.Milliseconds(), res.Load.Milliseconds()
		call.PromptEvalMS, call.EvalMS = res.PromptEval.Milliseconds(), res.Eval.Milliseconds()
		call.ThinkingChars = len(res.Thinking)
		if err != nil {
			call.Error = err.Error()
			p.Calls = append(p.Calls, call)
			var retry errRetryable
			if !errors.As(err, &retry) || ctx.Err() != nil {
				return p, err
			}
			last = err
			if attempt < maxAttempts {
				select {
				case <-ctx.Done():
					return p, ctx.Err()
				case <-time.After(o.Backoff * time.Duration(1<<(attempt-1))):
				}
			}
			continue
		}
		a, perr := ParseAction(res.Content)
		if perr == nil {
			call.Valid = true
			p.Calls = append(p.Calls, call)
			p.Action, p.Raw = a, res.Content
			return p, nil
		}
		call.Error = perr.Error()
		p.Calls = append(p.Calls, call)
		last = perr
		messages = append(messages,
			Message{"assistant", res.Content},
			Message{"user", "That was not one valid action JSON object (" +
				perr.Error() + "). Reply with only the JSON object."})
	}
	return p, fmt.Errorf("model output malformed after %d attempts: %w", maxAttempts, last)
}

// ModelInfo describes one model the Ollama server lists.
type ModelInfo struct {
	Name          string    `json:"name"`
	SizeBytes     int64     `json:"size_bytes"`
	Family        string    `json:"family"`
	ParameterSize string    `json:"parameter_size"`
	Quantization  string    `json:"quantization"`
	ContextLength int       `json:"context_length"`
	Capabilities  []string  `json:"capabilities"`
	RemoteHost    string    `json:"remote_host,omitempty"`
	Modified      time.Time `json:"modified"`
}

// Cloud reports whether Ollama would forward requests for this model
// to another host. Aylmeri refuses such models.
func (m ModelInfo) Cloud() bool {
	return m.RemoteHost != "" || strings.HasSuffix(m.Name, "-cloud") ||
		strings.HasSuffix(m.Name, ":cloud")
}

// ListModels returns every model the local server lists, cloud ones
// included, so a console can show what would be refused and why.
func (o *Ollama) ListModels(ctx context.Context) ([]ModelInfo, error) {
	data, err := o.do(ctx, http.MethodGet, "/api/tags", nil, 4<<20)
	if err != nil {
		return nil, err
	}
	var out struct {
		Models []struct {
			Name        string    `json:"name"`
			Model       string    `json:"model"`
			Size        int64     `json:"size"`
			ModifiedAt  time.Time `json:"modified_at"`
			RemoteModel string    `json:"remote_model"`
			RemoteHost  string    `json:"remote_host"`
			Details     struct {
				Family            string `json:"family"`
				ParameterSize     string `json:"parameter_size"`
				QuantizationLevel string `json:"quantization_level"`
				ContextLength     int    `json:"context_length"`
			} `json:"details"`
			Capabilities []string `json:"capabilities"`
		} `json:"models"`
	}
	if err := json.Unmarshal(data, &out); err != nil {
		return nil, fmt.Errorf("ollama tags: %w", err)
	}
	models := make([]ModelInfo, 0, len(out.Models))
	for _, m := range out.Models {
		name := m.Name
		if name == "" {
			name = m.Model
		}
		host := m.RemoteHost
		if host == "" && m.RemoteModel != "" {
			host = "remote"
		}
		models = append(models, ModelInfo{Name: name, SizeBytes: m.Size,
			Family: m.Details.Family, ParameterSize: m.Details.ParameterSize,
			Quantization: m.Details.QuantizationLevel, ContextLength: m.Details.ContextLength,
			Capabilities: m.Capabilities, RemoteHost: host, Modified: m.ModifiedAt})
	}
	return models, nil
}

// Version returns the Ollama server version string.
func (o *Ollama) Version(ctx context.Context) (string, error) {
	data, err := o.do(ctx, http.MethodGet, "/api/version", nil, 64<<10)
	if err != nil {
		return "", err
	}
	var v struct {
		Version string `json:"version"`
	}
	if err := json.Unmarshal(data, &v); err != nil {
		return "", err
	}
	return v.Version, nil
}

func sameModel(a, b string) bool {
	norm := func(s string) string {
		if !strings.Contains(s, ":") {
			return s + ":latest"
		}
		return s
	}
	return norm(a) == norm(b)
}

// CheckLocal proves the configured model is installed on this server
// and is not a cloud model that Ollama would forward elsewhere.
func (o *Ollama) CheckLocal(ctx context.Context) (ModelInfo, error) {
	models, err := o.ListModels(ctx)
	if err != nil {
		return ModelInfo{}, fmt.Errorf("cannot list local models: %w", err)
	}
	for _, m := range models {
		if !sameModel(m.Name, o.Settings.Model) {
			continue
		}
		if m.Cloud() {
			if m.RemoteHost == "" {
				m.RemoteHost = "a remote host"
			}
			return m, fmt.Errorf("model %q is a cloud model served from %s: refused, "+
				"Aylmeri sends scope and evidence to local models only", m.Name, m.RemoteHost)
		}
		return m, nil
	}
	return ModelInfo{}, fmt.Errorf("model %q is not installed in the local Ollama", o.Settings.Model)
}
