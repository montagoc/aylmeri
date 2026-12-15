package app

import (
	"context"

	"github.com/montagoc/aylmeri/internal/task"
)

// SelfTestResult is the outcome of the built-in checks. It is a
// diagnostic: nothing in it is written to Evidence or History.
type SelfTestResult struct {
	ScopePassed int                `json:"scope_passed"`
	ScopeTotal  int                `json:"scope_total"`
	ScopeLines  []string           `json:"scope_lines"`
	Scenarios   []SelfTestScenario `json:"scenarios"`
	Problem     string             `json:"problem,omitempty"`
}

// SelfTestScenario is one scripted task-loop check.
type SelfTestScenario struct {
	Name     string   `json:"name"`
	Pass     bool     `json:"pass"`
	Status   string   `json:"status"`
	Problems []string `json:"problems,omitempty"`
}

// SelfTest runs the embedded scope-validation and task-loop checks in
// temporary folders. It contacts no network and changes nothing.
func (a *App) SelfTest(ctx context.Context) SelfTestResult {
	var out SelfTestResult
	passed, total, lines, err := task.RunScopeChecks(task.ScopeCheckSuite())
	if err != nil {
		out.Problem = err.Error()
		return out
	}
	out.ScopePassed, out.ScopeTotal, out.ScopeLines = passed, total, lines
	results, err := task.RunScenarios(ctx, task.ScenarioSuite(), task.DefaultInstructions("selftest"), nil)
	if err != nil {
		out.Problem = err.Error()
		return out
	}
	for _, r := range results {
		out.Scenarios = append(out.Scenarios, SelfTestScenario{Name: r.Name, Pass: r.Pass, Status: r.Status, Problems: r.Problems})
	}
	return out
}

func (a *App) selftestHandlers(h map[string]Handler) {
	h["app.selftest"] = handle(func(ctx context.Context, _ struct{}) (any, error) { return a.SelfTest(ctx), nil })
}
