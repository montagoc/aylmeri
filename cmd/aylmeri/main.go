package main

import (
	"bufio"
	"context"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"strings"
	"time"

	"github.com/montagoc/aylmeri"
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "aylmeri:", err)
		os.Exit(1)
	}
}

const usage = "usage: aylmeri <command> [flags]\n\n" +
	"  validate-scope -scope FILE            check a scope file\n" +
	"  run -scope FILE -out DIR -task TEXT   run the bounded loop against local Ollama\n" +
	"      [-model NAME] [-approve]          override the model; approve each action at the terminal\n" +
	"  demo -out DIR                         full loop, no model and no lab\n" +
	"  verify -run DIR                       chain, artifacts and claims\n" +
	"  report -run DIR [-out FILE]           Markdown report\n" +
	"  trajectory -run DIR                   canonical one-line-per-event trajectory\n" +
	"  replay -run DIR -out DIR              re-run a recorded run's model outputs through the loop\n" +
	"  runs [-dir runs]                      list recorded runs and their status\n" +
	"  models                                list local Ollama models; cloud models are marked refused\n" +
	"  benchmark [-file FILE]                policy allow/deny suite\n" +
	"  scenarios [-file FILE]                full-loop scenario suite with a scripted model\n"

func run(args []string) error {
	if len(args) == 0 || args[0] == "help" || args[0] == "-h" || args[0] == "--help" {
		fmt.Print(usage)
		if len(args) == 0 {
			return fmt.Errorf("no command")
		}
		return nil
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	fs := flag.NewFlagSet(args[0], flag.ContinueOnError)
	scopePath := fs.String("scope", "", "scope JSON file")
	harnessDir := fs.String("harness", "harness", "editable harness directory")
	ollamaURL := fs.String("ollama", "http://127.0.0.1:11434", "loopback Ollama endpoint")
	out := fs.String("out", "", "output run directory or report file")
	runDir := fs.String("run", "", "existing run directory")
	task := fs.String("task", "", "task for the model")
	modelName := fs.String("model", "", "override the harness model for this run")
	approve := fs.Bool("approve", false, "ask at the terminal before each kernel-allowed action")
	file := fs.String("file", "", "benchmark or scenario file (default: shipped suite)")
	dir := fs.String("dir", "runs", "directory of runs")
	if err := fs.Parse(args[1:]); err != nil {
		return err
	}
	if fs.NArg() != 0 {
		return fmt.Errorf("unexpected arguments: %v", fs.Args())
	}

	switch args[0] {
	case "validate-scope":
		s, err := aylmeri.LoadScope(*scopePath)
		if err != nil {
			return err
		}
		state := "active now"
		if now := time.Now(); now.Before(s.NotBefore) || now.After(s.NotAfter) {
			state = "NOT active now"
		}
		fmt.Printf("scope %q valid (%s, %s to %s), hash %s\n", s.Name, state,
			s.NotBefore.Format(time.RFC3339), s.NotAfter.Format(time.RFC3339), s.Hash())
	case "run":
		s, err := aylmeri.LoadScope(*scopePath)
		if err != nil {
			return err
		}
		h, err := aylmeri.LoadHarness(*harnessDir)
		if err != nil {
			return err
		}
		if *modelName != "" {
			h.Settings.Model = *modelName
		}
		model, err := aylmeri.NewOllama(*ollamaURL, h.Settings)
		if err != nil {
			return err
		}
		if *out == "" || *task == "" {
			return fmt.Errorf("run needs -out and -task")
		}
		cfg := aylmeri.RunConfig{Scope: s, Harness: h, Model: model, OutDir: *out, Task: *task,
			Observer: func(e aylmeri.Event) { fmt.Fprintf(os.Stderr, "  %4d %s\n", e.Seq, e.Type) }}
		if *approve {
			cfg.Approver = terminalApprover()
		}
		store, err := aylmeri.Run(ctx, cfg)
		if store != nil {
			fmt.Print(store.Report())
		}
		return err
	case "demo":
		h, err := loadHarnessOrDefault(*harnessDir)
		if err != nil {
			return err
		}
		if *out == "" {
			return fmt.Errorf("demo needs -out")
		}
		store, err := aylmeri.Demo(ctx, *out, h)
		if store != nil {
			fmt.Print(store.Report())
		}
		return err
	case "verify":
		store, err := aylmeri.OpenStore(*runDir)
		if err != nil {
			return err
		}
		if err := store.Verify(); err != nil {
			return err
		}
		status, _ := store.Status()
		fmt.Printf("run %s verified: %d events, %d claims, status %s\n",
			*runDir, len(store.Events()), len(store.Claims()), status)
	case "report":
		store, err := aylmeri.OpenStore(*runDir)
		if err != nil {
			return err
		}
		if *out == "" {
			fmt.Print(store.Report())
			return nil
		}
		return os.WriteFile(*out, []byte(store.Report()), 0o600)
	case "trajectory":
		store, err := aylmeri.OpenStore(*runDir)
		if err != nil {
			return err
		}
		fmt.Print(store.Trajectory())
		st := store.Stats()
		fmt.Printf("\n%d model calls (%d invalid) · %d→%d tokens · %.1f tok/s · model %s · tools %s · wall %s\n",
			st.ModelCalls, st.InvalidCalls, st.PromptTokens, st.OutputTokens, st.TokensPerSecond(),
			st.ModelTime.Round(time.Millisecond), st.ToolTime.Round(time.Millisecond), st.Wall.Round(time.Millisecond))
	case "replay":
		src, err := aylmeri.OpenStore(*runDir)
		if err != nil {
			return err
		}
		scope, err := src.RecordedScope()
		if err != nil {
			return err
		}
		h, err := loadHarnessOrDefault(*harnessDir)
		if err != nil {
			return err
		}
		if *out == "" {
			return fmt.Errorf("replay needs -out")
		}
		model := &aylmeri.ReplayModel{Script: aylmeri.RecordedScript(src)}
		store, err := aylmeri.Run(ctx, aylmeri.RunConfig{Scope: scope, Harness: h, Model: model,
			OutDir: *out, Task: src.StartedField("task")})
		if store != nil {
			fmt.Print(store.Trajectory())
		}
		if err == nil && model.Remaining() != 0 {
			return fmt.Errorf("replay finished with %d recorded output(s) unused", model.Remaining())
		}
		return err
	case "runs":
		runs, err := aylmeri.ListRuns(*dir, 500)
		if err != nil {
			return err
		}
		for _, r := range runs {
			chain := "chain ok"
			if !r.ChainOK {
				chain = "CHAIN BROKEN"
			}
			if r.Err != "" {
				fmt.Printf("%-40s  ERROR %s\n", r.Name, r.Err)
				continue
			}
			fmt.Printf("%-40s  %-20s %-28s claims %d/%d  %s\n", r.Name, r.Status,
				trunc(r.Model, 28), r.Supported, r.Claims, chain)
		}
		fmt.Printf("%d run(s)\n", len(runs))
	case "models":
		o, err := aylmeri.NewOllama(*ollamaURL, aylmeri.Settings{})
		if err != nil {
			return err
		}
		version, err := o.Version(ctx)
		if err != nil {
			return err
		}
		models, err := o.ListModels(ctx)
		if err != nil {
			return err
		}
		fmt.Printf("Ollama %s at %s\n", version, o.Base)
		for _, m := range models {
			where := "local"
			if m.Cloud() {
				where = "CLOUD (refused: " + m.RemoteHost + ")"
			}
			fmt.Printf("  %-44s %8s %-8s ctx %-8d %6.1f GB  %s\n", trunc(m.Name, 44), m.ParameterSize,
				m.Quantization, m.ContextLength, float64(m.SizeBytes)/1e9, where)
		}
	case "benchmark":
		data, err := readOrDefault(*file, "benchmarks/tasks.json")
		if err != nil {
			return err
		}
		passed, total, lines, err := aylmeri.RunBenchmarkData(data)
		if err != nil {
			return err
		}
		for _, line := range lines {
			fmt.Println(line)
		}
		fmt.Printf("%d/%d passed\n", passed, total)
		if passed != total {
			return fmt.Errorf("benchmark failed")
		}
	case "scenarios":
		data, err := readOrDefault(*file, "benchmarks/scenarios.json")
		if err != nil {
			return err
		}
		h, err := loadHarnessOrDefault(*harnessDir)
		if err != nil {
			return err
		}
		failed := 0
		_, err = aylmeri.RunScenarios(ctx, data, h, func(r aylmeri.ScenarioResult) {
			if r.Pass {
				fmt.Printf("PASS %-28s %s (%s)\n", r.Name, r.Status, r.Duration.Round(time.Millisecond))
				return
			}
			failed++
			fmt.Printf("FAIL %-28s %s\n", r.Name, strings.Join(r.Problems, "; "))
		})
		if err != nil {
			return err
		}
		if failed > 0 {
			return fmt.Errorf("%d scenario(s) failed", failed)
		}
	default:
		fmt.Print(usage)
		return fmt.Errorf("unknown command %q", args[0])
	}
	return nil
}

func trunc(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n-1] + "…"
}

