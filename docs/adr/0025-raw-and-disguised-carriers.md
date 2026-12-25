# ADR-0025: Raw IP, DNS and SSH carriers and packet looks

Status: Accepted. ADR-0005 stays: no carrier sends from an address the host
does not own.

## Context
Some networks throttle all UDP they cannot name, or block TCP connections by
server name, but let other IP protocols pass. Other tunnels offer one program
per method, each with its own loss recovery, keys and defects.

## Decision
1. **One datagram protocol.** Raw carriers only change what a packet looks
   like. Masking, pacing, FEC, Noise and multipath come from the `udp`
   transport and the session, so every carrier can be a lane beside others.
2. **faketcp** sends segments of one plausible TCP flow without its loss
   recovery. A filtered listening socket stops the kernel from answering with
   RST; no firewall rule is installed. A decoy_sni option starts the flow
   with a TLS ClientHello that names an allowed domain, for a path that blocks
   by the server name in the first bytes; the record is cover, thrown away.
3. **icmp, raw-gre, raw-esp, raw-l2tp, raw-etherip, raw-ipip, raw-6in4,
   raw-sctp, raw-mpls, raw-dccp and raw-udplite** use one implementation and a
   table of header shapes. The last three are one MPLS-in-IP packet of two
   label entries, one DCCP-Data packet, and one UDP-Lite packet; DCCP and
   UDP-Lite carry a checksum over the real addresses so a validator passes
   them. Two 16-bit
   fields of each header carry a tag, made of the port label and direction,
   and the flow. The kernel filters on both, so lanes do not read each
   other's packets.
4. **Looks.** The `udp` option `look` starts masked datagrams with the header
   of SRTP, DTLS, WireGuard, TURN, QUIC, OpenVPN, GTP-U, an NTP server reply or
   ESP in UDP. It is decoration
   and carries no security. There is no imitation of their handshakes.
5. **frag_sni** cuts the ClientHello inside the server name into two TLS
   records, beside the TCP split of `frag_bytes`.
6. **dns and ssh** carry the same session in DNS queries to our own server
   and in an SSH channel.

## Consequences
- Raw carriers need Linux and CAP_NET_RAW, faketcp CAP_NET_ADMIN too.
- NAT routers often pass only TCP, UDP and ICMP. The other protocols need
  public addresses on both ends.
- A kernel module that owns a protocol (for example `ip_gre`) may answer
  with ICMP errors. They do not disturb the carrier.
