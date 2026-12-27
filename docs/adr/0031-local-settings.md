# ADR 0031 · Local settings and listener transactions

The panel needs section edits without replacing unrelated TOML. Both overlays expose GET, POST (preview) and PUT (apply) at /config/sections/{section}. POST and PUT require If-Match, use the same validation under cfgMu and operate on the file's raw TOML tree. Unknown transport options survive. Unsupported keys outside options remain errors in the existing strict parser. Structured edits remove comments, so GET and preview identify commented files. The panel warns before the first save.

Listeners use transport plus port or range as identity, together with the file version. Operators and owners can change listeners. Viewers receive safe state only. ECH keys are generated in the controller during a transaction. The private key stays in the server configuration. Raw configuration views omit it and writes keep matching server-side material. No new wire protocol, config key or dependency is required.

A successful edit records only the section and operation in audit. Node reload failures keep the existing safe rollback semantics, including the prohibition on undoing revocations. Panel path and access-list transactions are extended in a separate decision before enabling those changes.
