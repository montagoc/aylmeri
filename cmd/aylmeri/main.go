package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"time"

	"github.com/montagoc/aylmeri"
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "aylmeri:", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	if len(args) == 0 {
		return fmt.Errorf("usage: aylmeri <validate-scope|run|demo|verify|report|benchmark> [flags]")
	}
	ctx := context.Background()
	fs := flag.NewFlagSet(args[0], flag.ContinueOnError)
	scopePath := fs.String("scope", "", "scope JSON file")
	harnessDir := fs.String("harness", "harness", "editable harness directory")
	ollamaURL := fs.String("ollama", "http://127.0.0.1:11434", "loopback Ollama endpoint")
	out := fs.String("out", "", "output run directory or report file")
	runDir := fs.String("run", "", "existing run directory")
	task := fs.String("task", "", "task for the model")
	file := fs.String("file", "benchmarks/tasks.json", "benchmark task file")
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
		model, err := aylmeri.NewOllama(*ollamaURL, h.Settings)
		if err != nil {
			return err
		}
		if *out == "" || *task == "" {
			return fmt.Errorf("run needs -out and -task")
		}
		store, err := aylmeri.Run(ctx, aylmeri.RunConfig{Scope: s, Harness: h,
			Model: model, OutDir: *out, Task: *task})
		if store != nil {
			fmt.Print(store.Report())
		}
		return err
	case "demo":
		h, err := aylmeri.LoadHarness(*harnessDir)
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
		fmt.Printf("run %s verified: %d events, %d claims\n",
			*runDir, len(store.Events()), len(store.Claims()))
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
	case "benchmark":
		passed, total, lines, err := aylmeri.RunBenchmark(*file)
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
	default:
		return fmt.Errorf("unknown command %q", args[0])
	}
	return nil
}
