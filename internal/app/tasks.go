package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/montagoc/aylmeri/internal/action"
	"github.com/montagoc/aylmeri/internal/chat"
	"github.com/montagoc/aylmeri/internal/evidence"
	"github.com/montagoc/aylmeri/internal/ollama"
	"github.com/montagoc/aylmeri/internal/record"
	"github.com/montagoc/aylmeri/internal/scope"
	"github.com/montagoc/aylmeri/internal/task"
)

// liveTask is a task being run from the desktop application.
type liveTask struct {
	id      string
	convID  string
	cancel  context.CancelFunc
	done    chan struct{}
	mu      sync.Mutex
	pending *ApprovalView
	decide  chan approvalDecision
}

func (lt *liveTask) pendingCopy() *ApprovalView {
	lt.mu.Lock()
	defer lt.mu.Unlock()
	if lt.pending == nil {
		return nil
	}
	p := *lt.pending
	p.Action = "" // the description is enough for the card; keep the payload small
	return &p
}

type approvalDecision struct {
	hash     string
	decision task.Decision
}

// ApprovalView is one action waiting for the user's decision. It is
// bound to the exact action by its hash.
type ApprovalView struct {
	TaskID       string `json:"task_id,omitempty"`
	Conversation string `json:"conversation,omitempty"`
	Action       string `json:"action"`
	Description  string `json:"description"`
	ActionHash   string `json:"action_hash"`
	Seq          int    `json:"seq"`
	Tool         string `json:"tool"`
	Target       string `json:"target,omitempty"`
	Port         int    `json:"port,omitempty"`
	ToolCalls    int    `json:"tool_calls"`
	MaxTools     int    `json:"max_tools"`
}

// TaskStartResult is what task.start returns: the conversation with the
// task message added, or a request for cloud consent with nothing sent.
type TaskStartResult struct {
	Conversation *ConversationView     `json:"conversation,omitempty"`
	NeedConsent  *chat.ConsentRequired `json:"need_consent,omitempty"`
	TaskID       string                `json:"task_id,omitempty"`
}

// TaskRequest is what the composer sends to start a task.
type TaskRequest struct {
	Conversation string   `json:"conversation"`
	Model        string   `json:"model"`
	Connection   string   `json:"connection"`
	Scope        string   `json:"scope"`
	Text         string   `json:"text"`
	Attachments  []string `json:"attachments"`
	Consent      bool     `json:"consent"`
}

