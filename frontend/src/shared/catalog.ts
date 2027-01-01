import type { Schemas } from '@/shared/api/client';
import { RAW_CARRIERS, UDP_LOOKS } from './carrierLabel';
import { families, faDescriptions, faRawDescription, native } from './i18n/text/carriers';
const catalog = [...Object.entries(native), ...Object.entries(families)].map(([id, line]) => ({
  id,
  line,
  faLine: id.startsWith('raw-') ? faRawDescription(id.slice(4).toUpperCase()) : faDescriptions[id],
  managed: Object.hasOwn(families, id),
}));
const looks = ['', ...UDP_LOOKS];
const fields: Record<string, string[]> = {
  tcp: ['mask', 'tls_record', 'text', 'socks'],
  udp: ['mask', 'pad_max', 'look', 'dscp'],
  icmp: ['mask', 'pad_max'],
  ...Object.fromEntries(RAW_CARRIERS.map((id) => [id, ['mask', 'pad_max']])),
  faketcp: ['mask', 'desync', 'decoy_sni'],
  ws: ['path', 'host'],
  ssh: ['user', 'version'],
  wss: ['sni', 'path', 'host', 'frag_bytes', 'frag_sni', 'ech'],
  grpc: ['sni', 'service', 'frag_bytes', 'frag_sni'],
  tls: ['sni', 'frag_bytes', 'frag_sni', 'ech'],
  cover: ['tls', 'sni', 'path', 'chameleon', 'frag_sni', 'frag_bytes'],
  quic: ['sni', 'alpn', 'quic_obfs'],
  quicv2: ['sni', 'alpn', 'quic_obfs'],
  kcp: ['kcp_fec', 'kcp_obfs'],
  dns: ['domain', 'mask', 'pad_max'],
  tide: ['tls', 'sni'],
  http2: ['sni', 'path'],
  h2c: ['path', 'host'],
  masque: ['sni'],
  https: ['sni', 'path'],
};
export const fingerprints = ['chrome', 'firefox', 'safari', 'edge', 'ios', 'randomized', 'go'];
export const advancedOptions = [
  'tls',
  'fingerprint',
  'frag_delay',
  'frag_bytes',
  'frag_sni',
  'user',
  'version',
  'ca_pem',
  'host',
  'datagrams',
];
for (const name of ['tls', 'wss', 'grpc', 'cover', 'tide']) {
  fields[name] = [
    ...new Set([...(fields[name] ?? []), 'frag_bytes', 'frag_delay', 'frag_sni', 'fingerprint', 'ech']),
  ];
}
for (const name of ['grpc', 'cover', 'tide', 'http2', 'https']) fields[name]?.push('host');
for (const name of ['https', 'http2', 'masque']) fields[name]?.push('ca_pem');
for (const name of ['quic', 'quicv2']) fields[name]?.push('datagrams');
const alias = (c: string) =>
  (({ wss: 'ws', ws: 'ws-plain', h2c: 'http2' }) as Record<string, string>)[c] || c;
const fromEndpoint = (e?: Schemas['Endpoint']) =>
  e?.transport === 'ws'
    ? e.options?.tls === false
      ? 'ws'
      : 'wss'
    : e?.transport === 'http2' && e.options?.tls === false
      ? 'h2c'
      : e?.transport === 'ws-plain'
        ? 'ws'
        : e?.transport || 'quic';

export const peerModes = Object.keys(native).flatMap((c) =>
  c === 'kcp' ? ['kcp', 'kcp-fec'] : c === 'h2c' ? [c] : [alias(c)],
);
export const peerCarrier = (c: string) =>
  c === 'ws' ? 'wss' : c === 'ws-plain' ? 'ws' : c === 'kcp-fec' ? 'kcp' : c;
export const certificateModes = ['https', 'http2', 'masque'];
export const pairAllowed = (id: string, listeners: string[]) =>
  id !== 'h2c' && (!certificateModes.includes(id) || listeners.includes(id));
export { catalog, looks, fields, alias, fromEndpoint };

// Options consumed by each local Listen implementation. Dial fields live alongside them.
const serverTLS = ['sni', 'cert_file', 'key_file', 'ech'];
const decoy = ['decoy', 'decoy_index', 'decoy_seed'];
export const listenerOptions: Record<string, string[]> = {
  tls: serverTLS,
  tcp: ['loopback_only', 'mask', 'tls_record', 'text'],
  udp: ['mask', 'pad_max', 'look', 'dscp'],
  ws: ['path', 'tls', ...serverTLS, ...decoy],
  grpc: ['service', 'tls', ...serverTLS, ...decoy],
  cover: ['path', 'tls', 'chameleon', ...serverTLS, ...decoy],
  tide: ['tls', ...serverTLS, ...decoy],
  quic: ['alpn', 'quic_obfs', ...serverTLS],
  quicv2: ['alpn', 'quic_obfs', ...serverTLS],
  https: ['path', ...serverTLS],
  http2: ['path', 'tls', ...serverTLS],
  masque: serverTLS,
  kcp: ['kcp_fec', 'kcp_obfs'],
  dns: ['mask', 'pad_max'],
  icmp: ['mask', 'pad_max', 'ignore_ping'],
  faketcp: ['mask', 'pad_max', 'decoy_sni'],
  ssh: ['version', 'key_file'],
  ...Object.fromEntries(RAW_CARRIERS.map((id) => [id, ['mask', 'pad_max']])),
};
export const datagramTransport = (id: string) =>
  ['udp', 'quic', 'quicv2', 'masque', 'kcp', 'dns', 'faketcp', 'icmp'].includes(id) || id.startsWith('raw-');
