import { useQuery } from '@tanstack/react-query';
import { useState } from 'react';
import { Link } from 'react-router-dom';
import { useLive } from '@/app/live';
import { api, call } from '@/shared/api/client';
import { statusKey } from '@/shared/hooks/useLiveEvents';
import { usePanelText } from '@/shared/i18n/panelText';
import { useI18n } from '@/shared/i18n/useI18n';
import { ErrorMessage, Loading } from '@/shared/ui';
import { AlertTriangleIcon, FlaskIcon, PlusIcon } from '@/shared/ui/icons';
import { LtrMetric, SparklineSVG } from '@/shared/ui/Sparkline';
import { TopologyGraph } from './TopologyGraph';
import { TrafficChart } from './TrafficChart';

type Range = '1h' | '24h' | '7d' | '30d';

export function DashboardPage() {
  const { locale, m, f } = useI18n();
  const t = usePanelText(locale);
  const { rxMbps, txMbps, rxHistory, rttHistory, openWizard } = useLive();
  const [range, setRange] = useState<Range>('24h');

  const status = useQuery({
    queryKey: statusKey,
    queryFn: () => call(api.GET('/node/status')),
    refetchInterval: 5000,
  });
  const traffic = useQuery({
    queryKey: ['traffic', range],
    queryFn: () => call(api.GET('/stats/traffic', { params: { query: { range } } })),
    refetchInterval: 30000,
  });

  const s = status.data;
  if (!s) {
    return (
      <div>
        <ErrorMessage error={status.error} />
        <Loading />
      </div>
    );
  }

  const hasDegradedPeer = s.peers.some((p) => p.state === 'down' || p.state === 'degraded');
  const bestRtt = Number((s.bestRttMs ?? 0).toFixed(1));
  const bestJitter = Number((s.bestJitterMs ?? 0).toFixed(1));
  const lossPct = Number((s.lossPct ?? 0).toFixed(2));
  const totalMbps = Number((rxMbps + txMbps).toFixed(2));

  return (
    <div className="space-y-5">
      <ErrorMessage error={status.error} />

      {/* Trouble-First Alert Banner (Real State) */}
      {s.peers.length === 0 ? (
        <div className="flex flex-col justify-between gap-3 rounded-xl border border-emerald-500/30 bg-emerald-500/10 p-4 sm:flex-row sm:items-center">
          <div>
            <h3 className="text-xs font-semibold text-emerald-800 sm:text-sm dark:text-emerald-300">
              {t.overview.noTunnelsTitle}
            </h3>
            <p className="mt-0.5 text-xs text-emerald-700/80 dark:text-emerald-200/75">
              {t.overview.noTunnelsDesc}
            </p>
          </div>
          <button
            type="button"
            onClick={openWizard}
            className="flex shrink-0 cursor-pointer items-center gap-1.5 rounded-lg bg-emerald-500 px-3.5 py-2 text-xs font-semibold text-zinc-950 hover:bg-emerald-400"
          >
            <PlusIcon className="h-3.5 w-3.5" />
            {t.newTunnel}
          </button>
        </div>
      ) : hasDegradedPeer ? (
        <div className="flex flex-col justify-between gap-3 rounded-xl border border-amber-500/30 bg-amber-500/10 p-3.5 sm:flex-row sm:items-center sm:p-4">
          <div className="flex items-start gap-3">
            <AlertTriangleIcon className="mt-0.5 h-5 w-5 shrink-0 text-amber-500" />
            <div>
              <h3 className="text-xs font-semibold text-amber-900 sm:text-sm dark:text-amber-300">
                {t.overview.degradedTitle}
              </h3>
              <p className="mt-0.5 text-xs text-amber-800/80 dark:text-amber-200/75">
                {t.overview.degradedDesc}
              </p>
            </div>
          </div>
          <Link
            to="/lab"
            className="flex shrink-0 items-center gap-1.5 rounded-lg bg-amber-500 px-3.5 py-2 text-xs font-semibold text-zinc-950 hover:bg-amber-400"
          >
            <FlaskIcon className="h-3.5 w-3.5" />
            {t.overview.runLabNow}
          </Link>
        </div>
      ) : null}

      {/* 4 Hero KPI Cards (100% Real Node Telemetry) */}
      <div className="grid grid-cols-1 gap-4 sm:grid-cols-2 xl:grid-cols-4">
        <div className="rounded-xl border border-zinc-200 bg-white p-4 dark:border-zinc-800/80 dark:bg-[#111114]">
          <div className="flex items-center justify-between">
            <span className="text-xs font-medium text-zinc-500 dark:text-zinc-400">
              {t.overview.kpiThroughput}
            </span>
            <LtrMetric className="text-[11px] text-emerald-500">{f.bytes(s.bytesIn + s.bytesOut)}</LtrMetric>
          </div>
          <div className="mt-2 flex items-end justify-between gap-2">
            <div>
              <LtrMetric className="text-2xl font-bold">{totalMbps}</LtrMetric>
              <span className="ms-1 text-xs text-zinc-500 dark:text-zinc-400">Mbps</span>
              <div className="mt-1 flex items-center gap-2 text-[11px]">
                <LtrMetric className="text-emerald-500">↓{f.bytes(s.bytesIn)}</LtrMetric>
                <LtrMetric className="text-blue-400">↑{f.bytes(s.bytesOut)}</LtrMetric>
              </div>
            </div>
            <SparklineSVG data={rxHistory} color="#10B981" />
          </div>
        </div>

        <div className="rounded-xl border border-zinc-200 bg-white p-4 dark:border-zinc-800/80 dark:bg-[#111114]">
          <div className="flex items-center justify-between">
            <span className="text-xs font-medium text-zinc-500 dark:text-zinc-400">{t.overview.kpiRtt}</span>
            <LtrMetric className="text-[11px] text-emerald-500">
              {s.sessions} {m.status.sessions}
            </LtrMetric>
          </div>
          <div className="mt-2 flex items-end justify-between gap-2">
            <div>
              <LtrMetric className="text-2xl font-bold">{bestRtt || '—'}</LtrMetric>
              {bestRtt > 0 && <span className="ms-1 text-xs text-zinc-500 dark:text-zinc-400">ms</span>}
              <div className="mt-1 text-[11px] text-zinc-500 dark:text-zinc-400">
                {t.overview.jitter}:{' '}
                <LtrMetric className="text-emerald-500">{bestJitter ? `${bestJitter} ms` : '—'}</LtrMetric>
              </div>
            </div>
            <SparklineSVG data={rttHistory} color="#3B82F6" />
          </div>
        </div>

        <div className="rounded-xl border border-zinc-200 bg-white p-4 dark:border-zinc-800/80 dark:bg-[#111114]">
          <div className="flex items-center justify-between">
            <span className="text-xs font-medium text-zinc-500 dark:text-zinc-400">{t.overview.kpiLoss}</span>
            <span className="font-mono text-[11px] text-emerald-500">Adaptive FEC</span>
          </div>
          <div className="mt-2 flex items-end justify-between gap-2">
            <div>
              <LtrMetric className="text-2xl font-bold">{lossPct}%</LtrMetric>
              <div className="mt-1 text-[11px] text-zinc-500 dark:text-zinc-400">
                {t.overview.fecRecovered}:{' '}
                <LtrMetric className="text-emerald-500">{s.fecRecovered ?? 0} pkts</LtrMetric>
              </div>
            </div>
          </div>
        </div>

        <div className="rounded-xl border border-zinc-200 bg-white p-4 dark:border-zinc-800/80 dark:bg-[#111114]">
          <div className="flex items-center justify-between">
            <span className="text-xs font-medium text-zinc-500 dark:text-zinc-400">
              {t.overview.kpiStreams}
            </span>
            <span className="font-mono text-[11px] text-blue-400">v{s.version}</span>
          </div>
          <div className="mt-2 flex items-end justify-between gap-2">
            <div>
              <LtrMetric className="text-2xl font-bold">{f.num(s.streams)}</LtrMetric>
              <div className="mt-1 text-[11px] text-zinc-500 dark:text-zinc-400">{t.overview.streamsSub}</div>
            </div>
          </div>
        </div>
      </div>

      {/* Multi-Layer Mesh Topology SVG Map */}
      <TopologyGraph nodeId={s.nodeId} role={m.roles.node[s.role]} peers={s.peers} />

      {/* Historical Traffic Series */}
      <div className="rounded-xl border border-zinc-200 bg-white p-4 sm:p-5 dark:border-zinc-800/80 dark:bg-[#111114]">
        <div className="mb-4 flex items-center justify-between">
          <h2 className="text-sm font-semibold">{m.traffic.title}</h2>
          <div className="flex rounded-lg border border-zinc-200 bg-zinc-50 p-0.5 text-xs dark:border-zinc-800 dark:bg-[#18181B]">
            {(['1h', '24h', '7d', '30d'] as const).map((r) => (
              <button
                key={r}
                type="button"
                onClick={() => {
                  setRange(r);
                }}
                className={`cursor-pointer rounded-md px-2.5 py-1 transition-colors ${
                  range === r
                    ? 'bg-emerald-500 font-semibold text-zinc-950'
                    : 'text-zinc-500 dark:text-zinc-400'
                }`}
              >
                {m.traffic.ranges[r]}
              </button>
            ))}
          </div>
        </div>
        <ErrorMessage error={traffic.error} />
        {traffic.data ? <TrafficChart points={traffic.data.points} /> : <Loading />}
      </div>
    </div>
  );
}
