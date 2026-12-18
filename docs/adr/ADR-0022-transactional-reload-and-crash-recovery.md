# ADR-0022: Transactional Reload, Operational Rollback, and Crash Recovery

- **Status:** Accepted
- **Date:** 2026-12-17
- **Context:** Round 2 Remediation (`R07`)

## Problem
Previously, `api/config_writer.go:applyConfig` persisted the candidate configuration to `marmot.toml` *before* calling `Node.Reload`, and then silently converted operational reload errors (such as port bind conflicts) into `200 OK` response `warnings`. This left a broken configuration on disk while reporting success to the operator.

## Decision
1. **Last-Known-Good (`.lkg`) + Pending Journal (`.pending`):**
   - Under `s.cfgMu`, before applying a candidate configuration, `applyConfig` atomically copies the current valid `marmot.toml` to `marmot.toml.lkg` and writes the candidate to `marmot.toml.pending`.
2. **Apply-Before-Commit with Operational Rollback:**
   - `Node.Reload(next)` is executed *before* replacing `marmot.toml`.
   - If `Node.Reload` returns an operational error (e.g. bind conflict), `.pending` is removed, runtime is rolled back to the previous running config, `marmot.toml` remains untouched, and the API returns `HTTP 409 Conflict` (`code: "reload_failed"`).
3. **Security Revocation Invariant:**
   - Rollback **never** re-grants access to a revoked peer (removed or re-keyed) or a revoked tunnel (removed or disabled). If a combined mutation both revokes access and fails an unrelated bind, `buildSafeRollbackConfig` strips the revoked peers/tunnels from the rollback snapshot and persists that sanitized config while still returning `409 reload_failed`.
4. **Idempotent Startup Crash Recovery:**
   - `RecoverConfigFile(configPath)` reconciles leftover `.pending`/`.lkg` files on startup: if `marmot.toml` is valid, stale `.pending` is removed; if `marmot.toml` is missing or corrupted, it is atomically restored from `.lkg`.
5. **Selective Reload Isolation:**
   - Unchanged tunnels (`tun-b`) retain their existing `SessionID`, TCP connections, and UDP flows with zero resets and zero reconnects during reloads or bind failures affecting sibling tunnels (`tun-a`).
