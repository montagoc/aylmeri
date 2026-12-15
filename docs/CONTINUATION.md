# Aylmeri redesign: checklist and continuation

The single place that says where the redesign stands. Update it in the same change as the work
it describes. A new session should be able to resume from this file alone.

Last updated: 2026-12-15, late evening. Phases 1 to 6 complete; Phase 7 validation done in
the real window, with the untestable items listed below. Ready to commit, push and open the
pull request to `main`.

## Where things stand

- **Phase 1 (discovery)** complete: `docs/product-audit.md`, `docs/design-research.md`,
  before-screenshots, baseline.
- **Phases 2 to 6 complete** on branch `redesign` (cut from `mvp-go` at `92a33fa`):
  core split, desktop application on embedded WebKitGTK, chat, settings, onboarding,
  evidence, hosts, tools, scopes and approvals, tasks from the composer, History, Reports,
  comparison, self-test, docs and cleanup.
- **What exists and was exercised in the real window on this machine this session:**
  - Evidence import (Nmap XML ×2, Nuclei JSONL), host inventory from it, Tools catalogue.
  - Scope picker and scope editor; an invalid scope refused with Go's message, a valid
    scope saved and listed in Settings → Scope and Approvals.
  - Task mode in the composer with the real local model (`AdySec/qwen4-cyber:latest`):
    proposed `scope_summary`, showed the approval card bound to the action hash, waited
    for **Allow once**, ran the tool, stored the artifact, verified all 3 findings, and
    showed the completed task card and the task in History.
  - History detail (integrity check, details, findings, timeline), Verify integrity,
    Replay (created a new complete record and opened it), Open folder handler compiled
    and wired.
  - Reports: drafted from the recorded task, edited (added an unverified finding), saved,
    previewed the Markdown export; list shows unverified count. Markdown/HTML/PDF export
    contents verified by Go tests; the native Save dialog step itself was not clicked
    through by automation.
  - Compare assessments: two Nmap imports compared; counts and lists for new hosts,
    no-longer-reported hosts, new/closed ports, changed services and findings; text
    comparison covered by Go tests.
  - Settings: Scope and Approvals, self-test from Advanced (scope validation 9 of 9, task
    loop 13 of 13), theme switching and persistence across restart, settings file save
    handler wired.
  - Both themes captured for every workspace in `docs/screenshots/after/`; onboarding
    captured on a fresh profile from the installed binary launched through the desktop
    entry (`gtk-launch io.github.montagoc.aylmeri`, class `io.github.montagoc.aylmeri`).
  - Installed copy updated with `./install.sh` to the final build (0.4.0); desktop entry
    validated with `desktop-file-validate`.
- **Checks run at the end:** `gofmt -l .` clean; `go vet ./...`; `go test -race -count=1
  ./...` all pass (new tests: report, scopes/tasks/approvals/reports workflow, out-of-scope
  loopback listener receives no connection, comparison handler, self-test); desktop
  `go vet -tags desktop,production,webkit2_41 .`; `aylmeri selftest` 9/9 and 13/13.

## Decisions (owner, 2026-12-15)

| # | Decision | Outcome |
| --- | --- | --- |
| 1 | Interface layer | **Embedded web view** (WebKitGTK), under the containment rules in `design-research.md` section 8. This replaces the 0.3 principle "no browser, no web server, no WebView" |
| 2 | Ollama cloud models | **Allowed**, labelled on every message, with per-conversation consent before any evidence or scope data is sent, a global off switch, and no automatic fallback. This replaces the 0.3 decision to refuse cloud models outright |
| 3 | Authority for this redesign | **Granted on `redesign` only**: edit source, download Go modules (Wails v2, chroma, goldmark, a Secret Service keyring binding; anything else is named first), commit, push, open a pull request to `main`. Never merge |

## Inputs still missing / not testable here

- **The book manuscript** is not on this machine. The Tools inventory is built from tools
  installed here and marked provisional until checked against the manuscript.
- **Cloud inference** has not been exercised: needs the owner's go-ahead to send a test
  prompt to a cloud model. The cloud consent gate was verified (nothing sent, items listed;
  task path covered by Go test).
- **X11** has not been tested. This machine is Wayland; XWayland is the only X11 route here.
- **Ollama management actions in the window** (model download, removal, unload, a remote
  server, a token in the real keyring) were not re-exercised this session; the handlers and
  Go tests exist, and the previous session exercised the connection UI.
