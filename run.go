package aylmeri

import (
	"context"
	"encoding/json"
	"fmt"
)

type RunConfig struct {
	Scope   *Scope
	Harness *Harness
	Model   *Ollama
	OutDir  string
	Task    string
}

// Run is the whole loop, deliberately small enough to read:
// propose, authorize in code, execute one typed tool, record raw
// evidence, repeat, then verify typed claims deterministically.
func Run(ctx context.Context, cfg RunConfig) (*Store, error) {
	if len(cfg.Task) == 0 || len(cfg.Task) > 8192 {
		return nil, fmt.Errorf("task must be 1-8192 bytes")
	}
	store, err := CreateStore(cfg.OutDir)
	if err != nil {
		return nil, err
	}
	kernel := NewKernel(cfg.Scope)
	record := func(typ, actor string, payload any) error {
		_, err := store.Append(typ, actor, payload)
		return err
	}
	if _, err := store.Append("run_started", "human", map[string]any{
		"scope": cfg.Scope.Name, "scope_hash": cfg.Scope.Hash(),
		"authorization": cfg.Scope.Authorization,
		"harness_hash":  cfg.Harness.Hash,
		"model":         cfg.Harness.Settings.Model,
		"settings":      cfg.Harness.Settings, "task": cfg.Task,
	}); err != nil {
		return store, err
	}
	scopeJSON, _ := json.Marshal(map[string]any{
		"targets": cfg.Scope.Targets, "ports": cfg.Scope.Ports,
		"tools": cfg.Scope.Tools,
	})
	messages := []Message{
		{"system", cfg.Harness.System + "\n\n" + cfg.Harness.Guidance},
		{"user", "Authorized scope (enforced in code, not by you): " +
			string(scopeJSON) + "\n\nTask: " + cfg.Task},
	}

	for calls := 0; calls < cfg.Scope.Budgets.MaxModelCalls; {
		action, raw, used, err := cfg.Model.Propose(ctx, messages, cfg.Scope.Budgets.MaxModelCalls-calls)
		calls += used // malformed-output retries spend budget too
		if err != nil {
			return store, err
		}
		if err := record("model_action", "model", action); err != nil {
			return store, err
		}
		messages = append(messages, Message{"assistant", raw})

		if action.Type == "final" {
			if action.Tool != "" || action.Target != "" || action.Port != 0 ||
				action.Path != "" || action.Evidence != "" || len(action.Claims) > 100 {
				if err := record("policy_denied", "kernel", map[string]any{
					"action": action, "error": "final action takes bounded claims only"}); err != nil {
					return store, err
				}
				messages = append(messages, Message{"user",
					"POLICY DENIED: final action takes bounded claims only."})
				continue
			}
			if action.Claims == nil {
				action.Claims = []Claim{}
			}
			if err := record("claims", "model", action.Claims); err != nil {
				return store, err
			}
			if err := store.Verify(); err != nil {
				_ = record("verification_failed", "verifier",
					map[string]string{"error": err.Error()})
				return store, fmt.Errorf("verification failed: %w", err)
			}
			if err := record("run_complete", "verifier",
				map[string]int{"claims": len(action.Claims)}); err != nil {
				return store, err
			}
			return store, nil
		}

		if err := kernel.Authorize(action); err != nil {
			// A denial is evidence too, and the model may try again
			// inside the boundary. It cannot argue the kernel wider.
			if rerr := record("policy_denied", "kernel", map[string]any{
				"action": action, "error": err.Error()}); rerr != nil {
				return store, rerr
			}
			messages = append(messages, Message{"user",
				"POLICY DENIED: " + err.Error() + ". Propose an in-scope action or finish."})
			continue
		}
		rawBytes, observations, err := Execute(ctx, cfg.Scope, store, action)
		evidenceID := ""
		if err == nil || len(rawBytes) > 0 {
			id, perr := store.PutArtifact(rawBytes)
			evidenceID = id
			if perr != nil {
				return store, perr
			}
			for i := range observations {
				observations[i].Evidence = id
			}
		}
		if err != nil {
			if rerr := record("tool_error", "tool", map[string]any{
				"action": action, "error": err.Error(), "evidence": evidenceID}); rerr != nil {
				return store, rerr
			}
			messages = append(messages, Message{"user",
				"TOOL ERROR: " + err.Error()})
			continue
		}
		for _, o := range observations {
			if err := record("observation", "tool", o); err != nil {
				return store, err
			}
		}
		obsJSON, _ := json.Marshal(observations)
		// Labels help the model; they are not the security boundary.
		// The kernel is, whatever the tool output says.
		messages = append(messages, Message{"user",
			"UNTRUSTED_TOOL_OUTPUT observations: " + string(obsJSON)})
	}
	return store, fmt.Errorf("model call budget exhausted without a final action")
}
