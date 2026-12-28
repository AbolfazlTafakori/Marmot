import { SharedGrant } from './Shared';
import { Certificates } from './Certificates';
import { Updates } from './Updates';
import { CarrierTrials } from './CarrierTrials';
import { IncidentRules } from './IncidentRules';
import { ServiceRestart } from './Restarts';
import { LiveLogs } from './LiveLogs';
import { Security, accessURL, movePanel } from './Security';
import { NodeSettings } from './NodeSettings';
import { displayLabel, panelDate } from '@/shared/i18n/display';
import { diagnosticStatus, diagnosticFields, hintFa } from './diagnostics';
import { describe, discardedIncidents } from './events';
import { useDraft } from './drafts';
import { Grants, Sessions } from './AccessControl';
import { useEffect, useRef, useState } from 'react';
import { useQueries, useQuery } from '@tanstack/react-query';
import {
  Activity,
  ChevronRight,
  Pause,
  Play,
  Download,
  FileChartColumn,
  Gauge,
  Stethoscope,
  History,
  Settings,
  ScrollText,
  Lock,
  ShieldCheck,
  SlidersHorizontal,
  Network,
} from 'lucide-react';
import {
  usePanel,
  Box,
  B,
  Icon,
  Mirror,
  Dot,
  Field,
  ErrorBox,
  Empty,
  Load,
  Tabs,
  Toggle,
  Diff,
  Skeleton,
  Meter,
  Rates,
  useTask,
  useFilter,
  useGet,
  get,
  command,
  esc,
  quote,
  bytes,
  save,
  sum,
  csv,
  demo,
  When,
  Disclosure,
} from './kit';
import { count, uptime } from './format';
import { auditLabel, optionLabel } from './labels';
import { Quota } from './Inventory';
import { SettingsPage } from '@/features/settings/SettingsPage';
import { EntryFailoverCard } from '@/features/settings/EntryFailoverCard';
import { AlertsCard } from '@/features/settings/AlertsCard';
import { AdminsPage } from '@/features/admins/AdminsPage';
import { ManagedUnits } from '@/features/system/ManagedUnits';
import { PortsPage } from '@/features/ports/PortsPage';

