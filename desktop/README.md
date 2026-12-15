# Aylmeri desktop

The operator workstation: a native desktop window (Go and
[Fyne](https://fyne.io); no browser, no web server, no WebView) for the
whole loop. Write a scope, pick a local model, start a run, approve or
reject each action the kernel allows, then open, verify and replay what
was recorded.

This is a separate Go module on purpose. The core stays standard
library only; the GUI dependency lives here and nowhere else. Every
decision still happens in the core: the window starts runs through the
same `aylmeri.Run` the CLI uses, and it cannot widen a scope, skip the
kernel or approve a denial.

## Screens

- **Mission Control.** Choose a scope file and a local model (or the
  synthetic demo), write the task, and start. Events stream in as they
  land: model calls with tokens and timings, kernel decisions, tool runs,
  observations, verifier verdicts. Budget bars fill from recorded
  `model_call` and `policy_allowed` events, never from estimates. In
  approval mode, which is the default, each action the kernel allows
  waits on a card showing the action, its effect, its hash and the tool
  budget left. **Approve once** runs it; **Reject** tells the model to
  choose again. **Stop** cancels the run and records the cancellation.
- **Run library.** Every run in the workspace, newest first, with
  status, model, scope and claims, searchable. Open, verify (chain,
  artifacts, claims), replay through the loop with no model attached, or
  copy the path. Unreadable runs are listed with their error, not hidden.
- **Run viewer.** One recorded run: typed tools, the authorized boundary
  (the written scope as a ring, the policy kernel at the centre, one
  node per scope target), every proposal with the decision that followed
  it, and tabs for the trajectory, stats, event log, evidence and report.
- **Scope builder.** A form for the scope file: tools, authorization
  note, validity window with quick-set buttons, targets, ports and
  budgets. The core validates it as you type and shows its hash. Saving
  asks before it overwrites a file.
- **Models.** What Ollama serves: family, size, quantization, context
  window and capabilities. Cloud models show as refused, with the host
  they would forward to. For a local model you can use it for runs, make
  it the harness default, or probe its JSON compliance. A probe asks for
  three proposals against a synthetic documentation-address scope;
  nothing is executed.
- **Harness.** Edit `system.md`, `guidance.md` and the model settings
  (including thinking on, off or the model's default). Settings are
  validated live and the harness hash is shown before you save. Earlier
  runs keep the hash they were recorded with.
- **Benchmarks.** The policy suite and the scenario suite. Each scenario
  result opens its trajectory.

On a narrow window, such as a half-screen tile, the sidebar folds to
an icon rail and the side panels stack. Every screen fits in 760 pixels
of width, and a test enforces that.

## Build

Fyne needs a C compiler and the platform graphics headers.

Arch (from Fyne's
[quick start](https://docs.fyne.io/started/quick/); a C compiler is
also required, which `base-devel` provides):

```sh
sudo pacman -S base-devel go xorg-server-devel libxcursor libxrandr libxinerama libxi wayland libxkbcommon
```

Debian and Ubuntu:

```sh
sudo apt-get install -y gcc libgl1-mesa-dev xorg-dev libwayland-dev libxkbcommon-dev
```

Then:

```sh
cd desktop
go test ./...
go build -o aylmeri-desktop .
```

The tests drive the real screens headlessly through Fyne's test driver.
They walk every screen, run the demo with every action approved and then
with every action rejected, and run both suites. The view-model tests
under `internal/viewmodel` import no GUI code, so they also run on a
machine without graphics headers: `go test ./internal/...`.

To drive a real local model through Mission Control, with every action
approved, against loopback listeners the test starts itself:

```sh
AYLMERI_LIVE_MODEL=<local model> go test -run LiveModel -v .
```

## Use

```sh
./aylmeri-desktop                          # Mission Control
./aylmeri-desktop -screen runs             # start on another screen
./aylmeri-desktop -run ~/.local/share/aylmeri/runs/<run>
./aylmeri-desktop -run old-run -scope scope.json   # a run recorded before 0.3
```

| Flag | Default | Meaning |
| --- | --- | --- |
| `-workspace` | `$AYLMERI_HOME`, else `~/.local/share/aylmeri` | folder holding `harness/`, `scopes/`, `runs/` and `benchmarks/` |
| `-ollama` | `http://127.0.0.1:11434` | Ollama endpoint; loopback IP literals only |
| `-screen` | `live` | first screen: `live`, `runs`, `viewer`, `scopes`, `models`, `harness`, `bench` |
| `-run` | | open this run in the viewer |
| `-scope` | | the scope file for a run recorded before 0.3, which kept no scope copy |

On first start the workspace is seeded with the shipped harness, both
suites and an example loopback scope. Seeding never overwrites a file
that is already there.

## What it touches

- **Network:** the Ollama endpoint, which must be loopback, and during a
  run the scope's targets, only through the core's typed tools. The
  demo and the scenario suite use listeners on 127.0.0.1.
- **Files:** it writes only inside the workspace: new runs, scope files
  you save, and the harness when you save it. Opening a run writes
  nothing to it.
- **Hostile run directories** are bounded before display. Oversized or
  symlinked event logs are refused, and every recorded string is
  stripped of control and bidirectional-override characters and
  truncated for display. Tool output is untrusted data and is shown
  only as plain text.

## What the window will not claim

- **Decisions come from the log.** Since 0.3 the core records allow
  decisions and approvals, so a proposal is labelled by what actually
  followed it: allowed, approved, rejected by the operator, denied,
  observation or tool error recorded, claims rejected or recorded. Runs
  recorded before 0.3 have no allow events, and their proposals are
  labelled only by their results.
- **A scope copy is trusted only by hash.** A run's own `scope.json` is
  used only when its hash equals the hash recorded at run start, and a
  broken event chain is refused.
- **No host labels or roles.** Targets are the IP literals and CIDRs
  the scope file names. A CIDR is one node, and the window never invents
  hosts inside it. Beyond 16 targets the graph draws the first 16 and
  says how many it left out.
- **Claim verdicts come from the core verifier** (`Store.VerifyClaim`):
  an exact cited-observation match, or unsupported. Opening a run is not
  the same as verifying it; the Run library's Verify does that.

Authorized, isolated labs only, same as the core. Licensed under the
Apache License, Version 2.0; see [../LICENSE](../LICENSE).
