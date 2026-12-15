package task

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/montagoc/aylmeri/internal/action"
	"github.com/montagoc/aylmeri/internal/ollama"
	"github.com/montagoc/aylmeri/internal/scope"
)

// How a live model is asked for one action.
const (
	// ModeStructured constrains the model's output to the action schema.
	// It is the most reliable way and what local models use. Ollama's
	// cloud models do not support it.
	ModeStructured = "structured"
	// ModeTools offers the scoped tools as functions the model may call.
	ModeTools = "tools"
	// ModeJSON only asks, in the instructions, for one JSON object.
	ModeJSON = "json"
)

// ChooseMode picks the way to ask a model for actions from where it
// runs and what it can do.
func ChooseMode(location string, capabilities []string) string {
	if location != LocationCloud {
		return ModeStructured
	}
	for _, c := range capabilities {
		if c == "tools" {
			return ModeTools
		}
	}
	return ModeJSON
}

// OllamaModel proposes actions by asking a model on an Ollama server.
// It never executes anything, and nothing it returns is trusted: every
// action still goes through the scope validator.
type OllamaModel struct {
	Client   *ollama.Client
	Settings Settings
	Mode     string
	// Backoff is the wait before retrying when the server could not be
	// reached or answered with a server error.
	Backoff time.Duration
	scope   *scope.Scope
}

// NewOllamaModel returns a proposer for one model.
func NewOllamaModel(c *ollama.Client, s Settings, mode string) *OllamaModel {
	if mode == "" {
		mode = ModeStructured
	}
	return &OllamaModel{Client: c, Settings: s, Mode: mode, Backoff: 500 * time.Millisecond}
}

// SetScope narrows what the model is offered to one task's scope.
func (o *OllamaModel) SetScope(s *scope.Scope) { o.scope = s }

func (o *OllamaModel) request(messages []Message) ollama.ChatRequest {
	req := ollama.ChatRequest{Model: o.Settings.Model, Stream: false,
		Options: map[string]any{
			"num_ctx": o.Settings.Context, "temperature": o.Settings.Temperature,
			"seed": o.Settings.Seed, "num_predict": o.Settings.MaxTokens,
		}}
	for _, m := range messages {
		req.Messages = append(req.Messages, ollama.Message{Role: m.Role, Content: m.Content})
	}
	if o.Settings.Think != nil {
		req.Think = *o.Settings.Think
	}
	switch o.Mode {
	case ModeTools:
		req.Tools = actionTools(o.scope)
	case ModeJSON:
	default:
		req.Format = ActionSchema(o.scope)
	}
	return req
}

