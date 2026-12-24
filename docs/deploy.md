# Deploying a Marmot node

One node per server. The image contains the `marmot` binary and the web
panel; configuration and keys stay on the host.

## With Docker Compose

From the repository's `deploy/` directory:

```sh
# 1. Build the image (or load a released one as marmot:latest)
docker compose build

# 2. Create the config and data directories, owned by the image's user
#    (uid 65532), so the panel can save marmot.toml and its database.
mkdir -p etc data
cp etc/marmot.toml.example etc/marmot.toml     # then edit it
sudo chown -R 65532:65532 etc data

# 3. Create this node's identity; the command prints its public key,
#    which the other nodes put in their [[peers]] public_key.
docker compose run --rm marmot keygen -out /etc/marmot/identity.key

# 4. Create the first panel owner (password from stdin, at least 12 chars)
docker compose run --rm -T marmot admin create -config /etc/marmot/marmot.toml -username admin

# 5. Start
docker compose up -d
docker compose ps        # "healthy" once the node is ready
```

The panel is at `http://<server>:7443/` (or `https://` with `api.tls_cert`).

### Why these settings

| Setting | Reason |
|---|---|
| `network_mode: host` | User ports and inter-node ports are bound on the host itself, with no Docker NAT on the data path. |
| `cap_add: NET_BIND_SERVICE` | Tunneled ports such as 443 are below 1024; the binary carries the file capability, the container must allow it. |
| `cap_add: NET_ADMIN` | Socket options for paths from several local addresses. |
| `cap_drop: ALL`, `read_only`, `no-new-privileges`, non-root user | Nothing else is needed. |
| `./etc` is a directory mount | The panel replaces `marmot.toml` atomically (write + rename); that needs the directory, not a single-file mount. |
| `memory` limit | `GOMEMLIMIT` is set to 90 % of it automatically. `GOGC` can be set in `environment:`. |

## Without Docker (systemd & `deploy/install.sh`)

Run the installer on both servers (builds or downloads the single self-contained `marmot` binary with the web panel embedded via `go:embed`, configures `systemd`, and tunes Linux `sysctl` `BBR + FQ` + 32 MiB socket buffers):

```sh
sudo bash deploy/install.sh install
sudo marmot admin create -config /etc/marmot/marmot.toml -username admin -must-change
sudo systemctl enable --now marmot
```

### Two-Server Symmetric Pairing (`marmot://pair`)

1. **On Server A (e.g. Iran relay):** create the tunnel and emit Leg 1 (contains only Server A's public key, never a private seed; expires in 10 minutes, single-use):
   ```sh
   sudo marmot link create -config /etc/marmot/marmot.toml -name kharej-01 -mode reverse -stack allweather -host <IRAN_PUBLIC_IP> -ports 443,8443
   ```
2. **On Server B (e.g. Kharej):** apply Leg 1, which prints Server B's signed return link (Leg 2):
   ```sh
   sudo marmot link apply 'marmot://pair...'
   ```
3. **Back on Server A:** apply Leg 2 (or paste it into Step 4 of the Web Panel Wizard) to pin Server B's real public key and bring the `Noise IK` Session v2 bond up immediately without restarting.

To update a running node with automatic health-checked binary rollback:

```sh
sudo bash deploy/install.sh update /path/to/new/marmot
```

## Operating

| Task | Command |
|---|---|
| Check a config before applying it | `marmot check -config /etc/marmot/marmot.toml` |
| Apply an edited file without a restart | `systemctl reload marmot` (SIGHUP), or the panel's *Re-read the file* |
| Health (exit code) | `marmot health -config /etc/marmot/marmot.toml` |
| Locked out of the panel | `marmot admin passwd -username admin` or `marmot admin reset-totp -username admin` |
| Back up config, identity, panel data, certificates and tokens | `marmot backup -out /root/marmot.backup` (password from stdin or `MARMOT_BACKUP_PASSWORD`; works while the node runs) |
| Restore on an empty host | `marmot restore -in marmot.backup`, then give the files to the service's user |
| Rehearse a restore | `marmot restore -in marmot.backup -root /tmp/check` |
| Metrics | `telemetry.metrics_listen`, Prometheus format at `/metrics` |

A config that fails validation is never applied: the running one stays.
Ports that cannot be bound (held by another process) are reported with the
owning process, and everything else is applied.

## Inter-node ports and firewalls

Every `[[transport_listen]]` port must be reachable from the peers that dial
it: TCP for `tcp`, `tls`, `ws` and `grpc`, **UDP** for `quic`. A `quic`
listener with `port_range` binds every port of the range (at most 256).
QUIC paths carry their records in UDP datagrams, where FEC repairs loss
([ADR-0014](adr/0014-quic-datagram-paths-fec.md)); a firewall that allows
only TCP leaves those paths dead, and the node falls back to the TCP-based
ones. Marmot itself never changes firewall rules (ARCHITECTURE §1).

A `udp` listener ([ADR-0016](adr/0016-udp-transport.md)) needs UDP open the
same way; with `port_range` it binds every port too.

The kernel's UDP buffers limit QUIC and udp throughput. On busy nodes raise them:

```sh
sysctl -w net.core.rmem_max=7500000 net.core.wmem_max=7500000
```

## Rotating IPv6 addresses

With `local.ipv6_rotation` the node dials from addresses of its `/64` that
change every epoch, and with a peer's `ipv6_subnet` it dials addresses of
the peer's `/64` ([ADR-0018](adr/0018-ipv6-rotation-port-hopping.md)). Both
need the whole `/64` routed to the host and accepted as local (Linux):

```sh
ip -6 route add local 2001:db8:1::/64 dev lo
```

Marmot binds the source addresses with `IPV6_FREEBIND`, so they need no
`ip addr add`. On other systems a node with `ipv6_rotation` enabled refuses
to start.
