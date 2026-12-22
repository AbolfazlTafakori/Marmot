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

## 20,000 active clients across four independent pairs

Run `sh ../scripts/mixed_distributed.sh` from backend on Linux. Use a high descriptor limit (210000 here). The script starts four separate test processes, each with a fresh entry, exit, origin services and 5000 sockets. Each client must complete a verified warm-up exchange. All groups start at the same Unix second. Missing the start or failing warm-up fails the run. The two configurations run sequentially. The first is TCP with one tunnel and one lane. The second uses HTTP/2 with two tunnels and two lanes each. Additional arguments such as `tcp/1x2 http2/2x1` select other combinations.

One isolated Docker container shared 16 logical CPUs and 9 GiB on an i7-11800H. Each process used GOMAXPROCS=4 unless indicated. These are separate node instances on one host. The 800000 game probes per configuration exclude warm-up. Response times include scheduling delays and up to five seconds of drain time after the ten-second send window. A pass checks correctness, delivery and progress, without a latency threshold. Downloads count only complete verified blocks delivered inside the ten-second window.

[Per-pair measurements](mixed-20k.csv) show one baseline run on cd06c7a using the new generator, synchronized start and the same origin socket tuning. The baseline had no queue instrumentation. Candidate1 and candidate2 are two runs of core 2b005ec. The rows marked central are a separate overload case with one pair, 5 logical CPUs, 6 GiB and no warm-up. The fallback rows describe a discarded experiment that continued unreliable sends on suspect lanes. Its centralized delivery was worse in both configurations.

| Distributed run | UDP replies out of 800000 | UDP p95 range in ms | Web p95 range in seconds | Combined downloads in Mbps |
|---|---:|---:|---:|---:|
| TCP baseline | 622848 | 58–71 | 1.08–2.16 | 379.09 |
| TCP candidate1 | 800000 | 204–375 | 3.43–4.48 | 746.79 |
| TCP candidate2 | 800000 | 269–314 | 3.33–4.41 | 610.98 |
| HTTP/2 baseline | 643312 | 154–168 | 0.82–1.32 | 78.68 |
| HTTP/2 candidate1 | 800000 | 260–318 | 3.05–3.94 | 111.56 |
| HTTP/2 candidate2 | 800000 | 232–272 | 2.93–4.29 | 38.37 |

The procs2 control used GOMAXPROCS=2 per pair. All probes returned, but combined download rates dropped to 0.84 Mbps for TCP and 7.03 Mbps for HTTP/2. This setting was not applied to the core.

The percentile ranges span the individual groups. They are conditional on delivery, which favors the baseline when it drops packets. All distributed probes in candidate1 and candidate2 returned, but delay increased, and HTTP/2 download rates varied strongly. A single overloaded pair still missed 524284 TCP-carried and 341912 HTTP/2-carried UDP replies and did not finish a single download block on time. That case remains a failure. No G9, internet route, hardware NIC, automatic lane choice or sustained 10 Gbit/s capacity was validated.

For diagnostics set MARMOT_MIXED_DIRECT=1 to bypass the tunnel on a single test, or MARMOT_MIXED_WARM=1 to validate all connections before measuring. Linux listener drop counters cover the socket lifetime. Session evictions and rejects count native datagrams discarded from the send queue and refused by a full receive queue. They exclude framed fallback and kernel drops. The application-level missing reply count remains the acceptance metric.


### Additional combinations on the same host

The cross rows use the retained core and the same four-process workload. Each row represents one run of four pairs. Host load varied across runs, so individual rate differences cannot be attributed to lane count alone.

| Transport | Tunnels x lanes per pair | UDP replies out of 800000 | UDP p95 range in ms | Web p95 range in seconds | Combined downloads in Mbps |
|---|---|---:|---:|---:|---:|
| TCP | 1x2 | 778015 | 1037–1187 | 10.35–10.48 | 1.57 |
| TCP | 2x1 | 800000 | 313–413 | 8.82–9.32 | 3.46 |
| TCP | 2x2 | 800000 | 419–536 | 7.49–8.45 | 6.92 |
| HTTP/2 | 1x1 | 776494 | 564–1061 | 10.30–11.04 | 0.47 |
| HTTP/2 | 1x2 | 626582 | 2087–2383 | 10.93–10.95 | 0.53 |
| HTTP/2 | 2x1 | 800000 | 241–353 | 6.70–8.05 | 3.06 |

Combining these six cases with the two repeated cases, five of eight configurations completed the observed 20000-client runs without missing UDP replies. This is not a reliability percentage. In HTTP/2 1x2 the four entry sessions evicted 92850 outgoing datagrams and listener drops were also present. Reducing the queue losses by buffering trades against response time. The results do not justify automatically adding lanes on congestion.

See the [UDP pressure follow-up](udp-pressure.md) for the ring queue measurements, repeated runs and CPU isolation procedure.
