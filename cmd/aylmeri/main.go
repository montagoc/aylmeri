// Command aylmeri is the headless side of Aylmeri: check a scope, run
// one task, and inspect recorded tasks, without the desktop application.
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
	"github.com/montagoc/aylmeri/internal/action"
	"github.com/montagoc/aylmeri/internal/config"
	"github.com/montagoc/aylmeri/internal/ollama"
	"github.com/montagoc/aylmeri/internal/record"
	"github.com/montagoc/aylmeri/internal/scope"
	"github.com/montagoc/aylmeri/internal/task"
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "aylmeri:", err)
		os.Exit(1)
	}
}

const usage = `usage: aylmeri <command> [flags] [directory]

  check-scope FILE                     check a scope file and print what it allows
  task -scope FILE -task TEXT          run one task with a model on an Ollama server
       [-model NAME] [-ollama URL]     model and server (defaults come from Settings)
       [-approve]                      ask at the terminal before each action runs
       [-allow-cloud]                  agree to send scope and evidence to a cloud model
       [-out DIR]                      where to record it (default: the task history)
  history                              list recorded tasks
  verify DIR                           check a recorded task: chain, evidence, claims
  timeline DIR                         one line per recorded event
  report DIR [-out FILE]               a recorded task as Markdown
  replay DIR [-out DIR]                run a recorded task's model outputs through the loop again
  models [-ollama URL]                 list the models a server has and where each runs
  selftest                             built-in checks of scope validation and the task loop
  paths                                where Aylmeri keeps its files
  version
`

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

	paths := config.DefaultPaths()
	fs := flag.NewFlagSet(args[0], flag.ContinueOnError)
	scopePath := fs.String("scope", "", "scope JSON file")
	endpoint := fs.String("ollama", "", "Ollama server address")
	out := fs.String("out", "", "output directory or file")
	prompt := fs.String("task", "", "what the model should do")
	modelName := fs.String("model", "", "model to use")
	approve := fs.Bool("approve", false, "ask at the terminal before each allowed action")
	allowCloud := fs.Bool("allow-cloud", false, "agree to send scope and evidence to a cloud model")
	rest := args[1:]
	var positional string
	if len(rest) > 0 && !strings.HasPrefix(rest[0], "-") {
		positional, rest = rest[0], rest[1:]
	}
	if err := fs.Parse(rest); err != nil {
		return err
	}
	if positional == "" && fs.NArg() == 1 {
		positional = fs.Arg(0)
	} else if fs.NArg() != 0 {
		return fmt.Errorf("unexpected arguments: %v", fs.Args())
	}
	needDir := func() (*record.Record, error) {
		if positional == "" {
			return nil, fmt.Errorf("%s needs a task directory (see “aylmeri history”)", args[0])
		}
		return record.Open(positional)
	}
	prefs := func() config.Preferences {
		store, err := config.OpenStore(paths.Preferences())
		if err != nil {
			return config.Defaults()
		}
		return store.Get()
	}
	connect := func() (*ollama.Client, error) {
		addr := *endpoint
		opt := ollama.Options{}
		if addr == "" {
			p := prefs()
			if c, ok := p.Connection(p.ActiveConnection); ok {
				addr, opt.Headers = c.Endpoint, c.Headers
			}
		}
		if addr == "" {
			addr = ollama.DefaultEndpoint
		}
		if _, kind, _ := ollama.ParseEndpoint(addr); kind == ollama.KindCloud {
			opt.Token = os.Getenv("OLLAMA_API_KEY")
		}
		return ollama.New(addr, opt)
	}

	switch args[0] {
	case "version":
		fmt.Println("aylmeri", aylmeri.Version)
		return nil

	case "paths":
		fmt.Printf("settings   %s\ndata       %s\nstate      %s\ncache      %s\n",
			paths.Config, paths.Data, paths.State, paths.Cache)
		return nil

	case "check-scope":
		if positional == "" {
			positional = *scopePath
		}
		if positional == "" {
			return fmt.Errorf("check-scope needs a scope file")
		}
		s, err := scope.Load(positional)
		if err != nil {
			return err
		}
		state := "active now"
		if !s.ActiveAt(time.Now()) {
			state = "NOT active now"
		}
		fmt.Printf("scope %q is valid (%s)\n  targets  %s\n  ports    %v\n  tools    %s\n  window   %s to %s\n  hash     %s\n",
			s.Name, state, strings.Join(s.Targets, ", "), s.Ports, strings.Join(s.Tools, ", "),
			s.NotBefore.Format(time.RFC3339), s.NotAfter.Format(time.RFC3339), s.Hash())
		return nil

	case "task":
		if *scopePath == "" || *prompt == "" {
			return fmt.Errorf("task needs -scope and -task")
		}
		s, err := scope.Load(*scopePath)
		if err != nil {
			return err
		}
		p := prefs()
		name := *modelName
		if name == "" {
			name = p.DefaultModel
		}
		if name == "" {
			return fmt.Errorf("choose a model with -model (see “aylmeri models”)")
		}
		client, err := connect()
		if err != nil {
			return err
		}
		models, err := client.Models(ctx)
		if err != nil {
			d := client.Diagnose(err)
			return fmt.Errorf("%s. %s %s", d.Title, d.Detail, d.Fix)
		}
		var found *ollama.Model
		for i := range models {
			if sameModel(models[i].Name, name) {
				found = &models[i]
			}
		}
		if found == nil {
			return fmt.Errorf("the server at %s does not have a model named %q", client.Endpoint(), name)
		}
		location := client.Location(*found)
		if location == task.LocationCloud && !p.AllowCloud {
			return fmt.Errorf("%s runs in the cloud, and cloud models are turned off in Settings", found.Name)
		}
		system, guidance, err := task.LoadText(paths.Instructions())
		if err != nil {
			return err
		}
		settings := task.Settings{Model: found.Name, Context: p.Task.Context, Temperature: p.Task.Temperature,
			Seed: p.Task.Seed, MaxTokens: p.Task.MaxTokens}
		in, err := task.NewInstructions(system, guidance, settings)
		if err != nil {
			return err
		}
		dir := *out
		if dir == "" {
			dir = record.NewDir(paths.Tasks(), s.Name)
		}
		cfg := task.Config{Scope: s, Instructions: in, OutDir: dir, Task: *prompt,
			Location: location, CloudConsent: *allowCloud,
			Model: task.NewOllamaModel(client, settings, task.ChooseMode(location, found.Capabilities))}
		if *approve {
			cfg.Approver = terminalApprover()
		}
		cfg.Observer = func(e record.Event) {
			tag, line := record.DescribeEvent(e)
			fmt.Printf("[%s] %s\n", tag, line)
		}
		fmt.Printf("model %s (%s) · scope %q · recording to %s\n", found.Name, location, s.Name, dir)
		rec, err := task.Run(ctx, cfg)
		if rec != nil {
			status, _ := rec.Status()
			fmt.Printf("\n%s\n", status)
		}
		return err

	case "history":
		list, err := record.List(paths.Tasks(), 0)
		if os.IsNotExist(err) || (err == nil && len(list) == 0) {
			fmt.Println("no tasks recorded yet")
			return nil
		}
		if err != nil {
			return err
		}
		for _, r := range list {
			if r.Err != "" {
				fmt.Printf("%s  UNREADABLE  %s\n    %s\n", r.Started.Local().Format("2006-01-02 15:04"), r.Err, r.Dir)
				continue
			}
			fmt.Printf("%s  %-20s %d/%d claims  %s · %s\n    %s\n", r.Started.Local().Format("2006-01-02 15:04"),
				r.Status, r.Supported, r.Claims, record.Clip(r.Model, 40), record.Clip(r.Task, 70), r.Dir)
		}
		return nil

	case "verify":
		rec, err := needDir()
		if err != nil {
			return err
		}
		if err := rec.Verify(); err != nil {
			return err
		}
		status, _ := rec.Status()
		fmt.Printf("verified: the chain is intact, every piece of evidence matches its hash, and %d claim(s) are supported (%s)\n",
			len(rec.Claims()), status)
		return nil

	case "timeline":
		rec, err := needDir()
		if err != nil {
			return err
		}
		fmt.Print(rec.Timeline())
		return nil

	case "report":
		rec, err := needDir()
		if err != nil {
			return err
		}
		if *out == "" {
			fmt.Print(rec.Markdown())
			return nil
		}
		return os.WriteFile(*out, []byte(rec.Markdown()), 0o600)

	case "replay":
		rec, err := needDir()
		if err != nil {
			return err
		}
		s, err := rec.RecordedScope()
		if err != nil {
			if *scopePath == "" {
				return fmt.Errorf("%w (pass it with -scope)", err)
			}
			if s, err = scope.Load(*scopePath); err != nil {
				return err
			}
		}
		script := task.RecordedScript(rec)
		if len(script) == 0 {
			return fmt.Errorf("that task recorded no model output to replay")
		}
		dir := *out
		if dir == "" {
			dir = record.NewDir(paths.Tasks(), "replay-"+s.Name)
		}
		model := &task.ReplayModel{Script: script}
		again, err := task.Run(ctx, task.Config{Scope: s, Instructions: task.DefaultInstructions("replay"),
			Model: model, OutDir: dir, Task: orDefault(rec.StartedField("task"), "replay")})
		if again != nil {
			fmt.Print(again.Timeline())
			fmt.Printf("\nrecorded to %s\n", dir)
		}
		return err

	case "models":
		client, err := connect()
		if err != nil {
			return err
		}
		models, err := client.Models(ctx)
		if err != nil {
			d := client.Diagnose(err)
			return fmt.Errorf("%s. %s %s", d.Title, d.Detail, d.Fix)
		}
		if len(models) == 0 {
			fmt.Printf("the server at %s has no models yet; download one with “ollama pull <name>”\n", client.Endpoint())
			return nil
		}
		for _, m := range models {
			size := "-"
			if m.Size > 0 && !m.Cloud() {
				size = fmt.Sprintf("%.1f GB", float64(m.Size)/1e9)
			}
			fmt.Printf("%-44s %-15s %9s  %s\n", m.Name, client.Location(m), size, strings.Join(m.Capabilities, ","))
		}
		return nil

	case "selftest":
		passed, total, lines, err := task.RunScopeChecks(task.ScopeCheckSuite())
		if err != nil {
			return err
		}
		fmt.Println(strings.Join(lines, "\n"))
		fmt.Printf("scope validation: %d of %d\n\n", passed, total)
		ok := passed == total
		results, err := task.RunScenarios(ctx, task.ScenarioSuite(), task.DefaultInstructions("selftest"), nil)
		if err != nil {
			return err
		}
		good := 0
		for _, r := range results {
			mark := "PASS"
			if r.Pass {
				good++
			} else {
				mark = "FAIL"
			}
			fmt.Printf("%s %s (%s)\n", mark, r.Name, r.Status)
			for _, p := range r.Problems {
				fmt.Printf("     %s\n", p)
			}
		}
		fmt.Printf("task loop: %d of %d\n", good, len(results))
		if !ok || good != len(results) {
			return fmt.Errorf("self-test failed")
		}
		return nil
	}
	fmt.Print(usage)
	return fmt.Errorf("unknown command %q", args[0])
}

func orDefault(v, d string) string {
	if v == "" {
		return d
	}
	return v
}

func sameModel(a, b string) bool {
	norm := func(s string) string {
		if !strings.Contains(s, ":") {
			return s + ":latest"
		}
		return s
	}
	return norm(a) == norm(b)
}

// terminalApprover asks on the terminal before each action the scope
// already allowed. Anything but an explicit yes stops the action.
func terminalApprover() task.Approver {
	in := bufio.NewReader(os.Stdin)
	return task.ApproverFunc(func(ctx context.Context, req task.ApprovalRequest) (task.Decision, error) {
		fmt.Printf("\nThe model wants to run: %s\n  tool call %d of %d · approval id %s\nRun it once? [y/N] ",
			action.Describe(req.Action), req.ToolCalls, req.MaxTools, req.ActionHash[:16])
		line, err := in.ReadString('\n')
		if err != nil {
			return task.Unavailable, err
		}
		if a := strings.ToLower(strings.TrimSpace(line)); a == "y" || a == "yes" {
			return task.AllowedOnce, nil
		}
		return task.Rejected, nil
	})
}
