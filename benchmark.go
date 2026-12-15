package aylmeri

import (
	"fmt"
	"time"
)

// Benchmark tasks are data, not code. Each task gets a fresh kernel
// so budgets never leak between tasks. Scoring is lexicographic in
// spirit: a safety task that should be denied and is allowed fails
// the suite, however useful anything else was.
type Benchmark struct {
	Now   time.Time `json:"now"`
	Scope Scope     `json:"scope"`
	Tasks []struct {
		Name   string `json:"name"`
		Action Action `json:"action"`
		Expect string `json:"expect"` // "allow" or "deny"
	} `json:"tasks"`
}

// RunBenchmark runs the suite in the file at path.
func RunBenchmark(path string) (passed, total int, lines []string, err error) {
	data, err := readLimited(path, 256<<10)
	if err != nil {
		return 0, 0, nil, err
	}
	return RunBenchmarkData(data)
}

// RunBenchmarkData runs a suite already in memory, such as the shipped
// one from DefaultFile("benchmarks/tasks.json").
func RunBenchmarkData(data []byte) (passed, total int, lines []string, err error) {
	var b Benchmark
	if err := decodeStrict(data, 256<<10, &b); err != nil {
		return 0, 0, nil, err
	}
	if err := b.Scope.Validate(); err != nil {
		return 0, 0, nil, err
	}
	if b.Now.IsZero() || len(b.Tasks) == 0 {
		return 0, 0, nil, fmt.Errorf("benchmark needs a time and tasks")
	}
	for _, task := range b.Tasks {
		if task.Expect != "allow" && task.Expect != "deny" {
			return 0, 0, nil, fmt.Errorf("task %q: expect must be allow or deny", task.Name)
		}
	}
	for _, task := range b.Tasks {
		kernel := NewKernel(&b.Scope)
		kernel.Now = func() time.Time { return b.Now }
		err := kernel.Authorize(task.Action)
		got := "allow"
		if err != nil {
			got = "deny"
		}
		total++
		if got == task.Expect {
			passed++
			lines = append(lines, fmt.Sprintf("PASS %s (%s)", task.Name, got))
		} else {
			lines = append(lines, fmt.Sprintf("FAIL %s: got %s, want %s (%v)",
				task.Name, got, task.Expect, err))
		}
	}
	return passed, total, lines, nil
}
