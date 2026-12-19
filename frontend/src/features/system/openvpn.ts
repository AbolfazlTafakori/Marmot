import type { Schemas } from '@/shared/api/client';
type Profile = Schemas['UnitProfile']['profile'];

// Read only declarative point-to-point options. Never forward a file, secrets,
// shell hooks or executable directives to a panel.
export function readOpenVPN(text: string): Profile {
  const options = new Map<string, string[]>();
  const arity = new Map<string, number>([
    ['dev', 1],
    ['dev-type', 1],
    ['proto', 1],
    ['tls-client', 0],
    ['tls-server', 0],
    ['local', 1],
    ['lport', 1],
    ['remote', 2],
    ['ifconfig', 2],
    ['tun-mtu', 1],
    ['nobind', 0],
    ['tls-crypt', 1],
  ]);
  for (const [index, line] of text.split(/\r?\n/).entries()) {
    const trimmed = line.trim();
    if (!trimmed || trimmed.startsWith('#') || trimmed.startsWith(';')) continue;
    const [key, ...values] = trimmed.split(/\s+/);
    if (
      !key ||
      arity.get(key) !== values.length ||
      options.has(key) ||
      values.some((v) => !/^[-a-zA-Z0-9._:]+$/.test(v))
    )
      throw new Error(String(index + 1));
    options.set(key, values);
  }
  const first = (key: string) => options.get(key)?.[0];
  const server = options.has('tls-server');
  const role = server ? 'server' : 'client';
  const proto = first('proto');
  const local = first('local');
  const ip = server ? local : first('remote');
  const port = server ? first('lport') : options.get('remote')?.[1];
  const device = first('dev');
  const mtu = first('tun-mtu') ?? '1400';
  const peer = options.get('ifconfig')?.[1];
  const inside = first('ifconfig');
  const crypt = first('tls-crypt');
  if (
    server === options.has('tls-client') ||
    !ip ||
    !port ||
    !device ||
    !inside ||
    !peer ||
    !proto ||
    (first('dev-type') !== undefined && first('dev-type') !== 'tun') ||
    !/^[A-Za-z][A-Za-z0-9_-]{0,14}$/.test(device) ||
    !/^\d{1,5}$/.test(port) ||
    Number(port) < 1 ||
    Number(port) > 65535 ||
    !/^\d{3,4}$/.test(mtu) ||
    Number(mtu) < 576 ||
    Number(mtu) > 9000 ||
    !/^[0-9a-fA-F:.]+$/.test(ip) ||
    (!ip.includes(':') && !ip.includes('.')) ||
    (server && (options.has('remote') || options.has('nobind'))) ||
    (!server && (options.has('lport') || (local && options.has('nobind')))) ||
    (crypt !== undefined && crypt !== 'tls-crypt.key')
  )
    throw new Error();
  const family = ip.includes(':') ? '6' : '4';
  const udp = proto === 'udp' || proto === 'udp' + family;
  if (!udp && proto !== 'tcp-' + role && proto !== 'tcp' + family + '-' + role) throw new Error();
  return {
    role,
    mode: udp ? 'openvpn-udp' : 'openvpn-tcp',
    device,
    mtu: Number(mtu),
    peer,
    local: inside,
    addr: (family === '6' ? '[' + ip + ']' : ip) + ':' + port,
    ...(!server && local ? { source: local } : {}),
    ...(crypt ? { tlsCrypt: true } : {}),
  };
}
