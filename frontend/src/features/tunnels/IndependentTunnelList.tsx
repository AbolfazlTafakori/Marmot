import { displayLabel } from '@/shared/i18n/display';
import type { Schemas } from '@/shared/api/client';
import { ErrorMessage } from '@/shared/ui';
import { TrashIcon } from '@/shared/ui/icons';
import { LtrMetric } from '@/shared/ui/Sparkline';

type TunnelView = Schemas['TunnelView'];

import { QuickPorts } from './QuickPorts';
interface Props {
  revision?: string;
  tunnels: TunnelView[] | undefined;
  isError: boolean;
  error: unknown;
  locale: 'fa' | 'en';
  canOperate: boolean;
  busy: boolean;
  onRetry: () => void;
  onEdit: (tun: TunnelView) => void;
  onStart: (id: string) => void;
  onStop: (id: string) => void;
  onClone: (tun: TunnelView) => void;
  onDelete: (id: string) => void;
}

export function IndependentTunnelList({
  revision,
  tunnels,
  isError,
  error,
  locale,
  canOperate,
  busy,
  onRetry,
  onEdit,
  onStart,
  onStop,
  onClone,
  onDelete,
}: Props) {
  if (isError) {
    return (
      <div
        data-testid="v2-tunnels-error"
        className="rounded-xl border border-rose-500/40 bg-rose-500/5 p-4 space-y-2"
      >
        <ErrorMessage error={error} />
        <button
          type="button"
          onClick={onRetry}
          className="cursor-pointer rounded-lg border border-rose-500/40 px-3 py-1 text-xs font-medium text-rose-500 hover:bg-rose-500/10"
        >
          {locale === 'fa' ? 'تلاش مجدد' : 'Retry'}
        </button>
      </div>
    );
  }

  if (!tunnels || tunnels.length === 0) {
    return null;
  }

  return (
    <div className="space-y-3" data-testid="v2-tunnels-list">
      <div className="flex items-center justify-between">
        <h2 className="text-xs font-semibold uppercase tracking-wide text-zinc-500 dark:text-zinc-400">
          {locale === 'fa' ? 'تانل‌های مستقل (v2)' : 'Independent Tunnels (v2)'}
        </h2>
      </div>
      <div className="grid grid-cols-1 gap-3 lg:grid-cols-2">
        {tunnels.map((tun) => (
          <div
            key={tun.id}
            data-testid={`tunnel-card-${tun.id}`}
            className="rounded-xl border border-zinc-200 bg-white p-4 dark:border-zinc-800 dark:bg-[#111114]"
          >
            <div className="flex flex-wrap items-start justify-between gap-2">
              <div className="min-w-0">
                <div className="flex flex-wrap items-center gap-2">
                  <span className="truncate text-sm font-semibold">{tun.name || tun.id}</span>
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
                          : tun.state === 'degraded' || tun.state === 'draining'
                            ? 'bg-amber-500/15 text-amber-500'
                            : 'bg-rose-500/15 text-rose-500'
                    }`}
                  >
                    {displayLabel(tun.state, locale === 'fa')}
                  </span>
                </div>
                <div className="mt-1 flex flex-wrap gap-3 text-[11px] text-zinc-500 dark:text-zinc-400">
                  <span>
                    {tun.mode} · {tun.profile} · {tun.routing}
                  </span>
                  <LtrMetric>
                    {tun.readyMembers}/{tun.totalMembers} peers · {tun.activeLanes}+{tun.standbyLanes} lanes ·
                    gen {tun.generation}
                  </LtrMetric>
                  {tun.quotaBytes > 0 && (
                    <LtrMetric>
                      quota {tun.bytesUsed}/{tun.quotaBytes} B
                    </LtrMetric>
                  )}
                  {tun.readyMembers === 0 && tun.bytesUsed === 0 && (
                    <span className="rounded bg-zinc-500/10 px-1.5 py-0.5 text-[10px] text-zinc-400">
                      {locale === 'fa' ? 'داده کافی نیست' : 'Insufficient data'}
                    </span>
                  )}
                </div>
              </div>
              {tun.members.some((m) => m.paths?.length) && (
                <details className="text-xs">
                  <summary className="cursor-pointer">
                    {locale === 'fa' ? 'جزئیات لاین‌های نشست‌های زنده' : 'Live session lanes'}
                  </summary>
                  <p className="mt-2 text-zinc-500">
                    {locale === 'fa'
                      ? 'سهم هر لاین از بایت‌های تأییدشده در مسیرهای زنده همان نشست'
                      : 'Share of acknowledged bytes across live paths in each session'}
                  </p>
                  {tun.members.map((m) => (
                    <MemberLanes fa={locale === 'fa'} key={m.peerId} member={m} />
                  ))}
                </details>
              )}
              {canOperate && revision && (
                <QuickPorts tunnel={tun} revision={revision} fa={locale === 'fa'} busy={busy} />
              )}
              {canOperate && (
                <div className="flex flex-wrap items-center gap-1.5">
                  <button
                    type="button"
                    disabled={busy}
                    onClick={() => {
                      onEdit(tun);
                    }}
                    className="cursor-pointer rounded-md border border-zinc-300 px-2 py-1 text-[11px] font-medium text-zinc-600 hover:border-emerald-500/40 dark:border-zinc-700 dark:text-zinc-300 disabled:opacity-50"
                  >
                    {locale === 'fa' ? 'ویرایش' : 'Edit'}
                  </button>
                  {tun.enabled ? (
                    <button
                      type="button"
                      disabled={busy}
                      onClick={() => {
                        onStop(tun.id);
                      }}
                      className="cursor-pointer rounded-md border border-amber-500/40 px-2 py-1 text-[11px] font-medium text-amber-500 hover:bg-amber-500/10 disabled:opacity-50"
                    >
                      {locale === 'fa' ? 'توقف' : 'Stop'}
                    </button>
                  ) : (
                    <button
                      type="button"
                      disabled={busy}
                      onClick={() => {
                        onStart(tun.id);
                      }}
                      className="cursor-pointer rounded-md border border-emerald-500/40 px-2 py-1 text-[11px] font-medium text-emerald-500 hover:bg-emerald-500/10 disabled:opacity-50"
                    >
                      {locale === 'fa' ? 'شروع' : 'Start'}
                    </button>
                  )}
                  <button
                    type="button"
                    disabled={busy}
                    onClick={() => {
                      onClone(tun);
                    }}
                    className="cursor-pointer rounded-md border border-zinc-300 px-2 py-1 text-[11px] font-medium text-zinc-600 hover:border-emerald-500/40 dark:border-zinc-700 dark:text-zinc-300 disabled:opacity-50"
                  >
                    {locale === 'fa' ? 'تکثیر' : 'Clone'}
                  </button>
                  <button
                    type="button"
                    disabled={busy}
                    aria-label={locale === 'fa' ? `حذف ${tun.id}` : `Delete ${tun.id}`}
                    onClick={() => {
                      onDelete(tun.id);
                    }}
                    className="cursor-pointer rounded-md border border-rose-500/40 p-1 text-rose-500 hover:bg-rose-500/10 disabled:opacity-50"
                  >
                    <TrashIcon className="h-3.5 w-3.5" />
                  </button>
                </div>
              )}
            </div>
          </div>
        ))}
      </div>
    </div>
  );
}

function MemberLanes({ member, fa }: { fa: boolean; member: TunnelView['members'][number] }) {
  const totals = new Map<string, number>();
  const paths = member.paths ?? [];
  for (const path of paths) {
    if (path.ackedBytes !== undefined)
      totals.set(path.session, (totals.get(path.session) ?? 0) + path.ackedBytes);
  }
  return (
    <>
      {paths.map((p) => {
        const total = totals.get(p.session) ?? 0;
        const share =
          total > 0 && p.ackedBytes !== undefined ? ((100 * p.ackedBytes) / total).toFixed(1) + '%' : '—';
        const id = p.idText ?? String(p.id);
        return (
          <div key={p.session + '-' + id} className="mt-2 break-all font-mono" dir="ltr">
            {member.peerId} · {p.session} · {p.transport} #{id} · {displayLabel(p.state, fa)} · RTT{' '}
            {p.rttMs === undefined ? '—' : p.rttMs.toFixed(2) + ' ms'} · ACK{' '}
            {p.ackedBytes === undefined ? '—' : p.ackedBytes.toLocaleString('en-US') + ' B'} · {share}
            {p.profile && ' · ' + p.profile}
            {p.sentBytesText !== undefined && ' · TX ' + p.sentBytesText + ' B'}
            {p.receivedBytesText !== undefined && ' · RX ' + p.receivedBytesText + ' B'}
            {p.laneDecision && ' · ' + p.laneDecision}
          </div>
        );
      })}
    </>
  );
}
