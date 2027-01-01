import { panelDate } from '@/shared/i18n/display';
import { describe, discardedIncidents } from './events';
import { useState } from 'react';
import { useQueries, useQuery } from '@tanstack/react-query';
import { Activity, Download, FileChartColumn, Gauge, History, SlidersHorizontal } from 'lucide-react';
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
  Skeleton,
  Meter,
  Rates,
  useFilter,
  useGet,
  get,
  command,
  esc,
  bytes,
  sum,
  csv,
  demo,
  When,
} from './kit';
import { count, uptime } from './format';
import { Quota } from './Quota';
import { member } from './wizardModel';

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
