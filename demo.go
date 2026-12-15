package aylmeri

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"regexp"
	"strconv"
	"time"
)

// Demo runs the real loop end to end with no model and no lab: a
// local TCP banner server, and a scripted mock of Ollama's native
// API that proposes one in-scope tool call, then a claim citing the
// evidence ID it was actually given.
func Demo(ctx context.Context, outDir string, harness *Harness) (*Store, error) {
	return DemoWith(ctx, RunConfig{OutDir: outDir, Harness: harness})
}

// DemoWith runs the demo with a caller's approver and observer, so a
// console can show a live run with no model and no lab.
func DemoWith(ctx context.Context, cfg RunConfig) (*Store, error) {
	harness := cfg.Harness
	banner, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	defer banner.Close()
	go func() {
		for {
			conn, err := banner.Accept()
			if err != nil {
				return
			}
			fmt.Fprint(conn, "SSH-2.0-OpenSSH_9.6\r\n")
			conn.Close()
		}
	}()
	port := banner.Addr().(*net.TCPAddr).Port
	subject := net.JoinHostPort("127.0.0.1", strconv.Itoa(port))
	evidenceID := regexp.MustCompile(`"evidence":"([0-9a-f]{64})"`)

	mux := http.NewServeMux()
	// The mock lists exactly one installed, local model: the one the
	// harness names. CheckLocal runs against it like a real server.
	mux.HandleFunc("/api/tags", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"models": []map[string]any{{
			"name": harness.Settings.Model, "model": harness.Settings.Model, "size": 0}}})
	})
	mux.HandleFunc("/api/chat", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Messages []Message `json:"messages"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		content := ""
		for _, m := range req.Messages {
			if match := evidenceID.FindStringSubmatch(m.Content); match != nil {
				action := Action{Type: "final", Claims: []Claim{{
					Predicate: "banner", Subject: subject,
					Value: "SSH-2.0-OpenSSH_9.6", Evidence: []string{match[1]},
				}}}
				data, _ := json.Marshal(action)
				content = string(data)
			}
		}
		if content == "" {
			data, _ := json.Marshal(Action{Type: "tool", Tool: "tcp_connect",
				Target: "127.0.0.1", Port: port})
			content = string(data)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"message":           Message{"assistant", content},
			"prompt_eval_count": len(req.Messages) * 64, "eval_count": len(content) / 4,
			"total_duration": int64(3 * time.Millisecond)})
	})
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	server := &http.Server{Handler: mux}
	go server.Serve(listener) //nolint:errcheck
	defer server.Close()

	now := time.Now()
	scope := &Scope{
		Version: 1, Name: "demo", Authorization: "local synthetic demo",
		NotBefore: now.Add(-time.Hour), NotAfter: now.Add(time.Hour),
		Targets: []string{"127.0.0.1"}, Ports: []int{port},
		Tools: []string{"tcp_connect"},
		Budgets: Budgets{MaxToolCalls: 4, MaxModelCalls: 6,
			MaxOutputBytes: 4096, ToolTimeoutMS: 2000},
	}
	if err := scope.Validate(); err != nil {
		return nil, err
	}
	model, err := NewOllama("http://"+listener.Addr().String(), harness.Settings)
	if err != nil {
		return nil, err
	}
	cfg.Scope, cfg.Model = scope, model
	cfg.Task = "Identify the scoped service from evidence only."
	return Run(ctx, cfg)
}
