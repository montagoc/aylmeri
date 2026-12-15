# Aylmeri desktop

The read-only operator console: a native desktop window (Go and
[Fyne](https://fyne.io), no browser, no web server, no WebView) over
one recorded run. Typed tools on the left, the authorized boundary in
the centre — the written scope as a ring, the policy kernel at the
middle, one node per scope target — and the selected target, every
proposal and every claim on the right, with the event log, evidence
and report in tabs below.

It runs no tools, calls no model and makes no network connections;
the only files it reads are the run and scope you open, and it
writes nothing to them. There is no shell in it, because there is
no shell in Aylmeri. A hostile or corrupt run directory is bounded
before display: oversized or symlinked event logs are refused, and
every recorded string is stripped of control and
bidirectional-override characters and truncated for display.

This is a separate Go module on purpose. The core stays standard
library only; the GUI dependency lives here and nowhere else.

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

The view-model tests under `internal/viewmodel` import no GUI code,
so they also run on a machine without graphics headers:
`go test ./internal/...`.

## Use

```sh
./aylmeri-desktop                                  # synthetic demo
./aylmeri-desktop -run ../runs/lab1 -scope ../scope.json
```

With no flags the window shows a clearly labelled synthetic demo:
documentation addresses, evidence IDs that say `synthetic` instead
of imitating hashes, and no report, because no run is loaded.
**Open run…** in the header asks for a run directory and then its
scope file.

`-run` and `-scope` go together. A run's `run_started` event records
only the scope name, hash and authorization note — not the targets,
ports, budgets or validity window — so the scope file must be
supplied again, and it is accepted only when its hash equals the hash
recorded at run start. A wider scope file than the run actually ran
under is refused, and so is a run whose event chain is broken.
Unsupported claims are shown as unsupported, not hidden: opening a
run is not the same as verifying it.

## What the window will not claim

The display is bound by what the store records:

- **No "allowed" verdicts.** The core records `policy_denied`, never
  an allow decision. A proposal is labelled by the event that
  followed it — denied, observation recorded, tool error recorded,
  claims recorded, or no result recorded — with the recorded error
  text for denials. No kernel reason is invented.
- **Counts, not budget usage.** Proposals are not model calls
  (malformed-output retries are not recorded) and observations are
  not tool calls, so the header shows recorded counts next to the
  scope's budget limits.
- **No host labels or roles.** Targets are the IP literals and CIDRs
  the scope file names. A CIDR is one node; observations may name
  concrete subjects inside it, but the window never invents hosts.
- **Claim verdicts come from the core verifier** (`Store.VerifyClaim`):
  an exact cited-observation match, or unsupported.
- **Tool output is untrusted data** and is only ever shown in
  plain-text labels, truncated for display. The artifact on disk
  keeps every byte.

Beyond 16 targets the graph draws the first 16 and says how many it
left out, rather than pretending to be a network map. Live runs,
approvals and a run switcher are future work; approvals, when tools
that change state exist, must still go through `Kernel.Authorize`.

Authorized, isolated labs only, same as the core. Licensed under the
Apache License, Version 2.0; see [../LICENSE](../LICENSE).
