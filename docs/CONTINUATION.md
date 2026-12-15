# Aylmeri redesign: checklist and continuation

The single place that says where the redesign stands. Update it in the same change as the work
it describes. A new session should be able to resume from this file alone.

Last updated: 2026-12-15, Phases 2 to 4 done, Phase 5 (security workspaces) starting.

## Where things stand

- **Phase 1 (discovery) is complete.**
- **Implementation is under way on branch `redesign`** (cut from `mvp-go` at `92a33fa`), pushed
  to `origin/redesign`. The pull request to `main` is opened at the end; it is never merged by
  the agent.
- **What exists and has been run on this machine:** the core split into packages, the desktop
  application (shell, chat, settings, setup guide) on an embedded web view, and a per-user
  install with a menu entry. Chat was exercised against the local model: streaming, stop,
  answer again, attachments, title suggestion, rename, search, the cloud consent prompt (which
  sent nothing), light and dark themes, a narrow window, quit and restart.
- **What does not exist yet:** Evidence, Hosts, Tools, tasks from the interface, approvals,
  History, Reports, `docs/DESIGN.md`, the rewritten README and SECURITY, the after-screenshots.
- **Installed on the owner's machine:** `~/.local/bin/aylmeri` and `aylmeri-desktop`, the menu
  entry and icons. The owner's 0.3 workspace was moved forward by the app on first launch; a
  copy from before is at `~/.local/share/aylmeri-0.3-backup-2026-12-15.tar.gz`. The setup guide
  in the real profile was left for the owner to complete.

## Decisions (owner, 2026-12-15)

| # | Decision | Outcome |
| --- | --- | --- |
| 1 | Interface layer | **Embedded web view** (WebKitGTK), under the containment rules in `design-research.md` section 8. This replaces the 0.3 principle "no browser, no web server, no WebView" |
| 2 | Ollama cloud models | **Allowed**, labelled on every message, with per-conversation consent before any evidence or scope data is sent, a global off switch, and no automatic fallback. This replaces the 0.3 decision to refuse cloud models outright |
| 3 | Authority for this redesign | **Granted on `redesign` only**: edit source, download Go modules (Wails v2, chroma, goldmark, a Secret Service keyring binding; anything else is named first), commit, push, open a pull request to `main`. Never merge |

## Inputs still missing

- **The book manuscript** is not on this machine. The Tools inventory will be built from the
  tools installed here and marked provisional until it is checked against the manuscript.
- **Cloud inference** has not been exercised. It needs the owner's go-ahead to send a test
  prompt to a cloud model.
- **X11** has not been tested. This machine is Wayland; XWayland is the only route here.

## Documents

| Document | State |
| --- | --- |
| `docs/product-audit.md` | Done. Audit, demo-content list, feature inventory, vocabulary |
| `docs/design-research.md` | Done. Patterns adopted and rejected, Ollama facts, framework evidence, desktop requirements |
| `docs/screenshots/before/` | Done. All seven 0.3 screens |
| `docs/spike/` | Done. WebKitGTK render test and its screenshot |
| `docs/DESIGN.md` | Not started. Design system: tokens, components, themes |
| `docs/screenshots/after/` | Not started |
| `README.md`, `SECURITY.md` | To be rewritten for the new product in Phase 6. They still describe 0.3 |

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
- [x] Split the core into packages: `safeio`, `action`, `tools`, `scope`, `record`, `task`,
      `ollama`, `config`, `chat`, `render`, and `app`, the service layer the interface calls
      (`evidence`, `hosts`, `catalog`, `report` come with Phase 5)
- [x] Rename to the new vocabulary in code, events (with a reader for 0.3 event names) and CLI
- [ ] `docs/DESIGN.md`: tokens, type scale, spacing, components, dark, light and system themes

### Phase 3: desktop foundation
- [x] Prove the interface bridge builds and runs here with no extra toolchain
- [x] Application shell: navigation, central workspace, inspector, status bar, menu, shortcuts
- [ ] Command palette
- [x] Preferences store in the XDG config directory; window and panel state in the state
      directory
- [x] Settings: General, AI and Models, Appearance, Privacy and Storage, Advanced, About
- [ ] Settings: Tools, and Scope and Approvals (arrive with those workspaces)
- [x] Onboarding: detect Ollama, explain it, connect, discover models, local and cloud, choose
- [x] Desktop entry, icon, install, update and uninstall script; launched through the entry
      with `gtk-launch` (the menu itself was not clicked by hand)
- [x] Migration of the existing `~/.local/share/aylmeri` workspace, nothing deleted (all eight
      files compared by hash before and after)

