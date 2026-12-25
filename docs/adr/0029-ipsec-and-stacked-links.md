# ADR-0029: IPsec, Ethernet over IP and stacked kernel links

Status: Accepted. Extends ADR-0025 and the kernel links of ADR-0022.

## Context
Kernel links carried GRE, IPIP and their relatives in the clear. Networks that
drop protocol 47 or 4 often pass 41, 50, 97 or plain UDP, and some far ends are
routers that speak only EoIP.

## Decision
1. All kernel links are described by one `tun.Link` and one table. A mode may
   need several devices: `6to4-gre` is GRE over IPv6 between the 2002: addresses
   of both servers, on a SIT device below it.
2. `ipsec` is keyed GRE inside ESP in transport mode, AES-256-GCM. `ipsec-udp`
   puts the same ESP packets into UDP, as through a NAT. Policies are installed
   before the device: outgoing packets are blocked until there are keys, and
   incoming ones must have been encrypted.
3. Keys come from a small exchange of our own over UDP (Noise NNpsk0), not IKE.
   A static key would be unsafe: the kernel starts counting from zero after a
   restart. The client repeats the exchange every hour and as soon as the server
   says it does not know the keys. That notice is not authenticated, so it only
   starts an exchange; the present keys stay in use until new ones work.
4. The secret is a file on both ends or, in a fleet, the Diffie-Hellman result
   of both node identities. It is never sent, and it does not change with the
   generation, since a kernel link outlives generations.
5. `eoip` and `etherip` have no kernel driver. This process moves the frames
   between a TAP device and a raw socket whose filter passes only that link.
6. Two modes the kernel cannot tell apart, such as `sit` and `6to4-gre`, are
   refused between the same pair of servers.

## Consequences
Measured between two network namespaces on two ARM cores, one TCP connection:

| Mode | Mbit/s |
|---|---|
| gre, gre-ecmp, fou-ipip | 25,700-27,500 |
| bareudp, 6to4 | 20,400-23,000 |
| 6to4-gre, xgre-ipip | 3,800-4,500 |
| ipsec, ipsec-udp | 1,550 |
| eoip, etherip | 1,100 |

- With new keys every three seconds under full load, none of 800 pings was lost.
- After `kill -9` of the server the link was back in 1.0-1.2 s, of the client in
  under 0.3 s.
- IKE is not spoken: `ipsec` works between two Marmot nodes only.
- EoIP follows the published packet format. It has not been tried against a
  router yet.
- 6to4 uses the direct route between both servers. The public anycast relays
  are gone (RFC 7526).