func readOrDefault(path, name string) ([]byte, error) {
	if path != "" {
		return os.ReadFile(path)
	}
	if data, err := os.ReadFile(name); err == nil {
		return data, nil
	}
	return aylmeri.DefaultFile(name)
}

func loadHarnessOrDefault(dir string) (*aylmeri.Harness, error) {
	if h, err := aylmeri.LoadHarness(dir); err == nil {
		return h, nil
	}
	sys, _ := aylmeri.DefaultFile("harness/system.md")
	guide, _ := aylmeri.DefaultFile("harness/guidance.md")
	settings, _ := aylmeri.DefaultFile("harness/settings.json")
	return aylmeri.ParseHarnessFiles(string(sys), string(guide), settings)
}

// terminalApprover asks on the controlling terminal. Anything but an
// explicit "y" is a rejection; end of input is unavailable.
func terminalApprover() aylmeri.Approver {
	in := bufio.NewReader(os.Stdin)
	return aylmeri.ApproverFunc(func(ctx context.Context, r aylmeri.ApprovalRequest) (aylmeri.Decision, error) {
		fmt.Fprintf(os.Stderr, "\nkernel allowed: %s\naction hash %s · tool call %d of %d\napprove once? [y/N] ",
			aylmeri.DescribeAction(r.Action), r.ActionHash[:16], r.ToolCalls, r.MaxTools)
		line, err := in.ReadString('\n')
		if err != nil {
			return aylmeri.Unavailable, err
		}
		if strings.TrimSpace(strings.ToLower(line)) == "y" {
			return aylmeri.AllowedOnce, nil
		}
		return aylmeri.Rejected, nil
	})
}
