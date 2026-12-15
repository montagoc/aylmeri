# Aylmeri

Aylmeri is a Linux desktop AI workspace for cybersecurity work and for
learning security with local models. It is a normal installed desktop
application: chat with the models an Ollama server offers (on this
computer, a private server you run, or Ollama's cloud), bring in scan
output and logs as evidence, build a host inventory from what was
actually reported, run explicitly authorized assessment tasks inside a
scope you write, and write evidence-backed reports.

Built as the companion application for *The Ultimate BlackArch Linux
Book*, local-AI edition. The name is a working name and is not legally
cleared. Licensed under Apache-2.0; version 0.4.0.

The model proposes. Aylmeri's Go code decides what is allowed and
records what happened. You make the decisions.

## Install and run

Requirements on Linux: Go 1.25 or newer (1.27 used here), `pkg-config`,
WebKitGTK 4.1 (`webkit2gtk-4.1`, 2.54 used here), and Ollama if you want
to chat with a model. No Node, Wails CLI or browser is needed.

```sh
./install.sh          # builds and installs to ~/.local; updates in place
# find "Aylmeri" in your application menu, or run:
~/.local/bin/aylmeri-desktop
./uninstall.sh        # removes the program; your data is kept
```

`./install.sh --no-build` installs the existing `build/` binaries;
`PREFIX` and `DESTDIR` work for staged packaging. The installer writes
the binary, icons and a Freedesktop `.desktop` entry, and calls
`update-desktop-database` / `gtk-update-icon-cache` when available.

Data follows the XDG base directories:

| Purpose | Location |
| --- | --- |
| Settings | `$XDG_CONFIG_HOME/aylmeri/preferences.json` (default `~/.config`) |
| Conversations, evidence, tasks, scopes, reports | `$XDG_DATA_HOME/aylmeri` |
| Window state and debug log | `$XDG_STATE_HOME/aylmeri` |
| Cache | `$XDG_CACHE_HOME/aylmeri` |

Set `AYLMERI_HOME=/absolute/path` to keep all four under one folder for
a scratch profile. Secrets (Ollama cloud API keys or tokens for a private
server) are stored in the desktop keyring through Secret Service, never
in the preferences file.

## First launch

The setup guide checks whether Ollama is running, explains what it is,
lets you add a connection, lists the models the server reports, explains
where each one runs (this computer, private server, Ollama cloud), and
helps you pick a model for conversation. That is all a first
conversation needs: no scope, no assessment, no configuration file. A
fresh profile starts genuinely empty — no sample hosts, findings or
conversations.

## What is in the application

- **Chat** — the default workspace. Streaming answers, multiple
  persistent conversations, search, rename, delete, export Markdown or
  JSON, model switching, stop, answer again, Markdown and highlighted
  code, file and image attachments, evidence and host-record
  attachments, context-window use, and clear recovery from connection
  errors. The model picker lists every model the server reports, not an
  allowlist; embedding-only models are marked and not offered for chat.
- **Hosts** — an inventory built only from evidence and task records.
  Table, address-range grouping and traceroute-path views; selecting a
  host separates what tools reported, what a tool guessed and what a
  model concluded, each with its source. Hundreds of hosts stay
  responsive; nothing is inferred or invented.
- **Tools** — Aylmeri's own typed actions, the outside tools whose output
  it can parse (Nmap XML/grepable, masscan JSON, Nessus `.nessus`,
  Nuclei JSONL), and a catalogue of security tools with honest install
  status and limits. Aylmeri never runs outside tools and a model cannot
  ask it to.
- **Evidence** — import files (native file dialog or drag-and-drop),
  paste text, or receive raw tool output from tasks. Originals are kept
  unchanged with SHA-256, source path, import time, detected tool, parsed
  data and parse errors. Annotate, rename, verify the stored copy, save a
  copy, and discuss an item with a model (as Aylmeri read it, or as the
  original text, wrapped as untrusted data). Formats: Nmap XML and
  grepable, masscan JSON, Nessus XML, Nuclei JSONL, JSON/JSONL, CSV, XML,
  logs, configuration and plain text; any other file is kept with its
  hash.
- **Reports** — an editor for executive summary, scope, methodology,
  observations, findings with evidence references, risk, remediation,
  limitations and annotations. Every finding with no evidence reference
  is exported as an unverified interpretation. Exports to Markdown, a
  self-contained HTML page, and a PDF (written by Go, no external
  converter). Drafts can be created from a recorded task or from
  imported evidence. The same screen compares two imported assessments:
  new and no-longer-reported hosts, newly open and closed ports, changed
  services, new and resolved findings, and line differences for text and
  configuration files.
- **History** — every task with its status, model, scope, statistics,
  findings matched to recorded observations, full event timeline, and an
  integrity check (hash chain, stored artifacts and claims). Recorded
  tasks can be replayed through the loop again as a new record, and a
  report can be drafted from any task.
- **Settings** — General, AI and Models (connections, model list and
  details, download/remove/unload, chat and task inference defaults,
  per-model settings), Appearance (system/light/dark theme, density, text
  size, code wrapping), Tools, Scope and Approvals, Privacy and Storage,
  Advanced (debug log, layout reset, self-test, settings export, file
  locations), and About.

## Scopes and tasks

A scope is a small JSON file you write in the scope editor or the
Settings screen: name, authorization note, validity window, targets
(IP addresses or CIDRs only — no hostnames, so DNS cannot move a target
out of scope), ports, built-in tools, and limits (tool calls, model
calls, output bytes, timeout, minimum interval).

In the chat composer, choose a scope and switch from **Chat** to
**Task**. Each task then runs in recorded steps:

1. The model proposes one typed action (or a final set of claims).
2. Aylmeri checks it in Go against the scope — window, target, port,
   tool, limits and argument shape. Denials are recorded with a
   plain-language reason and fix and never reach the network.
3. If approvals are on, the action waits in the conversation for an
   explicit **Allow once** or **Reject**, bound to a hash of the scope,
   instructions, sequence and exact action. Anything else fails closed.
4. One of five built-in tools runs: `scope_summary` and `read_evidence`
   read only; `tcp_connect`, `http_get` and `tls_certificate` make one
   probe to a scoped target. Raw bytes are stored with their SHA-256 hash.
5. The model's final claims must each copy one recorded observation
   (subject, field, value and evidence ID) or the verifier rejects them.
6. Progress, approvals, denials, evidence and findings appear inline in
   the conversation and in full in History.

A task can be stopped at any time. The model never decides what is
allowed; prompts and tool output cannot widen the scope; no shell, free
form command or elevated privilege exists in the action set.

## Ollama connections and cloud models

- Connections can be local (`http://127.0.0.1:11434`), a private server
  on a hostname/address (HTTP or HTTPS), or Ollama cloud
  (`https://ollama.com`) using an API key stored in the keyring. Extra
  request headers are supported for a reverse proxy; an `Authorization`
  header is refused there and must use the token field.
- Every model is labelled on screen with where it runs: on-device,
  private server, or Ollama cloud. Cloud models can be switched off
  globally in Settings.
- Typed messages go to the model you chose. Attached files, evidence,
  host records, task results and a task's scope are **not** sent to a
  cloud model until you explicitly agree for that conversation; the
  consent is shown in the inspector and can be taken back. Aylmeri never
  falls back from a local model to a cloud model.
- Capability discovery uses `/api/tags` and `/api/show`: tools, vision,
  thinking and embedding-only are reported plainly. Tasks use structured
  output on local models and tool calling (or JSON) on cloud models.

## Command line

The same core works headless for scripts and diagnostics:

```sh
go build -o aylmeri ./cmd/aylmeri
./aylmeri check-scope scope.json
./aylmeri task -scope scope.json -task "Identify the scoped services." -model MODEL [-approve] [-allow-cloud]
./aylmeri history
./aylmeri verify <task-dir>
./aylmeri timeline <task-dir>
./aylmeri report <task-dir> [-out file.md]
./aylmeri replay <task-dir> [-out new-dir]
./aylmeri models
./aylmeri selftest        # scope validation suite + scripted task-loop suite
./aylmeri paths
```

## Build and test

```sh
go vet ./... && go test -race -count=1 ./...
cd desktop && go vet -tags desktop,production,webkit2_41 . && cd ..
go build -tags desktop,production,webkit2_41 -o build/aylmeri-desktop ./desktop
```

`go test -race` covers the scope validator, task loop, Ollama client,
evidence parsers, host inventory, tool catalogue, report rendering and
comparison, and the application service layer including end-to-end task
approval, out-of-scope refusal (proven against a loopback listener that
receives no connection) and report export. The self-test in Settings
runs the embedded scope and scenario suites as a diagnostic; its results
are never stored as history.

The desktop window is an embedded WebKitGTK view (Wails v2) that loads
only assets built into the binary: no listening port, no browser, strict
CSP, and model/evidence text is parsed in Go before it reaches the
screen. Go remains the deterministic application and execution layer.

## Explicit limits

- **No OS-level isolation yet.** Scope checks are application code, not a
  network namespace or firewall. A bug could bypass them. For stronger
  assurance run authorized tasks from an environment you control and
  consider OS network policy as defense in depth.
- **No DNS targets.** Scopes accept IP addresses and CIDRs only.
- **No state-changing tools.** The action set is five read-only or
  single-probe tools; there are no exploit, brute-force, credential or
  arbitrary-command actions.
- **No secret redaction in evidence.** Do not import credentials; any
  file imported is stored as-is and can be attached to a conversation.
- **The hash chain is not a signature.** It detects casual alteration;
  it does not prove who produced a record.
- **The tool catalogue is provisional** until checked against the book's
  manuscript: it lists tools installed here and BlackArch tools referenced
  in the companion material, with what Aylmeri can honestly do with each.
- **X11 and other distributions** are unverified; this build is tested on
  Wayland (Hyprland) and XWayland is the only X11 route on this machine.
- **Cloud inference** requires an Ollama API key; Aylmeri never sends a
  request to a cloud model without the user choosing one and consenting
  where attached material is involved.

If you do not have written authorization for a target, it does not go in
the scope file.
