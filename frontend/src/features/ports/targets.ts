/** "443 = 10.0.0.2:443, 10.0.0.3:443" per line, both ways. */
export function formatTargets(t?: Record<string, string[]>): string {
  return Object.entries(t ?? {})
    .map(([port, list]) => `${port} = ${list.join(', ')}`)
    .join('\n');
}

/** Returns null when a line is not understood; the server checks the rest. */
export function parseTargets(text: string): Record<string, string[]> | null {
  const out: Record<string, string[]> = {};
  for (const line of text.split('\n')) {
    if (!line.trim()) continue;
    const m = /^\s*(\d{1,5})\s*=\s*(\S.*)$/.exec(line);
    const port = m?.[1];
    const list = m?.[2]?.split(/[,\s]+/).filter(Boolean) ?? [];
    if (!port || port in out || list.length === 0 || !list.every((s) => /:\d+$/.test(s))) return null;
    out[port] = list;
  }
  return out;
}