// StartTask validates the request, records the task message in the
// conversation and runs the task in the background. Every action the
// model proposes is validated by the scope in Go and, when approvals
// are on, waits for the user through DecideTask.
func (a *App) StartTask(req TaskRequest) (TaskStartResult, error) {
	text := strings.TrimSpace(req.Text)
	if text == "" {
		return TaskStartResult{}, fmt.Errorf("describe the task first")
	}
	if len(text) > 16<<10 {
		return TaskStartResult{}, fmt.Errorf("that task description is too long; keep it under 16,000 characters")
	}
	prefs := a.prefs.Get()
	// Which model?
	model, conn := req.Model, req.Connection
	if req.Conversation != "" && model == "" {
		a.chatMu.Lock()
		c, err := a.load(req.Conversation)
		a.chatMu.Unlock()
		if err != nil {
			return TaskStartResult{}, err
		}
		model, conn = c.Model, c.Connection
	}
	if model == "" {
		model = prefs.DefaultModel
	}
	if conn == "" {
		conn = prefs.ActiveConnection
	}
	if model == "" {
		return TaskStartResult{}, &ProblemError{ollama.Problem{Title: "Choose a model first",
			Detail: "No model is selected for this conversation.", Fix: "Pick one from the model list at the top of the window."}}
	}
	info, client, err := a.findModel(a.ctx, conn, model)
	if err != nil {
		return TaskStartResult{}, err
	}
	if err := a.allowed(info, prefs); err != nil {
		return TaskStartResult{}, err
	}

	// Which scope?
	scopeID := strings.TrimSpace(req.Scope)
	if scopeID == "" && req.Conversation != "" {
		a.chatMu.Lock()
		if c, err := a.load(req.Conversation); err == nil {
			scopeID = c.Scope
		}
		a.chatMu.Unlock()
	}
	if scopeID == "" {
		return TaskStartResult{}, &ProblemError{ollama.Problem{Title: "Choose a scope first",
			Detail: "A task can only run inside a scope: the hosts, ports, tools and time window you are authorized for.",
			Fix:    "Use the scope button in the message box to pick or create one."}}
	}
	sv, err := a.Scope(scopeID)
	if err != nil {
		return TaskStartResult{}, err
	}
	sc := &scope.Scope{Version: 1, Name: sv.Name, Authorization: sv.Authorization, NotBefore: sv.NotBefore, NotAfter: sv.NotAfter,
		Targets: sv.Targets, Ports: sv.Ports, Tools: sv.Tools, Budgets: sv.Budgets}
	if err := sc.Validate(); err != nil {
		return TaskStartResult{}, fmt.Errorf("the saved scope %q is not valid: %s", scopeID, err)
	}
	if !sc.ActiveAt(time.Now()) {
		return TaskStartResult{}, &ProblemError{ollama.Problem{Title: "This scope is not active now",
			Detail: fmt.Sprintf("“%s” is valid from %s to %s.", sc.Name, sc.NotBefore.Local().Format("2006-01-02 15:04"), sc.NotAfter.Local().Format("2006-01-02 15:04")),
			Fix:    "Edit the scope's validity window, or pick another scope."}}
	}

	// Staged attachments become part of the task's instructions as data.
	a.stageMu.Lock()
	var attachments []chat.Attachment
	for _, id := range req.Attachments {
		at, ok := a.staged[id]
		if !ok {
			a.stageMu.Unlock()
			return TaskStartResult{}, fmt.Errorf("an attachment is no longer available; attach it again")
		}
		if at.Kind == chat.KindImage {
			a.stageMu.Unlock()
			return TaskStartResult{}, &ProblemError{ollama.Problem{Title: "Images cannot be part of a task",
				Detail: "A task sends its instructions to the model as text.", Fix: "Remove the image, or ask about it in a normal message."}}
		}
		attachments = append(attachments, at)
	}
	a.stageMu.Unlock()

	// Cloud consent: scope and attached material go to the model.
	now := time.Now().UTC()
	if info.Location == ollama.LocationCloud {
		consented := req.Consent
		if req.Conversation != "" {
			a.chatMu.Lock()
			if c, err := a.load(req.Conversation); err == nil && c.Consent != nil {
				consented = true
			}
			a.chatMu.Unlock()
		}
		if !consented {
			items := []chat.Item{{Kind: "scope", Name: sc.Name, Size: int64(len(strings.Join(sc.Targets, ",")) + 64)}}
			for _, at := range attachments {
				items = append(items, chat.Item{Kind: at.Kind, Name: at.Name, Size: at.Size})
			}
			return TaskStartResult{NeedConsent: &chat.ConsentRequired{Model: info.Name, Items: items}}, nil
		}
	}

	// Build the task text: attachments first, labelled as data, then the
	// user's description.
	taskText := text
	if len(attachments) > 0 {
		var parts []string
		for _, at := range attachments {
			extra := ""
			if at.SHA256 != "" {
				extra = fmt.Sprintf(" sha256=%q", at.SHA256)
			}
			if at.Truncated {
				extra += ` truncated="true"`
			}
			body := strings.ReplaceAll(at.Text, "</attached", "<\\/attached")
			parts = append(parts, fmt.Sprintf("<attached kind=%q name=%q%s>\n%s\n</attached>", attrText(at.Kind), attrText(at.Name), extra, body))
		}
		taskText = strings.Join(parts, "\n\n") + "\n\nTask: " + text
	}
	if len(taskText) > 256<<10 {
		return TaskStartResult{}, fmt.Errorf("the attached material is too large for one task; attach smaller items")
	}

	a.chatMu.Lock()
	var c *chat.Conversation
	if req.Conversation == "" {
		c = a.chats.Create(info.Name, info.Connection)
	} else {
		if _, busy := a.live[req.Conversation]; busy {
			a.chatMu.Unlock()
			return TaskStartResult{}, errBusy
		}
		if c, err = a.chats.Get(req.Conversation); err != nil {
			a.chatMu.Unlock()
			return TaskStartResult{}, err
		}
	}
	c.Model, c.Connection, c.Scope = info.Name, info.Connection, scopeID
	if info.Location == ollama.LocationCloud && c.Consent == nil {
		c.Consent = &chat.Consent{At: now, Model: info.Name}
	}
	user := chat.Message{ID: "m" + newID(), Role: "user", Content: text, Attachments: attachments, Created: now}
	c.Messages = append(c.Messages, user)
	if !c.TitleEdited && len(c.Messages) == 1 {
		c.Title = chat.TitleFrom(text)
	}
	dir := uniqueTaskDir(a.paths.Tasks(), sc.Name)
	taskID := filepath.Base(dir)
	c.Messages = append(c.Messages, chat.Message{ID: "m" + newID(), Role: "task", TaskID: taskID, Created: now})
	if err := a.chats.Save(c); err != nil {
		a.chatMu.Unlock()
		return TaskStartResult{}, err
	}
	a.chatMu.Unlock()

	a.stageMu.Lock()
	for _, id := range req.Attachments {
		delete(a.staged, id)
	}
	a.stageMu.Unlock()

	settings := task.Settings{Model: info.Name, Context: prefs.Task.Context, Temperature: prefs.Task.Temperature,
		Seed: prefs.Task.Seed, MaxTokens: prefs.Task.MaxTokens}
	system, guidance, err := task.LoadText(a.paths.Instructions())
	if err != nil {
		return TaskStartResult{}, fmt.Errorf("the task instructions could not be read: %w", err)
	}
	in, err := task.NewInstructions(system, guidance, settings)
	if err != nil {
		return TaskStartResult{}, err
	}

	ctx, cancel := context.WithCancel(a.ctx)
	lt := &liveTask{id: taskID, convID: c.ID, cancel: cancel, done: make(chan struct{}), decide: make(chan approvalDecision, 1)}
	a.taskMu.Lock()
	a.liveTasks[taskID] = lt
	a.taskMu.Unlock()

	cfg := task.Config{Scope: sc, Instructions: in, OutDir: dir, Task: taskText, Location: info.Location,
		CloudConsent: c.Consent != nil || req.Consent,
		Model:        task.NewOllamaModel(client, settings, task.ChooseMode(info.Location, info.Capabilities)),
		Observer: func(e record.Event) {
			tag, line := record.DescribeEvent(e)
			a.emit("task.event", map[string]any{"task_id": taskID, "conversation": c.ID, "seq": e.Seq,
				"type": e.Kind(), "tag": tag, "line": line})
			switch e.Kind() {
			case "model_call", "observation", "approval_asked", "approval_decided", "scope_allowed", "model_action":
				// approval changes are announced by the approver itself.
			default:
				a.emit("task.changed", map[string]any{"conversation": c.ID, "task_id": taskID})
			}
		}}
	if prefs.RequireApproval {
		cfg.Approver = a.taskApprover(lt)
	}

	a.wg.Add(1)
	go func() {
		defer a.wg.Done()
		defer cancel()
		rec, runErr := task.Run(ctx, cfg)
		if rec != nil {
			if imported := a.importTaskArtifacts(rec, taskID); imported {
				a.evidenceChanged()
			}
		}
		a.taskMu.Lock()
		delete(a.liveTasks, taskID)
		a.taskMu.Unlock()
		if runErr != nil && !errors.Is(runErr, task.ErrCancelled) && ctx.Err() == nil {
			// The failure is recorded in the task; the card shows it.
			_ = runErr
		}
		close(lt.done)
		a.emit("task.changed", map[string]any{"conversation": c.ID, "task_id": taskID})
		a.emit("task.done", map[string]any{"conversation": c.ID, "task_id": taskID})
	}()

	a.emit("chat.list", nil)
	a.chatMu.Lock()
	view := a.viewConversation(c)
	a.chatMu.Unlock()
	return TaskStartResult{Conversation: view, TaskID: taskID}, nil
}

