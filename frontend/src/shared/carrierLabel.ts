/** Our packets behind the header of another IP protocol. Linux only. */
export const RAW_CARRIERS = [
  'raw-gre',
  'raw-esp',
  'raw-l2tp',
  'raw-etherip',
  'raw-ipip',
  'raw-6in4',
  'raw-sctp',
  'raw-mpls',
  'raw-dccp',
  'raw-udplite',
] as const;

/** UDP packets that start with the header of a well-known protocol. */
export const UDP_LOOKS = [
  'srtp',
  'dtls',
  'wireguard',
  'turn',
  'quic',
  'openvpn',
  'gtpu',
  'ntp',
  'esp',
  'dnscrypt',
] as const;

const RAW_LABELS: Record<string, string | undefined> = {
  'raw-gre': 'GRE (raw)',
  'raw-esp': 'ESP (raw)',
  'raw-l2tp': 'L2TPv3 (raw)',
  'raw-etherip': 'EtherIP (raw)',
  'raw-ipip': 'IPIP (raw)',
  'raw-6in4': '6in4 (raw)',
  'raw-sctp': 'SCTP (raw)',
  'raw-mpls': 'MPLS (raw)',
  'raw-dccp': 'DCCP (raw)',
  'raw-udplite': 'UDP-Lite (raw)',
};

export function formatCarrierStackLabel(tr: string, opts?: Record<string, unknown>): string {
  const upper = tr.toUpperCase();
  const look = opts?.['look'];
  if (tr === 'udp' && typeof look === 'string') return `UDP (${look})`;
  if (tr.startsWith('udp-')) return `UDP (${tr.slice(4)})`;
  if (tr === 'udp') return opts?.['mask'] ? 'UDP+Mask+FEC' : 'UDP+FEC';
  if (tr === 'tls') return opts?.['frag_bytes'] ? 'TLS+Frag+Splash' : 'TLS 1.3+uTLS';
  if (tr === 'ws') return opts?.tls === false ? 'WS' : 'WSS';
  if (tr === 'kcp') return opts?.kcp_obfs ? 'KCP+Obfs' : opts?.kcp_fec ? 'KCP + FEC' : 'KCP';
  if (tr === 'grpc') return 'gRPC/H2+Decoy';
  if (tr === 'quicv2')
    return opts?.quic_obfs ? 'QUIC v2+Obfs' : opts?.datagrams === false ? 'QUIC v2 (stream)' : 'QUIC v2';
  if (tr === 'quic') return opts?.quic_obfs ? 'QUIC+Obfs' : 'QUIC+FEC';
  if (tr === 'reality') return 'VLESS+Reality';
  if (tr === 'http2') return opts?.tls === false ? 'h2c' : 'HTTP/2+TLS';
  if (tr === 'https') return 'HTTPS';
  if (tr === 'direct-ws') return 'TUN/WebSocket';
  if (tr === 'cover') return 'HTTP-Cover';
  if (tr === 'tide') return 'HTTP-Cover (split)';
  if (tr === 'tcp')
    return opts?.['text']
      ? 'TCP+Text'
      : opts?.['tls_record']
        ? 'TCP+TLS-rec'
        : opts?.['mask']
          ? 'TCP+Stealth+'
          : 'TCP';
  if (tr === 'faketcp') return opts?.['decoy_sni'] ? 'FakeTCP+SNI' : 'FakeTCP';
  if (tr === 'icmp') return 'ICMP';
  if (tr === 'dns') return 'DNS/UDP';
  if (tr === 'ssh') return 'SSH';
  return RAW_LABELS[tr] ?? upper;
}
