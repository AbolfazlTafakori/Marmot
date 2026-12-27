import { displayLabel } from '../shared/i18n/display';
// The server emits structured facts. Only a tunnel with both ends denotes a completed switch.
const text = (value) => (['string', 'number', 'boolean'].includes(typeof value) ? String(value) : '');
const sensitive =
  /mask|token|key|password|passwd|secret|authorization|cookie|credential|private|passphrase|webhook|uri|رمز|توکن|کلید/i;
export const clean = (v) =>
  text(v)
    .replace(
      /(\\?["']?(?:[\w.-]*(?:mask|token|password|passwd|secret|key|authorization|cookie|credential|passphrase)|رمز|توکن|کلید)\\?["']?\s*[:=]\s*)(?!(?:open(?=\s+(?:\/|[A-Za-z]:))|permission(?=\s+denied)|invalid|missing|unknown|expected|wrong|unsupported|malformed|mismatch|not|failed|is)\b)(?:Bearer\s+\S+|"(?:\\.|[^"\\])*"|'[^']*'|[^\s,;]+)/giu,
      '$1…',
    )
    .replace(/Bearer\s+[^\s,;]+|marmot:\/\/[^\s"']+|\bmm_[\w.-]+/gi, '…')
    .replace(
      /\b(mask|token|password|passwd|secret|passphrase)\s+(?!is\b|missing\b|invalid\b|mismatch\b|file\b|length\b)(?!"?\s*[:=])(?:".*?"|'[^']*'|[^\s,;]+)/gi,
      '$1 …',
    );
function details(data, depth = 0) {
  if (depth > 3) return '';
  if (!data || typeof data !== 'object') return clean(data);
  return Object.entries(data)
    .filter(([k]) => !sensitive.test(k) && k !== 'attrs')
    .map(([k, v]) => clean(k) + '=' + details(v, depth + 1))
    .join(' · ');
}
const allowed = new Set([
  'peer',
  'tunnel',
  'transport',
  'state',
  'reason',
  'path',
  'err',
  'error',
  'component',
  'code',
  'direction',
  'node',
]);
export const ruleFor = ({ type }) =>
  ({ 'peer.state': 'node', failover: 'failover', 'quota.exceeded': 'cap' })[type];
export function describe(event, t) {
  const { at, type } = event,
    d = event.data || {};
  const raw = Object.fromEntries(
    ['peer', 'tunnel', 'to', 'transport', 'state', 'reason', 'remote', 'path', 'direction'].map((k) => [
      k,
      clean(d[k]),
    ]),
  );
  const { peer, tunnel, to, transport, state } = raw;
  let transfer = false,
    message = clean(type),
    severity = 'info',
    detail = [
      raw.reason,
      raw.remote,
      displayLabel(raw.direction, t(false, true)),
      displayLabel(state, t(false, true)),
    ]
      .filter(Boolean)
      .join(' · ');
  switch (type) {
    case 'peer.state':
      if (state === 'up') {
        severity = 'success';
        message = t('Server ' + peer + ' connected', 'سرور ' + peer + ' وصل شد');
      } else if (state === 'down') {
        severity = 'error';
        message = t('Server ' + peer + ' disconnected', 'ارتباط با سرور ' + peer + ' قطع شد');
      }
      break;
    case 'path.state':
      if (state === 'down') {
        severity = 'warning';
        message = t(
          transport + ' path to ' + peer + ' went down',
          'یک مسیر ' + transport + ' به ' + peer + ' قطع شد',
        );
      }
      break;
    case 'failover':
      severity = 'warning';
      if (tunnel && peer && to) {
        transfer = true;
        message = t(
          'Tunnel ' + tunnel + ' switched from ' + peer + ' to ' + to,
          'تونل ' + tunnel + ' از ' + peer + ' به ' + to + ' منتقل شد',
        );
      } else if (state === 'suspect')
        message = t('Active path to ' + peer + ' is unresponsive', 'مسیر فعال ' + peer + ' پاسخ نمی‌دهد');
      else if (state === 'down')
        message = t('Active path to ' + peer + ' went down', 'مسیر فعال ' + peer + ' قطع شد');
      break;
    case 'rotation':
      message = t('Path to ' + peer + ' refreshed', 'مسیر ' + peer + ' تازه شد');
      break;
    case 'config.applied':
      severity = d.ok ? 'success' : 'error';
      message = d.ok
        ? t('Configuration applied', 'تنظیمات جدید اعمال شد')
        : t('Configuration failed', 'اعمال تنظیمات کامل نشد');
      detail = clean(d.error);
      break;
    case 'quota.exceeded':
      severity = 'warning';
      message =
        t('Quota exceeded', 'پایان سهمیه') +
        ' · ' +
        t(d.kind, { peer: 'همتا', port: 'پورت', tunnel: 'تونل' }[d.kind]) +
        ' ' +
        clean(d.id);
      break;
    case 'log': {
      message = clean(d.message);
      const level = text(d.level).toLowerCase();
      severity = level === 'warn' ? 'warning' : level || 'info';
      detail = details(
        Object.fromEntries(
          Object.entries(d.attrs || {}).filter(([key, v]) => allowed.has(key) && typeof v !== 'object'),
        ),
      );
      break;
    }
    default:
      detail = details(d);
  }
  const tone = { critical: 'red', error: 'red', warning: 'amber', success: 'green' }[severity] || 'cyan';
  return {
    at,
    type: clean(type),
    ...raw,
    node: peer || clean(d.nodeId) || 'local',
    message,
    detail,
    severity,
    tone,
    transfer,
  };
}
export function quotaChanges(previous, groups) {
  const changes = [];
  for (const [kind, rows] of Object.entries(groups)) {
    if (!rows) continue;
    const next = new Map();
    for (const row of rows) {
      const id = String(row.id ?? row.port),
        over = row.quotaExceeded ?? row.health?.quotaExceeded ?? false;
      if (previous[kind]?.get(id) === false && over === true)
        changes.push({ type: 'quota.exceeded', at: new Date().toISOString(), data: { kind, id } });
      next.set(id, over);
    }
    previous[kind] = next;
  }
  return changes;
}

export const initialFeed = (events = []) => ({ events, discarded: 0, counts: new Map() });
export function appendEvent(feed, e) {
  const events = [e, ...feed.events];
  if (events.length <= 1000) return { ...feed, events };
  const lost = events.pop();
  let counts = feed.counts;
  const down = lost.type === 'peer.state' && lost.data?.state === 'down';
  const moved = lost.type === 'failover' && lost.data?.peer && lost.data.tunnel && lost.data.to;
  if (down || moved) {
    const minute = Math.floor(Date.parse(lost.at) / 60000);
    counts = new Map(counts);
    const old = counts.get(minute) || [0, 0];
    counts.set(minute, [old[0] + Number(down), old[1] + Number(!!moved)]);
    for (const k of counts.keys()) if (k < Math.floor(Date.parse(e.at) / 60000) - 43200) counts.delete(k);
  }
  return { events, counts, discarded: feed.discarded + 1 };
}
export function discardedIncidents(counts, since) {
  let down = 0,
    moved = 0;
  for (const [minute, pair] of counts)
    if (minute >= Math.floor(since / 60000)) {
      down += pair[0];
      moved += pair[1];
    }
  return [down, moved];
}
