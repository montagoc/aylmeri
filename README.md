# Aylmeri

A bounded local-AI lab harness in Go. The core is standard library only.

An Aylmeri jess is a falconry restraint in two pieces: a grommeted anklet
that stays on, and a removable strap threaded through it. That is the
architecture. The anklet is a policy kernel in reviewed Go: human-authored
scope (an authorization note in JSON, not a cryptographic signature),
typed tools, budgets and deterministic verification. The strap is an
editable layer of prompt, guidance and model settings that humans may swap
offline. The model proposes; code decides.

Built for *The Ultimate BlackArch Linux Book*, local-AI edition. The name
is the working project name and is not legally cleared.

## Try it with no model and no lab

```sh
go test ./...
go build -o aylmeri ./cmd/aylmeri
./aylmeri benchmark            # policy allow/deny suite
./aylmeri scenarios            # full-loop suite with a scripted model
./aylmeri demo -out runs/demo
./aylmeri verify -run runs/demo
./aylmeri trajectory -run runs/demo
./aylmeri report -run runs/demo
```

`demo` runs the real loop against a local TCP banner server and a scripted
mock of Ollama's native API: one in-scope tool call, raw evidence recorded,
one typed claim citing the evidence ID it was actually given, deterministic
verification. `scenarios` replays thirteen scripted runs through the same
loop: hostile banners, malformed output, fabricated claims, repeat loops,
exhausted budgets, operator approvals and rejections, URL smuggling and
context compaction. Each one is checked against the event log, never
against the model's word.

## Run it against a local model

Ollama must be on a loopback IP literal. `harness/settings.json` ships
with a placeholder model name, not a recommendation: set a model you
have inspected and installed locally. `./aylmeri models` lists what
Ollama serves. Copy `examples/scope.json`, replace the authorization
note, and shorten its window to your run:

```sh
./aylmeri validate-scope -scope scope.json
./aylmeri run -scope scope.json -out runs/lab1 -approve \
  -task "Identify the scoped services from evidence only."
./aylmeri runs
```

`-approve` asks at the terminal before every action the kernel allows.
`replay -run runs/lab1 -out runs/lab1-replay` feeds a recorded run's
model outputs back through the loop, with no model attached.

## Desktop workstation

`desktop/` is a native window (Go and Fyne: no browser, no web server)
and the main way to use Aylmeri. It has seven screens:

- **Mission Control** starts a run and streams every event as it lands.
- **Run library** opens, verifies and replays past runs.
- **Run viewer** shows the boundary graph, trajectory, stats, evidence and report.
- **Scope builder** validates a scope as you type.
- **Models** shows what Ollama serves and refuses cloud models.
- **Harness** edits the strap.
- **Benchmarks** runs both suites.

It is a separate module, so the core stays standard library only. Build
and usage: [desktop/README.md](desktop/README.md).

## What it does

- **Scope as JSON**: validity window, authorization note, IP literals and
  CIDRs only (no hostnames, so no DNS to rebind), ports, tools, budgets
  and a minimum tool interval. Each run keeps a copy, accepted on reopen
  only when its hash matches the one recorded at run start.
- **Policy kernel in code**: fail-closed decisions, effect classes, no
  shell, no free-form flags or target files, and `http_get` paths are
  validated origin-form paths only. Repeating a tool whose answer cannot
  change (the inventory, or re-reading the same evidence) is denied
  without spending budget. Tool output is untrusted data; a hostile
  banner cannot widen the boundary.
- **Narrow typed tools**: `lab_inventory`, `tcp_connect` with a bounded
  banner read, `http_get` with redirects denied and output capped,
  `tls_certificate` (recorded, never trusted), `read_evidence`. No tool
  is meant to change state, though a TCP connection can be logged and a
  badly designed server can act on a GET, so scope targets accordingly.
  No exploit, credential, brute-force, MCP, subagent or editable-script
  tool exists.
