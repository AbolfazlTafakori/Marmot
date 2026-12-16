import { useQueries, useQuery } from '@tanstack/react-query';
import { useMemo, useState } from 'react';
import { useLive } from '@/app/live';
import { api, call, type Schemas } from '@/shared/api/client';
import { formatCarrierStackLabel } from '@/shared/carrierLabel';
import { usePanelText } from '@/shared/i18n/panelText';
import { useI18n } from '@/shared/i18n/useI18n';
import { isThemeDark, useTheme } from '@/shared/theme';
import { NetworkIcon, PlusIcon } from '@/shared/ui/icons';
import { LtrMetric } from '@/shared/ui/Sparkline';

type PeerHealth = Schemas['PeerHealth'];
type PeerView = Schemas['PeerView'];

interface Lane {
  id: string;
  from: string;
  to: string;
  label: string;
  pathD: string;
  health: 'healthy' | 'degraded' | 'critical';
  rttMs: number;
  jitterMs: number;
  lossPct: number;
  score: number;
  mbps: number;
  speedSec: number;
}

export function TopologyGraph({
  nodeId,
  role,
  peers,
}: {
  nodeId: string;
  role: string;
  peers: PeerHealth[];
}) {
  const { locale } = useI18n();
  const t = usePanelText(locale);
  const [theme] = useTheme();
  const dark = isThemeDark(theme);
  const { openWizard, rxMbps, txMbps } = useLive();

  const peersDetail = useQuery<PeerView[]>({
    queryKey: ['peers'],
    queryFn: () => call(api.GET('/peers')),
    refetchInterval: 10000,
  });

  const pathQueries = useQueries({
    queries: peers.map((p) => ({
      queryKey: ['peer-paths', p.id],
      queryFn: () => call(api.GET('/peers/{peerId}/paths', { params: { path: { peerId: p.id } } })),
      refetchInterval: 5000,
    })),
  });

  const lanes = useMemo<Lane[]>(() => {
    const out: Lane[] = [];
    const totalPeers = Math.max(1, peers.length);

    peers.forEach((ph, pIdx) => {
      const peerY = peers.length === 1 ? 160 : 72 + (pIdx * 176) / (totalPeers - 1);
      const livePaths = pathQueries[pIdx]?.data ?? [];
      const cfgPeer = peersDetail.data?.find((x) => x.id === ph.id);

      if (livePaths.length > 0) {
        livePaths.forEach((lp, lIdx) => {
          const offset = (lIdx - (livePaths.length - 1) / 2) * 38;
          const cy = (160 + peerY) / 2 + offset;
          const health: Lane['health'] =
            lp.lossPct > 5 ? 'critical' : lp.role === 'active' ? 'healthy' : 'degraded';
          out.push({
            id: lp.id,
            from: nodeId,
            to: ph.id,
            label: formatCarrierStackLabel(lp.transport),
            pathD: `M 160 160 C 330 ${cy}, 510 ${cy}, 680 ${peerY}`,
            health,
            rttMs: Number(lp.rttMs.toFixed(1)),
            jitterMs: Number(lp.jitterMs.toFixed(1)),
            lossPct: Number(lp.lossPct.toFixed(2)),
            score: Number((lp.score * 100).toFixed(0)),
            mbps: Number(((lp.throughputBps * 8) / 1e6).toFixed(2)),
            speedSec: lp.role === 'active' ? 1.5 : 2.8,
          });
        });
      } else {
        const eps: { transport: string; options?: Record<string, unknown> }[] = cfgPeer?.endpoints.length
          ? cfgPeer.endpoints
          : [{ transport: 'reverse' }];
        eps.forEach((ep, eIdx) => {
          const offset = (eIdx - (eps.length - 1) / 2) * 38;
          const cy = (160 + peerY) / 2 + offset;
          const health: Lane['health'] =
            ph.state === 'up' ? 'healthy' : ph.state === 'down' ? 'critical' : 'degraded';
          out.push({
            id: `${ph.id}-${ep.transport}-${eIdx}`,
            from: nodeId,
            to: ph.id,
            label:
              ep.transport === 'reverse'
                ? 'Reverse Inbound'
                : formatCarrierStackLabel(ep.transport, ep.options),
            pathD: `M 160 160 C 330 ${cy}, 510 ${cy}, 680 ${peerY}`,
            health,
            rttMs: Number(ph.rttMs.toFixed(1)),
            jitterMs: 0,
            lossPct: Number(ph.lossPct.toFixed(2)),
            score: ph.state === 'up' ? 98 : 0,
            mbps: 0,
            speedSec: ph.state === 'up' ? 1.6 : 4.0,
          });
        });
      }
    });
    return out;
  }, [nodeId, pathQueries, peers, peersDetail.data]);

  const [hoveredId, setHoveredId] = useState<string | null>(null);
  const [lockedId, setLockedId] = useState<string | null>(null);

  const activeLane = lanes.find((l) => l.id === (hoveredId ?? lockedId)) ?? lanes[0] ?? null;

  const healthColor = (h: Lane['health']) =>
    h === 'healthy' ? '#10B981' : h === 'degraded' ? '#F59E0B' : '#EF4444';

  const nodeBg = dark ? '#111114' : '#FFFFFF';
  const nodeBorder = dark ? '#27272A' : '#E4E4E7';
  const textMain = dark ? '#FAFAFA' : '#09090B';
  const textMuted = dark ? '#A1A1AA' : '#71717A';

  return (
    <div className="rounded-xl border border-zinc-200 bg-white p-4 transition-colors sm:p-5 dark:border-zinc-800/80 dark:bg-[#111114]">
      <div className="mb-4 flex flex-col justify-between gap-2 sm:flex-row sm:items-center">
        <div>
          <h2 className="flex items-center gap-2 text-sm font-semibold">
            <NetworkIcon className="h-4 w-4 text-emerald-500" />
            {t.overview.topoTitle}
          </h2>
          <p className="mt-0.5 text-xs text-zinc-500 dark:text-zinc-400">{t.overview.topoSubtitle}</p>
        </div>
        <div className="flex items-center gap-3 text-[11px]">
          <span className="flex items-center gap-1.5">
            <span className="h-2 w-2 rounded-full bg-emerald-500 shadow-[0_0_8px_#10B981]" />
            {t.overview.healthHealthy}
          </span>
          <span className="flex items-center gap-1.5">
            <span className="h-2 w-2 rounded-full bg-amber-500 shadow-[0_0_8px_#F59E0B]" />
            {t.overview.healthDegraded}
          </span>
          <span className="flex items-center gap-1.5">
            <span className="h-2 w-2 rounded-full bg-red-500 shadow-[0_0_8px_#EF4444]" />
            {t.overview.healthCritical}
          </span>
        </div>
      </div>

      {peers.length === 0 ? (
        <div className="flex flex-col items-center justify-between gap-3 rounded-lg border border-dashed border-zinc-300 p-8 text-center sm:flex-row sm:text-start dark:border-zinc-800">
          <p className="text-xs text-zinc-500 dark:text-zinc-400">{t.overview.noLanes}</p>
          <button
            type="button"
            onClick={openWizard}
            className="flex cursor-pointer items-center gap-1.5 rounded-lg bg-emerald-500 px-3.5 py-2 text-xs font-semibold text-zinc-950 hover:bg-emerald-400"
          >
            <PlusIcon className="h-3.5 w-3.5" />
            {t.newTunnel}
          </button>
        </div>
      ) : (
        <div className="grid grid-cols-1 items-center gap-4 lg:grid-cols-12">
          {/* SVG Canvas */}
          <div
            dir="ltr"
            className="relative overflow-hidden rounded-lg border border-zinc-200 bg-zinc-50/70 lg:col-span-8 dark:border-zinc-800/80 dark:bg-[#09090B]"
          >
            <svg viewBox="0 0 840 320" className="block h-auto w-full select-none">
              <defs>
                <pattern id="marmot-mesh-grid" width="28" height="28" patternUnits="userSpaceOnUse">
                  <circle cx="1" cy="1" r="0.8" fill={dark ? '#27272A' : '#D4D4D8'} />
                </pattern>
              </defs>
              <rect width="840" height="320" fill="url(#marmot-mesh-grid)" />

              {lanes.map((lane) => {
                const color = healthColor(lane.health);
                const selected = activeLane?.id === lane.id;
                return (
                  <g
                    key={lane.id}
                    className="cursor-pointer"
                    onMouseEnter={() => {
                      setHoveredId(lane.id);
                    }}
                    onMouseLeave={() => {
                      setHoveredId(null);
                    }}
                    onClick={() => {
                      setLockedId(lane.id);
                    }}
                  >
                    <path d={lane.pathD} fill="none" stroke="transparent" strokeWidth="18" />
                    <path
                      d={lane.pathD}
                      fill="none"
                      stroke={color}
                      strokeWidth={selected ? 3 : 1.75}
                      strokeOpacity={selected ? 0.35 : 0.2}
                    />
                    <path
                      d={lane.pathD}
                      fill="none"
                      stroke={color}
                      strokeWidth={selected ? 2.6 : 1.75}
                      strokeDasharray="6 10"
                      strokeLinecap="round"
                      style={{
                        animation:
                          lane.health === 'critical'
                            ? 'none'
                            : `marmotFlow ${lane.speedSec}s linear infinite`,
                        filter: selected ? `drop-shadow(0 0 5px ${color})` : 'none',
                      }}
                    />
                  </g>
                );
              })}

              {/* This Node */}
              <g transform="translate(26, 126)">
                <rect width="136" height="68" rx="10" fill={nodeBg} stroke="#10B981" strokeWidth="1.5" />
                <circle cx="16" cy="20" r="4" fill="#10B981" />
                <text x="27" y="24" fill={textMain} fontSize="11.5" fontWeight="600" fontFamily="monospace">
                  {nodeId.slice(0, 14)}
                </text>
                <text x="14" y="42" fill={textMuted} fontSize="10">
                  {role}
                </text>
                <text x="14" y="57" fill="#10B981" fontSize="10" fontFamily="monospace">
                  {(rxMbps + txMbps).toFixed(1)} Mbps
                </text>
              </g>

              {/* Peer Nodes */}
              {peers.map((ph, idx) => {
                const total = Math.max(1, peers.length);
                const y = (peers.length === 1 ? 160 : 72 + (idx * 176) / (total - 1)) - 33;
                const dot = ph.state === 'up' ? '#10B981' : ph.state === 'down' ? '#EF4444' : '#F59E0B';
                const cfgPeer = peersDetail.data?.find((x) => x.id === ph.id);
                const addr = cfgPeer?.ipv4Pool?.[0] ?? cfgPeer?.ipv6Pool?.[0] ?? 'reverse peer';
                return (
                  <g key={ph.id} transform={`translate(680, ${y})`}>
                    <rect
                      width="136"
                      height="66"
                      rx="10"
                      fill={nodeBg}
                      stroke={nodeBorder}
                      strokeWidth="1.25"
                    />
                    <circle cx="16" cy="20" r="4" fill={dot} />
                    <text
                      x="27"
                      y="24"
                      fill={textMain}
                      fontSize="11.5"
                      fontWeight="600"
                      fontFamily="monospace"
                    >
                      {ph.id.slice(0, 14)}
                    </text>
                    <text x="14" y="41" fill={textMuted} fontSize="10">
                      {ph.activePaths} active · {ph.rttMs ? `${ph.rttMs.toFixed(1)}ms` : ph.state}
                    </text>
                    <text x="14" y="55" fill={textMuted} fontSize="9.5" fontFamily="monospace">
                      {addr}
                    </text>
                  </g>
                );
              })}
            </svg>
          </div>

          {/* Lane Telemetry Inspector */}
          {activeLane && (
            <div className="flex h-full flex-col justify-between rounded-lg border border-zinc-200 bg-zinc-50 p-4 lg:col-span-4 dark:border-zinc-800/80 dark:bg-[#09090B]">
              <div>
                <div className="mb-3 flex items-center justify-between">
                  <span className="text-[11px] font-medium text-zinc-500 uppercase dark:text-zinc-400">
                    {t.overview.laneInspector}
                  </span>
                  <span
                    className="rounded-full border px-2 py-0.5 text-[11px] font-medium"
                    style={{
                      color: healthColor(activeLane.health),
                      borderColor: `${healthColor(activeLane.health)}40`,
                      backgroundColor: `${healthColor(activeLane.health)}15`,
                    }}
                  >
                    {activeLane.health === 'healthy'
                      ? t.overview.healthHealthy
                      : activeLane.health === 'degraded'
                        ? t.overview.healthDegraded
                        : t.overview.healthCritical}
                  </span>
                </div>

                <div className="mb-4">
                  <LtrMetric className="text-base font-semibold">{activeLane.label}</LtrMetric>
                  <div className="mt-1 text-xs text-zinc-500 dark:text-zinc-400">
                    <LtrMetric>
                      {activeLane.from} → {activeLane.to}
                    </LtrMetric>
                  </div>
                </div>

                <div className="grid grid-cols-2 gap-2.5">
                  <div className="rounded-lg border border-zinc-200 bg-white p-2.5 dark:border-zinc-800/80 dark:bg-[#111114]">
                    <div className="text-[11px] text-zinc-500 dark:text-zinc-400">{t.overview.rtt}</div>
                    <LtrMetric className="mt-0.5 text-sm font-semibold">{activeLane.rttMs} ms</LtrMetric>
                  </div>
                  <div className="rounded-lg border border-zinc-200 bg-white p-2.5 dark:border-zinc-800/80 dark:bg-[#111114]">
                    <div className="text-[11px] text-zinc-500 dark:text-zinc-400">{t.overview.jitter}</div>
                    <LtrMetric className="mt-0.5 text-sm font-semibold">{activeLane.jitterMs} ms</LtrMetric>
                  </div>
                  <div className="rounded-lg border border-zinc-200 bg-white p-2.5 dark:border-zinc-800/80 dark:bg-[#111114]">
                    <div className="text-[11px] text-zinc-500 dark:text-zinc-400">{t.overview.loss}</div>
                    <LtrMetric
                      className={`mt-0.5 text-sm font-semibold ${activeLane.lossPct > 1 ? 'text-red-500' : ''}`}
                    >
                      {activeLane.lossPct}%
                    </LtrMetric>
                  </div>
                  <div className="rounded-lg border border-zinc-200 bg-white p-2.5 dark:border-zinc-800/80 dark:bg-[#111114]">
                    <div className="text-[11px] text-zinc-500 dark:text-zinc-400">{t.overview.score}</div>
                    <LtrMetric className="mt-0.5 text-sm font-semibold text-emerald-500">
                      {activeLane.score}%
                    </LtrMetric>
                  </div>
                </div>
              </div>

              <div className="mt-4 flex items-center justify-between border-t border-zinc-200 pt-3 text-xs dark:border-zinc-800/80">
                <span className="text-zinc-500 dark:text-zinc-400">{t.overview.rxTx}</span>
                <LtrMetric className="font-semibold text-emerald-500">{activeLane.mbps} Mbps</LtrMetric>
              </div>
            </div>
          )}
        </div>
      )}
    </div>
  );
}
