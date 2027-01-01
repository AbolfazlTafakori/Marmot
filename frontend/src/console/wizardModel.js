import { omit } from './format';

export const clean = (o) =>
  Object.fromEntries(Object.entries(o).filter(([, v]) => v !== undefined && v !== ''));
export const service = (port) => ({
  id: 'svc-' + port,
  kind: 'port',
  port,
  targetPort: 443,
  bind: '',
  class: 'tunneled',
  protocols: ['tcp'],
});
export const member = (id, priority = 0) => ({
  peerId: id,
  role: 'exit',
  weight: 1,
  priority,
  sourceIPs: [],
});
export const serviceRules = {
  mixed: ['tcp', 'udp'],
  socks5: ['tcp', 'udp'],
  http_connect: ['tcp'],
  split_dns: ['udp'],
};
export function normalize(s) {
  if (s.kind === 'port') return s;
  const other = omit(s, 'targetPort');
  return {
    ...other,
    protocols: serviceRules[s.kind],
    bind: ['http_connect', 'mixed'].includes(s.kind) ? '127.0.0.1' : s.bind || '127.0.0.1',
  };
}