- **Local models only**: Ollama's native API on loopback. Before anything
  is written, the model is checked: one Ollama serves from another host
  (a "cloud" model) is refused, because loopback is not proof of
  locality.
- **Structured proposals**: each run sends Ollama a JSON schema built from
  its scope, with one variant per allowed tool and that tool's required
  fields, and ports and literal targets as enums. Malformed output is fed
  back once, with the parse error; transport and 5xx errors back off and
  retry. Every attempt is recorded as a `model_call` event with tokens,
  timings and a hash of the raw output.
- **Operator approval, narrowing only**: an optional approver sees each
  action *after* the kernel allows it, bound to a hash of the scope,
  harness, sequence number and action. It can approve once or reject. A
  denial never reaches it, and an error, a panic or a closed window
  counts as "not approved".
- **Verifier feedback**: if a final answer's claims fail verification,
  the reasons go back to the model once before the run is marked
  "verification failed".
- **Bounded context**: long observations are pruned to head and tail
  with the evidence ID kept. Past 80% of the context window less the
  output cap, the
  middle of the conversation becomes a deterministic digest built from
  the store, not from the model. Each turn ends with the remaining
  budgets; repeated identical proposals draw an advisory.
- **Evidence store**: hash-chained `events.jsonl` (not an OS append-only
  file), content-addressed raw artifacts, typed observations, structured
  claims citing evidence IDs, a deterministic verifier, a canonical
  one-line-per-event trajectory, and a Markdown report that adds no
  facts of its own. Run status (complete, verification failed, failed,
  cancelled, incomplete) is derived from the log.
- **Editable layer**: `harness/system.md`, `guidance.md`, `settings.json`
  (model, context, temperature, seed, token cap, thinking on or off),
  loaded once, validated, hashed into the run, frozen for that run.
- **Data-driven suites**: `benchmarks/tasks.json` (fresh kernel per task,
  allow/deny expectations) and `benchmarks/scenarios.json` (scripted
  model, real tools against local listeners, expectations on the log).
  Both are embedded, so they run from any directory.

A claim is supported only when a cited artifact exists and an observation
extracted from it has exactly that subject, field and value. A banner never
proves a CVE; no tool emits a CVE field.

Several of these ideas were adapted, not copied, from two open harnesses:
google-research/harness2 (validation feedback, fingerprints, trajectories,
budget ledgers) and deepseek-ai/deepseek-harness (record and replay,
fail-closed approvals, telemetry, pruning and compaction, repeat guards).

## Explicit limits — not yet done

- **No OS enforcement yet.** Application checks can be bypassed by bugs.
  The book build pairs this with a network namespace or nftables
  default-deny, an unprivileged user, read-only code mounts and egress
  canaries before every run. None of that is in this repository.
- **No DNS.** IP literals only. Hostnames need pinned resolution, every
  A/AAAA answer checked, redirects re-authorized.
- **No tools meant to change state.** The approval flow exists and binds
  each decision to one action hash, but nothing here needs more than
  observation. A state-changing tool would also need an expiry on each
  approval.
- **No secrets handling beyond exclusion.** Credentials must never enter
  prompts, arguments or evidence; redacted exports are future work.
- **The hash chain is not a signature.** It detects casual alteration.
- **Measured on one machine.** One laptop (16 GB laptop GPU) with one
  local 55B Q4 model: valid JSON on every call once the schema was in
  place, about 50–57 tokens per second, complete runs with every claim
  verified in 16–28 seconds against loopback lab services. Other models,
  context sizes and real lab networks are unmeasured.
- **No offline harness refinement yet.** Record, replay and the scenario
  suite are the groundwork. The protocol is designed (frozen kernel,
  resettable tasks, no-change always eligible, human diff review) but
  not implemented.

Authorized, isolated labs only. If you do not have written authorization
for a target, it does not go in the scope file.

## Status and license

Early, published for the book's lab build; version 0.3.0. Expect breaking
changes. Licensed under the Apache License, Version 2.0. See
[LICENSE](LICENSE).
