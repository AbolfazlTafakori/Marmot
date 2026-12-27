import type { Schemas } from '@/shared/api/client';
import { RAW_CARRIERS, UDP_LOOKS } from './carrierLabel';
const native = {
  tcp: 'Reliable byte stream · TCP connections',
  udp: 'Low-overhead datagrams · UDP packets',
  ws: 'Browser sockets · Clear HTTP upgrade',
  wss: 'Encrypted sockets · TLS with WebSocket frames',
  tls: 'Encrypted stream · TLS records',
  quic: 'Multiplexed streams · QUIC over UDP',
  quicv2: 'Version 2 handshakes · QUIC v2 over UDP',
  masque: 'Datagram proxy · HTTP/3 CONNECT',
  grpc: 'RPC stream · HTTP/2 frames',
  h2c: 'Clear multiplexing · HTTP/2 frames',
  http2: 'Stream multiplexing · TLS and HTTP/2',
  https: 'Request transport · HTTPS requests',
  kcp: 'Reliable datagrams · KCP over UDP',
  faketcp: 'Raw datagrams · TCP-shaped segments',
  icmp: 'Control messages · ICMP echo',
  dns: 'Resolver transport · DNS exchanges',
  ssh: 'Secure stream · SSH session',
  cover: 'HTTP transport · Request and response',
  tide: 'Split flow · Paired HTTP streams',
  ...Object.fromEntries(
    RAW_CARRIERS.map((n) => [n, 'Linux raw socket · ' + n.slice(4).toUpperCase() + ' IP headers']),
  ),
};
const families = {
  reality: 'VLESS service · TLS handshake',
  vision: 'VLESS flow · TLS records',
  xhttp: 'HTTP stream · Segmented requests',
  wireguard: 'Layer 3 VPN · WireGuard UDP',
  awg: 'AmneziaWG · Customized UDP',
  openvpn: 'Managed VPN · OpenVPN records',
  shabdiz: 'Managed link · Profile-defined packets',
  naive: 'Forward proxy · HTTPS CONNECT',
  gre: 'Kernel routing · GRE packets',
  '6to4': 'IPv6 transition · IPv4 protocol 41',
  vxlan: 'Layer 2 overlay · VXLAN over UDP',
  geneve: 'Virtual overlay · GENEVE over UDP',
  eoip: 'Ethernet bridge · GRE payloads',
  ipsec: 'Network encryption · ESP or NAT-T',
  ipip: 'IP encapsulation · IPv4 in IPv4',
  gretap: 'Ethernet tunnel · GRE frames',
};
const faDescriptions: Record<string, string> = {
  tcp: 'جریان بایت مطمئن · اتصال‌های TCP',
  udp: 'دیتاگرام کم‌هزینه · بسته‌های UDP',
  ws: 'سوکت مرورگر · ارتقای اتصال HTTP',
  wss: 'سوکت رمزگذاری‌شده · قاب WebSocket روی TLS',
  tls: 'جریان رمزگذاری‌شده · رکوردهای TLS',
  quic: 'چند جریان همزمان · QUIC روی UDP',
  quicv2: 'دست‌دادن نسخهٔ ۲ · QUIC v2 روی UDP',
  masque: 'پروکسی دیتاگرام · HTTP/3 CONNECT',
  grpc: 'جریان RPC · قاب‌های HTTP/2',
  h2c: 'چند جریان بدون TLS · قاب‌های HTTP/2',
  http2: 'چند جریان همزمان · TLS و HTTP/2',
  https: 'انتقال درخواست · درخواست‌های HTTPS',
  kcp: 'دیتاگرام مطمئن · KCP روی UDP',
  faketcp: 'دیتاگرام خام · قطعه‌های شبیه TCP',
  icmp: 'پیام کنترلی · پژواک ICMP',
  dns: 'انتقال از طریق نام‌گشا · تبادل DNS',
  ssh: 'جریان امن · نشست SSH',
  cover: 'انتقال با HTTP · درخواست و پاسخ',
  tide: 'جریان تفکیک‌شده · جریان‌های جفت HTTP',
  reality: 'سرویس VLESS · دست‌دادن TLS',
  vision: 'جریان VLESS · رکوردهای TLS',
  xhttp: 'جریان HTTP · درخواست‌های قطعه‌بندی‌شده',
  wireguard: 'شبکهٔ خصوصی لایهٔ ۳ · WireGuard روی UDP',
  awg: 'AmneziaWG · بسته‌های سفارشی UDP',
  openvpn: 'شبکهٔ خصوصی مدیریت‌شده · رکوردهای OpenVPN',
  shabdiz: 'لینک مدیریت‌شده · بسته‌های طبق پروفایل',
  naive: 'پروکسی مستقیم · HTTPS CONNECT',
  gre: 'مسیریابی هسته · بسته‌های GRE',
  '6to4': 'گذار به IPv6 · پروتکل ۴۱ در IPv4',
  vxlan: 'شبکهٔ مجازی لایهٔ ۲ · VXLAN روی UDP',
  geneve: 'شبکهٔ مجازی · GENEVE روی UDP',
  eoip: 'پل اترنت · محتوای GRE',
  ipsec: 'رمزگذاری شبکه · ESP یا NAT-T',
  ipip: 'کپسوله‌سازی IP · IPv4 در IPv4',
  gretap: 'تونل اترنت · قاب‌های GRE',
};
const catalog = [...Object.entries(native), ...Object.entries(families)].map(([id, line]) => ({
  id,
  line,
  faLine: id.startsWith('raw-')
    ? 'سوکت خام لینوکس · سرآیند IP برای ' + id.slice(4).toUpperCase()
    : faDescriptions[id],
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
