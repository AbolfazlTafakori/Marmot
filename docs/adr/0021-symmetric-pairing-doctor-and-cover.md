# ADR-0021: Symmetric pairing links, Path Lab diagnostics, TCP masking, and HTTP cover

Status: Accepted

## Context
Following Phase 4 and ADR-0020, deploying a two-server tunnel still required manual key generation, copying public keys, and writing TOML on both machines. Operators also lacked a built-in diagnostic benchmark to compare carriers end-to-end (`Noise IK` handshake + in-session RTT/jitter/loss) or verify Linux kernel `sysctl` settings (`bbr`, `fq`, socket buffers). Finally, two additional L0 stream carriers (`tcp` outer stream masking and an `HTTP/1.1` chunked NDJSON cover transport) were added alongside staggered parallel dial racing.

## Decision

### 1. Symmetric `marmot://pair` public-key exchange (`internal/link`)
- Every node generates and retains its own Ed25519 identity key (`ADR-0004`); private keys or seeds **never** travel inside pairing URIs.
- **Leg 1 (`A -> B`):** The initiator creates an awaiting peer slot with `public_key = "pending"` (accepted by `config.Validate` with a warning; skipped by `Acceptor`, `peerLink.run`, and `doctor` until bound) and issues an Ed25519-signed URI `marmot://pair.<base64url(json)>.<base64url(sig)>` carrying `InitiatorID`, `InitiatorKey`, `InitiatorAddrs`, `TargetID` (slot name), `Topology`, `Listeners`, `Nonce`, and `IssuedAt`.
- **Leg 2 (`B -> A`):** Applying Leg 1 imports `A` with `A`'s real public key (never mutating `B`'s `node.id` or `identity_key_file`) and emits a signed reply URI (`reply = true`, `target = A.id`, `slot = Leg1.target`) carrying `B`'s real `Node.ID`, `PublicKey`, and active listeners (or `topo = "reverse_ack"` when `B` is an outbound-only reverse dialer).
- **Completion on `A`:** Applying Leg 2 verifies `target == A.id`, resolves the exact pending `slot` (supporting multiple concurrent pending wizards and rejecting duplicate peer ID collisions), renames the slot and any `steering.port_peers` references to `B`'s real `Node.ID`, and hot-reloads `Acceptor`/`peerLink` so the `Noise IK` session comes up without restarting either daemon.
- **TTL, replay guard, and secret hygiene:** `ParseURIAt` rejects links older than `10m` or skewed more than `2m` into the future. The panel API tracks consumed `SHA-256` envelope digests (`ReplayKey`) to enforce single-use links within the TTL window, and strips `mask` / `pad_max` options from stored configuration history snapshots (`history/*.toml`), re-hydrating unchanged listener/endpoint secrets on rollback.

### 2. Path Lab (`internal/doctor`) and kernel optimizer
- `doctor.Probe` dials configured peer candidates concurrently, runs a real `session.Dial` (`Noise IK` + `Session v2`) probe with in-session `PING`/`PONG` measurements, and ranks carriers by composite RTT/jitter/loss score (`marmot doctor` CLI and `POST /api/v1/node/doctor`).
- `doctor.TuneKernel` inspects and optionally applies Linux `sysctl` settings (`bbr`, `fq`, `32 MiB` socket buffers, `tcp_notsent_lowat`, `tcp_fastopen`, `fs.file-max`).

### 3. Stream masking (`tcp`), `cover` transport, `TypeData` splash, and dial racing
- `tcp` accepts `mask` (directional `ChaCha20` XOR stream derived via `BLAKE2s` from a random per-direction nonce + initial random handshake padding). Security remains inside `Noise IK`; `mask` only removes plaintext prefixes on raw TCP paths.
- `cover` wraps a full-duplex byte stream inside `HTTP/1.1` chunked NDJSON requests/responses behind `httpx.Decoy`. Because base64-encoded ciphertext inside fixed JSON fields has limited entropy disguise against statistical ML classifiers, `cover` is treated as an auxiliary decoy-backed HTTP carrier rather than a primary stealth replacement for `tls` (`uTLS` + `frag_bytes`) or masked `udp`.
- `frame.Conn` applies `SetSplash(8)` padding (`[900..1350]` bytes) strictly to `TypeData` records so path control frames (`PING`, `PONG`, `ACK`, `CLOSE`) remain unpadded.
- `peerLink.establish` races up to `3` distinct candidates staggered by `1s`, deduplicating in-flight candidate keys and draining all in-flight results on cancellation.

## Consequences
- CLI (`marmot link create` / `marmot link apply`) and Web Panel (`POST /api/v1/tunnels/wizard` / `POST /api/v1/tunnels/join`) share identical symmetric public-key semantics with zero private key exposure.
- Expired or replayed pairing URIs are rejected, and transport `mask` secrets are excluded from config history snapshots and logs.
