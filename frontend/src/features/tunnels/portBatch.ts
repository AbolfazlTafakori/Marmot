import type { Schemas } from '@/shared/api/client';
type Item = Schemas['PortAddition'];
type Tunnel = Schemas['TunnelView'];

export function portBatch(text: string, protocol: Item['protocol'], services: Tunnel['services']) {
  const items: Item[] = [];
  const used = new Set(services.flatMap((s) => s.protocols.map((p) => String(s.port) + '/' + p)));
  const normalized = text.replace(/[۰-۹٠-٩]/g, (d) => String(d.charCodeAt(0) & 15)).trim();
  if (/(^|[,،])\s*([,،]|$)/.test(normalized)) return { error: 'format' as const };
  const tokens = normalized.split(/[\s,،]+/);
  for (const value of tokens) {
    const parts =
      /^([0-9]{1,5})(?:-([0-9]{1,5}))?(?:=(?:127\.0\.0\.1:)?([0-9]{1,5})(?:-([0-9]{1,5}))?)?$/.exec(value);
    if (!parts) return { error: 'format' as const };
    const start = Number(parts[1]),
      end = Number(parts[2] ?? parts[1]);
    const target = Number(parts[3] ?? parts[1]),
      last = parts[3] ? Number(parts[4] ?? parts[3]) : end;
    if (start < 1 || target < 1 || end > 65535 || last > 65535 || end < start || last < target)
      return { error: 'format' as const };
    if (end - start !== last - target) return { error: 'width' as const };
    if (items.length + end - start + 1 > 128) return { error: 'limit' as const };
    for (let port = start; port <= end; port++) {
      const targetPort = target + port - start;
      if (port === 22) return { error: 'protected' as const };
      for (const p of protocol === 'both' ? ['tcp', 'udp'] : [protocol]) {
        const key = String(port) + '/' + p;
        if (used.has(key)) return { error: 'duplicate' as const };
        used.add(key);
      }
      items.push({ port, targetPort, protocol });
    }
  }
  return { items };
}
