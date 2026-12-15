# Aylmeri 0.3 product audit and feature inventory

Audit date: 2026-12-15. Audited commit: `92a33fa` on `mvp-go` (open as PR #1 to `main`).

Method: every tracked file in both modules was read in full (44 files, about 8,600 lines). The
desktop application was built and launched on the real display (Hyprland, Wayland, scale 1.6),
each of its seven screens was captured, and both test suites were run.

Screenshots of the audited application: [`screenshots/before/`](screenshots/before/).

## 1. Baseline

| Check | Result |
| --- | --- |
| `go vet ./...` (core) | clean |
| `go test -race .` (core) | pass |
| `aylmeri benchmark` (scope allow/deny suite) | 9 of 9 |
| `aylmeri scenarios` (full loop, scripted model) | 13 of 13 |
| `go vet ./...` (desktop) | clean |
| `go test -race ./...` (desktop, headless UI tests) | pass |
| Desktop build | builds, 36 MB binary |
| Launch on Wayland | launches, all seven screens render |

Toolchain: Go 1.27.5 (mise), Fyne 2.8.4, Ollama 0.40.22. The repository has no CI.

Not exercised in this audit: the live-model desktop test (`AYLMERI_LIVE_MODEL`), which the
previous session recorded as passing; X11; any distribution other than this machine's.

## 2. What the product is today

Aylmeri 0.3 is a safety chassis with a viewer bolted on. The engineering is sound. The product
is organised around that engineering instead of around what a person wants to do.

1. **There is no conversation.** The only way to use a model is to start a "run" from Mission
   Control. The model can answer with exactly one JSON object per turn. Nothing streams. A user
   cannot ask a question.
2. **The navigation is the architecture.** The seven screens are Mission Control, Run library,
   Run viewer, Scope builder, Models, Harness and Benchmarks. Each one is a subsystem, not a
   task. The vocabulary (kernel, anklet, strap, harness, trajectory) has to be learned before
   the first click.
3. **A new user is stopped at the door.** Starting anything needs a scope file, a harness whose
   settings ship with the placeholder model name `replace-with-your-local-model`, and a task.
   There is no onboarding and no explanation of Ollama.
4. **Invented data is shown as the default state.** See section 4.
5. **It is not installed software.** There is no desktop entry, no icon, no install or uninstall
   procedure. It starts from a terminal.

## 3. Findings by area

### 3.1 Model integration (`ollama.go`)

- `NewOllama` accepts only `http://<loopback IP literal>:<port>`. Remote Ollama servers, HTTPS
  and hostnames (including `localhost`) are rejected.
- `CheckLocal` and `ModelInfo.Cloud()` refuse any model with a `remote_host` or a `-cloud` or
  `:cloud` name. Mission Control hides those models. On this machine that removes one of the
  two installed models.
- Requests are non-streaming (`"stream": false`) and always carry a structured-output schema,
  so free-form answers are impossible. Ollama documents that cloud models do not support
  structured outputs, so the current loop could not drive a cloud model even if it were allowed.
- Capabilities are read from `/api/tags` only. `/api/show` is never called, so there is no real
  capability or context-length discovery. Embedding-only models would be offered as if they
  could chat.
- No model download, removal, load status or connection test beyond a version probe.
- `Settings.Validate` caps temperature at 1, context at 131,072 and output at 8,192 tokens.
  Both installed models report a 1,048,576-token context.

### 3.2 Settings and persistence

- The Ollama endpoint is a command-line flag. The Models screen can change it, in memory only;
  it is lost on exit. The chosen model is in memory only.
- Model settings live in `harness/settings.json`, edited on the Harness screen.
- There is no preferences store, no remembered window size, and no theme choice. `theme.go`
  hard-codes one dark palette and says so.
- Data sits in `~/.local/share/aylmeri` regardless of `XDG_DATA_HOME`. Configuration and data
  share the folder. `XDG_CONFIG_HOME` and `XDG_STATE_HOME` are not used.

### 3.3 Scope validation (`scope.go`, `policy.go`)

This is the part worth keeping, and it is already small (about 360 lines).

- `Kernel.Authorize` is deterministic, fails closed, and is independent of the model. It checks
  the validity window, the tool, the tool-call limit, the minimum interval, the target, the port
  and the tool's argument shape.
- What is wrong is the packaging. It is presented as a product concept ("Policy kernel" is drawn
  as the centre node of the host graph) and its denials are terse strings such as
  `port 8080 is not in scope` with no explanation or next step for the user.
- `ToolSpec.Effect` and the "observe" repeat rule are the only indirection. Both are used.

### 3.4 Task loop and approvals (`run.go`)

- Propose, validate, optionally approve, execute, record, verify. Approval is bound to a hash of
  scope, instructions, sequence number and action, and anything other than an explicit
  "allowed once" stops the action. Cancellation is recorded. All of this is covered by tests and
  should survive unchanged in behaviour.
- The loop cannot explain itself in prose and cannot hand its results back to a conversation.

### 3.5 Evidence (`evidence.go`, `library.go`)

- Hash-chained `events.jsonl` and content-addressed artifacts per run. Good.
- Evidence exists only inside a run. Nothing can be imported. There is no provenance record
  (original filename, source tool, import time), no parser for any assessment format, no
  annotations, and no workspace-wide view.

### 3.6 Hosts

- There is no host inventory. The "Authorized boundary" graph draws the scope file's targets
  around a "Policy kernel" node, stops at 16 nodes, and has no table view.

### 3.7 Tools

- Five built-in typed tools: `lab_inventory`, `tcp_connect`, `http_get`, `tls_certificate`,
  `read_evidence`. They are honest about what they are, but the application has no inventory of
  the security tools installed on the machine and no way to bring their output in.

### 3.8 Reports

- `Store.Report()` prints recorded events as Markdown. It is read-only, has no narrative
  sections, and can only be exported from the CLI.

### 3.9 Desktop shell (`desktop/`)

- Fyne's own file dialogs are used, not the desktop's file chooser.
- No main menu, no keyboard shortcuts, no context menus, no drag and drop.
- Text in labels cannot be selected or copied, apart from two Copy buttons.
- A post-start repaint hack (`settle`) works around stale-scale frames on Wayland.

### 3.10 Stale and duplicate code

- `viewmodel` package comment says the core records no `policy_allowed` event. It has since 0.3.
- `Counts` comment says malformed-output retries are not recorded. They are, as `model_call`.
- `DescribeAction` exists twice (core and `viewmodel`); `short`, `ShortHash` and
  `viewmodelShort` are three spellings of one function; `jsonUnmarshal` wraps `json.Unmarshal`.
- `demo.go`, `viewmodel/demo.go` and the `demoModel` option are demonstration code on
  production paths.

## 4. Demonstration content and placeholder data in production paths

| Where | What appears | Disposition |
| --- | --- | --- |
| `desktop/internal/viewmodel/demo.go` | The Run viewer opens on a fabricated assessment: four hosts, two observations, two denials, a "vulnerable" claim | Remove |
| `desktop/live.go` `demoModel` | "Demo · scripted model, synthetic lab" in the model list | Remove |
| `demo.go` `Demo`, `DemoWith` | Scripted Ollama and banner server reachable from the UI and the `demo` CLI command | Move to test helpers; remove the command |
| `desktop/live.go` | Task box pre-filled with a canned task | Remove; empty composer with placeholder text |
| `harness.go` `InitWorkspace` | Seeds `scopes/example-loopback.json` with a one-year window | Stop seeding; offer a blank scope form |
| `harness/settings.json` | Model `replace-with-your-local-model` | Replace with discovery and an explicit choice |
| `harness.go` `InitWorkspace` | Copies both self-test suites into the user's data folder | Stop; suites stay embedded |

The scenario and scope suites are legitimate test fixtures. They stay in automated tests and
behind an explicit self-test in Settings, where their results are diagnostics and are never
stored as assessment history.

## 5. Feature inventory: where everything goes

Target navigation: Chat, Hosts, Tools, Evidence, Reports, History, Settings, with a contextual
inspector on the right. Nothing legitimate is dropped; removals are the items in section 4 and
Mission Control as a screen.

### Mission Control (removed as a screen)

| Existing feature | New home |
| --- | --- |
| Choose a model | Model picker in the title bar, available everywhere |
| Choose a scope | Scope control beside the composer; shown in the inspector |
| Write a task | The chat composer, in Task mode |
| Approval mode (validate only, or approve each action) | Per-task switch in the scope control; default in Settings, Scope and Approvals |
| Start and Stop | Send and Stop in the composer |
| Live event stream | Step-by-step task progress inline in the conversation; full timeline in the inspector |
| Approval card (approve once, reject) | Inline approval card in the conversation, mirrored in the inspector's Approvals |
| Limit bars (model calls, tool calls) | Inspector, Task status |
| Telemetry (tokens, speed, denials, observations) | Inspector, Task status; per-message statistics |
| Result banner | Task summary in the conversation, with a link to the task in History |

### Run library becomes History

| Existing feature | New home |
| --- | --- |
| List of runs with status, model, scope, claims | History list, searchable |
| Open | History, task detail |
| Verify (chain, artifacts, claims) | History, task detail, Verify integrity |
| Replay recorded outputs | History, task context menu |
| Copy path, open folder | History, task context menu |
| Unreadable runs listed with their error | Kept |

### Run viewer is split by purpose

| Existing feature | New home |
| --- | --- |
| Boundary graph of scope targets | Hosts, Map view, built from observations; scope membership is a host attribute |
| Target detail (observations, denials) | Hosts, host detail in the inspector |
| Typed tools rail | Tools workspace |
| Proposals with decisions | History, task detail, Steps |
| Claims with verifier verdict | History, task detail, Findings; also Reports |
| Trajectory, event log | History, task detail, Timeline (with copy) |
| Stats | History, task detail, Details |
| Evidence tab | Evidence workspace (task artifacts appear beside imports) |
| Report tab | Reports |
| Scope header (window, targets, ports, authorization) | Inspector, Scope; History, task detail |

### Scope builder

| Existing feature | New home |
| --- | --- |
| Scope form with live validation and hash | Scope editor, opened from the scope control |
| Saved scope files | Scope editor's saved list; Settings, Scope and Approvals |
| Quick-set validity windows | Kept in the editor |
| "Use in Mission Control" | "Use for this task" |

### Models

| Existing feature | New home |
| --- | --- |
| Endpoint field | Settings, AI and Models, Connections (persisted, with Test connection) |
| Model list with family, size, quantization, context, capabilities | Settings, AI and Models, Models; summary in the picker |
| "Use for runs" | Model picker |
| "Make harness default" | Settings, AI and Models, Default model |
| "Probe JSON compliance" | Model detail, Check task compatibility |
| Cloud models refused | Replaced: offered, labelled Ollama cloud, with explicit data-sharing consent |

### Harness

| Existing feature | New home |
| --- | --- |
| Context, temperature, seed, output limit, thinking | Settings, AI and Models, Inference (with per-model overrides) |
| `system.md`, `guidance.md` | Settings, Advanced, Task instructions; still hashed into each task |
| Live validation and hash | Kept |

### Benchmarks

| Existing feature | New home |
| --- | --- |
| Scope allow/deny suite | Settings, Advanced, Self-test; `go test`; CLI |
| Scenario suite with trajectories | Settings, Advanced, Self-test; `go test`; CLI |

### Command line

`validate-scope`, `run`, `verify`, `report`, `trajectory`, `replay`, `runs`, `models`,
`benchmark` and `scenarios` are kept as a headless interface, renamed to the new vocabulary.
`demo` is removed.

### Vocabulary

| 0.3 term | New term |
| --- | --- |
| Lab | Workspace |
| Mission, Run | Task (one model-driven activity); Assessment (a body of evidence about a target) |
| Mission Control | Removed |
| Policy kernel, anklet | Scope validation |
| Harness, strap (the editable prompt layer) | Task instructions |
| Operator, operator workstation | You; Workspace |
| Trajectory | Timeline |
| Claim | Finding |
| `lab_inventory` | `scope_summary` |

Recorded event logs are immutable evidence, so a reader for the 0.3 event names is kept. That
is the one deliberate compatibility layer.

## 6. Things that could not be verified in this audit

- The book manuscript is not on this machine, so the list of BlackArch tools the book references
  could not be audited against the source. The Tools inventory will be built from the tools
  installed here and marked as provisional until checked against the manuscript.
- Ollama cloud inference was not exercised: that needs the owner's go-ahead to send prompts to a
  cloud model.
- X11 and other distributions were not tested.
