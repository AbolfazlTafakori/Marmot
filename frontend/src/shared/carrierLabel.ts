export function formatCarrierStackLabel(tr: string, opts?: Record<string, unknown>): string {
  const upper = tr.toUpperCase();
  if (tr === 'udp') return opts?.['mask'] ? 'UDP+Mask+FEC' : 'UDP+FEC';
  if (tr === 'tls') return opts?.['frag_bytes'] ? 'TLS+Frag+Splash' : 'TLS 1.3+uTLS';
  if (tr === 'ws') return opts?.tls === false ? 'WS' : 'WSS';
  if (tr === 'kcp') return opts?.kcp_fec ? 'KCP + FEC' : 'KCP';
  if (tr === 'grpc') return 'gRPC/H2+Decoy';
  if (tr === 'quicv2') return opts?.datagrams === false ? 'QUIC v2 (stream)' : 'QUIC v2';
  if (tr === 'quic') return 'QUIC+FEC';
  if (tr === 'cover') return 'HTTP-Cover';
  if (tr === 'tcp') return opts?.['mask'] ? 'TCP+Stealth+' : 'TCP';
  return upper;
}
