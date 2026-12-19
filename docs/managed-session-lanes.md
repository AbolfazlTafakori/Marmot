# Managed session lanes

Marmot can carry an authenticated v2 session over native transports and local
managed services in the same peer. The core owns path selection, joins,
replacement, health, traffic measurement and quota enforcement. The external
service still owns its protocol and lifecycle. A running service by itself
does not count as a ready path.

## Configuration

Create and start the local profiles first. Each unit must appear in the
daemon's space-separated MARMOT_MANAGED_UNITS and have a validated JSON
profile under /var/lib/marmot/profiles. Use a distinct listening port per
listener. Configure the local profile on each host independently. Pairing
links omit these listeners because the remote host has its own unit names
and addresses.

Example for an existing peer with an AWG interface and an independent
native TCP path. The AWG link addresses are 10.1.1.1 on the dialer and
10.1.1.2 on the listener. Set session.version to 2 on both hosts. Append
these endpoints under the dialer's existing peer with its public IP pool.

```toml
[[peers.endpoints]]
transport = "managed-tcp"
ports = [24001]
options = { profile = "marmot-awg@west", target = "10.1.1.2" }

[[peers.endpoints]]
transport = "tcp"
ports = [24002]
```

On the receiving host add the matching listeners at the top level.

```toml
[[transport_listen]]
transport = "managed-tcp"
port = 24001
options = { profile = "marmot-awg@east" }

[[transport_listen]]
transport = "tcp"
port = 24002
```

For two active lanes, configure the existing tunnel policy on both nodes
with target_active_lanes = 2, min_ready_lanes = 1 and max_total_lanes = 2.
Use independent carriers for redundancy. Multiple sockets on the same
underlay can fail together.

| Profile | Transport | Dial target | Listener |
| --- | --- | --- | --- |
| AWG, OpenVPN, kernel links, TUN, direct TLS or direct MASQUE | managed-tcp | Inner peer IP and fixed session port | Inner local IP on the named Linux interface |
| Vision or XHTTP | managed-tcp | Client helper's loopback addr and port | Server helper's loopback peer and port |
| Shabdiz TCP or UDP | managed-udp | Server helper's loopback peer and port | Client helper's loopback peer and port |

Only use a TUN link whose parent does not depend on the session it carries.
A managed endpoint owns its address and ignores pool rotation. A peer with
only managed endpoints needs no public IP pool. Source selection for the
outer connection belongs to the profile. A missing interface or an
incompatible address fails closed. Start the interface before binding the
listener. After changing a profile's binding or recreating a device, restart
the affected listener. Existing sockets keep their original binding.

The tunnel details show the local profile, per-path TX/RX counters and
acknowledged bytes. Path counters reset when the path is replaced. They
include session traffic and must not be added to quota usage. Quota usage
is tracked at stream and datagram boundaries. A healthy path in a second
session cannot satisfy the first session's active lane target.

## Verification scope

The managed transport tests use validated profiles and local sockets. They
exercise mixed TCP and UDP sessions, loss of either lane, replacement and
byte-for-byte echo. They do not start helper processes or provision kernel
interfaces. Verify each deployed pair under real routing, interface restarts
and load before treating it as production-tested.
