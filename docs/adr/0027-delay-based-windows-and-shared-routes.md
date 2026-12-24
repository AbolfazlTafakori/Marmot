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
4. **TCP lanes** do the same while the kernel retransmits little. On a lossy
   path the round trip shows waiting for retransmissions, so the kernel
   controls the window there. `TCP_NOTSENT_LOWAT` keeps unsent data with the
   session.
5. **FEC** groups hold 20 packets by default, so a parity packet costs 5%. A
   group closed early gets its share of the parity. Parity counts against the
   pacing budget. The decoder drops the oldest groups.
6. **Batches.** A lane out of budget waits for a millisecond's worth. ACKs of
   a fast datagram path are 2 ms apart. A busy socket is read every 0.5 ms,
   and stream readers wake once per group of packets.

## Consequences
- At 10,000 packets a second and more, a packet may wait 1.5 ms longer.
- Several `udp` lanes to one address are not faster than one unless the
  network limits each flow. Adaptive lanes find out by themselves.
- A configured `fec.data_shards` stays as it is; 4 is no longer advisable.

## Verification
`TestLanesShareABottleneck` and `TestDatagramCongestionControl` run the real
code over a simulated bottleneck of up to 2 Gbit/s with one and four lanes:
jitter, loss, route changes, short first samples, slow links. Apart from
lanes that are idle by design they use 92-100% of it, with less than 20 ms of
queue.
