# ADR-0028: AES-256-GCM records

Status: Accepted. Extends ADR-0004 and the record layer of the protocol.

## Context
ChaCha20-Poly1305 took 22% of the processor time of a busy TCP lane. Nearly
every server computes AES-GCM in hardware, at more than twice the speed.

## Decision
1. The Noise handshake keeps its suite (25519, ChaChaPoly, BLAKE2s). A
   capability bit in the encrypted hello and welcome offers AES-256-GCM for
   the records of that path. Both ends must have hardware AES. Otherwise, and
   with older peers, records stay ChaCha20-Poly1305.
2. The AES key of a direction is SHA-256 over a label, the Noise transport
   key and an epoch. The epoch grows every 2^22 records, well inside the
   limits of GCM, and follows from the record number, so nothing is sent and
   late datagrams still open.
3. Records are put together and sealed in place, and leave in one vectored
   write. This removes two copies of every byte.

## Consequences
- The bit is inside the handshake's authenticated payload: a third party
  cannot force the other cipher.
- Record sizes on the wire do not change.
