package task

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"github.com/montagoc/aylmeri/internal/action"
	"github.com/montagoc/aylmeri/internal/record"
	"github.com/montagoc/aylmeri/internal/safeio"
	"github.com/montagoc/aylmeri/internal/scope"
)

// Message is one turn of the task's conversation with the model.
type Message struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

// Proposal is the outcome of asking for one action: the action (when
// valid), its raw text, and every model call that was spent on it.
type Proposal struct {
	Action action.Action
	Raw    string
	Calls  []record.ModelCall
}

// Proposer is anything that can propose one action: a live model, or a
// recorded script for replay. It never executes anything.
type Proposer interface {
	Propose(ctx context.Context, messages []Message, maxAttempts int) (Proposal, error)
}

const maxRecordedRaw = 16 << 10

// NewModelCall starts the record of one model call from its raw output.
func NewModelCall(attempt int, model, raw string) record.ModelCall {
	c := record.ModelCall{Attempt: attempt, Model: model, RawBytes: len(raw),
		RawSHA256: safeio.SHA256Hex([]byte(raw)), Raw: raw}
	if len(c.Raw) > maxRecordedRaw {
		c.Raw = strings.ToValidUTF8(c.Raw[:maxRecordedRaw], "") + "…[truncated for the record]"
	}
	return c
}

// ParseAction decodes one model reply as exactly one action.Action object.
func ParseAction(content string) (action.Action, error) {
	var a action.Action
	if err := safeio.DecodeStrict([]byte(strings.TrimSpace(content)), 256<<10, &a); err != nil {
		return action.Action{}, err
	}
	if a.Type != "tool" && a.Type != "final" {
		return action.Action{}, fmt.Errorf("type must be tool or final")
	}
	return a, nil
}

// ActionSchema is passed to Ollama as a structured-output format: one
// variant per scoped tool with that tool's required fields, ports
// limited to the scope's ports and literal targets to the scope's
// literals, so a model decodes only well-formed, in-scope
// shapes. The validator still validates everything; the schema is defence
// in depth and a reliability aid, never the boundary.
func ActionSchema(s *scope.Scope) map[string]any {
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
	tools := action.Names()
	if s != nil {
		tools = tools[:0]
		for _, t := range s.Tools {
			tools = append(tools, action.Canonical(t))
		}
		if len(s.Ports) > 0 {
			port = map[string]any{"type": "integer", "enum": s.Ports}
		}
		if s.OnlyLiteralTargets() && len(s.Targets) > 0 {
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