export function Sentinel({ compact = false }) {
  const { t, write } = usePanel(),
    [tab, pick] = useState('events');
  if (compact || !write) return <EventList compact={compact} />;
  return (
    <div className="stack">
      <Tabs
        items={[
          ['events', t('Events', 'رویدادها')],
          ['logs', t('Log', 'لاگ')],
        ]}
        value={tab}
        on={pick}
      />
      {tab === 'logs' ? <LiveLogs /> : <EventList />}
    </div>
  );
}
function EventList({ compact = false }) {
  const { t, go, events, discarded, online, nodes, refresh } = usePanel(),
    [freeze, hold] = useState(null),
    [node, N] = useState(''),
    [level, L] = useState('');
  const list = (freeze || events).map((e) => describe(e, t)),
    { rows, tools, reset, filtered } = useFilter(
      list.filter((e) => (!node || e.node === node) && (!level || level === e.tone)),
      'sentinel',
      (e) => Object.values(e).join(' '),
    ),
    narrowed = !!(node || level || filtered || freeze);
  return (
    <Box
      icon={Activity}
      title={t('Sentinel log', 'گزارش رویدادها')}
      cls="sentinel"
      tools={
        <>
          <Dot tone={online && !freeze ? 'green' : 'amber'}>
            {freeze ? t('Paused', 'مکث') : online ? t('Live', 'زنده') : t('Offline', 'قطع')}
          </Dot>
          <div className="spacer" />
          {compact ? (
            <B kind="link" onClick={() => go('logs')}>
              {t('View all', 'نمایش همه')}
              <ChevronRight />
            </B>
          ) : (
            <Icon
              label={freeze ? t('Resume', 'ادامه') : t('Pause', 'مکث')}
              i={freeze ? Play : Pause}
              onClick={() => hold(freeze ? null : events)}
            />
          )}
        </>
      }
    >
      {!compact && (
        <div className="bar wrap pad controls">
          <Field
            label={t('Source', 'منبع')}
            value={node}
            on={N}
            opts={[
              ['', t('All nodes', 'همه')],
              ...new Set([...nodes.map((n) => n.id), ...list.map((e) => e.node)]),
            ]}
          />
          <Field
            label={t('Severity', 'اهمیت')}
            value={level}
            on={L}
            opts={[
              ['', t('All levels', 'همه')],
              ['red', t('Critical', 'خطا و بحرانی')],
              ['amber', t('Warning', 'هشدار')],
              ['cyan', t('Info', 'اطلاع')],
              ['green', t('Success', 'موفق')],
            ]}
          />
          {tools}
        </div>
      )}
      {!compact && discarded > 0 && (
        <small className="pad">
          {t('Older events removed', 'رویدادهای قدیمی حذف‌شده')} · {count(discarded, t(false, true))}
        </small>
      )}
      {(compact ? rows.slice(0, 5) : rows).map((e, i) => (
        <div className="event" data-type={e.type} data-level={e.severity} key={e.at + i}>
          <time>
            <When at={e.at} options={{ timeStyle: 'medium', hour12: false }} />
          </time>
          <Dot tone={e.tone}>{e.message}</Dot>
          <span className="muted">
            {[displayLabel(e.severity, t(false, true)), e.detail].filter(Boolean).join(' · ')}
          </span>
          <bdi>{e.node === 'local' ? t('local', 'محلی') : e.node}</bdi>
        </div>
      ))}
      {!rows.length && (
        <Empty
          title={
            narrowed ? t('No matching events', 'رویدادی پیدا نشد') : t('No events yet', 'هنوز رویدادی نیست')
          }
          hint={
            narrowed
              ? undefined
              : t(
                  'Connections, failovers and configuration changes appear here as they happen.',
                  'وصل و قطع، انتقال مسیر و تغییر تنظیمات هم‌زمان اینجا دیده می‌شوند.',
                )
          }
          on={
            narrowed
              ? () => {
                  N('');
                  L('');
                  reset();
                  hold(null);
                  refresh();
                }
              : undefined
          }
          action={t('Reset filters', 'بازنشانی')}
        />
      )}
    </Box>
  );
}
function Plot({ points }) {
  const max = Math.max(1, ...points.flatMap((p) => [p.bytesIn, p.bytesOut])),
    [hover, set] = useState(null),
    { t } = usePanel();
  const x = (i) => (i * 850) / Math.max(1, points.length - 1),
    y = (v) => 202 - (184 * v) / max,
    idx = Math.min(hover ?? points.length - 1, points.length - 1),
    p = points[idx],
    stamp = { month: 'short', day: 'numeric', hour: '2-digit', minute: '2-digit' },
    date = (v) => <When at={v.t} options={stamp} />;
  return (
    <div dir="ltr" className="plot">
      <div className="tools">
        <small>{date(p)}</small>
        <Dot tone="cyan">{bytes(p.bytesIn)}</Dot>
        <Dot tone="purple">{bytes(p.bytesOut)}</Dot>
      </div>
      <svg
        viewBox="0 0 850 215"
        preserveAspectRatio="none"
        tabIndex={0}
        role="slider"
        aria-label="Traffic history"
        aria-valuenow={idx}
        aria-valuemax={points.length - 1}
        aria-valuetext={
          panelDate(p.t, t(false, true), stamp) + ' ' + bytes(p.bytesIn) + ' / ' + bytes(p.bytesOut)
        }
        onKeyDown={(e) => {
          if (e.key === 'ArrowRight' || e.key === 'ArrowLeft') {
            e.preventDefault();
            set(Math.min(points.length - 1, Math.max(0, idx + (e.key === 'ArrowRight' ? 1 : -1))));
          }
        }}
        onPointerMove={(e) => {
          const b = e.currentTarget.getBoundingClientRect();
          set(Math.round((points.length - 1) * Math.min(1, Math.max(0, (e.clientX - b.left) / b.width))));
        }}
      >
        {[0, 1, 2, 3, 4].map((v) => (
          <path key={v} d={'M0 ' + (202 - 46 * v) + 'h850'} stroke="var(--line)" strokeDasharray="4 4" />
        ))}
        {['bytesIn', 'bytesOut'].map((key, i) => {
          const d = 'M' + points.map((r, j) => x(j) + ',' + y(r[key])).join('L');
          return (
            <g className={i ? 'purple' : 'cyan'} key={key}>
              <defs>
                <linearGradient id={key} x2="0" y2="1">
                  <stop stopColor="currentColor" stopOpacity=".35" />
                  <stop offset="1" stopColor="currentColor" stopOpacity=".01" />
                </linearGradient>
              </defs>
              <path fill={'url(#' + key + ')'} d={d + 'V202H0Z'} />
              <path
                d={d}
                stroke="currentColor"
                fill="none"
                strokeWidth="2"
                vectorEffect="non-scaling-stroke"
              />
              <circle cx={x(idx)} cy={y(p[key])} r="4" fill="currentColor" />
            </g>
          );
        })}
        <path d={'M' + x(idx) + ' 4v198'} stroke="currentColor" opacity=".45" />
      </svg>
      <div className="bar">
        <small>{date(points[0])}</small>
        <small>{date(points.at(-1))}</small>
      </div>
    </div>
  );
}
const spans = { '1h': 3600, '24h': 86400, '7d': 604800, '30d': 2592000 };
export function Traffic() {
  const {
      t,
      page,
      status,
      nodes,
      tunnels,
      peers,
      rates,
      events,
      counts,
      open,
      go,
      write,
      refresh,
      online,
      lastSample,
    } = usePanel(),
    report = page === 'reports';
  const [period, P] = useState('24h'),
    [scope, S] = useState('node'),
    [kind, K] = useState('tunnel'),
    steering = useGet('/steering', true, 'steering', 15000),
    ports = steering.data?.ports || [],
    [group, id] = scope.split(':'),
    tun = tunnels.find((r) => r.id === id);
  const root = '/stats/traffic?range=' + period;
  const historyPath =
      '/console/history?range=' +
      period +
      (group === 'fleet' ? '&node=' + esc(id) : group === 'tunnel' ? '&tunnel=' + esc(id) : ''),
    samples = useGet(historyPath, report || group === 'tunnel' || group === 'fleet', historyPath, 60000),
    direct = group === 'tunnel' && !demo && samples.data?.points != null;
  const paths =
    direct || group === 'fleet'
      ? [historyPath]
      : group === 'tunnel'
        ? [...new Set((tun?.members || []).map((m) => root + '&peer=' + esc(m.peerId)))]
        : [root + (group === 'node' ? '' : '&' + group + '=' + esc(id))];
  const q = useQuery({
    queryKey: ['series', ...paths],
    queryFn: async () => {
      const res = await Promise.all(paths.map((p) => get(p))),
        map = new Map();
      for (const r of res)
        for (const v of r.points || []) {
          const old = map.get(v.t) || { t: v.t, bytesIn: 0, bytesOut: 0 };
          old.bytesIn += v.bytesIn;
          old.bytesOut += v.bytesOut;
          map.set(v.t, old);
        }
      return [...map.values()].sort((a, b) => a.t.localeCompare(b.t));
    },
    refetchInterval: 60000,
  });
  const missingHistory = samples.error?.status === 404,
    points = q.data || [],
    rx = sum(points, (p) => p.bytesIn),
    tx = sum(points, (p) => p.bytesOut);
  const [pastDown, pastMoves] = discardedIncidents(counts, Date.now() - spans[period] * 1000);
  const windowEvents = events
      .filter((e) => Date.now() - Date.parse(e.at) <= spans[period] * 1e3)
      .map((e) => describe(e, t)),
    incidents = windowEvents.filter((e) => e.type === 'peer.state' && e.state === 'down'),
    swaps = windowEvents.filter((e) => e.transfer);
  const ranks = useQueries({
    queries: report
      ? peers.slice(0, 50).map((p) => ({
          queryKey: ['series', root + '&peer=' + esc(p.id)],
          queryFn: () => get(root + '&peer=' + esc(p.id)).then((a) => a.points || []),
          staleTime: 60000,
        }))
      : [],
  });
  const top = ranks
    .flatMap((r, i) =>
      r.data
        ? [
            {
              id: peers[i].id,
              bytesIn: sum(r.data, (p) => p.bytesIn),
              bytesOut: sum(r.data, (p) => p.bytesOut),
            },
          ]
        : [],
    )
    .sort((a, b) => usedTotal(b) - usedTotal(a));
  function usedTotal(o) {
    return o.bytesIn + o.bytesOut;
  }
  const list = kind === 'tunnel' ? tunnels : kind === 'peer' ? peers : ports;
  const { rows, tools, reset, filtered } = useFilter(list, 'usage-' + kind, (r) =>
    [r.id, r.name, r.port].join(' '),
  );
  const modeTitle = t('Traffic history', 'تاریخچهٔ ترافیک');
  return (
    <div className="stack">
      <Box
        title={modeTitle}
        icon={Activity}
        tools={<Tabs items={Object.keys(spans)} value={period} on={P} />}
      >
        <div className="pad stack">
          <div className="bar wrap controls">
            <Field
              label={t('Scope', 'محدوده')}
              value={scope}
              on={S}
              opts={[
                ['node', t('Node', 'سرور') + ' · ' + status.nodeId],
                ...nodes
                  .filter((n) => !n.local && (demo || n.resources))
                  .map((n) => ['fleet:' + n.id, t('Node', 'سرور') + ' · ' + n.id]),
                ...tunnels.map((r) => ['tunnel:' + r.id, t('Tunnel', 'تونل') + ' · ' + r.id]),
                ...peers.map((r) => ['peer:' + r.id, t('Peer', 'همتا') + ' · ' + r.id]),
                ...ports.map((r) => ['port:' + r.port, 'Port ' + r.port]),
              ]}
            />
            <div className="tools noprint">
              <B
                icon={Download}
                disabled={!points.length}
                onClick={() =>
                  csv(
                    points.map((p) => ({ ...p, scope, period })),
                    'traffic-' + period,
                  )
                }
              >
                CSV
              </B>
              {report && (
                <B icon={FileChartColumn} onClick={() => window.print()}>
                  PDF
                </B>
              )}
            </div>
          </div>
          {missingHistory && (
            <small>
              {t(
                'Install the console extension for resource and tunnel history.',
                'تاریخچهٔ منابع و تونل به افزونهٔ پنل نیاز دارد.',
              )}
            </small>
          )}
          {group === 'tunnel' && !direct && (
            <small className="amber">
              {t(
                'Sum of member histories. Traffic shared with other tunnels is included.',
                'مجموع همتاها شامل ترافیک تونل‌های مشترک است.',
              )}
            </small>
          )}
          <div className="totals">
            {[
              [t('Inbound', 'ورودی'), rx, 'cyan'],
              [t('Outbound', 'خروجی'), tx, 'purple'],
              [t('Total', 'مجموع'), rx + tx, ''],
            ].map(([n, k, c]) => (
              <div key={n}>
                <small>{n}</small>
                <strong className={c} dir="ltr">
                  {points.length ? bytes(k) : '—'}
                </strong>
              </div>
            ))}
          </div>
          {!(group === 'fleet' && missingHistory) && (
            <Load q={q}>
              {points.length ? (
                <Plot points={points} />
              ) : (
                <Empty
                  title={t('No samples in this period', 'داده‌ای در این بازه نیست')}
                  hint={t(
                    'Traffic is sampled while the node runs. Try a longer period.',
                    'تا وقتی سرور روشن است ترافیک ثبت می‌شود. بازهٔ بلندتری را انتخاب کنید.',
                  )}
                />
              )}
            </Load>
          )}
          <Mirror text={paths.map((p) => command(p)).join('\n')} />
        </div>
      </Box>
      {report ? (
        <>
          <div className="columns">
            <Box
              title={t('Top talkers', 'بیشترین مصرف')}
              tools={
                <B onClick={() => csv(top, 'top-' + period)} disabled={!top.length}>
                  CSV
                </B>
              }
            >
              <div className="pad stack">
                {ranks.some((r) => r.isPending) && <Skeleton />}
                {ranks.some((r) => r.error) && (
                  <ErrorBox e={ranks.find((r) => r.error).error} retry={refresh} />
                )}
                {peers.length > 50 && <small>{t('First 50 peers', '۵۰ همتای نخست')}</small>}
                {top.slice(0, 10).map((p) => (
                  <div key={p.id}>
                    <div className="bar">
                      <b>{p.id}</b>
                      <small dir="ltr">
                        ↓ {bytes(p.bytesIn)} · ↑ {bytes(p.bytesOut)}
                      </small>
                    </div>
                    <Meter n={usedTotal(p)} max={usedTotal(top[0])} />
                  </div>
                ))}
                {!peers.length && (
                  <Empty
                    title={t('No traffic by peer yet', 'هنوز مصرفی برای همتاها نیست')}
                    action={t('Manage peers', 'مدیریت همتاها')}
                    on={() => go('peers')}
                  />
                )}
              </div>
            </Box>
            <Box title={t('Availability & incidents', 'دسترسی و رخدادها')}>
              <div className="pad stack">
                <small>{t('Controller uptime', 'زمان فعالیت کنترل‌کننده') + ' · ' + status.nodeId}</small>
                <strong className="bigNumber">
                  <bdi>{uptime(status.uptimeSec, t(false, true))}</bdi>
                </strong>
                {samples.data?.samples > 0 ? (
                  <>
                    <small>
                      {group === 'tunnel'
                        ? t('Tunnel readiness', 'آمادگی تونل')
                        : t('Node readiness', 'آمادگی سرور')}{' '}
                      · {period}
                    </small>
                    <strong className="bigNumber green" dir="ltr">
                      {((100 * samples.data.ready) / samples.data.samples).toFixed(2)}%
                    </strong>
                    <small>
                      <bdi>
                        {count(samples.data.ready, t(false, true))} /{' '}
                        {count(samples.data.samples, t(false, true))}
                      </bdi>{' '}
                      {t(
                        'observed samples. Unobserved downtime is excluded.',
                        'نمونهٔ ثبت‌شده. وقفه‌های ثبت‌نشده لحاظ نشده‌اند.',
                      )}
                    </small>
                  </>
                ) : (
                  <small>{t('No availability samples.', 'نمونهٔ دسترسی موجود نیست.')}</small>
                )}
                <small>
                  {t(
                    'Incidents during this live session within the selected period',
                    'رخدادهای این نشست در بازهٔ انتخابی',
                  )}
                </small>
                <div className="line">
                  <strong>{t('Server disconnects', 'قطع سرور')}</strong>
                  {pastDown + incidents.length
                    ? count(pastDown + incidents.length, t(false, true))
                    : t('Not recorded this session', 'در این نشست ثبت نشده')}
                </div>
                <div className="line">
                  <strong>{t('Standby switches', 'انتقال به پشتیبان')}</strong>
                  {pastMoves + swaps.length
                    ? count(pastMoves + swaps.length, t(false, true))
                    : t('Not recorded this session', 'در این نشست ثبت نشده')}
                </div>
                <B
                  onClick={() => csv([...incidents, ...swaps], 'incidents')}
                  disabled={!incidents.length && !swaps.length}
                >
                  {pastDown + pastMoves
                    ? t('Export retained incidents', 'خروجی رخدادهای باقی‌مانده')
                    : t('Export incidents', 'خروجی رخدادها')}
                </B>
              </div>
            </Box>
          </div>
        </>
      ) : (
        <Box
          title={
            online ? (
              t('Live usage & limits', 'مصرف زنده و محدودیت‌ها')
            ) : (
              <>
                {t('Last known', 'آخرین وضعیت') + ' · '}
                {lastSample ? <When at={lastSample} options={{ timeStyle: 'medium' }} /> : '—'}
              </>
            )
          }
          icon={Gauge}
        >
          <div className="pad stack">
            <div className="bar wrap">
              <Tabs
                items={[
                  ['tunnel', t('Tunnels', 'تونل‌ها')],
                  ['peer', t('Peers', 'همتاها')],
                  ['port', t('Ports', 'پورت‌ها')],
                  ['node', t('Node', 'سرور')],
                ]}
                value={kind}
                on={K}
              />
              {kind !== 'node' && tools}
            </div>
            {kind === 'node' ? (
              nodes.map((n) => (
                <div key={n.id} className="line wrap">
                  <strong>{n.id}</strong>
                  <Rates
                    rate={
                      n.off
                        ? null
                        : n.local
                          ? rates[n.id]
                          : rates['node:' + n.id] || (demo ? rates[n.id] : null)
                    }
                  />
                  <span>{n.bytesIn != null && n.bytesOut != null ? bytes(n.bytesIn + n.bytesOut) : '—'}</span>
                  <B
                    disabled={!n.local && (missingHistory || (!demo && !n.resources))}
                    onClick={() => S(n.local ? 'node' : 'fleet:' + n.id)}
                  >
                    {t('History', 'تاریخچه')}
                  </B>
                </div>
              ))
            ) : (
              <>
                {kind === 'port' && <ErrorBox e={steering.error} retry={() => steering.refetch()} />}
                {rows.map((r) => (
                  <div className="line quotaLine" key={r.id || r.port}>
                    <div>
                      <strong>{r.id || r.port}</strong>
                      {r.activeLanes != null && (
                        <small>
                          {count(r.activeLanes, t(false, true))} {t('lanes', 'مسیر')}
                        </small>
                      )}
                    </div>
                    {kind !== 'port' && (
                      <Rates
                        rate={
                          rates[kind === 'tunnel' ? 'tunnel:' + r.id : r.id] ||
                          (demo && r.enabled ? rates[r.members?.[0]?.peerId] : undefined)
                        }
                      />
                    )}
                    <Quota row={r} />
                    <Icon
                      i={SlidersHorizontal}
                      disabled={!write}
                      label={t('Edit limits', 'ویرایش محدودیت')}
                      onClick={() => open('limits', kind, r)}
                    />
                  </div>
                ))}
                {!rows.length && (
                  <Empty
                    title={
                      filtered
                        ? t('No matches', 'بدون نتیجه')
                        : t('Nothing to measure yet', 'هنوز چیزی برای اندازه‌گیری نیست')
                    }
                    on={() =>
                      filtered
                        ? reset()
                        : go(kind === 'port' ? 'ports' : kind === 'peer' ? 'peers' : 'tunnels')
                    }
                    action={filtered ? t('Clear filter', 'پاک کردن فیلتر') : t('Manage', 'مدیریت')}
                  />
                )}
              </>
            )}
          </div>
        </Box>
      )}
    </div>
  );
}
export function Doctor() {
  const { peers, t } = usePanel(),
    params = new URLSearchParams(location.search || location.hash.split('?')[1]),
    [peer, P] = useState(peers.find((p) => p.id === params.get('peer'))?.id || ''),
    [transport, T] = useState(''),
    [seconds, S] = useState(5),
    [streams, N] = useState(4),
    [report, set] = useState(null),
    [speed, meter] = useState(null),
    job = useTask(),
    ran = useRef(false),
    autorun = useRef(null);
  const req = ['/node/doctor', 'POST', { peer, transport }],
    test = ['/node/speedtest', 'POST', { peer, seconds, streams }];
  const run = () =>
    job.run(async () => {
      set(null);
      set(await get(...req));
    });
  // A ?run=1 link starts diagnostics once, on arrival.
  autorun.current = () => {
    if (!ran.current && (params.has('run') || location.hash.includes('?run=1'))) {
      ran.current = true;
      run();
    }
  };
  useEffect(() => {
    autorun.current();
  }, []);
  const results = [...(report?.results || [])].sort(
      (a, b) => Number(b.ok) - Number(a.ok) || (a.score || 0) - (b.score || 0),
    ),
    best = results.find((v) => v.ok);
  return (
    <div className="stack">
      <Box title={t('Path diagnostics', 'عیب‌یابی مسیر')} icon={Stethoscope}>
        <div className="pad stack">
          <div className="fields">
            <Field
              label={t('Peer', 'همتا')}
              opts={[['', t('All peers', 'همه')], ...peers.map((p) => p.id)]}
              value={peer}
              on={(v) => {
                P(v);
                set(null);
                meter(null);
              }}
            />
            <Field
              label={t('Carrier', 'حامل')}
              opts={[
                ['', t('All configured', 'همه')],
                ...new Set(peers.flatMap((p) => p.endpoints.map((e) => e.transport))),
              ]}
              value={transport}
              on={(v) => {
                T(v);
                set(null);
              }}
            />
            <B kind="primary" disabled={job.busy} onClick={run} icon={Play}>
              {t('Run doctor', 'اجرای عیب‌یابی')}
            </B>
          </div>
          <Mirror text={command(...req)} />
          <ErrorBox e={job.err} />
          {job.busy && <Skeleton />}
          {report && (
            <>
              {best && (
                <div className="warn green">
                  <ShieldCheck />
                  {t('Highest ranked', 'بهترین مسیر')} · {best.peer} · {best.transport} ·{' '}
                  {best.rtt_ms?.toFixed(1)} ms
                </div>
              )}
              {report.skipped_transports?.length > 0 && (
                <small className="amber">
                  {t('These transports were not tested', 'این حامل‌ها آزمایش نشدند')} ·{' '}
                  <bdi>{report.skipped_transports.join(', ')}</bdi>
                </small>
              )}
              {(results.length > 0 || report.skipped_transports?.length > 0) && (
                <B
                  onClick={() =>
                    csv(
                      (results.length ? results : [{}]).map((r) => ({
                        ...diagnosticFields(r),
                        skipped_transports: report.skipped_transports?.join(', '),
                      })),
                      'doctor',
                    )
                  }
                >
                  CSV
                </B>
              )}
              {results.length ? (
                <>
                  {results.map((r, i) => {
                    const v = diagnosticFields(r);
                    const weak = r.loss > 0 || r.jitter_ms > 30;
                    return (
                      <Disclosure
                        key={i}
                        summaryClass="line wrap"
                        summary={
                          <>
                            <Dot tone={!r.ok ? 'red' : weak ? 'amber' : 'green'}>
                              {diagnosticStatus(r, t)}
                            </Dot>
                            <b>
                              {r.peer} · {r.transport}
                            </b>
                            <bdi>{r.remote}</bdi>
                            <small dir="ltr">{r.rtt_ms?.toFixed(1) ?? '—'} ms</small>
                            <small>{t('Details', 'جزئیات')}</small>
                          </>
                        }
                      >
                        <div className="pad stack">
                          {r.hint && (
                            <span>
                              <bdi>{r.hint}</bdi> {t('', hintFa(r.hint))}
                            </span>
                          )}
                          {r.error && <bdi className="red">{r.error}</bdi>}
                          {[
                            [t('Dial', 'اتصال'), v.dial_ms, ' ms'],
                            [t('Handshake', 'دست‌دادن'), v.noise_ms, ' ms'],
                            [t('Latency', 'تأخیر'), v.rtt_ms, ' ms'],
                            [t('Jitter', 'جیتر'), v.jitter_ms, ' ms'],
                            [t('Loss', 'افت'), v.loss_pct, '%'],
                            [t('Score', 'امتیاز'), v.score],
                            [t('Local address', 'آدرس محلی'), v.local],
                            [t('Destination', 'مقصد'), v.remote],
                            ...(v.datagram
                              ? [[t('Largest UDP packet', 'بزرگ‌ترین بستهٔ UDP'), v.max_datagram_size, ' B']]
                              : []),
                          ].map(([label, value, unit = '']) => (
                            <div className="line wrap" key={label}>
                              <small>{label}</small>
                              <bdi>{value == null ? '—' : value + unit}</bdi>
                            </div>
                          ))}
                        </div>
                      </Disclosure>
                    );
                  })}
                </>
              ) : (
                <Empty title={t('No eligible paths', 'مسیر معتبری نیست')} on={run} />
              )}
              <small>
                {t(
                  'Compare ports on the same address before attributing a failure to the IP. Check clock synchronization if authentication fails across all carriers.',
                  'قبل از نسبت دادن خطا به IP، پورت‌ها و همگامی ساعت دو سرور را بررسی کنید.',
                )}
              </small>
            </>
          )}
        </div>
      </Box>
      <CarrierTrials peer={peer} />
      <SharedGrant peer={peer} />
      <Box title={t('Speed test', 'آزمایش سرعت')} icon={Gauge}>
        <div className="pad stack">
          <div className="fields">
            <Field
              label={t('Seconds per direction', 'ثانیه در هر جهت')}
              type="number"
              value={seconds}
              on={(v) => S(+v)}
            />
            <Field label={t('Streams', 'جریان‌ها')} type="number" value={streams} on={(v) => N(+v)} />
            <B
              icon={Play}
              disabled={!peer || job.busy || seconds < 1 || seconds > 15 || streams < 1 || streams > 16}
              onClick={() => job.run(async () => meter(await get(...test)))}
            >
              {t('Test speed', 'آزمایش سرعت')}
            </B>
          </div>
          <Mirror text={command(...test)} />
          {!peer && (
            <small>
              {t(
                'Choose one peer above. This test transfers data.',
                'یک همتا انتخاب کنید. آزمایش ترافیک مصرف می‌کند.',
              )}
            </small>
          )}
          {speed && (
            <div className="totals" dir="ltr">
              <strong className="cyan">↓ {(speed.downBps / 1e6).toFixed(2)} Mbps</strong>
              <strong className="purple">↑ {(speed.upBps / 1e6).toFixed(2)} Mbps</strong>
              <strong>
                {speed.idlePingMs} / {speed.loadPingMs} ms
              </strong>
            </div>
          )}
        </div>
      </Box>
    </div>
  );
}
function equivalent(r) {
  const [kind, action] = r.action.split('.'),
    target = esc(String(r.target).split(' ')[0]),
    paths = {
      admin: 'admins',
      peer: 'peers',
      tunnel: 'tunnels',
      config: 'config',
      grant: 'console/grants',
      session: 'console/sessions',
      fleet: 'fleet',
    };
  if (/^(GET|POST|DELETE|PUT) \//.test(r.action)) {
    const [method, path] = r.action.split(' ');
    return command(path, method);
  }
  const known = {
    'config.update': ['/config', 'PUT'],
    'config.rollback': ['/config/rollback', 'POST'],
    'login.ok': ['/auth/login', 'POST'],
    'login.fail': ['/auth/login', 'POST'],
    'node.reload': ['/node/reload', 'POST'],
    'tunnel.wizard': ['/tunnels/wizard', 'POST'],
    'tunnel.join': ['/tunnels/join', 'POST'],
    'system.sysctl': ['/system/sysctl', 'POST'],
    'steering.update': ['/steering', 'PUT'],
    'alerts.update': ['/alerts', 'PUT'],
    'alerts.test': ['/alerts/test', 'POST'],
  };
  if (known[r.action]) return command(...known[r.action]);
  if (!paths[kind]) return null;
  const path = '/' + paths[kind];
  if (action === 'create') return command(path, 'POST');
  if (action === 'memberships') return command(path + '/' + target + '/memberships', 'PUT');
  if (kind === 'grant') return command(path + '/' + target + '/' + action, 'POST');
  if (kind === 'tunnel' && ['start', 'stop', 'clone'].includes(action))
    return command(path + '/' + esc(String(r.target).split('->')[0]) + '/' + action, 'POST');
  if (
    ['delete', 'revoke', 'update'].includes(action) &&
    ['peer', 'tunnel', 'session', 'fleet'].includes(kind)
  )
    return command(path + '/' + target, action === 'update' ? 'PUT' : 'DELETE');
  return null;
}
export function Audit() {
  const { t } = usePanel(),
    [cursor, set] = useState(''),
    q = useGet('/audit?limit=100' + (cursor ? '&cursor=' + esc(cursor) : '')),
    { rows, tools, reset, filtered } = useFilter(q.data?.items || [], 'audit', (r) =>
      [...Object.values(r), auditLabel(r.action, t(false, true))].join(' '),
    );
  return (
    <Box title={t('Administrative changes', 'تغییرات مدیران')} icon={ScrollText}>
      <div className="pad stack">
        {tools}
        <Load q={q}>
          {rows.length ? (
            rows.map((r, i) => (
              <div className="line wrap" key={i}>
                <small>
                  <When at={r.at} />
                </small>
                <b>{r.admin}</b>
                <div className="action">
                  {auditLabel(r.action, t(false, true)) && (
                    <span>{auditLabel(r.action, t(false, true))}</span>
                  )}
                  <bdi className="code">{r.action}</bdi>
                </div>
                <bdi>{r.target}</bdi>
                <small>{r.sourceIp}</small>
                {equivalent(r) && <Mirror text={equivalent(r)} mini />}
              </div>
            ))
          ) : (
            <Empty
              title={
                filtered ? t('No matches', 'بدون نتیجه') : t('No changes recorded', 'تغییری ثبت نشده است')
              }
              hint={
                filtered
                  ? undefined
                  : t(
                      'Sign-ins and changes made by administrators appear here.',
                      'ورودها و تغییرهای مدیران اینجا دیده می‌شوند.',
                    )
              }
              action={t('Clear filter', 'پاک کردن فیلتر')}
              on={filtered ? reset : undefined}
            />
          )}
        </Load>
        <div className="actions">
          {cursor && <B onClick={() => set('')}>{t('Latest', 'تازه‌ترین')}</B>}
          {q.data?.nextCursor && <B onClick={() => set(q.data.nextCursor)}>{t('Older', 'قدیمی‌تر')}</B>}
        </div>
      </div>
    </Box>
  );
}

