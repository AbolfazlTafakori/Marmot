# ADR-0024: Fast crash recovery and tuned windows

Status: Accepted. Extends ADR-0013 and ADR-0023. ADR-0027 changes how lanes size their windows.

## Context
A peer that crashed came back without its sessions, yet the other end tried
to resume them until the resume timeout, about 35 s. Receive windows were
fixed, so either long paths starved or many streams used much memory. Four
`udp` lanes behind one bottleneck could also settle far below its rate.

## Decision
1. **Unknown session.** A peer that refuses to resume a session it does not
   know makes the link open a new one at once.
2. **Receive windows** grow with what the reader takes in one round trip,
   and stay small for idle streams.
3. **Application-limited samples** are marked by packet number. ACK-only
   packets no longer count as proof that the lane had data to send.
4. **Startup** ends because of a full path only with evidence: loss or a
   queue. Two successful probes in a row start it again.
5. **Route changes.** If every sample of 1 s is above three times the
   minimum RTT plus 10 ms, the minimum is measured again, at most every 10 s.
6. **Pacing** holds back data only. ACKs, probes and keepalives always leave.
7. **KCP** no longer uses its own congestion control, which halves on each
   loss. The window follows the round trip instead: it grows until about
   15 ms of queue stand in front of the path.

## Consequences
- A restart of a peer costs about a second instead of 35.
- On a simulated 100 Mbit/s path of 80 ms, KCP reaches 98 Mbit/s, and
  59 Mbit/s with 1% loss. The fixed window allowed 15. The plain `udp`
  carrier remains the better choice on lossy paths: one lost KCP packet holds
  its window.
