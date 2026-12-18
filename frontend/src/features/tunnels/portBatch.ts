import type { Schemas } from '@/shared/api/client';
type Item = Schemas['PortAddition'];
type Tunnel = Schemas['TunnelView'];

export function portBatch(text: string, protocol: Item['protocol'], services: Tunnel['services']) {
  const items: Item[] = [];
  const used = new Set(services.flatMap((s) => s.protocols.map((p) => String(s.port) + '/' + p)));
  const tokens = text.trim().split(/[\s,،]+/);
  if (tokens.length > 128) return { error: 'limit' as const };
  for (const value of tokens) {
    const parts = /^([0-9]{1,5})(?:=(?:127\.0\.0\.1:)?([0-9]{1,5}))?$/.exec(value);
    if (!parts) return { error: 'format' as const };
    const port = Number(parts[1]),
      targetPort = Number(parts[2] ?? parts[1]);
    if (Math.min(port, targetPort) < 1 || Math.max(port, targetPort) > 65535)
      return { error: 'format' as const };
    if (port === 22) return { error: 'protected' as const };
    for (const p of protocol === 'both' ? ['tcp', 'udp'] : [protocol]) {
      const key = String(port) + '/' + p;
      if (used.has(key)) return { error: 'duplicate' as const };
      used.add(key);
    }
    items.push({ port, targetPort, protocol });
  }
  return { items };
}
