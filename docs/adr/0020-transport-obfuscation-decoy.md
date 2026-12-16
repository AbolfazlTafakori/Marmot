# ADR-0020: Transport obfuscation, active-probe decoy, and TLS fragmentation

Status: Accepted

## Context
Phase 4 left three L0 detectability gaps noted in `ARCHITECTURE.md` §18 and ADR-0016:
1. Plain `udp` datagrams start with a plaintext kind byte (`1`, `2`, `3`), and `kindClose` is a 1-byte datagram. Stateless DPI can match the prefix and size.
2. HTTP-based listeners (`ws`, `grpc`) return Go's default `404 page not found` on unmatched requests, which active probes fingerprint as a Go `net/http` server.
3. Stateless SNI inspection on `tls`, `ws`, and `grpc` reads the unfragmented `ClientHello` in the first TCP segment.

## Decision

### 1. Masked `udp` datagrams
`udp` listeners and endpoints accept `mask` (string secret) and `pad_max` (int `0..255`, default `32` when `mask` is set).
- Key: `blake2s-256("marmot-udp-mask-v1" || mask)`.
- Wire format when `mask` is set: `salt[12] | ChaCha20(key, salt) XOR (pad_len:u8 | payload | random_pad[pad_len])`, where `payload` is `kind:u8 | body`.
- Every datagram uses a fresh 12-byte `crypto/rand` salt. `MaxDatagramSize()` shrinks by `13 + pad_max` so every masked datagram still fits in 1,200 bytes.
- Small control datagrams (`kindClose`, `kindHandshake`) are padded up to `pad_max` so no 1-byte packets or fixed handshake sizes appear on the wire.
- When `mask` is empty, the wire format of ADR-0016 is unchanged.

### 2. Personalized active-probe decoy (`httpx`)
`ws` and `grpc` listeners use a shared `httpx.Decoy` for non-tunnel requests (configured via `decoy = "nginx" | "none"`, default `"nginx"`, and optional `decoy_seed` string).
- `Decoy` derives a deterministic `nginx` identity (version, `server_tokens`, HTML variant, `ETag`, `Last-Modified`) from `decoy_seed` (or a per-listener random seed when omitted), preventing fleet-wide enumeration from a single identical response.
- When `decoy_index = true` is set, non-tunnel `GET`/`HEAD` requests to `/` receive a `200 OK` nginx welcome page; otherwise unmatched requests receive a `404 Not Found` nginx HTML page.

### 3. `ClientHello` fragmentation (`tls`) and initial record shaping (`frame`)
`tls` endpoint options accept `frag_bytes` (`0..512`, default `0`) and `frag_delay` (duration, default `0`). When `frag_bytes > 0`, `tls.Client` wraps the TCP socket for the duration of the handshake so the first write (`ClientHello`) is split across TCP segments of at most `frag_bytes` bytes (with `TCP_NODELAY` enabled and optional inter-chunk delay), then passes subsequent writes through untouched. `ws` and `grpc` inherit this via `httpx.Dial`.
In addition, `frame.Conn` supports `SetSplash(n)` (enabled for `n = 8` on stream paths in `session`) to pad the first `n` small records into `[900..1350]` bytes inside encryption, obscuring inner TLS handshake record sizes without changing the wire format.

## Consequences
- `udp` with `mask` has no plaintext kind byte, no 1-byte close packets, and no nonce reuse across restarts.
- Active probes against `ws` and `grpc` see a per-node `nginx` server rather than Go's `http.NotFound`.
- All new options are backward compatible when omitted; existing configs and session v1/v2 protocols are unaffected.
