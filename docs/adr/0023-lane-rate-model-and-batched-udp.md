# ADR-0023: Rate-model pacing, BBR lanes and batched UDP

Status: Accepted. Replaces ADR-0016 §5.

## Context
A plain `udp` lane paced at 1.25 × window / RTT and cut its window on any
loss. In simulation it used 26% of a link with 0.2% random loss. Its minimum
RTT never expired, so a lane whose route became longer kept a window that
was too small. Stream lanes used the host's congestion control, usually
CUBIC, which random loss stalls in the same way.

Every UDP flow also held 64 KiB read buffers, a port accepted any number of
flows, and a port over its rate limit slept in the loop all clients share.

## Decision
1. **Pacing.** A self-paced lane sends at the highest delivery rate of the
   last 10 round trips, probes at 1.25 and drains at 0.75. While it cruises
   over a queue it sends at 0.88 of the rate.
2. **Loss.** The window is cut only above 2% loss together with a growing
   queue, or above 15% loss. FEC and retransmission repair the rest.
3. **Minimum RTT.** After 10 s without a sample near the minimum, the lane
   drains its queue, measures again and looks for its rate again.
4. **Stream lanes** select BBR per socket on Linux when the socket would use
   `cubic` or `reno`. Any other choice of the administrator stays. User and
   target sockets are not touched. A process may select BBR if it has
   `CAP_NET_ADMIN` or the kernel lists it as allowed.
5. **UDP I/O** uses `recvmmsg`/`sendmmsg` with GRO and GSO on Linux, and
   falls back to single calls.
6. **UDP flows** hold a read buffer only while reading. A port has at most
   65,536 flows; a new one replaces a flow idle for 5 s or is refused. Over
   its rate limit a port drops datagrams and never waits.
7. **Kernel settings** go to `/etc/sysctl.d/zz-marmot.conf`: files apply in
   name order and `99-sysctl.conf` overrode the old `99-marmot.conf`. Sizes
   are floors, so a host tuned higher stays as it is.

## Consequences
- A lane that uses the whole link queues a little: requests beside a bulk
  transfer wait longer than they did when the lane left most of it unused.
- BBR and the rate model take a larger share than CUBIC on a lossy path.
- `TCP_NOTSENT_LOWAT` per lane was tried and dropped: no measurable gain.

## Measurements
`TestUDPLaneLab`, four bulk streams and one small request, `netem`, MTU
1500, one run each unless noted:

| Lane | Path | Before | After |
|---|---|---|---|
| udp | 300 Mbit/s, 80 ms | 77 Mbit/s, request p50 81 ms | 273 Mbit/s, 105 ms |
| udp | the same, 0.5% loss | 50 Mbit/s, 81 ms | 243 Mbit/s, 96 ms |
| tcp | 200 Mbit/s, 100 ms, 0.5% loss | 3 Mbit/s, 783 ms | 125 Mbit/s, 246 ms |

Mixed traffic with 5,000 and 20,000 users and memory per UDP flow are in
[scale-20000](../scale-20000.fa.md); there the change is within noise.

Run the lane lab on an isolated Linux host after shaping `lo` with `tc`:

```sh
MARMOT_UDP_LAB=1 MARMOT_LANE=tcp go test -count=1 -v -run '^TestUDPLaneLab$' ./internal/session
```
