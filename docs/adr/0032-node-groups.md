# ADR 0032 · Independent node settings
Extend the local section resource to seven allow-listed groups. Apply only submitted keys, with dotted names for the three rotation fields. Null removes an override. The effective values and defaults are produced by the node parser and ApplyDefaults. Zero on a defaulted numeric field retains the core's existing semantics. Session version is read-only. Operators can preview and apply. Viewers may inspect only these fields.

Require explicit confirmation for PROXY v2 and non-loopback SOCKS. Local address ownership is checked against interface addresses and their configured IPv6 networks. Unsupported delegated networks without a matching on-link prefix require host provisioning first. Validate relay references against known peers. No remote writes.