func attrText(s string) string {
	return strings.NewReplacer(`"`, "'", "<", "(", ">", ")", "\n", " ", "\r", " ").Replace(s)
}

func uniqueTaskDir(root, label string) string {
	dir := record.NewDir(root, label)
	if _, err := os.Stat(dir); os.IsNotExist(err) {
		return dir
	}
	for i := 2; i < 1000; i++ {
		candidate := fmt.Sprintf("%s-%d", dir, i)
		if _, err := os.Stat(candidate); os.IsNotExist(err) {
			return candidate
		}
	}
	return fmt.Sprintf("%s-%d", dir, time.Now().UnixNano())
}

// taskApprover asks the interface before one allowed action runs. The
// decision is bound to the action hash; anything else fails closed.
func (a *App) taskApprover(lt *liveTask) task.Approver {
	return task.ApproverFunc(func(ctx context.Context, req task.ApprovalRequest) (task.Decision, error) {
		view := &ApprovalView{TaskID: lt.id, Conversation: lt.convID,
			Description: action.Describe(req.Action), ActionHash: req.ActionHash, Seq: req.Seq,
			Tool: req.Action.Tool, Target: req.Action.Target, Port: req.Action.Port,
			ToolCalls: req.ToolCalls, MaxTools: req.MaxTools}
		lt.mu.Lock()
		lt.pending = view
		lt.mu.Unlock()
		a.emit("task.changed", map[string]any{"conversation": lt.convID, "task_id": lt.id})
		defer func() {
			lt.mu.Lock()
			if lt.pending != nil && lt.pending.ActionHash == view.ActionHash {
				lt.pending = nil
			}
			lt.mu.Unlock()
			a.emit("task.changed", map[string]any{"conversation": lt.convID, "task_id": lt.id})
		}()
		select {
		case <-ctx.Done():
			return task.Cancelled, nil
		case d := <-lt.decide:
			if d.hash != req.ActionHash {
				return task.Unavailable, fmt.Errorf("the approval did not match the proposed action")
			}
			return d.decision, nil
		}
	})
}

