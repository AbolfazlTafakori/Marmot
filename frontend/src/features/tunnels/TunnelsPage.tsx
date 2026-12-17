import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import QRCode from 'qrcode';
import { Fragment, useState, type FormEvent } from 'react';
import { useNavigate } from 'react-router-dom';
import { useLive } from '@/app/live';
import { formatCarrierStackLabel } from '@/shared/carrierLabel';
import { PathsTable } from '@/features/peers/PathsTable';
import { PeerForm } from '@/features/peers/PeerForm';
import { api, call, validationOf, type Schemas } from '@/shared/api/client';
import { useAuth } from '@/shared/auth/context';
import { usePanelText } from '@/shared/i18n/panelText';
import { fill, useI18n } from '@/shared/i18n/useI18n';
import { ApplyWarnings, ErrorMessage, Loading } from '@/shared/ui';
import {
  CheckIcon,
  CopyIcon,
  FileTextIcon,
  FlaskIcon,
  LinkIcon,
  PlusIcon,
  TerminalIcon,
  TrashIcon,
  XIcon,
} from '@/shared/ui/icons';
import { LtrMetric } from '@/shared/ui/Sparkline';
import { ValidationIssues } from '@/shared/ui/ValidationIssues';

type PeerView = Schemas['PeerView'];
type Peer = Schemas['Peer'];
type TunnelView = Schemas['TunnelView'];

