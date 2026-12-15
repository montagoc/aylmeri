# Security

Aylmeri is early software for authorized, isolated labs. Its policy kernel
is application code, not OS isolation; see the explicit limits in the
README before relying on it.

Please do not put credentials, client data or real target details in
issues, scope files or evidence you share. If you find a scope bypass,
open an issue with a synthetic reproduction (loopback or documentation
addresses only) and no sensitive data. The same goes for any way to:

- run a tool the kernel denied or the operator did not approve;
- get a kernel denial in front of the approver;
- send scope or evidence to a model Ollama serves from another host;
- make the viewer trust a scope copy whose hash does not match the run.
