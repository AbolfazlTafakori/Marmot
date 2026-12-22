# UDP pressure follow-up

**The 20,000-user target remains open.** See the [per-pair measurements](udp-pressure.csv) and [workload description](mixed-traffic.md). All runs use Linux loopback on a shared desktop. Each synthetic user holds one socket. A run expects 800,000 UDP replies across all pairs, with concurrent 32 KiB web responses and continuous downloads. The load lasts 10 seconds with 5 seconds for outstanding responses. Web delay includes generator scheduling. Percentiles cover completed samples only. Timeouts can make the remaining samples look faster.

## Reading the CSV

The suffix c means a single cold pair with 20,000 clients, origins and nodes sharing five logical CPUs and 6 GiB. The suffix d means four independent, synchronized, warmed pairs on one host with 5,000 clients per pair, 16 logical CPUs and 9 GiB total. These runs differ in warm-up and resources as well as topology. Compare within a setup. Each distributed pair expects 200,000 replies. Sum received counts and download rates across pairs. Report the range of pair percentiles instead of averaging percentiles.

- hbase uses 375a5a7. hring and verify use the ring alone.
- hcredit, hdirect and hshard are discarded trials of stream credit changes, inline UDP processing and queue sharding respectively.
- notify and repeat use e447ae7. A successful test exit checks delivery and basic progress. It imposes no latency target.
- isolated places the ring-only node pair on five CPUs and the generator and origins on eleven others. direct bypasses both nodes entirely, regardless of its topology label.

Socket counters cover the socket lifetime. Entry evictions measure discarded queued datagrams, while rejects measure receive queue refusals. Client errors count clients with an error. Counters at different layers cannot be added to infer unique lost packets.

## Findings

In the cold HTTP/2 two-lane run, replies rose from 126,739 to 256,809 across the baseline and retained builds. The latter still recorded 412,350 entry queue evictions and 81,394 entry socket drops. None of the three cold configurations completed a download block during the measurement window. The bypass control missed 1,366 replies at the origin and had 14 ms web p95. This shows a lab limitation, but leaves substantial additional delay and loss in the tunneled runs. CPU isolation alone also failed. Host contention varied, so these runs cannot establish a causal speedup or predict G9 capacity.

Replacing one item at full queue capacity took a median 60.47 ns and 145 B per operation with slice append, versus 9.058 ns and 0 B using the ring across three benchmark runs. This measures queue storage only. Payload copies, scheduling, transport and socket costs are outside that benchmark.

## Retained build under load

Each distributed run returned all 800,000 UDP replies for each topology with zero client errors. The wide variation in latency and download rate prevents a stability claim.

| Transport | Cold UDP replies | Cold web p95 (s) | Distributed run | UDP p95 (ms) | Web p95 (s) | Downloads (Mbps) |
| --- | ---: | ---: | ---: | ---: | ---: | ---: |
| http2/1x2 | 256809 | 13.25 | 1 | 335.79–470.45 | 7.58–8.43 | 17.57 |
| http2/1x2 | 256809 | 13.25 | 2 | 311.01–510.50 | 8.24–9.27 | 2.80 |
| http2/1x1 | 257040 | 12.75 | 1 | 267.82–404.21 | 8.99–9.54 | 0.23 |
| http2/1x1 | 257040 | 12.75 | 2 | 76.34–202.99 | 1.71–2.86 | 11.74 |
| tcp/1x2 | 222025 | 12.82 | 1 | 286.65–346.34 | 7.22–8.55 | 20.48 |
| tcp/1x2 | 222025 | 12.82 | 2 | 208.54–277.61 | 2.96–3.96 | 157.62 |

## Reproduction

Run from backend on Linux with a file limit of 210000 or higher. Set the CPU and memory limits externally for each scenario. The last command requires taskset and access to logical CPUs 0 through 15.

```sh
go test ./internal/session -run '^$' -bench BenchmarkDatagramQueueAtCapacity -benchmem -count=3
MARMOT_MIXED=1 MARMOT_MIXED_USERS=20000 go test -count=1 -v -run '^TestMixedTraffic$/http2/1x2' ./internal/node
sh ../scripts/mixed_distributed.sh http2/1x2 http2/1x1 tcp/1x2
MARMOT_MIXED=1 MARMOT_MIXED_USERS=20000 MARMOT_MIXED_NODE_CPUS=11-15 taskset -c 0-10 go test -count=1 -v -run '^TestMixedTraffic$/http2/1x2' ./internal/node
```
