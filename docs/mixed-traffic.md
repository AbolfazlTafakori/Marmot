## Mixed traffic acceptance test

Run from backend on isolated Linux with at least 210000 open file descriptors. The stress case is opt-in and currently **fails** on the local five-CPU, 6 GiB container. Both nodes, traffic generator and origins share the same resources and loopback. This is a whole-system overload observation, not a G9 capacity estimate.

```sh
MARMOT_MIXED=1 go test -count=1 -timeout=8m -v -run '^TestMixedTraffic$' ./internal/node
MARMOT_MIXED=1 MARMOT_MIXED_USERS=20000 go test -count=1 -timeout=8m -v -run '^TestMixedTraffic$/(tcp|http2)/(1x1|2x2)$' ./internal/node
```

Topology is tunnels x active lanes per tunnel, checked before and after the load. One continuous download per tunnel, 20% of users each sending 64-byte UDP probes at 20 Hz, remaining users requesting 32 KiB over persistent TCP every five seconds. Each simulated user holds one socket. UDP sends are independent of replies. Clients are created before the start signal, but first application traffic includes flow setup. Run length is ten seconds plus five seconds to drain replies. Latency includes generator scheduling delay and is conditional on receiving a response. These synthetic traffic patterns do not emulate an entire browser or game.

With 100 users all eight configurations passed once. With 20000 users the following two scenarios were measured with independent UDP sends. Both failed.

| Carrier | Topology | Missing UDP replies / 800000 | Namespace UDP RcvbufErrors | Web p95 received | Download Mbps per flow |
|---|---|---:|---:|---:|---|
| TCP | 1x1 | 665468 | 478275 | 11024 ms | 0 |
| HTTP/2 | 2x2 | 599983 | 580380 | 9732 ms | 0.03 and 0 |

Namespace counters cover every endpoint. Missing replies include late packets. Neither metric isolates the tunnel. Compare against direct traffic at identical offered load on separate hosts, measure per-socket drops, CPU saturation, per-flow goodput and latency under concurrent transfers before attributing a bottleneck or accepting capacity. For a single 10 Gbit/s subscriber, measure one flow separately from aggregate throughput and compare to the direct path at the same RTT and loss.
