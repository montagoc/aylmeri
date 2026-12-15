package ollama_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/montagoc/aylmeri/internal/ollama"
)

func TestEndpoints(t *testing.T) {
	good := map[string][2]string{
		"http://127.0.0.1:11434":        {"http://127.0.0.1:11434", ollama.KindLocal},
		"localhost":                     {"http://localhost:11434", ollama.KindLocal},
		"http://[::1]:11434/":           {"http://[::1]:11434", ollama.KindLocal},
		"https://ollama.com":            {"https://ollama.com", ollama.KindCloud},
		"http://gpu-box.lan:11434":      {"http://gpu-box.lan:11434", ollama.KindRemote},
		"https://ai.example.org/ollama": {"https://ai.example.org/ollama", ollama.KindRemote},
		"192.168.1.20:11434":            {"http://192.168.1.20:11434", ollama.KindRemote},
	}
	for in, want := range good {
		got, kind, err := ollama.ParseEndpoint(in)
		if err != nil || got != want[0] || kind != want[1] {
			t.Errorf("%q: got %q %q %v, want %v", in, got, kind, err, want)
		}
	}
	for _, bad := range []string{"", "ftp://x", "http://user:pw@127.0.0.1:11434", "http://127.0.0.1:11434?x=1", "http://", "http://h/#f"} {
		if _, _, err := ollama.ParseEndpoint(bad); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
}

func server(t *testing.T, h http.HandlerFunc) *ollama.Client {
	t.Helper()
	s := httptest.NewServer(h)
	t.Cleanup(s.Close)
	c, err := ollama.New(s.URL, ollama.Options{Token: "tok", Headers: map[string]string{"X-Proxy": "1"}})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// No model is allowed or hidden by its name. Where it runs comes from
// what the server reports.
func TestDiscoveryAndLocation(t *testing.T) {
	c := server(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer tok" || r.Header.Get("X-Proxy") != "1" {
			http.Error(w, `{"error":"unauthorized"}`, 401)
			return
		}
		switch r.URL.Path {
		case "/api/version":
			fmt.Fprint(w, `{"version":"0.40.22"}`)
		case "/api/tags":
			fmt.Fprint(w, `{"models":[
			 {"name":"qwen:latest","size":1000,"details":{"family":"qwen","parameter_size":"7B","quantization_level":"Q4_K_M"},"capabilities":["completion","tools"]},
			 {"name":"oddly-named-cloud","size":5},
			 {"name":"plain:latest","remote_host":"https://ollama.com","remote_model":"plain"},
			 {"name":"embedder","capabilities":["embedding"]}]}`)
		case "/api/show":
			fmt.Fprint(w, `{"parameters":"num_ctx 8192\ntemperature 0.7","capabilities":["completion","vision","thinking"],
			 "details":{"family":"qwen"},"model_info":{"qwen.context_length":262144,"general.parameter_count":7}}`)
		case "/api/ps":
			fmt.Fprint(w, `{"models":[{"name":"qwen:latest","size":100,"size_vram":48,"context_length":4096}]}`)
		}
	})
	ctx := context.Background()
	if v, err := c.Version(ctx); err != nil || v != "0.40.22" {
		t.Fatalf("version %q %v", v, err)
	}
	models, err := c.Models(ctx)
	if err != nil || len(models) != 4 {
		t.Fatalf("models: %v %+v", err, models)
	}
	want := []string{ollama.LocationDevice, ollama.LocationDevice, ollama.LocationCloud, ollama.LocationDevice}
	for i, m := range models {
		if got := c.Location(m); got != want[i] {
			t.Errorf("%s: location %s, want %s", m.Name, got, want[i])
		}
	}
	if !models[0].Has("tools") || models[3].Has("completion") {
		t.Fatal("capabilities not read")
	}
	d, err := c.Show(ctx, "qwen:latest")
	if err != nil || d.MaxContext != 262144 || d.NumCtx != 8192 || !d.Has("vision") {
		t.Fatalf("show: %v %+v", err, d)
	}
	loaded, err := c.Running(ctx)
	if err != nil || len(loaded) != 1 || loaded[0].GPUPercent() != 48 {
		t.Fatalf("running: %v %+v", err, loaded)
	}
	// A remote endpoint is a private server; the cloud endpoint is cloud.
	remote, _ := ollama.New("http://gpu-box.lan:11434", ollama.Options{})
	cloud, _ := ollama.New(ollama.CloudEndpoint, ollama.Options{})
	if remote.Location(models[0]) != ollama.LocationPrivate || cloud.Location(models[0]) != ollama.LocationCloud ||
		remote.Encrypted() || !cloud.Encrypted() || !c.Encrypted() {
		t.Fatal("endpoint kind not reflected in location or encryption")
	}
}

