# Aylmeri

A bounded local-AI lab harness in Go, standard library only.

An Aylmeri jess is a falconry restraint in two pieces: a grommeted anklet
that stays on, and a removable strap threaded through it. That is the
architecture. The anklet is a policy kernel in reviewed Go — human-authored
scope (an authorization note in JSON, not a cryptographic signature), typed tools, budgets, deterministic verification. The strap is an
editable layer of prompt, guidance and model settings that humans may swap
offline. The model proposes; code decides.

Built for *The Ultimate BlackArch Linux Book*, local-AI edition. The name
is the working project name and is not legally cleared.

## Try it with no model and no lab

```sh
go test ./...
go build -o aylmeri ./cmd/aylmeri
./aylmeri benchmark
./aylmeri demo -out runs/demo
./aylmeri verify -run runs/demo
./aylmeri report -run runs/demo
```

`demo` runs the real loop against a local TCP banner server and a scripted
mock of Ollama's native API: one in-scope tool call, raw evidence recorded,
one typed claim citing the evidence ID it was actually given, deterministic
verification.

## Run it against a local model

Ollama must be on a loopback IP literal. `harness/settings.json` ships
with a placeholder model name, not a recommendation: set a model you
have inspected and installed locally. Copy `examples/scope.json`,
replace the authorization note, and shorten its window to your run:

```sh
./aylmeri validate-scope -scope examples/scope.json
./aylmeri run -scope scope.json -out runs/lab1 \
  -task "Identify the scoped services from evidence only."
```

## What the MVP does

- **Scope as JSON**: validity window, authorization note, IP literals and
  CIDRs only (no hostnames, so no DNS to rebind), ports, tools, budgets
  and a minimum tool interval.
- **Policy kernel in code**: fail-closed decisions, effect classes, no
  shell, no free-form flags or target files, and `http_get` paths are
  validated origin-form paths only. Tool output is
  untrusted data; a hostile banner cannot widen the boundary; a test
  covers that case.
- **Narrow typed tools**: `lab_inventory`, `tcp_connect` with a bounded
  banner read, `http_get` with redirects denied and output capped,
  `tls_certificate` (recorded, never trusted), `read_evidence`. No tool is meant to
  change state — though a TCP connection can be logged and a badly
  designed server can act on a GET, so scope targets accordingly. No exploit, credential, brute-force, MCP, subagent or
  editable-script tool exists.
- **Local model only**: Ollama's native API on loopback, configurable
  model, context, temperature, seed and token cap, structured JSON action
  proposals, bounded retries for malformed output.
- **Evidence store**: hash-chained `events.jsonl`
  (not an OS append-only file),
  content-addressed raw artifacts, typed observations, structured claims
  citing evidence IDs, a deterministic verifier, and a Markdown report
  that adds no facts of its own.
- **Editable layer**: `harness/system.md`, `guidance.md`, `settings.json`,
  loaded once, hashed into the run, frozen for that run.
- **Data-driven benchmarks**: `benchmarks/tasks.json`, fresh kernel per
  task, allow/deny expectations.

A claim is supported only when a cited artifact exists and an observation
extracted from it has exactly that subject, field and value. A banner never
proves a CVE; no tool emits a CVE field.

## Desktop console

`desktop/` is a read-only native window (Go and Fyne, no browser and
no web server) over one recorded run: typed tools, the authorized
boundary with the policy kernel at the centre, proposals, claims,
event log, evidence and report. It is a separate module, so the core
stays standard library only, and it runs no tools and calls no model.
A run records only the scope hash, so the scope file is supplied
again and accepted only when its hash matches. Build and usage:
[desktop/README.md](desktop/README.md).

## Explicit limits — not yet done

- **No OS enforcement yet.** Application checks can be bypassed by bugs.
  The book build pairs this with a network namespace or nftables
  default-deny, an unprivileged user, read-only code mounts and egress
  canaries before every run. None of that is in this MVP.
- **No DNS.** IP literals only. Hostnames need pinned resolution, every
  A/AAAA answer checked, redirects re-authorized.
- **No tools meant to change state**, so no approval flow yet. When they arrive,
  approval must bind to the exact action hash, target, effect and expiry.
- **No secrets handling beyond exclusion.** Credentials must never enter
  prompts, arguments or evidence; redacted exports are future work.
- **The hash chain is not a signature.** It detects casual alteration.
- **Not tested on the author's operator laptop or lab yet.** Model JSON
  compliance, context size and timeouts need measurement there.
- **No offline harness refinement yet.** The protocol is designed —
  frozen kernel, resettable tasks, no-change always eligible, human diff
  review — but not implemented.

Authorized, isolated labs only. If you do not have written authorization
for a target, it does not go in the scope file.

## Status and license

Early MVP, published for the book's lab build. Expect breaking changes.
Licensed under the Apache License, Version 2.0. See [LICENSE](LICENSE).
