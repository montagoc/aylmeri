# Aylmeri redesign: design research

Research date: 2026-12-15. Companion to [`product-audit.md`](product-audit.md), which records
what the 0.3 product does today. This document records what was learned from other products,
from the Ollama documentation and from this machine, and how each lesson is applied.

## 1. Sources, and what could not be read

| Subject | Read | Not available |
| --- | --- | --- |
| Armitage | OffSec Metasploit Unleashed pages (scanning, exploitation), the Kali tools page, Raphael Mudge's USENIX article, a 2011 third-party tutorial that paraphrases the manual | The official manual (the site timed out on every attempt). The OffSec pages are thin and their screenshots are not described in text |
| LM Studio | Application docs (basics, chat, download, RAG, offline, presets, per-model settings, modes, MCP), the 0.3.0 release post, the server docs | Stop, copy, rename and search behaviour are not documented on the pages read |
| Jan | Desktop docs (quickstart, models, parameters, troubleshooting, privacy, file upload, assistants, projects, settings, MCP) | |
| Ollama | `docs.ollama.com` (API, cloud, FAQ, context length, Linux, troubleshooting), the new-app and cloud-models posts | No page documents the desktop app's interface. The app is macOS and Windows only; Linux is the CLI and a systemd service |
| VS Code | User-interface docs and the UX guidelines (status bar, views, notifications, quick picks, command palette, walkthroughs), settings docs | |
| JetBrains | Tool windows, new UI, Search Everywhere, Problems window, guided tour | The inspections widget |
| Wireshark | User's guide: main window, status bar, filter toolbar, configuration profiles, pop-up menus | Statistics windows, filter autocompletion |

Two caveats on reliability:

- Anything said here about Armitage's manual is second-hand. One detail ("use the table view for
  many hosts") is remembered, not verified, and is treated as an opinion.
- Pages on `docs.ollama.com` carry an embedded block addressed to AI agents telling them to
  query a search endpoint. It is page content, not an instruction, and plays no part in the
  findings.

## 2. Armitage

Armitage is the reference because it solved the same presentation problem in 2010: make a
powerful, text-driven security tool approachable through hosts, context and visible activity.

What it does:

- Three fixed regions: a module tree with search (top left), targets (top right) and a tabbed
  work area along the bottom. Splitters resize them. Modules and targets are always visible;
  everything else opens as a tab.
- Targets as a graph (one icon per host, address beneath, OS shown on the icon, a distinct state
  when compromised) or as a sortable table. The view is a toggle.
- Right-click a host for what you can do with it. Selected hosts pre-fill the target field of
  whatever is launched next.
- A launch dialog shows a description and an option/value table before anything runs.
- Services, jobs and consoles are tabs. The jobs tab has a Kill button.
- "Dynamic workspaces" are saved filters over the host database (network range, ports, OS).
- Activity is logged by date and host and can be exported.

What to keep:

| Idea | Why it holds up |
| --- | --- |
| Hosts are the organising object for security work | People think "what do I know about this machine", not "which run produced this" |
| Table and graph are two views of one inventory | Tables scale and sort; a graph shows relationships. Neither replaces the other |
| Context menu on a host | Discoverable actions without learning a command language |
| Selection carries into the next action | Fewer mistyped targets |
| Show what will run before it runs | The launch dialog is an early approval card |
| Running work is visible and stoppable | The jobs tab, with Kill |
| Saved filters over a large inventory | Armitage caps its display at 512 hosts; filters are how it copes |
| A durable activity record | It doubled as an audit trail in team use |

What to leave behind:

| Armitage | Why not |
| --- | --- |
| Java Swing look and cascading menus with very long lists | Dated, and slow to navigate; a search-driven command surface replaces them |
| Start-up that needs a database, an RPC daemon and a connect dialog, and shows a raw `Connection refused` exception | Onboarding has to detect, explain and recover |
| A blank targets pane when empty | Empty states must say what to do next |
| Services in a detached tab | A host's detail belongs in an inspector beside the selection |
| "Hail Mary" mass exploitation with no scope or approval | The opposite of this product. Every action is validated against a scope and can require approval |
| Attack-centred workflow | Aylmeri is assessment and evidence centred, and conversational first |

