// Numbers, directions and request text as the console shows them.

/** A count inside prose: Persian digits in Persian. Codes and units stay Latin. */
export function count(n: number | null | undefined, fa: boolean) {
  if (n == null) return '—';
  return fa ? new Intl.NumberFormat('fa-IR', { useGrouping: false }).format(n) : String(n);
}

/** Keeps a value's own direction when it is joined into a sentence. */
export const isolate = (s: string) => '\u2068' + s + '\u2069';

/** How long the node has been up, in prose. */
export function uptime(sec: number, fa: boolean) {
  const parts: [number, string][] = [
    [Math.floor(sec / 86400), fa ? 'روز' : 'd'],
    [Math.floor(sec / 3600) % 24, fa ? 'ساعت' : 'h'],
    [Math.floor(sec / 60) % 60, fa ? 'دقیقه' : 'm'],
  ];
  return parts.map(([n, unit]) => count(n, fa) + (fa ? ' ' : '') + unit).join(fa ? ' و ' : ' ');
}

const requestLine = /^(GET|HEAD|POST|PUT|PATCH|DELETE) /;

/**
 * Splits an API mirror into the lines that stay visible and whether a body is
 * worth hiding behind a control. Plain shell commands are never split.
 */
export function requestView(text: string) {
  const lines = text.split('\n');
  const body = requestLine.test(text) && lines.some((l) => l.startsWith('{') || l.startsWith('['));
  return { body, short: body ? lines.filter((l) => requestLine.test(l)).join('\n') : text };
}

/** The session the viewer is using comes first; the rest stay newest first. */
export function currentFirst<T extends { current?: boolean; created: number }>(rows: T[]) {
  return [...rows].sort((a, b) => Number(!!b.current) - Number(!!a.current) || b.created - a.created);
}

/** A copy without the named keys, for request bodies the API would refuse them in. */
export function omit<T extends object, K extends string>(value: T, ...keys: K[]) {
  return Object.fromEntries(
    Object.entries(value).filter(([key]) => !(keys as string[]).includes(key)),
  ) as Omit<T, K>;
}
