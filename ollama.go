package aylmeri

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"time"
)

type Message struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

// Ollama is a native-API client restricted to a loopback IP literal.
// The model is local by construction, not by configuration promise.
type Ollama struct {
	Base     string
	Settings Settings
	Client   *http.Client
}

func NewOllama(base string, settings Settings) (*Ollama, error) {
	u, err := url.Parse(base)
	port, perr := strconv.Atoi(u.Port())
	if err != nil || perr != nil || port < 1 || port > 65535 || u.Scheme != "http" ||
		(u.Path != "" && u.Path != "/") || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return nil, fmt.Errorf("ollama endpoint must be http://<loopback-ip>:<port>")
	}
	ip := net.ParseIP(u.Hostname())
	if ip == nil || !ip.IsLoopback() {
		return nil, fmt.Errorf("ollama endpoint %q is not a loopback IP literal", base)
	}
	return &Ollama{Base: "http://" + net.JoinHostPort(u.Hostname(), u.Port()), Settings: settings,
		Client: &http.Client{Timeout: 10 * time.Minute,
			// No proxy, no redirects: either could leave loopback.
			Transport:     &http.Transport{Proxy: nil},
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}, nil
}

func (o *Ollama) chat(ctx context.Context, messages []Message) (string, error) {
	body, _ := json.Marshal(map[string]any{
		"model": o.Settings.Model, "messages": messages,
		"stream": false, "format": "json",
		"options": map[string]any{
			"num_ctx": o.Settings.Context, "temperature": o.Settings.Temperature,
			"seed": o.Settings.Seed, "num_predict": o.Settings.MaxTokens,
		},
	})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost,
		o.Base+"/api/chat", bytes.NewReader(body))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := o.Client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20+1))
	if err != nil {
		return "", err
	}
	if len(data) > 4<<20 {
		return "", fmt.Errorf("ollama: response too large")
	}
	if resp.StatusCode != http.StatusOK {
		if len(data) > 512 {
			data = data[:512]
		}
		return "", fmt.Errorf("ollama: %s: %s", resp.Status, data)
	}
	var out struct {
		Message Message `json:"message"`
	}
	if err := json.Unmarshal(data, &out); err != nil {
		return "", err
	}
	return out.Message.Content, nil
}

// Propose asks for one structured action, retrying malformed JSON a
// bounded number of times. It never executes anything.
// The returned count is the number of model calls actually made, so
// retries spend the run's model budget too.
func (o *Ollama) Propose(ctx context.Context, messages []Message, maxAttempts int) (Action, string, int, error) {
	if maxAttempts > 3 {
		maxAttempts = 3
	}
	if maxAttempts < 1 {
		return Action{}, "", 0, fmt.Errorf("model call budget exhausted")
	}
	var last error
	for attempt := 0; attempt < maxAttempts; attempt++ {
		content, err := o.chat(ctx, messages)
		if err != nil {
			return Action{}, "", attempt + 1, err
		}
		var a Action
		if err := decodeStrict([]byte(content), 256<<10, &a); err == nil && (a.Type == "tool" || a.Type == "final") {
			return a, content, attempt + 1, nil
		} else if err != nil {
			last = err
		} else {
			last = fmt.Errorf("type must be tool or final")
		}
		messages = append(messages,
			Message{"assistant", content},
			Message{"user", "That was not one valid action JSON object (" +
				last.Error() + "). Reply with only the JSON object."})
	}
	return Action{}, "", maxAttempts, fmt.Errorf("model output malformed after %d attempts: %w", maxAttempts, last)
}
