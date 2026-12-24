# ADR-0027: Delay-based windows, shared routes and cheaper FEC

Status: Accepted. Changes ADR-0014 §4, ADR-0023 §§1-3 and ADR-0024 §7.

## Context
Under the same load `udp` lanes varied threefold between runs, and four of
them queued up to 400 ms. Traces and wire counters showed the causes:

- FEC groups held 4 packets and up to 3 parity packets. The parity filled the
  path, the full path lost packets, and the loss raised the parity. Less than
  half of what was on the wire was data.
- The FEC decoder kept 512 groups and refused new ones when full, so at high
  rates nothing was rebuilt.
- Each lane took its best momentary share for the capacity. Together they
  believed in twice what the path carries.
- Each lane measured the empty path while the others kept it full.
- One round trip shorter than the path ever shows again made a lane yield to
  a queue that did not exist, down to 2 Mbit/s.
- A probe was judged one round trip before its result arrived.
- The dialing end's receive buffer held 7 ms of a 300 Mbit/s lane.

## Decision
1. **Window.** A paced lane limits its window by the queueing delay. It
   allows itself a quarter of the round trip, at least 10 ms.
2. **Base.** If a lane has given all it can and the delay stays, the queue is
   not its own. It takes the round trip it sees as the new base, at most twice
   the minimum plus 50 ms.
3. **Lanes to one address** measure the empty path together, and while there
   is a queue the sum of their estimates is held to what they deliver.
4. **TCP lanes** do the same with the round trip the kernel measures for
   single segments. Their own grows while a lost segment is sent again and
   says nothing about the queue. `TCP_NOTSENT_LOWAT` keeps unsent data with
   the session; lanes do not use MPTCP, whose listeners do not pass that
   option on.
   - BBR learns the rate only while it always has data, and until then sends
     at almost three times what it knows. The window stays open until it has
     settled or a queue shows.
   - BBR that settled on a quiet lane needs ten seconds and more to fill a
     fast path. A lane with work and without a queue makes it search again,
     less often each time that finds nothing, and never while segments are
     being sent again: the detour over another algorithm cuts the window then.
5. **FEC** groups hold 20 packets by default, so a parity packet costs 5%. A
   group closed early gets its share of the parity. Parity counts against the
   pacing budget. The decoder drops the oldest groups. Packets lost into a
   queue do not raise the parity.
6. **Batches.** A lane out of budget waits for a millisecond's worth. ACKs of
   a fast datagram path are 2 ms apart. A busy socket is read every 0.5 ms,
   and stream readers wake once per group of packets.

7. **Memory.** A connection holds a read buffer only while there is something
   to read, and stream buffers return to a pool when they run empty.

## Consequences
- At 10,000 packets a second and more, a packet may wait 1.5 ms longer.
- Several `udp` lanes to one address are not faster than one unless the
  network limits each flow. Adaptive lanes find out by themselves.
- A configured `fec.data_shards` stays as it is; 4 is no longer advisable.

## Measurements
A server with 2 ARM cores and 4 GB held both ends, the load and a path of 300
Mbit/s and 80 ms between them, kernel 6.8, one run each.

| Lanes | 8 downloads, before | after | ping beside them, before | after |
|---|---|---|---|---|
| tcp, 1 | - | 285 Mbit/s | - | 92 ms |
| tcp, 4 | 263 Mbit/s | 283 Mbit/s | 151 ms, p95 311 | 92 ms, p95 106 |
| udp, 4 | 210 Mbit/s | 253 Mbit/s | 83 ms | 86 ms |
| udp, 4, 2% loss | 69 Mbit/s | 233 Mbit/s | 82 ms | 86 ms |

20,000 connections that load a page of 24 KiB every 20 s, over 1 Gbit/s and
80 ms: none failed, and a node used 379-535 MB instead of about 1.5 GB.

At 2% loss `tcp` lanes vary: 170-251 Mbit/s with four, 165-268 with one, and
a ping of 210-310 ms, since everything waits for a lost segment. `udp` lanes
are the better choice there.

## Verification
`TestLanesShareABottleneck` and `TestDatagramCongestionControl` run the real
code over a simulated bottleneck of up to 2 Gbit/s with one and four lanes:
jitter, loss, route changes, short first samples, slow links. Apart from
lanes that are idle by design they use 92-100% of it, with less than 20 ms of
queue.
