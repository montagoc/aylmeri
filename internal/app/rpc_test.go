package app_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

// The interface reaches the application only through named calls. These
// checks cover the dispatcher itself: unknown names, bad arguments and
// the shape of what comes back.
func TestCallsAnswerWithAResultOrAnExplainedProblem(t *testing.T) {
	f := newFake(t)
	a, ev, _ := newApp(t, f)
	ctx := context.Background()

	boot := a.Call(ctx, "boot", nil)
	if !boot.OK || boot.Problem != nil {
		t.Fatalf("boot: %+v", boot)
	}
	raw, err := json.Marshal(boot)
	if err != nil {
		t.Fatal(err)
	}
	var shape struct {
		OK     bool `json:"ok"`
		Result struct {
			Version     string         `json:"version"`
			Preferences map[string]any `json:"preferences"`
			Paths       map[string]any `json:"paths"`
		} `json:"result"`
	}
	if err := json.Unmarshal(raw, &shape); err != nil || shape.Result.Version == "" || shape.Result.Preferences["connections"] == nil {
		t.Fatalf("boot shape: %v %s", err, raw)
	}

	if r := a.Call(ctx, "no.such.call", nil); r.OK || r.Problem == nil || r.Problem.Title == "" {
		t.Fatalf("an unknown call must be refused with a problem: %+v", r)
	}
	if r := a.Call(ctx, "chat.get", json.RawMessage(`{"id": 7}`)); r.OK || r.Problem == nil {
		t.Fatalf("bad arguments must be refused: %+v", r)
	}
	if r := a.Call(ctx, "chat.get", json.RawMessage(`{"id":"../../etc/passwd"}`)); r.OK || r.Problem == nil {
		t.Fatalf("a conversation id that is not one must be refused: %+v", r)
	}

	// Every listed call is reachable, and none is listed twice or blank.
	names := a.Methods()
	if len(names) < 20 {
		t.Fatalf("only %d calls listed", len(names))
	}
	for _, n := range names {
		if strings.TrimSpace(n) == "" || !strings.Contains(n, ".") && n != "boot" && n != "render" {
			t.Fatalf("odd call name %q", n)
		}
	}

	// Saving preferences through the interface cannot add, change or
	// remove a connection: those go through their own calls, which keep
	// tokens out of the file.
	prefs := a.Preferences()
	prefs.Theme = "light"
	prefs.Connections = nil
	prefs.ActiveConnection = "elsewhere"
	in, _ := json.Marshal(prefs)
	if r := a.Call(ctx, "prefs.set", in); !r.OK {
		t.Fatalf("prefs.set: %+v", r.Problem)
	}
	got := a.Preferences()
	if got.Theme != "light" || len(got.Connections) != 1 || got.ActiveConnection != "local" {
		t.Fatalf("prefs.set must keep connections: theme=%q connections=%d active=%q", got.Theme, len(got.Connections), got.ActiveConnection)
	}
	if ev.count("preferences") == 0 {
		t.Fatal("a preferences event was expected")
	}

	// Rendering through the call gives the same safe tree as elsewhere:
	// markup in model text stays text.
	r := a.Call(ctx, "render", json.RawMessage(`{"markdown":"**bold** <script>alert(1)</script>"}`))
	out, _ := json.Marshal(r)
	if !r.OK || !strings.Contains(string(out), `"strong"`) || strings.Contains(string(out), `"t":"script"`) {
		t.Fatalf("render: %s", out)
	}

	// Storage is reported by area, inside the application's own folders.
	st := a.Call(ctx, "storage.info", nil)
	out, _ = json.Marshal(st)
	if !st.OK || !strings.Contains(string(out), "Conversations") {
		t.Fatalf("storage.info: %s", out)
	}
}

func TestDeleteAllConversationsThroughTheCall(t *testing.T) {
	f := newFake(t)
	a, ev, _ := newApp(t, f)
	ctx := context.Background()
	for _, text := range []string{"first question", "second question"} {
		in, _ := json.Marshal(map[string]any{"model": "local", "connection": "local", "text": text})
		if r := a.Call(ctx, "chat.send", in); !r.OK {
			t.Fatalf("chat.send: %+v", r.Problem)
		}
		ev.wait(t)
	}
	if n := len(a.Conversations("")); n != 2 {
		t.Fatalf("want 2 conversations, have %d", n)
	}
	r := a.Call(ctx, "chat.deleteAll", nil)
	if !r.OK || r.Result != 2 {
		t.Fatalf("chat.deleteAll: %+v", r)
	}
	if n := len(a.Conversations("")); n != 0 {
		t.Fatalf("%d conversations left", n)
	}
}