### Phase 4: conversational AI
- [x] Ollama client: connections (local, remote, cloud), discovery, capabilities, streaming,
      mid-stream errors, pull, delete, loaded status, per-model settings
- [x] Conversations: create, persist, rename, search, delete, export
- [x] Composer: send, stop, regenerate, copy, model switch, file attachments
- [ ] Evidence attachments in the composer (with the Evidence workspace)
- [x] Markdown and highlighted code rendered from a whitelisted tree built in Go
- [x] Location badge on every model and message; cloud consent gate; no automatic fallback
- [x] Context-window use shown; failures shown in place with recovery
- [ ] Not yet exercised in the window: model download and removal, a remote server, a
      connection token in the real keyring, export to a file, an answer from a cloud model

### Phase 5: security workspaces
- [ ] Scope editor and scope control; plain-language denial explanations
- [ ] Tasks from the composer: proposal, validation, approval card, execution, evidence,
      findings; structured output for local models, tool calling for cloud models
- [ ] Evidence: import with provenance and hash, originals preserved, parsers (Nmap XML first),
      parse errors shown, annotations, attach to chat
- [ ] Hosts: table, detail, relationship view from observed data only, hundreds of hosts
- [ ] Tools: inventory of installed tools with honest integration status
- [ ] Reports: editor, evidence references, unverified marking, export Markdown, HTML, PDF,
      comparison of two assessments
- [ ] History: tasks with steps, findings, timeline, verify, replay

### Phase 6: cleanup
- [ ] Remove Mission Control, the seven old screens, the boundary graph and their tests
- [ ] Remove demonstration content from production paths (audit section 4)
- [ ] Remove the kernel, anklet, strap, harness and lab vocabulary from the interface and docs
- [ ] Remove duplicate helpers and stale comments (audit section 3.10)
- [ ] Rewrite `README.md`, `desktop/README.md`, `SECURITY.md`

### Phase 7: validation
- [ ] Install, launch from the app menu, complete onboarding on a clean profile
- [ ] Every item of the brief's section 20, each recorded as passed, failed or not testable
- [ ] Out-of-scope rejection proven against a loopback fixture with no packet sent
- [ ] After-screenshots of every workspace in both themes, inspected
- [ ] Quality-gate review against the brief's section 21; fix and repeat

## How to work on this machine

- Go 1.27.5 comes from mise. Every shell needs `eval "$(mise env -s bash)"` first.
- Baseline checks: `gofmt -l . ; go vet ./... && go test -race -count=1 ./...` in the root,
  `go vet -tags desktop,production,webkit2_41 .` in `desktop/`, then `aylmeri selftest`
  (scope validation 9 of 9, task loop 13 of 13).
- Build the desktop program with plain Go, no Wails CLI and no Node:
  `cd desktop && go build -tags desktop,production,webkit2_41 -o ../build/aylmeri-desktop .`
  `./install.sh` does both builds and installs for the current user.
- End-to-end checks in the real window: build with the extra tag `uitest`. That build reads
  lines of JavaScript from standard input and runs them in the window, prints lines the page
  reports, and keeps tokens in memory instead of the keyring. Start it with `AYLMERI_HOME` set
  to a scratch folder. Never install a `uitest` build.
- Window control on this compositor (Hyprland 0.57, Lua dispatch):
  `hyprctl dispatch 'hl.dsp.window.float({ action = "enable", window = "pid:N" })'`, then
  `hl.dsp.window.resize({ x = W, y = H, window = "pid:N" })`. The older
  `hyprctl dispatch resizewindowpixel ...` form fails here.
- The web view keeps its own cache in `~/.local/share/aylmeri-desktop` and
  `~/.cache/aylmeri-desktop`; Wails v2 offers no setting to move it.
- Ollama 0.40.22 listens on `127.0.0.1:11434` with one local and one cloud model.
- Screenshots: find the window by process id with `hyprctl clients -j`, wait about three
  seconds after it maps, then `grim -g "x,y wxh"`.
- The repository has no CI. Pull request 1 (`mvp-go` to `main`) is open and mergeable.
- Dependencies added so far: goldmark and chroma (root module, for rendering), Wails v2 and
  go-keyring (desktop module). The scope, tools, record and task packages import only the
  standard library.

## Next step

Phase 5: `internal/evidence` (import with provenance and hash, Nmap XML first), `internal/hosts`
(inventory built only from evidence and task observations), `internal/catalog` (installed
security tools with honest status), then their screens, wired through `desktop/ui/js/extras.js`
and `extensionHandlers` in `internal/app/extensions.go`. Then tasks, approvals and History;
then Reports; then cleanup, documentation and validation.
