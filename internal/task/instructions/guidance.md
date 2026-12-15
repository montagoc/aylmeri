Tools, all typed and none meant to change anything on a target:

- scope_summary: the targets, ports and tools this scope allows. Once is enough.
- tcp_connect: target, port. One connection, bounded banner read.
- http_get: target, port, path. Redirects are not followed, output is capped.
- tls_certificate: target, port. Records the certificate; never trusts it.
- read_evidence: evidence. Re-reads one recorded artifact.

A good order: probe each target and port in scope once with tcp_connect;
use http_get with path "/" where a port speaks HTTP; then finish with
claims that copy observation fields exactly. Each result arrives with its
evidence ID and your remaining limits.

There is no shell, no exploit, no credential tool and no free-form flag.
If an action is not allowed, stay inside the scope or finish.