- **Native Save dialog** for report/conversation/settings export was not clicked through
  by automation; exports and `saveAs` code are tested at the Go layer and bridge builds.
- **Onboarding in the real profile** was left unfinished on purpose; a fresh-profile
  onboarding screen was launched and captured from the installed binary.
- **Task cancellation via the window button**, keyboard navigation across every screen and
  backend failure recovery in the window were not exhaustively driven this session;
  cancellation and failure paths are covered by existing Go tests and the previous
  session's window checks.

## Documents

| Document | State |
| --- | --- |
| `docs/product-audit.md` | Done. Audit, demo-content list, feature inventory, vocabulary |
| `docs/design-research.md` | Done. Patterns adopted and rejected, Ollama facts, framework evidence, desktop requirements |
| `docs/DESIGN.md` | Done. Tokens, typography, layout, components, themes, accessibility |
| `docs/CONTINUATION.md` | This file |
| `docs/screenshots/before/` | Done. All seven 0.3 screens |
| `docs/screenshots/after/` | Done. Onboarding plus eight workspaces in dark and light themes, inspected |
| `docs/spike/` | Done. WebKitGTK render test and screenshot |
| `README.md`, `SECURITY.md` | Rewritten for 0.4 |

## Checklist

### Phase 1: discovery
- [x] Read every tracked file in both modules
- [x] Build, test and launch the 0.3 application; capture every screen
- [x] Feature inventory with a new home for every feature
- [x] Research: Armitage, LM Studio, Jan, Ollama, VS Code, JetBrains, Wireshark
- [x] Ollama API facts verified against the docs and the local server
- [x] Framework evaluation with a rendering test on this machine
- [x] Checklist and continuation document

### Phase 2: product architecture
- [x] Owner decisions 1 to 3
- [x] Branch `redesign` from `mvp-go`
- [x] Split the core into packages
- [x] Rename to the new vocabulary in code, events (with a reader for 0.3 event names) and CLI
- [x] `docs/DESIGN.md`

### Phase 3: desktop foundation
- [x] Interface bridge builds and runs here with no extra toolchain
- [x] Application shell: navigation, central workspace, inspector, status bar, menu, shortcuts
- [x] Preferences store in the XDG config directory; window and panel state in the state directory
- [x] Settings: General, AI and Models, Appearance, Tools, Scope and Approvals, Privacy and
      Storage, Advanced, About
- [x] Onboarding: detect Ollama, explain it, connect, discover models, local and cloud, choose
- [x] Desktop entry, icon, install, update and uninstall script; launcher opened through the
      desktop entry with `gtk-launch`; `desktop-file-validate` passes
- [x] Migration of the existing 0.3 workspace, nothing deleted

### Phase 4: conversational AI
- [x] Ollama client: connections (local, remote, cloud), discovery, capabilities, streaming,
      mid-stream errors, pull, delete, loaded status, per-model settings
- [x] Conversations: create, persist, rename, search, delete, export
- [x] Composer: send, stop, regenerate, copy, model switch, file attachments,
      evidence and host-record attachments
- [x] Markdown and highlighted code rendered from a whitelisted tree built in Go
- [x] Location badge on every model and message; cloud consent gate; no automatic fallback
- [x] Context-window use shown; failures shown in place with recovery

### Phase 5: security workspaces
- [x] Scope editor and scope control; plain-language denial explanations (scope.Explain,
      shown in the timeline/activity line)
- [x] Tasks from the composer: proposal, validation, approval card, execution, evidence,
      findings; structured output for local models, tool calling for cloud models
- [x] Evidence: import with provenance and hash, originals preserved, parsers, parse errors,
      annotations, attach to chat, task artifacts imported into the library
- [x] Hosts: table, detail, grouping and traceroute views from observed data only
- [x] Tools: inventory of installed tools with honest integration status
- [x] Reports: editor, evidence references, unverified marking, export Markdown, HTML, PDF,
      comparison of two assessments
- [x] History: tasks with steps, findings, timeline, verify, replay, open folder

### Phase 6: cleanup
- [x] Mission Control and the old seven Fyne screens are absent from this branch (removed in
      the core split); no replacement dashboard
