# Aylmeri redesign: checklist and continuation

The single place that says where the redesign stands. Update it in the same change as the work
it describes. A new session should be able to resume from this file alone.

Last updated: 2026-12-15, start of Phase 2.

## Where things stand

- **Phase 1 (discovery) is complete.**
- **Implementation is under way on branch `redesign`** (cut from `mvp-go` at `92a33fa`). The
  pull request to `main` is opened once the new shell runs; it is never merged by the agent.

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
| `README.md`, `desktop/README.md`, `SECURITY.md` | To be rewritten for the new product in Phase 6 |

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
- [ ] Split the core into packages: `scope`, `tools`, `evidence`, `ollama`, `task`, `chat`,
      `hosts`, `report`, `config`, and an application service layer the interface calls
- [ ] Rename to the new vocabulary in code, events (with a reader for 0.3 event names) and CLI
- [ ] `docs/DESIGN.md`: tokens, type scale, spacing, components, dark, light and system themes

### Phase 3: desktop foundation
- [ ] Prove the interface bridge builds and runs here with no extra toolchain
- [ ] Application shell: navigation, central workspace, inspector, status bar, menu, shortcuts,
      command palette
- [ ] Preferences store in the XDG config directory; window and panel state in the state
      directory
- [ ] Settings: General, AI and Models, Appearance, Tools, Scope and Approvals, Privacy and
      Storage, Advanced, About
- [ ] Onboarding: detect Ollama, explain it, connect, discover models, local and cloud, choose
- [ ] Desktop entry, icon, install, update and uninstall script; validated from the app menu
- [ ] Migration of the existing `~/.local/share/aylmeri` workspace, nothing deleted

### Phase 4: conversational AI
- [ ] Ollama client: connections (local, remote, cloud), discovery, capabilities, streaming,
      mid-stream errors, pull, delete, loaded status, per-model settings
- [ ] Conversations: create, persist, rename, search, delete, export
- [ ] Composer: send, stop, regenerate, copy, model switch, file and evidence attachments
- [ ] Markdown and highlighted code rendered from a whitelisted tree built in Go
- [ ] Location badge on every model and message; cloud consent gate; no automatic fallback
- [ ] Context-window use shown; failures shown in place with recovery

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
- Baseline checks: `go vet ./... && go test -race -count=1 .` in the root, the same with `./...`
  in `desktop/`, then `aylmeri benchmark` (9 of 9) and `aylmeri scenarios` (13 of 13).
- Ollama 0.40.22 listens on `127.0.0.1:11434` with one local and one cloud model.
- Screenshots: find the window by process id with `hyprctl clients -j`, wait about three
  seconds after it maps, then `grim -g "x,y wxh"`.
- The repository has no CI. Pull request 1 (`mvp-go` to `main`) is open and mergeable.

## Next step

Prove the web view bridge builds and runs here, then split the core into packages with both
test suites green at every commit.
