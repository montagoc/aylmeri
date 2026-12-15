package main

import (
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/montagoc/aylmeri"
)

// TestLiveModelThroughMissionControl drives a real local model through
// the desktop's run path, approving every card. It talks to Ollama, so it
// only runs when asked:
//
//	AYLMERI_LIVE_MODEL=<local model> go test -run LiveModel -v .
//
// AYLMERI_LIVE_OLLAMA overrides the endpoint (default 127.0.0.1:11434).
func TestLiveModelThroughMissionControl(t *testing.T) {
	model := os.Getenv("AYLMERI_LIVE_MODEL")
	if model == "" {
		t.Skip("set AYLMERI_LIVE_MODEL to run against a local model")
	}
	endpoint := os.Getenv("AYLMERI_LIVE_OLLAMA")
	if endpoint == "" {
		endpoint = "http://127.0.0.1:11434"
	}
	a, _, q := newTestApp(t)
	a.setEndpoint(endpoint)

	// The lab: an SSH-style banner and an HTTP server, loopback only.
	ssh, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ssh.Close()
	go func() {
		for {
			c, err := ssh.Accept()
			if err != nil {
				return
			}
			fmt.Fprint(c, "SSH-2.0-OpenSSH_9.6 lab-target\r\n")
			c.Close()
		}
	}()
	web, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Server", "lab-httpd/2.4")
		fmt.Fprint(w, "lab index")
	})}
	go srv.Serve(web)
	defer srv.Close()

	now := time.Now().UTC()
	scope := aylmeri.Scope{Version: 1, Name: "live-desktop", Authorization: "loopback test servers started by this test",
		NotBefore: now.Add(-time.Minute), NotAfter: now.Add(2 * time.Hour),
		Targets: []string{"127.0.0.1"},
		Ports:   []int{ssh.Addr().(*net.TCPAddr).Port, web.Addr().(*net.TCPAddr).Port},
		Tools:   []string{"lab_inventory", "tcp_connect", "http_get", "read_evidence"},
		Budgets: aylmeri.Budgets{MaxToolCalls: 10, MaxModelCalls: 14, MaxOutputBytes: 8192, ToolTimeoutMS: 3000}}
	data, _ := json.MarshalIndent(scope, "", "  ")
	if err := os.WriteFile(filepath.Join(a.ws.ScopesDir(), "live-desktop.json"), data, 0o600); err != nil {
		t.Fatal(err)
	}
	h, err := aylmeri.LoadHarness(a.ws.HarnessDir())
	if err != nil {
		t.Fatal(err)
	}
	off := false
	h.Settings.Model, h.Settings.Context, h.Settings.MaxTokens, h.Settings.Think = model, 8192, 512, &off
	settings, _ := json.MarshalIndent(h.Settings, "", "  ")
	if _, err := aylmeri.SaveHarness(a.ws.HarnessDir(), h.System, h.Guidance, settings); err != nil {
		t.Fatal(err)
	}

	a.navigate("live")
	l := a.live
	deadline := time.Now().Add(10 * time.Second)
	for q.pump(); len(l.modelSel.Options) < 2; q.pump() { // wait for the model list
		if time.Now().After(deadline) {
			t.Fatalf("no local models listed: %s", l.modelMsg.Text)
		}
		time.Sleep(20 * time.Millisecond)
	}
	l.scopeSel.SetSelected("live-desktop")
	l.modelSel.SetSelected(model)
	if l.modelSel.Selected != model {
		t.Fatalf("model %q not offered; options %v", model, l.modelSel.Options)
	}
	l.mode.SetSelected(modeApproval)
	l.start()

	approved := 0
	deadline = time.Now().Add(10 * time.Minute)
	for q.pump(); l.running; q.pump() {
		if time.Now().After(deadline) {
			l.cancelRun()
			t.Fatal("live run did not finish in 10 minutes")
		}
		if b := findButton(l.approve, "Approve once"); b != nil {
			t.Logf("approving: %s", findText(l.approve, "action hash"))
			b.OnTapped()
			approved++
		}
		time.Sleep(20 * time.Millisecond)
	}
	store, err := aylmeri.OpenStore(l.runDir)
	if err != nil {
		t.Fatal(err)
	}
	status, detail := store.Status()
	st := store.Stats()
	t.Logf("status %s %s", status, detail)
	t.Logf("model calls %d (%d valid) · %.1f tok/s · tool runs %d · denied %d · approved %d · claims %d/%d · wall %s",
		st.ModelCalls, st.ValidCalls, st.TokensPerSecond(), st.ToolRuns, st.Denied, st.Approved, st.Supported, st.Claims, st.Wall.Round(time.Millisecond))
	t.Logf("\n%s", store.Trajectory())
	if status == aylmeri.StatusIncomplete || status == aylmeri.StatusCancelled {
		t.Fatalf("run ended %s: %s", status, detail)
	}
	if st.Approved != approved || st.ToolRuns+st.ToolErrors > st.Approved {
		t.Fatalf("a tool ran without the operator: approved %d, tapped %d, ran %d", st.Approved, approved, st.ToolRuns+st.ToolErrors)
	}
	if err := store.VerifyChain(); err != nil {
		t.Fatalf("hash chain: %v", err)
	}
}