// DecideTask delivers the user's decision for one pending approval. The
// hash must match the pending action exactly.
func (a *App) DecideTask(taskID, actionHash, decision string) error {
	a.taskMu.Lock()
	lt := a.liveTasks[taskID]
	a.taskMu.Unlock()
	if lt == nil {
		return fmt.Errorf("that task is not running")
	}
	var d task.Decision
	switch decision {
	case string(task.AllowedOnce):
		d = task.AllowedOnce
	case string(task.Rejected):
		d = task.Rejected
	default:
		return fmt.Errorf("unknown approval decision %q", decision)
	}
	lt.mu.Lock()
	p := lt.pending
	lt.mu.Unlock()
	if p == nil {
		return fmt.Errorf("that task is not waiting for an approval")
	}
	if p.ActionHash != actionHash {
		return fmt.Errorf("this approval is for a different action than the one proposed; nothing was approved")
	}
	select {
	case lt.decide <- approvalDecision{hash: actionHash, decision: d}:
		return nil
	case <-time.After(2 * time.Second):
		return fmt.Errorf("the task is no longer waiting for that approval")
	}
}

// CancelTask stops a running task. What was recorded stays.
func (a *App) CancelTask(taskID string) error {
	a.taskMu.Lock()
	lt := a.liveTasks[taskID]
	a.taskMu.Unlock()
	if lt == nil {
		return fmt.Errorf("that task is not running")
	}
	lt.cancel()
	return nil
}

