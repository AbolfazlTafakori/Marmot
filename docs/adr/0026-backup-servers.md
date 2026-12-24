# ADR-0026: Automatic backup servers

Status: Accepted.

## Context
Operators add a second server abroad or in Iran that must take over without
them. Until now a standby exit took new streams only after the primary had
refused a connection or its session had expired. An exit that went silent
kept open streams for 30 s, one that worked badly was never left, and a
flapping one was chosen again at once.

## Decision
**Exits (one entry, several servers abroad)**
1. A stream whose exit goes silent before it answered is opened again through
   the next exit. Nothing the client sent was delivered before, so this
   repeats no request.
2. If an exit was silent for `failover_after`, or talks but acknowledges
   nothing because the route is cut one way, and another one answers, its
   session ends. Its clients reconnect and reach the standby. Without a
   working standby the session waits, as before.
3. Loss above `failover_loss`, or a round trip of over 600 ms and four times
   that of the standby, for 5 s demotes an exit. Good moments count half
   against bad ones. Loss is counted over all lanes of the session, since a
   bad lane is soon replaced by one without a record.
4. A failed exit leads again after `failback_after` of health. Each further
   failure within 10 minutes doubles that, up to 5 minutes. A demoted exit is
   still used if no other works.

**Entries (several servers in Iran)**
5. Clients choose the entry by a DNS name, so a node abroad moves the name.
   An entry works if its tunnel is up and, optionally, its public port
   answers. The node changes one Cloudflare record, calls a webhook, or both.
6. The name never moves when no entry works: the node itself may be cut off.
7. An entry that lost only its own path abroad relays through another one
   (ADR-0012), and its users notice nothing.

## Consequences
- Open TCP connections cannot move to another server: its address and state
  differ. They end quickly and reconnect.
- DNS moves take the time until the name expires, 60 s at Cloudflare or more
  where resolvers ignore that.
- Only one node should own a name.

## Measurements
`TestExitGuardBlackhole` on loopback with `failover_after` 2 s: the first new
stream answered through the standby after 0.5 s, stuck streams were released
after 2 s, and the primary led again after the 3 s of `failback_after`.

With three virtual machines and 80 ms between them: a primary that went
silent cost new connections 0.4 s at worst and released stuck ones after
6.2 s; one that lost 30% of its packets both ways was left after 8 s (`udp`)
or 12 s (`tcp`).