func TestStreamingOutcomes(t *testing.T) {
	mode := "ok"
	c := server(t, func(w http.ResponseWriter, r *http.Request) {
		var req map[string]any
		_ = json.NewDecoder(r.Body).Decode(&req)
		fl := w.(http.Flusher)
		line := func(s string) { fmt.Fprintln(w, s); fl.Flush() }
		line(`{"message":{"role":"assistant","thinking":"let me see"}}`)
		line(`{"message":{"role":"assistant","content":"Hello"}}`)
		switch mode {
		case "ok":
			line(`{"message":{"role":"assistant","content":", world"}}`)
			line(`{"done":true,"done_reason":"stop","prompt_eval_count":10,"eval_count":4,"eval_duration":2000000000,"total_duration":3000000000}`)
		case "error":
			line(`{"error":"out of memory"}`)
		case "cut":
		}
	})
	var chunks []string
	res, err := c.Chat(context.Background(), ollama.ChatRequest{Model: "m", Stream: true,
		Messages: []ollama.Message{{Role: "user", Content: "hi"}}}, func(ch ollama.Chunk) { chunks = append(chunks, ch.Content+ch.Thinking) })
	if err != nil || res.Message.Content != "Hello, world" || res.Message.Thinking != "let me see" ||
		!res.Done || res.OutputTokens != 4 || res.TokensPerSecond() != 2 || len(chunks) != 3 {
		t.Fatalf("ok stream: %v %+v %v", err, res, chunks)
	}
	mode = "error"
	res, err = c.Chat(context.Background(), ollama.ChatRequest{Model: "m", Stream: true}, nil)
	var se *ollama.StreamError
	if !errors.As(err, &se) || se.Message != "out of memory" || res.Message.Content != "Hello" || res.Done {
		t.Fatalf("mid-stream error: %v %+v", err, res)
	}
	mode = "cut"
	res, err = c.Chat(context.Background(), ollama.ChatRequest{Model: "m", Stream: true}, nil)
	if !errors.Is(err, ollama.ErrIncomplete) || res.Message.Content != "Hello" || res.Done {
		t.Fatalf("cut stream: %v %+v", err, res)
	}
	if ollama.Retryable(err) || ollama.Retryable(se) || !ollama.Retryable(&ollama.APIError{Status: 503}) ||
		ollama.Retryable(&ollama.APIError{Status: 404}) || ollama.Retryable(context.Canceled) {
		t.Fatal("retry classification wrong")
	}
}

func TestCancelStopsAStream(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	c := server(t, func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintln(w, `{"message":{"content":"partial"}}`)
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	})
	res, err := c.Chat(ctx, ollama.ChatRequest{Model: "m", Stream: true}, func(ollama.Chunk) { cancel() })
	if !errors.Is(err, context.Canceled) || res.Message.Content != "partial" {
		t.Fatalf("cancel: %v %+v", err, res)
	}
}

func TestPullDeleteAndDiagnosis(t *testing.T) {
	c := server(t, func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/api/pull":
			fmt.Fprintln(w, `{"status":"pulling manifest"}`)
			fmt.Fprintln(w, `{"status":"downloading","digest":"sha256:ab","total":100,"completed":40}`)
			fmt.Fprintln(w, `{"status":"success"}`)
		case r.URL.Path == "/api/delete" && r.Method == http.MethodDelete:
			w.WriteHeader(200)
		case r.URL.Path == "/api/show":
			http.Error(w, `{"error":"model 'nope' not found"}`, 404)
		}
	})
	var seen []ollama.Progress
	if err := c.Pull(context.Background(), "m", func(p ollama.Progress) { seen = append(seen, p) }); err != nil || len(seen) != 3 || seen[1].Completed != 40 {
		t.Fatalf("pull: %v %+v", err, seen)
	}
	if err := c.Delete(context.Background(), "m"); err != nil {
		t.Fatal(err)
	}
	_, err := c.Show(context.Background(), "nope")
	if p := c.Diagnose(err); p.Title != "The model was not found" || p.Fix == "" || !strings.Contains(p.Raw, "not found") {
		t.Fatalf("diagnose 404: %+v", p)
	}
	dead, _ := ollama.New("http://127.0.0.1:1", ollama.Options{})
	_, err = dead.Version(context.Background())
	if p := dead.Diagnose(err); p.Title != "Ollama is not answering" || !strings.Contains(p.Fix, "ollama serve") {
		t.Fatalf("diagnose refused: %+v (%v)", p, err)
	}
}
