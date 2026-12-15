# Security

Aylmeri is early software for authorized security work. Its scope checks
are deterministic Go code in the application, not operating-system
isolation; read the explicit limits in the README before relying on them.

## Reporting

Please do not put credentials, client data or real target details in
issues, scope files, evidence or reports you share. If you find a way to:

- run a built-in tool outside the scope, or after the user rejected it;
- let a scope denial reach an approval prompt, or let an approval be
  replayed onto a different action;
- get a model's words treated as authorization;
- send scope, evidence, host records or task results to a cloud model
  without the user's explicit consent for that conversation;
- make a report present an unverified claim as evidence-backed;
- escape the desktop view's containment (network access, script
  injection, or rendering model/evidence content as markup or code);

open an issue with a synthetic reproduction (loopback or documentation
addresses only) and no sensitive data.

## Design properties to preserve

- **Deterministic boundary.** `internal/scope` validates every proposed
  action against the saved scope in Go. The model never authorizes
  anything. `internal/tools` contains only five typed read-only or
  single-probe actions; there is no shell, free-form command, file path
  argument or elevated privilege.
- **Approvals fail closed.** When approvals are on, an action that passes
  the scope check waits for the user's explicit "allowed once". The
  decision is bound to a SHA-256 hash of the scope, instructions,
  sequence number and action. Errors, cancellations and mismatched
  hashes stop the action. A scope denial never reaches the approver.
- **Evidence integrity.** Imported originals are stored unchanged with
  their SHA-256 and provenance. Task artifacts are content-addressed and
  the event log is hash-chained; `Verify` rechecks both and every claim.
  The chain detects casual alteration and is not a signature.
- **Untrusted content stays data.** Model output, tool output, files and
  server replies are parsed by bounded, non-executing parsers. Attachments
  are wrapped in labelled blocks before going to a model. The interface
  builds DOM nodes only and never assigns HTML strings; Markdown is parsed
  in Go into a whitelisted tree. The web view loads embedded assets under
  a strict CSP with no network access and no listener.
- **Cloud boundary.** Every model is labelled with where it runs. Attached
  files, evidence, host records, task results and a task's scope are held
  back from a cloud model until the user agrees for that conversation.
  There is a global off switch for cloud models and no automatic fallback
  from a local model.
- **Secrets.** Connection tokens and API keys are stored in the desktop
  keyring through Secret Service and excluded from preferences, settings
  exports and logs. The debug log records request names and durations,
  never their content.
- **Tool catalogue honesty.** Aylmeri does not run outside security tools.
  The catalogue only reports whether a program is present and its package
  version; it never executes the tool to find out.

## Data and privacy

Everything Aylmeri stores is ordinary files, readable only by the user
account, under the XDG data and config directories. Conversations,
evidence and tasks are never uploaded anywhere by Aylmeri. The only
outbound connections are to the Ollama servers the user configured and,
when a task runs, to hosts and ports inside an active scope.