// Propose asks for one action. Malformed output is fed back and retried,
// unreachable-server and server errors are retried after a pause, at most
// three calls in all, each recorded and each counted against the limit.
func (o *OllamaModel) Propose(ctx context.Context, messages []Message, maxAttempts int) (Proposal, error) {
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
		res, err := o.Client.Chat(ctx, o.request(messages), nil)
		raw := res.Message.Content
		a, perr := action.Action{}, error(nil)
		if err == nil {
			if o.Mode == ModeTools && len(res.Message.ToolCalls) > 0 {
				a, perr = actionFromToolCall(res.Message.ToolCalls[0])
				if perr == nil {
					data, _ := json.Marshal(a)
					raw = string(data) // recorded in the one form replay understands
				}
			} else {
				a, perr = ParseAction(stripFence(raw))
			}
		}
		call := NewModelCall(attempt, o.Settings.Model, raw)
		call.PromptTokens, call.OutputTokens = res.PromptTokens, res.OutputTokens
		call.DurationMS, call.LoadMS = res.Total.Milliseconds(), res.Load.Milliseconds()
		call.PromptEvalMS, call.EvalMS = res.PromptEval.Milliseconds(), res.Eval.Milliseconds()
		call.ThinkingChars = len(res.Message.Thinking)
		if err != nil {
			call.Error = err.Error()
			p.Calls = append(p.Calls, call)
			if !ollama.Retryable(err) || ctx.Err() != nil {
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
		if perr == nil {
			call.Valid = true
			p.Calls = append(p.Calls, call)
			p.Action, p.Raw = a, raw
			return p, nil
		}
		call.Error = perr.Error()
		p.Calls = append(p.Calls, call)
		last = perr
		messages = append(messages,
			Message{"assistant", raw},
			Message{"user", "That was not one valid action JSON object (" +
				perr.Error() + "). Reply with only the JSON object."})
	}
	return p, fmt.Errorf("model output malformed after %d attempts: %w", maxAttempts, last)
}

// stripFence removes a Markdown code fence around a JSON object, which
// models add when nothing constrains their output.
func stripFence(s string) string {
	s = strings.TrimSpace(s)
	if !strings.HasPrefix(s, "```") {
		return s
	}
	s = strings.TrimPrefix(s, "```")
	if i := strings.IndexByte(s, '\n'); i >= 0 && !strings.HasPrefix(strings.TrimSpace(s), "{") {
		s = s[i+1:]
	}
	if i := strings.LastIndex(s, "```"); i >= 0 {
		s = s[:i]
	}
	return strings.TrimSpace(s)
}

// actionTools describes the scoped tools as callable functions, plus one
// "finish" function for the final claims.
func actionTools(s *scope.Scope) []ollama.Tool {
	names := action.Names()
	var target any = map[string]any{"type": "string", "description": "IP address of a host in scope"}
	var port any = map[string]any{"type": "integer", "minimum": 1, "maximum": 65535}
	if s != nil {
		names = names[:0]
		for _, t := range s.Tools {
			names = append(names, action.Canonical(t))
		}
		port = map[string]any{"type": "integer", "enum": s.Ports}
		if s.OnlyLiteralTargets() {
			target = map[string]any{"type": "string", "enum": s.Targets}
		}
	}
	var out []ollama.Tool
	for _, name := range names {
		spec, ok := action.Lookup(name)
		if !ok {
			continue
		}
		p := map[string]any{}
		var req []string
		if spec.Target {
			p["target"], p["port"] = target, port
			req = append(req, "target", "port")
		}
		if spec.Path {
			p["path"] = map[string]any{"type": "string", "description": "absolute path, for example /"}
			req = append(req, "path")
		}
		if spec.Evidence {
			p["evidence"] = map[string]any{"type": "string", "description": "64-character evidence ID"}
			req = append(req, "evidence")
		}
		out = append(out, ollama.Tool{Type: "function", Function: ollama.ToolFunction{
			Name: spec.Name, Description: spec.Summary,
			Parameters: map[string]any{"type": "object", "properties": p, "required": req}}})
	}
	str := map[string]any{"type": "string"}
	out = append(out, ollama.Tool{Type: "function", Function: ollama.ToolFunction{
		Name:        "finish",
		Description: "End the task with claims that each repeat one observation exactly. An empty list is valid.",
		Parameters: map[string]any{"type": "object", "required": []string{"claims"},
			"properties": map[string]any{"claims": map[string]any{"type": "array", "items": map[string]any{
				"type": "object", "required": []string{"predicate", "subject", "value", "evidence"},
				"properties": map[string]any{"predicate": str, "subject": str, "value": str,
					"evidence": map[string]any{"type": "array", "items": str}}}}}}}})
	return out
}

func actionFromToolCall(tc ollama.ToolCall) (action.Action, error) {
	name := tc.Function.Name
	args := tc.Function.Arguments
	if len(args) == 0 {
		args = json.RawMessage("{}")
	}
	if name == "finish" {
		var f struct {
			Claims []action.Claim `json:"claims"`
		}
		if err := json.Unmarshal(args, &f); err != nil {
			return action.Action{}, fmt.Errorf("finish: %w", err)
		}
		if f.Claims == nil {
			f.Claims = []action.Claim{}
		}
		return action.Action{Type: "final", Claims: f.Claims}, nil
	}
	if _, ok := action.Lookup(name); !ok {
		return action.Action{}, fmt.Errorf("unknown tool %q", name)
	}
	var f struct {
		Target   string `json:"target"`
		Port     int    `json:"port"`
		Path     string `json:"path"`
		Evidence string `json:"evidence"`
	}
	if err := json.Unmarshal(args, &f); err != nil {
		return action.Action{}, fmt.Errorf("%s: %w", name, err)
	}
	return action.Action{Type: "tool", Tool: name, Target: f.Target, Port: f.Port,
		Path: f.Path, Evidence: f.Evidence}, nil
}

// The location names tasks record are the Ollama client's.
var _ = [...]string{LocationDevice, LocationPrivate, LocationCloud}
