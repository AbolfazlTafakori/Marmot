# ADR 0035 · Panel upgrade and certificate validation

PUT /config uses the current If-Match revision or the document version when the header is absent. Two supplied revisions must agree. Missing preconditions return 428, stale or conflicting versions return 409. POST /config/rollback, including preview, still requires If-Match because its body identifies the target. Older clients must read the current revision and send that header before rollback.

An owner can change from an IP or proxy to a different DNS name. When either TLS file changes, verify readability, the pair and validity dates. A host mismatch is an advisory. Show the public names and suggested post-restart URL. Never return file contents. A section read exposes explicit key names separately from effective values to support resetting an explicitly stored default.
