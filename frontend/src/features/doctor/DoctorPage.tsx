import { useMutation, useQuery } from '@tanstack/react-query';
import { useState, type FormEvent } from 'react';
import { useSearchParams } from 'react-router-dom';
import { RAW_CARRIERS, formatCarrierStackLabel } from '@/shared/carrierLabel';
import { api, call, type Schemas } from '@/shared/api/client';
import { usePanelText } from '@/shared/i18n/panelText';
import { useI18n } from '@/shared/i18n/useI18n';
import { ErrorMessage } from '@/shared/ui';
import { FlaskIcon, RefreshIcon, SparklesIcon } from '@/shared/ui/icons';
import { LtrMetric } from '@/shared/ui/Sparkline';
import { SpeedTest } from './SpeedTest';

type DoctorReport = Schemas['DoctorReport'];
type DoctorResult = Schemas['DoctorResult'];

const CARRIERS = [
  '',
  'udp',
  'tls',
  'quic',
  'quicv2',
  'https',
  'http2',
  'masque',
  'kcp',
  'ws',
  'grpc',
  'cover',
  'tcp',
  'faketcp',
  'icmp',
  ...RAW_CARRIERS,
  'dns',
  'ssh',
] as const;

export function DoctorPage() {
  const { locale, f, m } = useI18n();
  const t = usePanelText(locale);
  const [params] = useSearchParams();
  const [peer, setPeer] = useState(params.get('peer') ?? '');
  const [transport, setTransport] = useState('');

  const peers = useQuery({
    queryKey: ['peers'],
    queryFn: () => call(api.GET('/peers')),
  });

  const probe = useMutation({
    mutationFn: () =>
      call(
        api.POST('/node/doctor', {
          body: {
            peer: peer.trim() || undefined,
            transport: transport.trim() || undefined,
          },
        }),
      ),
  });

  const onSubmit = (e: FormEvent) => {
    e.preventDefault();
    probe.mutate();
  };

  const report: DoctorReport | undefined = probe.data;
  const results: DoctorResult[] = report?.results ?? [];
  const bestOk = results.find((r) => r.ok);

  return (
    <div className="space-y-5">
      <div>
        <h1 className="flex items-center gap-2 text-lg font-bold">
          <FlaskIcon className="h-5 w-5 text-emerald-500" />
          {t.lab.title}
        </h1>
        <p className="mt-0.5 text-xs text-zinc-500 dark:text-zinc-400">{t.lab.subtitle}</p>
      </div>

      <SpeedTest peers={(peers.data ?? []).map((p) => p.id)} />

      {/* Controls */}
      <form
        onSubmit={onSubmit}
        className="flex flex-wrap items-center gap-3 rounded-xl border border-zinc-200 bg-white p-4 dark:border-zinc-800/80 dark:bg-[#111114]"
      >
        <div className="flex items-center gap-2">
          <span className="text-xs text-zinc-500 dark:text-zinc-400">{t.lab.peerLabel}:</span>
          <select
            value={peer}
            onChange={(e) => {
              setPeer(e.target.value);
            }}
            className="rounded-lg border border-zinc-200 bg-zinc-50 px-2.5 py-1.5 font-mono text-xs outline-none dark:border-zinc-800 dark:bg-[#18181B]"
          >
            <option value="">{t.lab.allPeers}</option>
            {(peers.data ?? []).map((p) => (
              <option key={p.id} value={p.id}>
                {p.id}
              </option>
            ))}
          </select>
        </div>

        <div className="flex items-center gap-2">
          <span className="text-xs text-zinc-500 dark:text-zinc-400">{t.lab.transportLabel}:</span>
          <select
            value={transport}
            onChange={(e) => {
              setTransport(e.target.value);
            }}
            className="rounded-lg border border-zinc-200 bg-zinc-50 px-2.5 py-1.5 font-mono text-xs outline-none dark:border-zinc-800 dark:bg-[#18181B]"
          >
            {CARRIERS.map((c) => (
              <option key={c || 'all'} value={c}>
                {c ? c.toUpperCase() : t.lab.allCarriers}
              </option>
            ))}
          </select>
        </div>

        <button
          type="submit"
          disabled={probe.isPending}
          className="ms-auto flex cursor-pointer items-center gap-1.5 rounded-lg bg-emerald-500 px-4 py-2 text-xs font-semibold text-zinc-950 transition-colors hover:bg-emerald-400 disabled:opacity-60"
        >
          <RefreshIcon className={`h-3.5 w-3.5 ${probe.isPending ? 'animate-spin' : ''}`} />
          {probe.isPending ? t.lab.running : t.lab.runBench}
        </button>
      </form>

      <ErrorMessage error={probe.error} />

      {/* Winning Carrier Banner */}
      {bestOk && (
        <div className="flex items-start gap-3 rounded-xl border border-emerald-500/30 bg-emerald-500/10 p-4">
          <SparklesIcon className="mt-0.5 h-5 w-5 shrink-0 text-emerald-500" />
          <div>
            <h3 className="text-sm font-bold text-emerald-900 dark:text-emerald-300">{t.lab.recTitle}</h3>
            <p className="mt-1 text-xs text-emerald-800 dark:text-emerald-200/80">
              {t.lab.recDesc}
              <LtrMetric className="font-semibold">
                {bestOk.peer} · {formatCarrierStackLabel(bestOk.transport)} ({bestOk.remote}) — RTT{' '}
                {bestOk.rtt_ms != null ? f.ms(bestOk.rtt_ms) : '—'}, Score{' '}
                {bestOk.score != null ? bestOk.score.toFixed(1) : '—'}
              </LtrMetric>
            </p>
          </div>
        </div>
      )}

      {/* Results Table */}
      <div className="overflow-hidden rounded-xl border border-zinc-200 bg-white dark:border-zinc-800/80 dark:bg-[#111114]">
        {!report ? (
          <div className="p-8 text-center text-xs text-zinc-500 dark:text-zinc-400">{m.doctor.empty}</div>
        ) : results.length === 0 ? (
          <div className="p-8 text-center text-xs text-zinc-500 dark:text-zinc-400">{m.common.none}</div>
        ) : (
          <>
            <div className="overflow-x-auto">
              <table className="w-full text-start text-xs">
                <thead className="border-b border-zinc-200 bg-zinc-50 text-zinc-500 dark:border-zinc-800 dark:bg-zinc-900/60 dark:text-zinc-400">
                  <tr>
                    <th className="px-4 py-3 text-start font-medium">{t.lab.colPeer}</th>
                    <th className="px-3 py-3 text-start font-medium">{t.lab.colCarrier}</th>
                    <th className="px-3 py-3 text-start font-medium">{t.lab.colRemote}</th>
                    <th className="px-3 py-3 text-start font-medium">{t.lab.colDial}</th>
                    <th className="px-3 py-3 text-start font-medium">{t.lab.colNoise}</th>
                    <th className="px-3 py-3 text-start font-medium">{t.lab.colPing}</th>
                    <th className="px-3 py-3 text-start font-medium">{t.lab.colJitter}</th>
                    <th className="px-3 py-3 text-start font-medium">{t.lab.colLoss}</th>
                    <th className="px-3 py-3 text-start font-medium">{t.lab.colPmtu}</th>
                    <th className="px-4 py-3 text-end font-medium">{t.lab.colScore}</th>
                  </tr>
                </thead>
                <tbody className="divide-y divide-zinc-200 dark:divide-zinc-800/70">
                  {results.map((r, idx) => (
                    <tr
                      key={`${r.peer}-${r.transport}-${r.remote}-${idx}`}
                      className={idx === 0 && r.ok ? 'bg-emerald-500/5' : ''}
                    >
                      <td className="px-4 py-3 font-medium">
                        <LtrMetric>{r.peer}</LtrMetric>
                      </td>
                      <td className="px-3 py-3 font-medium">
                        <LtrMetric>{formatCarrierStackLabel(r.transport)}</LtrMetric>
                      </td>
                      <td className="px-3 py-3 text-zinc-500 dark:text-zinc-400">
                        <LtrMetric>{r.remote}</LtrMetric>
                      </td>
                      <td className="px-3 py-3">
                        <LtrMetric>{r.dial_ms != null ? `${r.dial_ms.toFixed(1)}ms` : '—'}</LtrMetric>
                      </td>
                      <td className="px-3 py-3">
                        <LtrMetric>
                          {r.ok && r.noise_ms != null ? `${r.noise_ms.toFixed(1)}ms` : '—'}
                        </LtrMetric>
                      </td>
                      <td className="px-3 py-3">
                        <LtrMetric>{r.ok && r.rtt_ms != null ? `${r.rtt_ms.toFixed(1)}ms` : '—'}</LtrMetric>
                      </td>
                      <td className="px-3 py-3">
                        <LtrMetric>
                          {r.ok && r.jitter_ms != null ? `${r.jitter_ms.toFixed(1)}ms` : '—'}
                        </LtrMetric>
                      </td>
                      <td className="px-3 py-3">
                        <LtrMetric
                          className={
                            r.ok ? ((r.loss ?? 0) > 0.01 ? 'text-amber-500' : 'text-emerald-500') : ''
                          }
                        >
                          {r.ok && r.loss != null ? `${(r.loss * 100).toFixed(1)}%` : '—'}
                        </LtrMetric>
                      </td>
                      <td className="px-3 py-3">
                        <LtrMetric>{r.max_datagram_size ? `${r.max_datagram_size} B` : 'stream'}</LtrMetric>
                      </td>
                      <td className="px-4 py-3 text-end">
                        <span
                          className={`rounded-full border px-2 py-0.5 text-[10px] font-semibold uppercase ${
                            r.ok
                              ? 'border-emerald-500/30 bg-emerald-500/15 text-emerald-500'
                              : 'border-red-500/30 bg-red-500/15 text-red-500'
                          }`}
                        >
                          {r.ok ? `v${r.session_version ?? 2} · ${(r.score ?? 0).toFixed(1)}` : r.status}
                        </span>
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>

            {results.some((r) => !r.ok && r.hint) && (
              <div className="space-y-1 border-t border-zinc-200 p-4 text-xs text-zinc-500 dark:border-zinc-800 dark:text-zinc-400">
                {results
                  .filter((r) => !r.ok && r.hint)
                  .map((r, i) => (
                    <p key={`hint-${i}`}>
                      <span className="font-semibold text-amber-500">{m.doctor.hint}</span>{' '}
                      <LtrMetric>
                        [{r.peer} {r.transport} {r.remote}]
                      </LtrMetric>
                      : {r.hint}
                    </p>
                  ))}
              </div>
            )}
          </>
        )}
      </div>
    </div>
  );
}
