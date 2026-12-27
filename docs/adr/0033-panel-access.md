# ADR 0033 · Confirm local access on the server

Only owners can read or write the security section. PUT on that section with operation confirm and the current If-Match confirms access from the active path. GET reports the current socket address, enrollment gaps and deadline. No forwarding header is trusted.

Originally both operations required If-Match. ADR 0035 now permits a body revision for raw PUT only. The revision in the rollback body selects the target. Operators cannot change api, alerts or entry_failover via either operation. The comparison uses parsed values with defaults. Raw validation and rollback with preview=true use the same policy. A 403 identifies the protected section. Direct filesystem edits remain an administrator responsibility.

Before changing base_path or allow_ips the server atomically writes a private side file with only the previous two values. While it exists, the config writer rejects competing changes. Timeout restores just those two fields on disk and in memory. Other edits and security revocations survive. Startup checks this file before accepting an otherwise valid configuration. Confirmation removes it under cfgMu. The default window is 60 seconds. A temporary path-scoped cookie keeps the owner signed in on the new path. Confirmation renews its scope and expires the old one. A browser leaving or closing cannot stop rollback.

ADR 0035 treats a host mismatch as a warning. A bind probe is a point-in-time check only. TLS and bind changes still require a restart. No restart endpoint is provided.