function Config() {
  const { t, write: canWrite, confirm, done } = usePanel(),
    q = useGet('/config', true, 'config'),
    history = useGet('/config/history'),
    [draft, D] = useState(null),
    job = useTask(),
    [result, V] = useState(null),
    [review, R] = useState(false),
    [tab, T] = useState('toml');
  const guard = useDraft(!!draft && draft.toml !== q.data?.toml);
  const write = canWrite && !q.data?.redacted;
  const doc = draft || q.data,
    change = (toml) => {
      D({ ...doc, toml });
      V(null);
      R(false);
    };
  const validate = async () => {
    const v = await get('/config/validate', 'POST', { toml: doc.toml, version: doc.version });
    V(v);
  };
  return (
    <div className="stack">
      <Box
        title="marmot.toml"
        tools={
          <Tabs
            items={[
              ['toml', t('Editor', 'ویرایشگر')],
              ['history', t('History', 'تاریخچه')],
            ]}
            value={tab}
            on={T}
          />
        }
      >
        {tab === 'history' ? (
          <div className="pad stack">
            <Mirror text={command('/config/history')} />
            <ErrorBox e={job.err} />
            <Load q={history}>
              {(rows) =>
                (rows || []).length ? (
                  <>
                    {rows.map((r) => (
                      <div className="line wrap" key={r.version}>
                        <strong>
                          <When at={r.at} />
                        </strong>
                        <code>{r.version.slice(0, 12)}</code>
                        <small>{bytes(r.size)}</small>
                        {r.active ? (
                          <Dot>{t('Active', 'فعال')}</Dot>
                        ) : (
                          <B
                            disabled={!write || !!draft}
                            icon={History}
                            onClick={() =>
                              job.run(async () => {
                                const rev = q.data?.version;
                                const preview = await get(
                                  '/config/rollback?preview=true',
                                  'POST',
                                  { version: r.version },
                                  rev,
                                );
                                confirm(
                                  t('Restore revision', 'بازگردانی نسخه') + ' ' + r.version.slice(0, 10),
                                  command('/config/rollback', 'POST', { version: r.version }, rev) +
                                    (preview.accessPath
                                      ? '\n' + accessURL(preview.accessPath) + ' · 60s'
                                      : ''),
                                  async () => {
                                    movePanel(
                                      await get('/config/rollback', 'POST', { version: r.version }, rev),
                                    );
                                    V(null);
                                    R(false);
                                    T('toml');
                                  },
                                );
                              })
                            }
                          >
                            {t('Rollback', 'بازگردانی')}
                          </B>
                        )}
                      </div>
                    ))}
                    <B onClick={() => csv(rows, 'versions')}>CSV</B>
                  </>
                ) : (
                  <Empty
                    title={t('No earlier revisions', 'نسخهٔ قبلی وجود ندارد')}
                    hint={t(
                      'Every saved change is kept here and can be restored.',
                      'هر تغییر ذخیره‌شده اینجا می‌ماند و می‌توان آن را بازگرداند.',
                    )}
                  />
                )
              }
            </Load>
          </div>
        ) : (
          <Load q={q}>
            {(data) => (
              <div className="pad stack">
                <div className="formactions">
                  {doc.redacted ? (
                    <small className="amber">
                      {t('Read-only · secrets hidden', 'فقط خواندنی · اطلاعات حساس پوشیده است')}
                    </small>
                  ) : (
                    <B icon={Download} onClick={() => save(doc.toml, 'marmot.toml')}>
                      {t('Download TOML', 'دانلود TOML')}
                    </B>
                  )}
                  {write && (
                    <label className="btn">
                      {t('Import', 'ورود فایل')}
                      <input
                        hidden
                        type="file"
                        accept=".toml"
                        onChange={async (e) => {
                          const file = e.target.files?.[0];
                          if (file) change(await file.text());
                        }}
                      />
                    </label>
                  )}
                  <B
                    kind="danger"
                    disabled={!draft}
                    onClick={() =>
                      guard.leave(() => {
                        D(null);
                        R(false);
                        V(null);
                      })
                    }
                  >
                    {t('Discard edits', 'حذف تغییرات')}
                  </B>
                </div>
                {draft && draft.version !== data.version && (
                  <p className="warn amber">
                    {t(
                      'The server revision changed. Download your draft before reloading.',
                      'نسخهٔ سرور تغییر کرده است. پیش‌نویس خود را دانلود کنید.',
                    )}
                  </p>
                )}
                {review ? (
                  <Diff before={data.toml} after={doc.toml} />
                ) : (
                  <textarea
                    spellCheck={false}
                    aria-label="marmot.toml"
                    className="editor"
                    dir="ltr"
                    readOnly={!write}
                    rows={18}
                    value={doc.toml}
                    onChange={(e) => change(e.target.value)}
                  />
                )}
                <Mirror
                  text={command(
                    review ? '/config' : '/config/validate',
                    review ? 'PUT' : 'POST',
                    {
                      version: doc.version,
                      toml: doc.toml,
                    },
                    doc.version,
                  )}
                />
                <ErrorBox e={job.err} />
                {result?.accessPath && (
                  <div className="warn amber">
                    {t('Confirm access within 60 seconds', 'دسترسی را در ۶۰ ثانیه تأیید کنید')}{' '}
                    <bdi>{accessURL(result.accessPath)}</bdi>
                  </div>
                )}
                {result?.valid && <Dot>{t('Valid configuration', 'پیکربندی معتبر')}</Dot>}
                {result?.issues?.map((e, i) => (
                  <small key={i} className="amber">
                    {e.path} {e.message}
                  </small>
                ))}
                <div className="formactions">
                  {write && (
                    <B
                      disabled={!draft || job.busy || !result?.valid || draft.version !== data.version}
                      kind="primary"
                      onClick={() =>
                        review
                          ? job.run(async () => {
                              const res = await get(
                                '/config',
                                'PUT',
                                {
                                  version: doc.version,
                                  toml: doc.toml,
                                },
                                doc.version,
                              );
                              guard.clear();
                              movePanel(res);
                              D(null);
                              V(null);
                              R(false);
                              done(res.warnings?.join(' · ') || t('Applied', 'انجام شد'));
                            })
                          : R(true)
                      }
                    >
                      {review ? t('Apply & reload', 'اعمال و بازخوانی') : t('Review diff', 'مقایسه تغییرات')}
                    </B>
                  )}
                  <B disabled={job.busy} onClick={() => job.run(validate)}>
                    {t('Validate', 'اعتبارسنجی')}
                  </B>
                  {review && <B onClick={() => R(false)}>{t('Edit', 'ویرایش')}</B>}
                </div>
              </div>
            )}
          </Load>
        )}
      </Box>
    </div>
  );
}
function Rules() {
  const { t, alerts, setAlerts } = usePanel();
  return (
    <Box title={t('In-panel notifications', 'اعلان‌های پنل')}>
      <div className="pad stack">
        <p>
          {t(
            'Show a notification for matching Sentinel events while this console is open.',
            'نمایش اعلان برای رخدادهای مرتبط هنگام باز بودن پنل.',
          )}
        </p>
        {[
          ['node', 'Node state', 'وضعیت سرور'],
          ['cap', 'Cap reached', 'پایان سهمیه'],
          ['failover', 'Failover', 'انتقال مسیر'],
        ].map(([k, en, fa]) => (
          <Toggle
            key={k}
            label={t(en, fa)}
            value={alerts.includes(k)}
            on={(v) => setAlerts(v ? [...alerts, k] : alerts.filter((a) => a !== k))}
          />
        ))}
      </div>
    </Box>
  );
}
function Elsewhere() {
  const { t, write, owner, go } = usePanel();
  const links = [
    ['account', t('Language and theme', 'زبان و پوسته'), t('In your account.', 'در حساب کاربری شما.')],
    owner && [
      'system',
      t('Managed units', 'سرویس‌ها'),
      t('Linux services Marmot may start and stop.', 'سرویس‌های لینوکسی که مارموت روشن و خاموش می‌کند.'),
    ],
    write && [
      'audit',
      t('Audit log', 'ممیزی'),
      t('Who changed what, and when.', 'چه کسی، چه چیزی را، کی تغییر داده است.'),
    ],
  ].filter(Boolean);
  return (
    <Box title={t('On other pages', 'در صفحه‌های دیگر')} icon={Settings}>
      {links.map(([page, label, text]) => (
        <div key={page} className="line">
          <small>{text}</small>
          <B kind="link" onClick={() => go(page)}>
            {label}
            <ChevronRight />
          </B>
        </div>
      ))}
    </Box>
  );
}
function Preferences() {
  const { t, write, owner, confirm } = usePanel(),
    q = useGet('/system/sysctl');
  return (
    <div className="stack">
      <div className="columns">
        <Rules />
        <Elsewhere />
      </div>
      <NodeSettings />
      {owner && <ServiceRestart />}
      {owner && <Certificates />}
      <Security />
      <Box
        title={t('Kernel tuning', 'تنظیمات کرنل')}
        tools={
          <B
            disabled={!write || !q.data}
            onClick={() =>
              confirm(
                t('Apply system tuning', 'اعمال تنظیمات'),
                command('/system/sysctl', 'POST'),
                async () => {
                  await get('/system/sysctl', 'POST');
                },
              )
            }
          >
            {t('Apply recommendations', 'اعمال پیشنهادها')}
          </B>
        }
      >
        <Load q={q}>
          {(r) =>
            r.items?.length ? (
              r.items.map((k) => (
                <div key={k.key} className="line wrap">
                  <code>{k.key}</code>
                  <span>
                    {k.before} → {k.after}
                  </span>
                  <small>{k.error || k.status}</small>
                </div>
              ))
            ) : (
              <Empty
                title={t('No tuning to report', 'تنظیمی برای نمایش نیست')}
                hint={t(
                  'Recommended kernel values appear here on a Linux server.',
                  'مقادیر پیشنهادی کرنل روی سرور لینوکسی اینجا دیده می‌شوند.',
                )}
              />
            )
          }
        </Load>
      </Box>
    </div>
  );
}
function AdminTools() {
  const { page, t, confirm, write } = usePanel(),
    [file, F] = useState('/var/backups/marmot.backup'),
    [when, W] = useState('02:00');
  const password = useRef(null),
    job = useTask(),
    [restore, D] = useState(null);
  async function crypt(encrypt, data) {
    const pw = password.current.value;
    if (pw.length < 12) throw Error(t('Use at least 12 characters', 'حداقل ۱۲ نویسه وارد کنید'));
    const enc = new TextEncoder(),
      salt = encrypt ? crypto.getRandomValues(new Uint8Array(16)) : data.slice(4, 20),
      iv = encrypt ? crypto.getRandomValues(new Uint8Array(12)) : data.slice(20, 32);
    const material = await crypto.subtle.importKey('raw', enc.encode(pw), 'PBKDF2', false, ['deriveKey']);
    const key = await crypto.subtle.deriveKey(
      { name: 'PBKDF2', hash: 'SHA-256', salt, iterations: 600000 },
      material,
      { name: 'AES-GCM', length: 256 },
      false,
      [encrypt ? 'encrypt' : 'decrypt'],
    );
    if (encrypt) {
      const out = await crypto.subtle.encrypt({ name: 'AES-GCM', iv }, key, enc.encode(data));
      save(new Blob(['MMT1', salt, iv, out]), 'marmot-config.mmt', 'application/octet-stream');
    } else {
      if (new TextDecoder().decode(data.slice(0, 4)) !== 'MMT1') throw Error('Expected .mmt');
      return new TextDecoder().decode(
        await crypto.subtle.decrypt({ name: 'AES-GCM', iv }, key, data.slice(32)),
      );
    }
  }
  if (page === 'updates') return <Updates />;
  const [hour, min] = when.split(':');
  return (
    <div className="stack">
      <Box title={t('Encrypted config snapshot', 'پشتیبان رمزگذاری‌شدهٔ تنظیمات')} icon={Lock}>
        <div className="pad stack">
          <p>
            {t(
              'Only the TOML document is included. This browser format is separate from full CLI archives. Keep the password safe.',
              'فقط فایل TOML در قالب مرورگر ذخیره می‌شود. گذرواژه را نگه دارید.',
            )}
          </p>
          <Field label={t('Password (12+ characters)', 'گذرواژه (۱۲ نویسه یا بیشتر)')}>
            <input ref={password} type="password" autoComplete="new-password" />
          </Field>
          <div className="formactions">
            <B
              kind="primary"
              disabled={!write || job.busy}
              icon={Download}
              onClick={() =>
                job.run(async () => {
                  const doc = await get('/config');
                  if (doc.redacted) throw Error(t('Read-only', 'فقط خواندنی'));
                  await crypt(true, doc.toml);
                })
              }
            >
              {t('Encrypt & download', 'رمزگذاری و دانلود')}
            </B>
            <label className="btn">
              {t('Restore .mmt', 'بازیابی .mmt')}
              <input
                type="file"
                accept=".mmt"
                hidden
                onChange={(e) => {
                  const f = e.target.files?.[0];
                  e.target.value = '';
                  if (f)
                    job.run(async () => {
                      D(null);
                      const toml = await crypt(false, new Uint8Array(await f.arrayBuffer())),
                        old = await get('/config'),
                        body = { version: old.version, toml },
                        r = await get('/config/validate', 'POST', body);
                      if (!r.valid) throw Error('Invalid config');
                      D({ old, body });
                    });
                }}
              />
            </label>
          </div>
          <ErrorBox e={job.err} />
          {restore && (
            <>
              <Diff before={restore.old.toml} after={restore.body.toml} />
              <B
                onClick={() =>
                  confirm(
                    t('Restore config', 'بازیابی تنظیمات'),
                    command('/config', 'PUT', restore.body),
                    async () => {
                      await get('/config', 'PUT', restore.body);
                      D(null);
                    },
                  )
                }
              >
                {t('Review restore', 'بررسی بازیابی')}
              </B>
            </>
          )}
        </div>
      </Box>
      <Box title={t('Full server archive', 'نسخهٔ کامل سرور')}>
        <div className="pad stack">
          <p>
            {t(
              'Run on the server. For unattended backups provide MARMOT_BACKUP_PASSWORD in a protected job environment. The schedule below is a crontab entry to install on that host.',
              'روی سرور اجرا کنید. رمز MARMOT_BACKUP_PASSWORD باید در محیط محافظت‌شدهٔ کار زمان‌بندی‌شده موجود باشد. خط زمان‌بندی را در crontab سرور قرار دهید.',
            )}
          </p>
          <div className="fields">
            <Field label={t('Archive', 'آرشیو')} value={file} on={F} />
            <Field type="time" label={t('Daily at', 'هر روز در')} value={when} on={W} />
          </div>
          <Mirror text={'marmot backup -out ' + quote(file)} />
          <Mirror text={'marmot restore -list -in ' + quote(file)} />
          <Mirror text={'marmot restore -in ' + quote(file)} />
          {when && (
            <Mirror
              text={
                min +
                ' ' +
                hour +
                ' * * * umask 077 && marmot backup -out ' +
                quote(file.replaceAll('%', '\\%') + '-') +
                '$(date +\\%F)'
              }
            />
          )}
        </div>
      </Box>
    </div>
  );
}
export function Operations() {
  const { page, t, owner, fa, write, go, tunnels, open, me } = usePanel();
  switch (page) {
    case 'config':
      return <Config />;
    case 'tokens':
      return <Grants />;
    case 'settings':
      return <Preferences />;
    case 'system':
      return (
        <div className="legacy stack">
          <ManagedUnits fa={fa} />
        </div>
      );
    case 'ports':
      return (
        <div className="legacy">
          <PortsPage />
        </div>
      );
    case 'admins':
      return (
        <div className="legacy">
          <AdminsPage />
        </div>
      );
    case 'account':
      return (
        <div className="stack">
          <Box title={t('Current session', 'نشست جاری')} icon={ShieldCheck}>
            <div className="line">
              <strong>{me.username}</strong>
              <Dot>{displayLabel(me.role, fa)}</Dot>
              <small>{location.hostname || 'Offline'}</small>
            </div>
          </Box>
          <Sessions />
          <div className="legacy">
            <SettingsPage />
          </div>
        </div>
      );
    case 'alerts':
      return (
        <div className="stack">
          <Box>
            <div className="line">
              <small>{t('Notifications inside this panel', 'اعلان‌های داخل همین پنل')}</small>
              <B kind="link" onClick={() => go('settings')}>
                {t('Set in Settings', 'تنظیم در بخش تنظیمات')}
                <ChevronRight />
              </B>
            </div>
          </Box>
          <IncidentRules />
          <fieldset className="legacy" disabled={!owner}>
            <AlertsCard />
          </fieldset>
        </div>
      );
    case 'failover':
      return (
        <div className="stack">
          <fieldset className="legacy" disabled={!owner}>
            <EntryFailoverCard />
          </fieldset>
          <Box title={t('Exit recovery', 'بازیابی خروجی')} icon={Network}>
            {tunnels.length ? (
              tunnels.map((r) => (
                <div className="line wrap" key={r.id}>
                  <strong>{r.id}</strong>
                  <span>{optionLabel(r.routing, fa)}</span>
                  <small>
                    {r.failoverAfterSeconds}s / {r.failbackAfterSeconds}s
                  </small>
                  <B disabled={!write} onClick={() => open('edit', r.id, { step: 3 })}>
                    {t('Edit policy', 'ویرایش سیاست')}
                  </B>
                </div>
              ))
            ) : (
              <Empty
                title={t('No tunnels yet', 'هنوز تونلی نیست')}
                on={() => go('tunnels')}
                action={t('Tunnels', 'تونل‌ها')}
              />
            )}
          </Box>
        </div>
      );
    default:
      return <AdminTools />;
  }
}
