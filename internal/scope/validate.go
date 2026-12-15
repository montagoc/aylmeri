package scope

import (
	"errors"
	"fmt"
	"net"
	"time"

	"github.com/montagoc/aylmeri/internal/action"
)

// Denial is why an action was not allowed. Message is precise and goes
// into the record and back to the model. Why and Fix are written for the
// person at the keyboard.
type Denial struct {
	Code    string `json:"code"`
	Message string `json:"message"`
	Why     string `json:"why"`
	Fix     string `json:"fix"`
}

func (d *Denial) Error() string { return d.Message }

// Explain returns the plain-language explanation carried by a validation
// error, or a generic one when the error came from somewhere else.
func Explain(err error) Denial {
	var d *Denial
	if errors.As(err, &d) {
		return *d
	}
	if err == nil {
		return Denial{}
	}
	return Denial{Code: "error", Message: err.Error(),
		Why: "The action could not be checked.", Fix: "See the message for details."}
}

func deny(code, why, fix, format string, args ...any) error {
	return &Denial{Code: code, Message: fmt.Sprintf(format, args...), Why: why, Fix: fix}
}

// Validator decides whether one proposed action may run. It is ordinary
// Go: prompts, tool output and editable instruction files cannot widen
// what it allows.
type Validator struct {
	Scope     *Scope
	Now       func() time.Time
	toolCalls int
	lastTool  time.Time
	// seen holds read-only actions already allowed. Their result cannot
	// change, so a repeat only spends the limit. Refusing it narrows what
	// is allowed and never widens it.
	seen map[string]bool
}

// NewValidator returns a validator for one task.
func NewValidator(s *Scope) *Validator { return &Validator{Scope: s, Now: time.Now} }

// ToolCalls is how many tool actions this validator has allowed.
func (v *Validator) ToolCalls() int { return v.toolCalls }

// Authorize checks one action and, if it is allowed, counts it against
// the task's limits. A nil result is the only thing that lets a tool run.
func (v *Validator) Authorize(a action.Action) error { return v.check(a, true) }

// Check answers the same question without counting the action, so an
// interface can explain in advance what would happen.
func (v *Validator) Check(a action.Action) error { return v.check(a, false) }

func (v *Validator) check(a action.Action, commit bool) error {
	if a.Type != "tool" || len(a.Claims) != 0 {
		return deny("not_a_tool_action",
			"Only a single tool call can be authorized. This was something else.",
			"Nothing to do: the model is asked again.",
			"only a tool action without claims can be authorized")
	}
	now := v.Now()
	s := v.Scope
	if now.Before(s.NotBefore) || now.After(s.NotAfter) {
		return deny("scope_not_active",
			fmt.Sprintf("The scope \"%s\" is only valid from %s to %s, and it is now outside that window.",
				s.Name, s.NotBefore.Local().Format("2 Jan 2006 15:04"), s.NotAfter.Local().Format("2 Jan 2006 15:04")),
			"Edit the scope's time window if you are still authorized, then start the task again.",
			"scope %q is not valid at %s", s.Name, now.Format(time.RFC3339))
	}
	spec, ok := action.Lookup(a.Tool)
	if !ok {
		return deny("unknown_tool",
			fmt.Sprintf("\"%s\" is not a tool Aylmeri has. A model cannot invent tools or run commands.", a.Tool),
			"Nothing to do: the model is told which tools exist and asked again.",
			"unknown tool %q", a.Tool)
	}
	if !s.AllowsTool(a.Tool) {
		return deny("tool_not_in_scope",
			fmt.Sprintf("The scope \"%s\" does not allow the tool %s.", s.Name, spec.Title),
			"Add the tool to the scope if you want it used.",
			"tool %q is not in scope", a.Tool)
	}
	if v.toolCalls >= s.Budgets.MaxToolCalls {
		return deny("tool_limit_reached",
			fmt.Sprintf("This task has used all %d tool calls its scope allows.", s.Budgets.MaxToolCalls),
			"Raise the tool-call limit in the scope, or start a new task.",
			"tool budget exhausted")
	}
	if gap := time.Duration(s.Budgets.MinToolIntervalMS) * time.Millisecond; gap > 0 &&
		!v.lastTool.IsZero() && now.Sub(v.lastTool) < gap {
		return deny("too_fast",
			fmt.Sprintf("The scope requires at least %s between tool calls, to keep the load on targets low.", gap),
			"Nothing to do: the model is asked again and the next call will be later.",
			"rate limit: tools must be at least %s apart", gap)
	}
	if spec.Network() {
		ip := net.ParseIP(a.Target)
		if ip == nil || ip.IsUnspecified() || ip.IsMulticast() || isMapped(a.Target, ip) {
			return deny("target_not_an_address",
				fmt.Sprintf("\"%s\" is not a plain IP address. Aylmeri does not resolve names, so a name can never be redirected to a different machine.", a.Target),
				"Use the host's IP address in the scope and in the request.",
				"target %q is not a plain host literal", a.Target)
		}
		if !s.Contains(ip) {
			return deny("target_out_of_scope",
				fmt.Sprintf("%s is not one of the hosts in the scope \"%s\". Nothing was sent to it.", a.Target, s.Name),
				"If you are authorized to assess that host, add it to the scope.",
				"target %s is out of scope", a.Target)
		}
		if !s.AllowsPort(a.Port) {
			return deny("port_out_of_scope",
				fmt.Sprintf("Port %d is not one of the ports in the scope \"%s\". Nothing was sent to it.", a.Port, s.Name),
				"If you are authorized to assess that port, add it to the scope.",
				"port %d is not in scope", a.Port)
		}
	}
	if err := action.CheckArgs(a); err != nil {
		return deny("bad_arguments",
			"The request did not have the shape this tool takes, so it was not run.",
			"Nothing to do: the model is told what the tool takes and asked again.",
			"%s", err.Error())
	}
	if spec.Effect == action.EffectRead {
		key := action.Canonical(a.Tool) + "\x00" + a.Evidence
		if v.seen[key] {
			return deny("already_done",
				fmt.Sprintf("%s already ran with the same input in this task and would return the same result.", spec.Title),
				"Nothing to do: the model is pointed at the result it already has.",
				"%s already ran with these arguments and its result cannot change; "+
					"use the evidence already recorded", a.Tool)
		}
		if commit {
			if v.seen == nil {
				v.seen = map[string]bool{}
			}
			v.seen[key] = true
		}
	}
	if commit {
		v.toolCalls++
		v.lastTool = now
	}
	return nil
}
