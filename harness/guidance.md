Tools, all typed and none meant to change state:

- lab_inventory: the scoped targets, ports and tools.
- tcp_connect: target, port. One connection, bounded banner read.
- http_get: target, port, path. Redirects are denied, output is capped.
- tls_certificate: target, port. Records the certificate; never trusts it.
- read_evidence: evidence. Re-reads one recorded artifact.

There is no shell, no exploit, no credential tool and no free-form flag.
If policy denies an action, stay inside the boundary or finish.