- [x] Remove demonstration content from production paths (no demo data, no seeded scopes)
- [x] Remove kernel/anklet/strap/harness/lab vocabulary from the interface and docs
      (only the deliberate 0.3 scope/event-name readers remain, documented in the audit)
- [x] Remove duplicate helpers and stale comments in the touched code
- [x] Rewrite `README.md`, `SECURITY.md`; add `docs/DESIGN.md`

### Phase 7: validation
- [x] Install final build, validate desktop entry, launch via `gtk-launch` from the entry
- [x] Fresh-profile onboarding screen shown from the installed binary
- [x] Real local model task end-to-end: approval, execution, verification, evidence, history
- [x] Scope creation/validation/refusal, reports draft/edit/save/preview, compare, self-test
- [x] Out-of-scope rejection proven against a loopback fixture with no connection accepted
      (`TestOutOfScopeActionNeverContactsTheTarget`)
- [x] After-screenshots of every workspace in both themes, inspected
- [x] Quality-gate review against the brief's section 21 (see below)

## Quality-gate review (brief section 21)

- **Product identity:** chat-first desktop AI workspace; navigation Chat, Hosts, Tools,
  Evidence, Reports, History, Settings; no Mission Control, no demo data.
- **Conversational experience:** chat and evidence questions work without a scope; Task
  mode is an explicit switch and requires a scope.
- **Desktop integration:** installed by `./install.sh`, desktop entry valid, launched via
  `gtk-launch`; window controls, resizing, clipboard, file dialogs wired.
- **Model compatibility:** no allowlists; every model on the server listed with capabilities
  and location; embedding-only models not offered for chat; cloud consent gate.
- **Interface quality:** tokenised dark/light/system themes; reviewed screenshots in both.
- **Evidence integrity:** originals with SHA-256, provenance, task artifacts imported;
  unverified findings labelled in editor, inspector and all exports.
- **Authorization:** deterministic Go scope validation before approval and before any
  connection; out-of-scope test against a real loopback listener accepted no connection.
- **Feature preservation:** 0.3 inventory mapped in `product-audit.md`; CLI retained with
  the new vocabulary; self-test suites available in Settings and CLI.
- **Code quality:** no Fyne/old screens, no demo paths, no dead routes; tests pass with `-race`.
- **Usability:** fresh-profile onboarding, empty states, contextual hints; first task
  completed through the UI with approval.

## How to work on this machine

- Go 1.27.5 comes from mise. Every shell needs `eval "$(mise env -s bash)"` first.
- Checks: `gofmt -l . ; go vet ./... && go test -race -count=1 ./...` in the root,
  `go vet -tags desktop,production,webkit2_41 .` in `desktop/`, then `go run ./cmd/aylmeri selftest`.
- Build desktop: `cd desktop && go build -tags desktop,production,webkit2_41 -o ../build/aylmeri-desktop .`
  `./install.sh` builds both and installs under `~/.local`.
- End-to-end window checks: build with extra tag `uitest` (never install that build), set
  `AYLMERI_HOME` to a scratch folder, drive JS through a named pipe; the app prints lines
  passed to `Bridge.Report`.
- On this compositor (Hyprland 0.57, Lua dispatch), float/resize/move the window by pid:
  `hyprctl dispatch 'hl.dsp.window.float({ action = "enable", window = "pid:N" })'`,
  `hl.dsp.window.resize({ x = 1320, y = 860, window = "pid:N" })`,
  `hl.dsp.window.move({ x = 120, y = 50, window = "pid:N" })`. The monitor is 2560×1600 at
  scale 1.6, so logical 1600×1000 — keep the window inside it before `grim -g "x,y wxh"`.
- A second `aylmeri-desktop` for the same data folder raises the first window (single
  instance lock keyed by the data path).
- Ollama 0.40.22 listens on `127.0.0.1:11434`; local model `AdySec/qwen4-cyber:latest`,
  cloud model `deepseek-v4.1-flash:1214-cloud`.
- Repository has no CI. `gh` 2.107.0 is installed via mise and logged in as `rtmontague`.

## Next step

Commit the work on `redesign`, push to `origin/redesign`, and open the pull request to `main`
(never merge). Then the owner's remaining inputs: finish the setup guide in the real profile,
give a go-ahead for one cloud-model prompt, and supply the book manuscript for the Tools
catalogue audit.