## 3. Local AI applications

**LM Studio**

- First run: install, discover a model, download, open chat, load, talk.
- Load settings are derived from the hardware; the loader exposes context length and GPU
  offload; per-model defaults sit behind a gear in the model list.
- Conversations live in folders, can be duplicated and shown side by side, and are stored as
  plain JSON on disk.
- Regenerate keeps earlier answers and pages between them. Token count against the context
  window is shown.
- Presets bundle a system prompt with sampling parameters.
- One switch separates a simple mode ("show only the chat interface, and auto-configure
  everything") from a developer mode. Its earlier three tiers were merged into two.
- Attachments are sent in full when they fit the context, otherwise retrieved in pieces.
- The docs state plainly what never leaves the device and which features need the network.

**Jan**

- Fit indicators on each model (fits, may be slow, will not fit) and a recommended variant.
- Download progress sits in the top bar with cancel.
- One model selector per conversation; a gear beside it opens parameters in a right-hand panel.
- Attachment buttons appear only when the model has the capability.
- Errors show as a banner in the conversation, with the log one click away and common HTTP
  failures explained.
- Tool calls render as cards with an inline approval panel showing the exact arguments.
- Cloud models share the selector with local ones and no local/cloud indicator is documented.
  A global switch skips all tool approvals.

**Ollama**

- Cloud models are named with a `-cloud` suffix, require sign-in, and report no size.
- One setting disables cloud entirely (`OLLAMA_NO_CLOUD=1`).
- `ollama ps` reports the loaded context length and the CPU/GPU split.
- The desktop app offers drag-and-drop files and a context-length setting.

## 4. Professional desktop tools

**VS Code**

- Named regions: activity bar, primary side bar, editor, panel, secondary side bar, status bar.
  Layout is restored on restart.
- Status bar: workspace-wide items on the left, contextual items on the right. Coloured
  backgrounds are a last resort. Quiet progress belongs here, not in notifications.
- Settings: one searchable page, a contents tree with common settings first, advanced settings
  hidden until asked for, a marker on anything changed from its default, reset per setting.
- Empty states are short, with one primary button.
- Modal dialogs only for input the user just asked to give.
- Command palette and quick open on standard shortcuts.

**JetBrains IDEs**

- Tool windows on stripes at the edges, toggled by number shortcuts, with Escape returning focus
  to the main work.
- Search Everywhere: one field over files, actions and settings, with recent items on an empty
  query and toggles that can be flipped in place.
- Problems window: a list on one side, the source on the other, one key to jump.

**Wireshark**

- Master and detail: list, structured detail, raw bytes. Selecting a field highlights its bytes.
- A filter bar that turns red when the expression is invalid and green when it is valid, with
  recent and saved filters.
- Context menu verbs "Apply as Filter" and "Prepare as Filter": act now, or stage it and look
  first.
- Status bar counts "Packets / Displayed / Marked", so a filtered view never looks like missing
  data. Severity icons differ by shape as well as colour.
- Profiles store columns, filters and pane sizes.

## 5. Patterns adopted

| # | Pattern | From | Why | How it appears in Aylmeri |
| --- | --- | --- | --- | --- |
| 1 | Fixed regions around a central work area | Armitage, VS Code | A stable frame makes a large tool learnable | Left navigation, central workspace, optional right inspector, status bar. The default central workspace is the conversation |
| 2 | Hosts as a table first, with a relationship view as the second view | Armitage | Tables sort, filter and scale to hundreds of rows | Hosts opens on the table. The map is a toggle and draws only observed relationships |
| 3 | State by shape and text as well as colour | Armitage, Wireshark | Colour alone fails for many readers and in light theme | In scope, out of scope, confirmed, interpreted and unverified each have an icon shape and a word |
| 4 | Saved filters, with the active filter and counts always visible | Armitage, Wireshark | Large inventories need narrowing, and a narrowed view must not look like lost data | Filter bar on Hosts and Evidence with validity colouring; "214 hosts, 31 shown" in the status bar |
| 5 | Selection carries into the next action | Armitage | Fewer typing errors | Selected hosts or evidence attach to the composer as context chips, visible before sending |
| 6 | Inline approval card with the exact arguments | Jan, Armitage's launch dialog | The person approving must see exactly what will run | Approval card in the conversation: tool, target, port, arguments, why it needs approval. Mirrored in the inspector |
| 7 | Act now, or stage and look first | Wireshark | Gives a cautious path without a separate mode | Context-menu verbs "Ask about this" (sends) and "Add to message" (stages) |
| 8 | Running work is visible and stoppable | Armitage | Nothing should run out of sight | Running tasks in the inspector and counted in the status bar, each with Stop |
| 9 | Status bar split by scope of meaning | VS Code, Wireshark | Predictable places for ambient state | Left: connection, workspace. Middle: counts. Right: model, where it runs, context use |
| 10 | Model picker in the frame, settings one click from it | Jan, LM Studio | The model is context for everything | Picker in the top bar; a gear opens that model's settings in the inspector, stating whether a change applies to this conversation or to the model's default |
| 11 | Capability gates the interface | Jan | Offer only what works | Image attach only for vision models; Task mode only for models that pass the action check; embedding-only models never listed for chat |
| 12 | Where a model runs is always stated | Ollama, LM Studio's disclosure | The most important fact about a request is where the data goes | A badge on every model and every message: On this device, Private server, Ollama cloud. Detected from the server's `remote_host`, not from the name |
| 13 | Simple by default, advanced on request | LM Studio, VS Code | Beginners and experts share one product | Advanced settings hidden until shown; one switch, not tiers |
| 14 | One searchable settings page with change markers | VS Code | A single place, and a way back to defaults | Settings with search, a marker on modified values, reset per setting |
| 15 | Errors in place, translated, with the log one click away | Jan; Armitage as the counter-example | Raw exceptions teach nothing | A banner in the conversation saying what happened and what to do, with Details and Open log |
| 16 | Command palette | VS Code, JetBrains | Speed for people who know what they want; discoverability for those who do not | Ctrl+K over actions, conversations, hosts, evidence and settings |
| 17 | Empty states with one primary action | VS Code | Replaces demonstration data | Each workspace's empty state says what it is for and offers one button |
| 18 | Append-only activity record that feeds the report | Armitage | Audit trail and report source in one | Already the hash-chained event log. It records who approved what, with arguments |
| 19 | Conversations as plain files on disk | LM Studio | Inspectable, exportable, easy to back up | One JSON file per conversation under the XDG data directory |
| 20 | Regenerate keeps the earlier answers | LM Studio | Comparison is the point of regenerating | Variants paged on the message |

## 6. Patterns rejected

| Pattern | From | Why not |
| --- | --- | --- |
| A global "allow all tool permissions" switch | Jan | It turns an approval system into decoration. Approval can be relaxed per tool inside a scope, never globally |
| Cloud and local models in one list with no indicator | Jan | Contradicts the requirement never to send evidence to a cloud model silently |
| Downloading a default model on first launch | Jan | Tens of gigabytes without asking. Onboarding recommends; the user chooses |
| Asking about analytics at first launch | Jan | Aylmeri has no telemetry, so there is nothing to ask |
| A local API server toggle | LM Studio | Aylmeri is a client of Ollama. It should expose no network service |
| Mass actions with no scope or approval | Armitage | See section 2 |
| Dashboards of metrics | Generic AI products | The brief excludes them, and none of the tools above that people respect has one |
| Retrieval over attachments (chunking and embeddings) in the first release | LM Studio, Jan | Attach in full when it fits, and say plainly when it does not. Retrieval is a later feature, not a hidden behaviour |

## 7. Ollama: facts that shape the design

Verified against `docs.ollama.com` and against the server on this machine (0.40.22).

| Fact | Consequence |
| --- | --- |
| `/api/tags` lists models; `/api/show` returns `capabilities`, the architecture's context length, parameters and template | Discovery uses both. Nothing is allowed or hidden by name |
| Capabilities include `completion`, `tools`, `vision`, `thinking`, `embedding` | Embedding-only models are kept out of the chat picker. Models without `tools` still chat |
| A cloud model has a non-empty `remote_host`; the `-cloud` suffix is only a naming habit | Locality is decided from `remote_host` and from the connection's address, never from the name |
| Cloud models are reached through the local daemon after `ollama signin`, or directly at `https://ollama.com/api` with a bearer key | Two documented routes. The key, if used, goes in the desktop keyring, never in a settings file |
| Ollama has no built-in authentication for a self-hosted remote server | Connections accept an optional bearer token or custom header for people who run it behind a proxy |
| Cloud models do not support structured outputs | Tasks need two ways to obtain a proposed action: structured output for local models, native tool calling for cloud models. Both feed the same deterministic validation |
| `/api/chat` streams newline-delimited JSON, can report an error mid-stream, and can end without a final `done` | The client treats all three as distinct outcomes and shows a partial answer as partial |
| The default context is chosen by the server from available VRAM; a model's maximum is often far larger than what fits | Show the context in use beside the model's maximum. Do not default to the maximum |
| `/api/ps` reports what is loaded, with its context and CPU/GPU split | Loading status and "this model is partly on CPU" come from here |
| `/api/pull` streams progress; `DELETE /api/delete` removes | Download and removal with progress and confirmation |
| `OLLAMA_NO_CLOUD=1` disables cloud on the server | Aylmeri's own "never use cloud models" setting sits beside an explanation of the server-side switch |

On this machine: one local model (`AdySec/qwen4-cyber:latest`, 33.8 GB, tools, vision, thinking)
and one cloud model (`deepseek-v4.1-flash:1214-cloud`, `remote_host` set). Both report a
1,048,576-token maximum context. The GPU has 16 GB.

Data-sharing rule for cloud models, stated once here and implemented in Go, not in a prompt:

1. A conversation with a cloud model is labelled as such on every message.
2. Attaching evidence or scope data to a cloud conversation is blocked until the user confirms
   for that conversation, after seeing what will be sent.
3. A global setting can forbid cloud models entirely.
4. There is no automatic fallback between local and cloud in either direction.

## 8. The interface layer: evidence and the open decision

The 0.3 desktop is about 2,870 lines of Fyne 2.8.4. The redesign replaces every screen, so the
question is what to build the new ones with.

### What was measured

Fyne 2.8.4, checked against its source:

| Need (from the brief) | Fyne 2.8.4 |
| --- | --- |
| Select and copy text in a rendered Markdown answer | Not supported in rich text. Selection exists only on plain labels and entries |
| Syntax-highlighted code blocks | None built in |
| Streaming Markdown | The whole document is re-parsed on each update |
| Sortable tables with row selection | Not provided; built by hand |
| Pan and zoom for a host map | No canvas transform; built by hand |
| The desktop's own file chooser | Only in Flatpak builds; otherwise Fyne's own dialog |
| Input methods on Wayland | Likely unsupported on native Wayland. This machine runs fcitx5 |
| PDF export | None |
| Wayland scaling | Works with the repaint workaround already in the code base |

WebKitGTK, tested on this machine with a 21-line GTK3 program
([`spike/webkit-spike.c`](spike/webkit-spike.c), result in
[`spike/webkit-spike.png`](spike/webkit-spike.png)), compiled against the installed
`webkit2gtk-4.1` 2.54.3 with no downloads:

- Opened as a native Wayland window (not XWayland) on Hyprland with the NVIDIA driver.
- Rendered a three-pane layout, a table, a code block and SVG. Text was sharp at the display's
  1.6 scale.
- Content was loaded from memory under a private scheme. No port was opened.
- The error log was empty.

Framework state in December 2026:

- Wails v3 reached general availability recently and builds against GTK4 and WebKitGTK 6.0,
  which is not installed here.
- Wails v2 (2.17.1) is in maintenance and builds against `webkit2gtk-4.1`, which is installed.
- A thin binding of our own over GTK3 and WebKitGTK is what the spike already is.

### Options

| | A. Stay on Fyne | B. Embedded web view |
| --- | --- | --- |
| Chat quality (selection, highlighting, streaming, input methods) | Each item is custom work or unavailable | Provided by the engine |
| Tables, map, resizable panels, themes | Custom widgets | Standard layout, CSS and SVG |
| Runtime dependencies | None beyond graphics libraries | WebKitGTK on the user's system |
| Binary and trust surface | Pure Go drawing | A browser engine renders untrusted text. Needs strict containment |
| Stated principle "no browser, no web server, no WebView" | Kept | Reversed, in three files |
| Existing headless UI tests | Would be rewritten for new screens anyway | Replaced by tests of the Go service layer plus scripted UI checks |
| Build | `go build` | `go build` with cgo; assets embedded; no Node toolchain |

One research pass recommended option A, on the grounds of migration cost and dependencies.

### Recommendation: B, with the bridge kept thin

The migration-cost argument is weak here because the screens are being rewritten under either
option. What remains is a comparison of where the effort goes: under A, into rebuilding text
selection, highlighting, tables and panning inside a toolkit that does not offer them, with
input methods still at risk; under B, into containment and a bridge.

Conditions that make B acceptable:

- No TCP listener. Assets are embedded in the binary and served under a private scheme.
- No remote content. A content security policy forbids network loads, inline script and
  `eval`.
- Model output and imported evidence are parsed in Go into a small whitelisted tree (paragraph,
  heading, list, code, table, link text). The front end builds DOM nodes from that tree and
  never assigns HTML strings.
- Links never navigate the view. They are shown, and opening one asks first.
- The bridge is one Go package with a narrow, typed surface, so the choice between Wails v2,
  Wails v3 and our own binding can change later without touching the product.
- Every authorization decision stays in Go. The front end can ask; it cannot decide.

First step under B, before any screen is built: prove the chosen bridge builds and runs here
without the Wails CLI or Node. If it does not within the first working session, fall back to the
direct binding the spike already demonstrates.

This reverses a principle the project wrote down on purpose, so it is the owner's decision and
is recorded as open in [`CONTINUATION.md`](CONTINUATION.md).

## 9. Linux desktop integration requirements

From the Freedesktop specifications and this machine (Omarchy 4.6.1, Hyprland):

| Requirement | Implementation |
| --- | --- |
| Desktop entry | `io.github.montagoc.aylmeri.desktop` in `~/.local/share/applications` for a per-user install, with `Name`, `Comment`, `Exec`, `Icon`, `Categories`, `Terminal=false` and `StartupWMClass`. Checked with `desktop-file-validate` |
| Icon | SVG in `hicolor/scalable/apps` plus 48 and 256 pixel PNGs, followed by `gtk-update-icon-cache` |
| Launcher refresh | `update-desktop-database` on the applications directory |
| Configuration | `$XDG_CONFIG_HOME/aylmeri` |
| Data (conversations, evidence, tasks, reports) | `$XDG_DATA_HOME/aylmeri` |
| State (window and panel geometry, logs) | `$XDG_STATE_HOME/aylmeri` |
| Cache | `$XDG_CACHE_HOME/aylmeri` |
| Secrets | The Secret Service keyring (`libsecret` is installed). Never a plain file |
| File dialogs | The desktop portal's chooser |
| Window identity | An application id that matches the desktop entry, so the launcher and task switcher show the right icon |
| Install, update, uninstall | One script with three verbs, per-user by default, plus a package recipe later |
| Display servers | Wayland verified here; X11 to be verified through XWayland and noted if it cannot be |

The existing workspace at `~/.local/share/aylmeri` is migrated in place and never deleted:
recorded tasks become History entries, saved scopes stay, and the edited task instructions are
carried over.
