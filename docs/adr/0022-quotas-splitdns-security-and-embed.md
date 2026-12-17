# ADR-0022: Quotas, token-bucket rate limits, anti-leak Split-DNS, panel hardening, and single-binary embed

Status: Accepted

## Context
To complete the 1.0 production baseline on real Iran/Kharej VPS deployments, four operational capabilities remained:
1. Per-peer and per-port traffic quotas and bandwidth caps (since Marmot is panel-agnostic and intentionally unaware of proxy users).
2. Anti-leak Split-DNS and domestic direct bypass in `exit` / `hybrid` (`SOCKS5`) mode.
3. Control-plane hardening against internet scanners and default-credential reuse (`api.base_path`, forced first-login password change, and `api.require_totp`).
4. Single-binary packaging so operators deploy one `marmot` executable without managing a separate `web_root` directory.

## Decision

### 1. Per-port and per-peer quotas and rate limits
- `steering.port_quota` / `steering.port_rate_bps` and `peers[].quota` / `peers[].rate_bps` accept `config.ByteSize` values (`0` = unlimited).
- `core.RateLimiter` implements a dependency-free token-bucket limiter (`250 ms` burst, minimum `64 KiB`).
- `steering` meters TCP connections and UDP flows per port, refusing new streams and closing active ones once `bytes_in + bytes_out >= quota`, and throttling throughput to `port_rate_bps`.
- `node` enforces per-peer quotas and rate limits across both outbound (`Node.Open`, `exitOpener`) and inbound (`Node.serveSession`) user streams via `shapedStream`, exposing `quotaBytes`, `rateBps`, and `quotaExceeded` on `PeerHealth` and `PortRule`.

### 2. Anti-leak Split-DNS and domestic direct routing (`[socks5]`)
- `socks5` accepts `split_dns_listen`, `dns_upstream` (default `1.1.1.1:53`), `direct_dns_upstream` (default `9.9.9.9:53`), `direct_domains`, and `direct_cidrs`.
- Domains matching `direct_domains` and IPs matching `direct_cidrs` bypass the tunnel directly from `exitOpener`.
- When `split_dns_listen` is set, Marmot binds a local UDP DNS stub resolver: queries whose QNAME matches `direct_domains` resolve via `direct_dns_upstream`; all other queries are framed over RFC 1035 TCP (`2-byte` length prefix) and carried inside an encrypted exit stream to `dns_upstream` on the remote exit node, preventing domestic DNS leakage.

### 3. Panel security hardening (`[api]` and `store`)
- `admins.must_change_password` (schema migration 2, `-must-change` on `marmot admin create`, and `mustChangePassword` on `POST /api/v1/admins`) blocks all non-onboarding API endpoints with `403 password_change_required` until the administrator updates their password via `PUT /api/v1/auth/password`.
- `api.require_totp = true` blocks non-onboarding endpoints with `403 totp_setup_required` until TOTP 2FA is enrolled and forbids `DELETE /api/v1/auth/totp`.
- `api.base_path` mounts the entire panel and API under a secret prefix (e.g. `/p-9f4c2a`), rewriting asset paths and `window.__MARMOT_BASE__` dynamically while answering any request outside `base_path` with `httpx.Decoy` (`nginx` `404`).

### 4. Single-binary `go:embed` (`internal/webui`)
- `internal/webui` embeds the built `frontend/dist` bundle into the `marmot` binary. When `api.web_root` is empty, `api.Server` serves the embedded SPA directly from memory (`api.web_root` still overrides it when set).

## Consequences
- Every Marmot release artifact (`marmot-linux-amd64.tar.gz`, `marmot-linux-arm64.tar.gz`) is a self-contained binary with zero runtime file dependencies beyond `marmot.toml` and `identity.key`.
- Internet scanners probing the panel port when `api.base_path` is set see only a personalized `nginx` 404 response.