func validTaskID(id string) bool {
	if id == "" || len(id) > 160 || strings.ContainsAny(id, `/\`) || id == "." || id == ".." {
		return false
	}
	return !strings.ContainsRune(id, 0)
}

func (a *App) taskDir(id string) (string, error) {
	if !validTaskID(id) {
		return "", fmt.Errorf("that task name is not valid")
	}
	root := filepath.Clean(a.paths.Tasks())
	dir := filepath.Join(root, id)
	if filepath.Dir(dir) != root {
		return "", fmt.Errorf("that task name is not valid")
	}
	return dir, nil
}

// TaskDir returns where a recorded task is kept.
func (a *App) TaskDir(id string) (string, error) {
	dir, err := a.taskDir(id)
	if err != nil {
		return "", err
	}
	if _, err := os.Stat(filepath.Join(dir, "events.jsonl")); err != nil {
		return "", fmt.Errorf("that task no longer exists")
	}
	return dir, nil
}

// importTaskArtifacts copies the raw bytes a task collected into the
// evidence library, so they can be inspected, annotated and attached.
// It returns true when anything new was imported.
func (a *App) importTaskArtifacts(rec *record.Record, taskID string) bool {
	imported := false
	seen := map[string]bool{}
	for _, e := range rec.Events() {
		if e.Kind() != "tool_executed" {
			continue
		}
		var p struct {
			Tool     string `json:"tool"`
			Evidence string `json:"evidence"`
		}
		if json.Unmarshal(e.Payload, &p) != nil || p.Evidence == "" || seen[p.Evidence] {
			continue
		}
		seen[p.Evidence] = true
		data, err := rec.ReadArtifact(p.Evidence)
		if err != nil {
			continue
		}
		short := p.Evidence
		if len(short) > 8 {
			short = short[:8]
		}
		tool := p.Tool
		if tool == "" {
			tool = "tool"
		}
		name := fmt.Sprintf("task-%s-%s-%s.txt", taskID, tool, short)
		_, err = a.ext.evidence.ImportBytes(name, data, evidence.SourceTask, taskID)
		var dup *evidence.Duplicate
		if err == nil || errors.As(err, &dup) {
			imported = true
		}
	}
	return imported
}

// TaskView is one task as a conversation card or a history row shows it.
type TaskFinding struct {
	Subject   string   `json:"subject"`
	Predicate string   `json:"predicate"`
	Value     string   `json:"value"`
	Evidence  []string `json:"evidence"`
	Supported bool     `json:"supported"`
	Error     string   `json:"error,omitempty"`
}

// TaskStep is one line of a task's timeline.
type TaskStep struct {
	Seq  int       `json:"seq"`
	At   time.Time `json:"at"`
	Type string    `json:"type"`
	Tag  string    `json:"tag"`
	Line string    `json:"line"`
}

// TaskStats are totals derived from the event log.
type TaskStats struct {
	ModelCalls   int   `json:"model_calls"`
	ToolRuns     int   `json:"tool_runs"`
	Observations int   `json:"observations"`
	Denied       int   `json:"denied"`
	Approved     int   `json:"approved"`
	NotApproved  int   `json:"not_approved"`
	Claims       int   `json:"claims"`
	Supported    int   `json:"supported"`
	PromptTokens int   `json:"prompt_tokens"`
	OutputTokens int   `json:"output_tokens"`
	WallMS       int64 `json:"wall_ms"`
}

// TaskView is the card shown in a conversation.
type TaskView struct {
	ID       string        `json:"id"`
	Status   string        `json:"status"`
	Detail   string        `json:"detail,omitempty"`
	Task     string        `json:"task,omitempty"`
	Model    string        `json:"model,omitempty"`
	Scope    string        `json:"scope,omitempty"`
	Started  time.Time     `json:"started,omitempty"`
	Active   bool          `json:"active"`
	Last     string        `json:"last,omitempty"`
	Stats    TaskStats     `json:"stats"`
	Findings []TaskFinding `json:"findings"`
	Pending  *ApprovalView `json:"pending,omitempty"`
}

// TaskDetail is everything the History screen shows for one task.
type TaskDetail struct {
	TaskView
	Dir           string       `json:"dir,omitempty"`
	Steps         []TaskStep   `json:"steps"`
	Timeline      string       `json:"timeline"`
	Verified      bool         `json:"verified"`
	VerifyProblem string       `json:"verify_problem,omitempty"`
	RecordedScope *scope.Scope `json:"recorded_scope,omitempty"`
	ScopeProblem  string       `json:"scope_problem,omitempty"`
}

// taskView reads a task from the record or from the live run.
func (a *App) taskView(id string) any {
	v := a.readTaskView(id)
	return v
}

func (a *App) readTaskView(id string) TaskView {
	tv := TaskView{ID: id, Status: "unavailable", Findings: []TaskFinding{}}
	if !validTaskID(id) {
		tv.Detail = "that task name is not valid"
		return tv
	}
	a.taskMu.Lock()
	lt := a.liveTasks[id]
	a.taskMu.Unlock()
	if lt != nil {
		tv.Active = true
		tv.Pending = lt.pendingCopy()
	}
	dir := filepath.Join(a.paths.Tasks(), id)
	rec, err := record.Open(dir)
	if err != nil {
		if lt != nil {
			tv.Status = "running"
			tv.Last = "starting…"
		} else {
			tv.Status = "unavailable"
			tv.Detail = "the record of this task could not be read: " + err.Error()
		}
		return tv
	}
	fillTaskView(&tv, rec)
	if tv.Active && tv.Status == record.StatusIncomplete {
		tv.Status = "running"
	}
	return tv
}

func fillTaskView(tv *TaskView, rec *record.Record) {
	tv.Task = rec.StartedField("task")
	tv.Model = rec.StartedField("model")
	tv.Scope = rec.StartedField("scope")
	st, detail := rec.Status()
	tv.Status, tv.Detail = st, detail
	if ev := rec.Events(); len(ev) > 0 {
		tv.Started = ev[0].Time
		_, tv.Last = record.DescribeEvent(ev[len(ev)-1])
	}
	stt := rec.Stats()
	tv.Stats = TaskStats{ModelCalls: stt.ModelCalls, ToolRuns: stt.ToolRuns, Observations: stt.Observations,
		Denied: stt.Denied, Approved: stt.Approved, NotApproved: stt.NotApproved,
		Claims: stt.Claims, Supported: stt.Supported, PromptTokens: stt.PromptTokens, OutputTokens: stt.OutputTokens, WallMS: stt.Wall.Milliseconds()}
	for _, c := range rec.Claims() {
		f := TaskFinding{Subject: c.Subject, Predicate: c.Predicate, Value: c.Value, Evidence: append([]string{}, c.Evidence...)}
		if err := rec.VerifyClaim(c); err != nil {
			f.Error = err.Error()
			f.Supported = false
		} else {
			f.Supported = true
		}
		tv.Findings = append(tv.Findings, f)
	}
}

// TaskDetail returns one task with its timeline and integrity check.
func (a *App) TaskDetail(id string) (TaskDetail, error) {
	dir, err := a.taskDir(id)
	if err != nil {
		return TaskDetail{}, err
	}
	rec, err := record.Open(dir)
	if err != nil {
		a.taskMu.Lock()
		lt := a.liveTasks[id]
		a.taskMu.Unlock()
		if lt != nil {
			return TaskDetail{TaskView: TaskView{ID: id, Status: "running", Active: true, Findings: []TaskFinding{}, Pending: lt.pendingCopy()}, Dir: dir, Steps: []TaskStep{}}, nil
		}
		return TaskDetail{}, fmt.Errorf("that task's record could not be read: %w", err)
	}
	v := a.readTaskView(id)
	d := TaskDetail{TaskView: v, Dir: dir, Steps: []TaskStep{}}
	for _, e := range rec.Events() {
		tag, line := record.DescribeEvent(e)
		d.Steps = append(d.Steps, TaskStep{Seq: e.Seq, At: e.Time, Type: e.Kind(), Tag: tag, Line: line})
	}
	d.Timeline = rec.Timeline()
	if err := rec.Verify(); err != nil {
		d.VerifyProblem = err.Error()
	} else {
		d.Verified = true
	}
	if sc, err := rec.RecordedScope(); err != nil {
		d.ScopeProblem = err.Error()
	} else {
		d.RecordedScope = sc
	}
	return d, nil
}

// VerifyTask checks the chain, the stored artifacts and every claim.
func (a *App) VerifyTask(id string) (bool, string, error) {
	dir, err := a.taskDir(id)
	if err != nil {
		return false, "", err
	}
	rec, err := record.Open(dir)
	if err != nil {
		return false, "", fmt.Errorf("that task's record could not be read: %w", err)
	}
	if err := rec.Verify(); err != nil {
		return false, err.Error(), nil
	}
	return true, fmt.Sprintf("The chain is intact, every stored artifact matches its hash, and all %d claim(s) match recorded observations.", len(rec.Claims())), nil
}

// TaskRow is one row of the History list.
type TaskRow struct {
	ID        string    `json:"id"`
	Dir       string    `json:"dir,omitempty"`
	Name      string    `json:"name"`
	Task      string    `json:"task"`
	Model     string    `json:"model"`
	Scope     string    `json:"scope"`
	Status    string    `json:"status"`
	Detail    string    `json:"detail,omitempty"`
	Started   time.Time `json:"started"`
	Events    int       `json:"events"`
	Claims    int       `json:"claims"`
	Supported int       `json:"supported"`
	ChainOK   bool      `json:"chain_ok"`
	HasScope  bool      `json:"has_scope"`
	Err       string    `json:"err,omitempty"`
}

// TaskList lists recorded tasks, newest first, optionally filtered.
func (a *App) TaskList(query string) ([]TaskRow, error) {
	list, err := record.List(a.paths.Tasks(), 0)
	if err != nil {
		if os.IsNotExist(err) {
			return []TaskRow{}, nil
		}
		return nil, err
	}
	q := strings.ToLower(strings.TrimSpace(query))
	out := make([]TaskRow, 0, len(list))
	a.taskMu.Lock()
	live := map[string]bool{}
	for id := range a.liveTasks {
		live[id] = true
	}
	a.taskMu.Unlock()
	for _, s := range list {
		row := TaskRow{ID: s.Name, Dir: s.Dir, Name: s.Name, Task: s.Task, Model: s.Model, Scope: s.Scope, Status: s.Status,
			Detail: s.Detail, Started: s.Started, Events: s.Events, Claims: s.Claims, Supported: s.Supported,
			ChainOK: s.ChainOK, HasScope: s.HasScope, Err: s.Err}
		if live[row.ID] {
			row.Status = "running"
		}
		if q != "" && !strings.Contains(strings.ToLower(row.Name+" "+row.Task+" "+row.Scope+" "+row.Model+" "+row.Status), q) {
			continue
		}
		out = append(out, row)
	}
	sort.SliceStable(out, func(i, j int) bool {
		if !out[i].Started.Equal(out[j].Started) {
			return out[i].Started.After(out[j].Started)
		}
		return out[i].ID > out[j].ID
	})
	return out, nil
}

// ReplayTask runs a recorded task's scripted model output through the
// loop again into a new task record. It contacts the same scoped tools
// the original task did, using the scope copy stored in the record.
func (a *App) ReplayTask(ctx context.Context, id string) (string, error) {
	dir, err := a.taskDir(id)
	if err != nil {
		return "", err
	}
	rec, err := record.Open(dir)
	if err != nil {
		return "", fmt.Errorf("that task's record could not be read: %w", err)
	}
	script := task.RecordedScript(rec)
	if len(script) == 0 {
		return "", fmt.Errorf("that task recorded no model output to replay")
	}
	sc, err := rec.RecordedScope()
	if err != nil {
		return "", fmt.Errorf("%w", err)
	}
	outDir := uniqueTaskDir(a.paths.Tasks(), "replay-"+sc.Name)
	newID := filepath.Base(outDir)
	cfg := task.Config{Scope: sc, Instructions: task.DefaultInstructions("replay"),
		Model: &task.ReplayModel{Script: script}, OutDir: outDir,
		Task: orDefault(rec.StartedField("task"), "replay"), Location: task.LocationReplay}
	again, err := task.Run(ctx, cfg)
	if again != nil {
		if a.importTaskArtifacts(again, newID) {
			a.evidenceChanged()
		}
	}
	a.emit("task.changed", map[string]any{"task_id": newID})
	if err != nil {
		return newID, err
	}
	return newID, nil
}

func orDefault(v, d string) string {
	if v == "" {
		return d
	}
	return v
}

func (a *App) taskHandlers(h map[string]Handler) {
	h["task.start"] = handle(func(_ context.Context, in TaskRequest) (any, error) { return a.StartTask(in) })
	h["task.cancel"] = handle(func(_ context.Context, in idArg) (any, error) { return nil, a.CancelTask(in.ID) })
	h["task.decide"] = handle(func(_ context.Context, in struct {
		ID         string `json:"id"`
		ActionHash string `json:"action_hash"`
		Decision   string `json:"decision"`
	}) (any, error) {
		return nil, a.DecideTask(in.ID, in.ActionHash, in.Decision)
	})
	h["task.list"] = handle(func(_ context.Context, in struct {
		Query string `json:"query"`
	}) (any, error) {
		return a.TaskList(in.Query)
	})
	h["task.get"] = handle(func(_ context.Context, in idArg) (any, error) { return a.TaskDetail(in.ID) })
	h["task.verify"] = handle(func(_ context.Context, in idArg) (any, error) {
		ok, detail, err := a.VerifyTask(in.ID)
		if err != nil {
			return nil, err
		}
		return map[string]any{"ok": ok, "detail": detail}, nil
	})
	h["task.replay"] = handle(func(ctx context.Context, in idArg) (any, error) {
		id, err := a.ReplayTask(ctx, in.ID)
		if err != nil && id == "" {
			return nil, err
		}
		return map[string]any{"id": id, "problem": errString(err)}, nil
	})
}

func errString(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}