export function TunnelsPage() {
  const { locale, m, f } = useI18n();
  const t = usePanelText(locale);
  const { can } = useAuth();
  const { events, openWizard } = useLive();
  const qc = useQueryClient();
  const navigate = useNavigate();

  const peers = useQuery({
    queryKey: ['peers'],
    queryFn: () => call(api.GET('/peers')),
    refetchInterval: 8000,
  });
  const tunnels = useQuery({
    queryKey: ['tunnels'],
    queryFn: async () => {
      try {
        return await call(api.GET('/tunnels'));
      } catch {
        return { tunnels: [] as TunnelView[] };
      }
    },
    refetchInterval: 8000,
  });
  const steering = useQuery({
    queryKey: ['steering'],
    queryFn: () => call(api.GET('/steering')),
  });

  const [joinOpen, setJoinOpen] = useState(false);
  const [joinUri, setJoinUri] = useState('');
  const [editing, setEditing] = useState<PeerView | null>(null);
  const [expandedPaths, setExpandedPaths] = useState<string | null>(null);
  const [logsPeer, setLogsPeer] = useState<string | null>(null);
  const [pairModal, setPairModal] = useState<{
    peerId: string;
    command: string;
    uri: string;
    qr: string;
    isReturn?: boolean;
  } | null>(null);
  const [copied, setCopied] = useState(false);
  const [warnings, setWarnings] = useState<string[] | null>(null);

  const joinMut = useMutation({
    mutationFn: (uri: string) => call(api.POST('/tunnels/join', { body: { uri } })),
    onSuccess: async (res) => {
      setWarnings(res.warnings ?? null);
      setJoinUri('');
      setJoinOpen(false);
      void qc.invalidateQueries();
      if (res.uri) {
        let qr = '';
        try {
          qr = await QRCode.toDataURL(res.uri, { margin: 1, width: 148 });
        } catch {
          qr = '';
        }
        setPairModal({
          peerId: res.peerId,
          command: res.command,
          uri: res.uri,
          qr,
          isReturn: true,
        });
      }
    },
  });

  const updatePeer = useMutation({
    mutationFn: (p: Peer) =>
      call(api.PUT('/peers/{peerId}', { params: { path: { peerId: p.id } }, body: p })),
    onSuccess: (res) => {
      setWarnings(res.warnings ?? null);
      setEditing(null);
      void qc.invalidateQueries();
    },
  });

  const removePeer = useMutation({
    mutationFn: (id: string) => call(api.DELETE('/peers/{peerId}', { params: { path: { peerId: id } } })),
    onSuccess: () => {
      void qc.invalidateQueries();
    },
  });

  const startTunnelMut = useMutation({
    mutationFn: (tunnelId: string) =>
      call(api.POST('/tunnels/{tunnelId}/start', { params: { path: { tunnelId } } })),
    onSuccess: () => {
      void qc.invalidateQueries({ queryKey: ['tunnels'] });
    },
  });

  const stopTunnelMut = useMutation({
    mutationFn: (tunnelId: string) =>
      call(api.POST('/tunnels/{tunnelId}/stop', { params: { path: { tunnelId } } })),
    onSuccess: () => {
      void qc.invalidateQueries({ queryKey: ['tunnels'] });
    },
  });

  const deleteTunnelMut = useMutation({
    mutationFn: (tunnelId: string) =>
      call(api.DELETE('/tunnels/{tunnelId}', { params: { path: { tunnelId } } })),
    onSuccess: () => {
      void qc.invalidateQueries();
    },
  });

  const cloneTunnelMut = useMutation({
    mutationFn: (tun: TunnelView) =>
      call(
        api.POST('/tunnels/{tunnelId}/clone', {
          params: { path: { tunnelId: tun.id } },
          body: {
            newId: `${tun.id}-copy`,
            newName: `${tun.name || tun.id} (Copy)`,
            newPort: (tun.services[0]?.port ?? 20000) + 100,
          },
        }),
      ),
    onSuccess: () => {
      void qc.invalidateQueries({ queryKey: ['tunnels'] });
    },
  });

  const openPairLink = async (peerId: string) => {
    const res = await call(api.GET('/tunnels/{peerId}/link', { params: { path: { peerId } } }));
    let qr = '';
    try {
      qr = await QRCode.toDataURL(res.uri, { margin: 1, width: 148 });
    } catch {
      qr = '';
    }
    setPairModal({ peerId, command: res.command, uri: res.uri, qr });
  };

  const onJoinSubmit = (e: FormEvent) => {
    e.preventDefault();
    if (!joinUri.trim()) return;
    joinMut.mutate(joinUri.trim());
  };

  const copyText = (txt: string) => {
    void navigator.clipboard.writeText(txt);
    setCopied(true);
    window.setTimeout(() => {
      setCopied(false);
    }, 1800);
  };

  const allPorts = steering.data?.ports ?? [];

  return (
    <div className="space-y-5">
      {/* Header */}
      <div className="flex flex-col justify-between gap-3 sm:flex-row sm:items-center">
        <div>
          <h1 className="text-lg font-bold">{t.tunnels.title}</h1>
          <p className="mt-0.5 text-xs text-zinc-500 dark:text-zinc-400">{t.tunnels.subtitle}</p>
        </div>
        {can('operator') && (
          <div className="flex items-center gap-2">
            <button
              type="button"
              onClick={() => {
                setJoinOpen(!joinOpen);
              }}
              className="flex cursor-pointer items-center gap-1.5 rounded-lg border border-zinc-200 bg-zinc-50 px-3 py-2 text-xs font-medium hover:border-emerald-500/50 dark:border-zinc-800 dark:bg-[#18181B]"
            >
              <LinkIcon className="h-3.5 w-3.5 text-emerald-500" />
              {t.joinTunnel}
            </button>
            <button
              type="button"
              onClick={openWizard}
              className="flex cursor-pointer items-center gap-1.5 rounded-lg bg-emerald-500 px-3.5 py-2 text-xs font-semibold text-zinc-950 hover:bg-emerald-400"
            >
              <PlusIcon className="h-4 w-4" />
              {t.newTunnel}
            </button>
          </div>
        )}
      </div>

      <ApplyWarnings warnings={warnings} />
      <ErrorMessage
        error={
          peers.error ??
          removePeer.error ??
          joinMut.error ??
          startTunnelMut.error ??
          stopTunnelMut.error ??
          cloneTunnelMut.error ??
          deleteTunnelMut.error
        }
      />

      {/* Independent v2 Tunnels (real backend state, decoupled from 1:1 peers) */}
      {(tunnels.data?.tunnels.length ?? 0) > 0 && (
        <div className="space-y-3" data-testid="v2-tunnels-list">
          <div className="grid grid-cols-1 gap-3 lg:grid-cols-2">
            {(tunnels.data?.tunnels ?? []).map((tun) => (
              <div
                key={tun.id}
                className="rounded-xl border border-zinc-200 bg-white p-4 dark:border-zinc-800 dark:bg-[#111114]"
              >
                <div className="flex items-start justify-between gap-2">
                  <div>
                    <div className="flex items-center gap-2">
                      <span className="text-sm font-semibold">{tun.name || tun.id}</span>
                      <span
                        dir="ltr"
                        className="rounded bg-zinc-100 px-1.5 py-0.5 font-mono text-[10px] text-zinc-600 dark:bg-zinc-800 dark:text-zinc-300"
                      >
                        {tun.id}
                      </span>
                      <span
                        className={`rounded-full px-2 py-0.5 text-[10px] font-medium ${
                          tun.state === 'ready'
                            ? 'bg-emerald-500/15 text-emerald-500'
                            : tun.state === 'stopped'
                              ? 'bg-zinc-500/15 text-zinc-400'
                              : tun.state === 'degraded'
                                ? 'bg-amber-500/15 text-amber-500'
                                : 'bg-rose-500/15 text-rose-500'
                        }`}
                      >
                        {tun.state}
                      </span>
                    </div>
                    <div className="mt-1 flex flex-wrap gap-3 text-[11px] text-zinc-500 dark:text-zinc-400">
                      <span>
                        {tun.mode} · {tun.profile} · {tun.routing}
                      </span>
                      <LtrMetric>
                        {tun.readyMembers}/{tun.totalMembers} peers · {tun.activeLanes}+{tun.standbyLanes}{' '}
                        lanes · gen {tun.generation}
                      </LtrMetric>
                      {tun.readyMembers === 0 && tun.bytesUsed === 0 && (
                        <span className="rounded bg-zinc-500/10 px-1.5 py-0.5 text-[10px] text-zinc-400">
                          {locale === 'fa' ? 'داده کافی نیست' : 'Insufficient data'}
                        </span>
                      )}
                    </div>
                  </div>
                  {can('operator') && (
                    <div className="flex items-center gap-1.5">
                      {tun.enabled ? (
                        <button
                          type="button"
                          disabled={stopTunnelMut.isPending}
                          onClick={() => {
                            stopTunnelMut.mutate(tun.id);
                          }}
                          className="cursor-pointer rounded-md border border-amber-500/40 px-2.5 py-1 text-[11px] font-medium text-amber-500 hover:bg-amber-500/10 disabled:opacity-50"
                        >
                          {locale === 'fa' ? 'توقف' : 'Stop'}
                        </button>
                      ) : (
                        <button
                          type="button"
                          disabled={startTunnelMut.isPending}
                          onClick={() => {
                            startTunnelMut.mutate(tun.id);
                          }}
                          className="cursor-pointer rounded-md border border-emerald-500/40 px-2.5 py-1 text-[11px] font-medium text-emerald-500 hover:bg-emerald-500/10 disabled:opacity-50"
                        >
                          {locale === 'fa' ? 'شروع' : 'Start'}
                        </button>
                      )}
                      <button
                        type="button"
                        disabled={cloneTunnelMut.isPending}
                        onClick={() => {
                          cloneTunnelMut.mutate(tun);
                        }}
                        className="cursor-pointer rounded-md border border-zinc-300 px-2 py-1 text-[11px] font-medium text-zinc-600 hover:border-emerald-500/40 dark:border-zinc-700 dark:text-zinc-300 disabled:opacity-50"
                        title={locale === 'fa' ? 'تکثیر با شناسه جدید' : 'Clone with new ID'}
                      >
                        {locale === 'fa' ? 'تکثیر' : 'Clone'}
                      </button>
                      <button
                        type="button"
                        disabled={deleteTunnelMut.isPending}
                        onClick={() => {
                          deleteTunnelMut.mutate(tun.id);
                        }}
                        className="cursor-pointer rounded-md border border-rose-500/30 p-1 text-rose-500 hover:bg-rose-500/10 disabled:opacity-50"
                        title={
                          locale === 'fa'
                            ? 'حذف تانل (همتا حفظ می‌شود)'
                            : 'Delete tunnel (keeps shared peers)'
                        }
                      >
                        <TrashIcon className="h-3.5 w-3.5" />
                      </button>
                    </div>
                  )}
                </div>
                {tun.lastError && (
                  <div className="mt-2 rounded bg-rose-500/10 px-2.5 py-1 text-[11px] text-rose-400">
                    {tun.lastError}
                  </div>
                )}
              </div>
            ))}
          </div>
        </div>
      )}

      {/* Join Existing Tunnel via marmot:// URI */}
      {joinOpen && (
        <form
          onSubmit={onJoinSubmit}
          className="space-y-3 rounded-xl border border-emerald-500/30 bg-white p-4 dark:bg-[#111114]"
        >
          <div className="text-xs font-semibold">{t.tunnels.joinTitle}</div>
          <div className="flex flex-wrap gap-2">
            <input
              dir="ltr"
              value={joinUri}
              onChange={(e) => {
                setJoinUri(e.target.value);
              }}
              placeholder={t.tunnels.joinPlaceholder}
              className="min-w-60 flex-1 rounded-lg border border-zinc-200 bg-zinc-50 px-3 py-2 font-mono text-xs outline-none focus:border-emerald-500 dark:border-zinc-800 dark:bg-[#09090B]"
            />
            <button
              type="submit"
              disabled={joinMut.isPending || !joinUri.trim()}
              className="cursor-pointer rounded-lg bg-emerald-500 px-4 py-2 text-xs font-semibold text-zinc-950 hover:bg-emerald-400 disabled:opacity-50"
            >
              {t.tunnels.joinSubmit}
            </button>
          </div>
        </form>
      )}

      {/* Inline Edit Modal/Card for Advanced Endpoint Tweaks */}
      {editing && (
        <div className="rounded-xl border border-zinc-200 bg-white p-4 dark:border-zinc-800 dark:bg-[#111114]">
          <ValidationIssues result={validationOf(updatePeer.error)} />
          <PeerForm
            initial={editing}
            busy={updatePeer.isPending}
            onSubmit={(p) => {
              updatePeer.mutate(p);
            }}
            onCancel={() => {
              setEditing(null);
            }}
          />
        </div>
      )}

      {/* Tunnel Cards Grid */}
      {!peers.data ? (
        <Loading />
      ) : peers.data.length === 0 ? (
        <div className="rounded-xl border border-dashed border-zinc-300 bg-white p-10 text-center dark:border-zinc-800 dark:bg-[#111114]">
          <p className="text-sm text-zinc-500 dark:text-zinc-400">{t.overview.noTunnelsDesc}</p>
          {can('operator') && (
            <button
              type="button"
              onClick={openWizard}
              className="mt-4 inline-flex cursor-pointer items-center gap-1.5 rounded-lg bg-emerald-500 px-4 py-2 text-xs font-semibold text-zinc-950 hover:bg-emerald-400"
            >
              <PlusIcon className="h-4 w-4" />
              {t.newTunnel}
            </button>
          )}
        </div>
      ) : (
        <div className="grid grid-cols-1 gap-4 lg:grid-cols-2">
          {peers.data.map((tun) => {
            const isPendingKey = !tun.publicKey || tun.publicKey === 'pending';
            const state = tun.health?.state ?? 'down';
            const statusDot = isPendingKey
              ? 'bg-amber-500'
              : state === 'up'
                ? 'bg-emerald-500 shadow-[0_0_8px_#10B981]'
                : state === 'down'
                  ? 'bg-red-500'
                  : 'bg-amber-500';
            const isReverse =
              tun.endpoints.length === 0 || tun.endpoints.every((e) => e.direction === 'inbound');
            const peerIp = tun.ipv4Pool?.[0] ?? tun.ipv6Pool?.[0] ?? 'inbound reverse';
            const rtt = isPendingKey
              ? t.common.pendingKeyBadge
              : tun.health?.rttMs
                ? `${tun.health.rttMs.toFixed(1)}ms RTT`
                : m.status.states[state];

            const stackLayers =
              tun.endpoints.length > 0
                ? [
                    ...new Set(tun.endpoints.map((e) => formatCarrierStackLabel(e.transport, e.options))),
                    'Session v2',
                  ]
                : ['Reverse Inbound', 'Noise_IK', 'Session v2'];

            return (
              <div
                key={tun.id}
                className="flex flex-col justify-between gap-4 rounded-xl border border-zinc-200 bg-white p-4 transition-all dark:border-zinc-800/80 dark:bg-[#111114]"
              >
                {/* Card Header */}
                <div className="flex items-start justify-between gap-2">
                  <div>
                    <div className="flex items-center gap-2">
                      <span className={`h-2 w-2 rounded-full ${statusDot}`} />
                      <LtrMetric className="text-sm font-bold">{tun.id}</LtrMetric>
                      <span className="rounded-full border border-zinc-200 bg-zinc-50 px-2 py-0.5 text-[10px] font-medium dark:border-zinc-800 dark:bg-[#18181B]">
                        {isReverse ? t.tunnels.topoTypes.reverse : t.tunnels.topoTypes.bidir}
                      </span>
                    </div>
                    <div className="mt-1 text-[11px] text-zinc-500 dark:text-zinc-400">
                      <LtrMetric>
                        {peerIp} · {rtt} · {tun.health?.activePaths ?? 0} {m.status.activePaths}
                      </LtrMetric>
                    </div>
                  </div>

                  {can('operator') && (
                    <div className="flex items-center gap-1.5">
                      <button
                        type="button"
                        onClick={() => {
                          setEditing(tun);
                        }}
                        className="cursor-pointer rounded-md border border-zinc-200 bg-zinc-50 px-2 py-1 text-[11px] hover:border-zinc-400 dark:border-zinc-800 dark:bg-[#18181B]"
                      >
                        {m.common.edit}
                      </button>
                      <button
                        type="button"
                        onClick={() => {
                          if (window.confirm(fill(m.peers.confirmDelete, { id: tun.id }))) {
                            removePeer.mutate(tun.id);
                          }
                        }}
                        className="cursor-pointer rounded-md p-1 text-zinc-500 hover:text-red-500"
                        title={m.common.delete}
                      >
                        <TrashIcon className="h-3.5 w-3.5" />
                      </button>
                    </div>
                  )}
                </div>

                {/* Carrier Stack Pipeline */}
                <div>
                  <div className="mb-1.5 text-[11px] text-zinc-500 dark:text-zinc-400">
                    {t.tunnels.carrierStack}
                  </div>
                  <div className="flex flex-wrap items-center gap-1.5" dir="ltr">
                    {stackLayers.map((layer, idx) => (
                      <Fragment key={layer}>
                        <span className="rounded border border-zinc-200 bg-zinc-100 px-2 py-0.5 font-mono text-[11px] text-zinc-800 dark:border-zinc-700/80 dark:bg-zinc-900 dark:text-zinc-200">
                          {layer}
                        </span>
                        {idx < stackLayers.length - 1 && <span className="text-[10px] text-zinc-500">→</span>}
                      </Fragment>
                    ))}
                  </div>
                </div>

                {/* Port Mappings */}
                <div>
                  <div className="mb-1.5 text-[11px] text-zinc-500 dark:text-zinc-400">{t.tunnels.ports}</div>
                  <div className="flex flex-wrap gap-1.5">
                    {allPorts.length === 0 ? (
                      <span className="text-xs text-zinc-500">{m.common.none}</span>
                    ) : (
                      allPorts.slice(0, 6).map((p) => (
                        <LtrMetric
                          key={p.port}
                          className="rounded border border-zinc-200 bg-zinc-50 px-2 py-0.5 text-[11px] dark:border-zinc-800 dark:bg-[#18181B]"
                        >
                          :{p.port} → :{p.targetPort ?? p.port} {p.class === 'vip' ? '(VIP)' : ''}
                        </LtrMetric>
                      ))
                    )}
                  </div>
                </div>

                {/* Live Traffic Quota & Rate-Limit Bar */}
                {(() => {
                  const usedBytes = (tun.health?.bytesSent ?? 0) + (tun.health?.bytesRecv ?? 0);
                  const quotaBytes = tun.quotaBytes ?? tun.health?.quotaBytes ?? 0;
                  const rateBps = tun.rateBps ?? tun.health?.rateBps ?? 0;
                  const pct = quotaBytes > 0 ? Math.min(100, (usedBytes / quotaBytes) * 100) : 0;
                  const exceeded =
                    Boolean(tun.health?.quotaExceeded) || (quotaBytes > 0 && usedBytes >= quotaBytes);
                  return (
                    <div className="space-y-1.5">
                      <div className="flex items-center justify-between text-[11px] text-zinc-500 dark:text-zinc-400">
                        <span>{t.tunnels.quotaUsage}</span>
                        <LtrMetric className={exceeded ? 'font-semibold text-red-500' : ''}>
                          {f.bytes(usedBytes)} /{' '}
                          {quotaBytes > 0 ? f.bytes(quotaBytes) : t.tunnels.quotaUnlimited}
                          {rateBps > 0 ? ` · ${((rateBps * 8) / 1e6).toFixed(0)} Mbps` : ''}
                        </LtrMetric>
                      </div>
                      {quotaBytes > 0 && (
                        <div className="h-1.5 w-full overflow-hidden rounded-full bg-zinc-200 dark:bg-zinc-800">
                          <div
                            className={`h-full rounded-full transition-all ${
                              exceeded ? 'bg-red-500' : pct > 80 ? 'bg-amber-500' : 'bg-emerald-500'
                            }`}
                            style={{ width: `${pct.toFixed(1)}%` }}
                          />
                        </div>
                      )}
                    </div>
                  );
                })()}

                {/* Live Paths Expandable Drawer */}
                {expandedPaths === tun.id && (
                  <div className="rounded-lg border border-zinc-200 bg-zinc-50 p-2.5 dark:border-zinc-800 dark:bg-[#09090B]">
                    <PathsTable peerId={tun.id} />
                  </div>
                )}

                {/* Quick Actions */}
                <div className="flex flex-wrap items-center gap-2 border-t border-zinc-200 pt-3 dark:border-zinc-800/80">
                  <button
                    type="button"
                    onClick={() => {
                      void openPairLink(tun.id);
                    }}
                    className="flex cursor-pointer items-center gap-1.5 rounded-lg border border-zinc-200 bg-zinc-50 px-2.5 py-1.5 text-xs font-medium transition-colors hover:border-emerald-500/50 dark:border-zinc-800 dark:bg-[#18181B]"
                  >
                    <LinkIcon className="h-3.5 w-3.5 text-emerald-500" />
                    {t.tunnels.pairLink}
                  </button>
                  <button
                    type="button"
                    onClick={() => {
                      setLogsPeer(tun.id);
                    }}
                    className="flex cursor-pointer items-center gap-1.5 rounded-lg border border-zinc-200 bg-zinc-50 px-2.5 py-1.5 text-xs font-medium transition-colors hover:border-zinc-500 dark:border-zinc-800 dark:bg-[#18181B]"
                  >
                    <FileTextIcon className="h-3.5 w-3.5" />
                    {t.tunnels.logs}
                  </button>
                  <button
                    type="button"
                    onClick={() => {
                      void navigate(`/lab?peer=${encodeURIComponent(tun.id)}`);
                    }}
                    className="flex cursor-pointer items-center gap-1.5 rounded-lg border border-zinc-200 bg-zinc-50 px-2.5 py-1.5 text-xs font-medium transition-colors hover:border-zinc-500 dark:border-zinc-800 dark:bg-[#18181B]"
                  >
                    <FlaskIcon className="h-3.5 w-3.5" />
                    {t.tunnels.pathTest}
                  </button>
                  <button
                    type="button"
                    onClick={() => {
                      setExpandedPaths(expandedPaths === tun.id ? null : tun.id);
                    }}
                    className="ms-auto cursor-pointer rounded-lg border border-zinc-200 bg-zinc-50 px-2.5 py-1.5 text-xs font-medium dark:border-zinc-800 dark:bg-[#18181B]"
                  >
                    {m.peers.paths}
                  </button>
                </div>
              </div>
            );
          })}
        </div>
      )}

      {/* PAIR LINK MODAL */}
      {pairModal && (
        <div className="fixed inset-0 z-50 flex items-center justify-center bg-black/70 p-4 backdrop-blur-sm">
          <div className="w-full max-w-lg space-y-4 rounded-xl border border-zinc-200 bg-white p-5 dark:border-zinc-800 dark:bg-[#111114]">
            <div className="flex items-center justify-between">
              <h3 className="flex items-center gap-2 text-sm font-bold">
                <LinkIcon className="h-4 w-4 text-emerald-500" />
                {pairModal.isReturn ? t.common.returnModalTitle : t.common.pairModalTitle} ·{' '}
                <LtrMetric>{pairModal.peerId}</LtrMetric>
              </h3>
              <button
                type="button"
                onClick={() => {
                  setPairModal(null);
                }}
                className="cursor-pointer rounded p-1 hover:bg-zinc-200 dark:hover:bg-zinc-800"
              >
                <XIcon className="h-4 w-4" />
              </button>
            </div>
            <div className="rounded-lg border border-amber-500/30 bg-amber-500/10 px-3 py-2 text-[11px] font-medium text-amber-600 dark:text-amber-400">
              {t.wizard.secWarning}
            </div>
            {pairModal.qr && (
              <div className="flex justify-center">
                <div className="rounded-xl border border-zinc-200 bg-white p-2">
                  <img src={pairModal.qr} alt="pairing QR" className="h-32 w-32" />
                </div>
              </div>
            )}
            <div
              dir="ltr"
              className="rounded-lg border border-zinc-200 bg-zinc-50 p-3 font-mono text-xs break-all text-emerald-700 dark:border-zinc-800 dark:bg-[#09090B] dark:text-emerald-400"
            >
              {pairModal.command}
            </div>
            <div className="flex justify-end gap-2">
              <button
                type="button"
                onClick={() => {
                  copyText(pairModal.command);
                }}
                className="flex cursor-pointer items-center gap-1.5 rounded-lg bg-emerald-500 px-3.5 py-2 text-xs font-semibold text-zinc-950"
              >
                {copied ? <CheckIcon className="h-3.5 w-3.5" /> : <CopyIcon className="h-3.5 w-3.5" />}
                {copied ? t.common.copied : t.common.copy}
              </button>
              <button
                type="button"
                onClick={() => {
                  setPairModal(null);
                }}
                className="cursor-pointer rounded-lg border border-zinc-200 bg-zinc-50 px-3.5 py-2 text-xs font-medium dark:border-zinc-800 dark:bg-[#18181B]"
              >
                {t.common.close}
              </button>
            </div>
          </div>
        </div>
      )}

      {/* REAL WEBSOCKET LIVE LOGS DRAWER */}
      {logsPeer && (
        <div className="fixed inset-0 z-50 flex justify-end bg-black/60 backdrop-blur-xs">
          <div className="flex h-full w-full max-w-md flex-col border-s border-zinc-200 bg-white p-5 dark:border-zinc-800 dark:bg-[#111114]">
            <div className="flex items-center justify-between border-b border-zinc-200 pb-3 dark:border-zinc-800">
              <div className="flex items-center gap-2">
                <TerminalIcon className="h-4 w-4 text-emerald-500" />
                <span className="text-sm font-bold">
                  {t.common.liveLogsTitle} · <LtrMetric>{logsPeer}</LtrMetric>
                </span>
              </div>
              <button
                type="button"
                onClick={() => {
                  setLogsPeer(null);
                }}
                className="cursor-pointer rounded p-1 hover:bg-zinc-200 dark:hover:bg-zinc-800"
              >
                <XIcon className="h-4 w-4" />
              </button>
            </div>
            <div
              dir="ltr"
              className="mt-3 flex-1 space-y-1.5 overflow-y-auto rounded-lg border border-zinc-800 bg-[#09090B] p-3 font-mono text-[11px] text-zinc-300"
            >
              {events.length === 0 ? (
                <div className="text-zinc-500">{t.common.noLogsYet}</div>
              ) : (
                events.map((ev, idx) => (
                  <div
                    key={`${ev.at}-${idx}`}
                    className={
                      ev.type === 'failover'
                        ? 'text-amber-400'
                        : ev.type === 'peer.state'
                          ? 'text-emerald-400'
                          : 'text-zinc-300'
                    }
                  >
                    [{new Date(ev.at).toLocaleTimeString('en-GB')}] {ev.type.toUpperCase()}{' '}
                    {ev.data ? JSON.stringify(ev.data) : ''}
                  </div>
                ))
              )}
            </div>
          </div>
        </div>
      )}
    </div>
  );
}
