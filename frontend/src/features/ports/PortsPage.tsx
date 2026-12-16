import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useEffect, useState, type FormEvent } from 'react';
import { api, call, validationOf, type Schemas } from '@/shared/api/client';
import { useAuth } from '@/shared/auth/context';
import { usePanelText } from '@/shared/i18n/panelText';
import { useI18n } from '@/shared/i18n/useI18n';
import { Alert, ApplyWarnings, ErrorMessage, Loading } from '@/shared/ui';
import { LockIcon, PlusIcon, TrashIcon } from '@/shared/ui/icons';
import { LtrMetric } from '@/shared/ui/Sparkline';
import { ValidationIssues } from '@/shared/ui/ValidationIssues';

type Rule = Schemas['PortRule'];

interface Row {
  port: string;
  class: Rule['class'];
  tcp: boolean;
  udp: boolean;
  targetPort: string;
}

function toRows(rules: Rule[]): Row[] {
  return rules.map((r) => ({
    port: String(r.port),
    class: r.class,
    tcp: r.protocols.includes('tcp'),
    udp: r.protocols.includes('udp'),
    targetPort: r.targetPort ? String(r.targetPort) : '',
  }));
}

function fromRows(rows: Row[]): Rule[] {
  return rows.map((r) => {
    const protocols: Rule['protocols'] = [];
    if (r.tcp) protocols.push('tcp');
    if (r.udp) protocols.push('udp');
    const rule: Rule = { port: Number(r.port), class: r.class, protocols };
    if (r.targetPort.trim() !== '') rule.targetPort = Number(r.targetPort);
    return rule;
  });
}

export function PortsPage() {
  const { locale, m } = useI18n();
  const t = usePanelText(locale);
  const { can } = useAuth();
  const qc = useQueryClient();
  const q = useQuery({ queryKey: ['steering'], queryFn: () => call(api.GET('/steering')) });

  const [rows, setRows] = useState<Row[] | null>(null);
  const [saved, setSaved] = useState(false);
  const [warnings, setWarnings] = useState<string[] | null>(null);

  useEffect(() => {
    if (q.data && rows === null) setRows(toRows(q.data.ports));
  }, [q.data, rows]);

  const save = useMutation({
    mutationFn: (ports: Rule[]) => call(api.PUT('/steering', { body: { ports } })),
    onSuccess: (data) => {
      setRows(toRows(data.ports));
      setWarnings(data.warnings ?? null);
      setSaved(true);
      void qc.invalidateQueries({ queryKey: ['steering'] });
    },
  });

  const update = (i: number, patch: Partial<Row>) => {
    setSaved(false);
    setRows((cur) => (cur ?? []).map((r, idx) => (idx === i ? { ...r, ...patch } : r)));
  };

  const onSubmit = (e: FormEvent) => {
    e.preventDefault();
    if (rows) save.mutate(fromRows(rows));
  };

  const writable = can('operator');
  const currentPorts = q.data?.ports ?? [];
  const tunneledList = currentPorts.filter((p) => p.class === 'tunneled');
  const vipList = currentPorts.filter((p) => p.class === 'vip');
  const panelPort = window.location.port || '7443';

  return (
    <div className="space-y-5">
      <div>
        <h1 className="text-lg font-bold">{t.routing.title}</h1>
        <p className="mt-0.5 text-xs text-zinc-500 dark:text-zinc-400">{t.routing.subtitle}</p>
      </div>

      {/* 3 Visual Steering Buckets */}
      <div className="grid grid-cols-1 gap-4 md:grid-cols-3">
        {/* Tunneled */}
        <div className="rounded-xl border border-zinc-200 bg-white p-4 dark:border-zinc-800/80 dark:bg-[#111114]">
          <h3 className="mb-3 flex items-center gap-2 text-xs font-semibold">
            <span className="h-2 w-2 rounded-full bg-emerald-500" />
            {t.routing.tunneledPorts}
          </h3>
          <div className="space-y-2">
            {tunneledList.length === 0 ? (
              <p className="text-xs text-zinc-500">{m.common.none}</p>
            ) : (
              tunneledList.map((p) => (
                <div
                  key={p.port}
                  className="rounded-lg border border-zinc-200 bg-zinc-50 p-2 text-xs dark:border-zinc-800 dark:bg-[#18181B]"
                >
                  <LtrMetric>
                    :{p.port} → :{p.targetPort ?? p.port} ({p.protocols.join('/').toUpperCase()})
                  </LtrMetric>
                </div>
              ))
            )}
          </div>
        </div>

        {/* VIP Duplicated */}
        <div className="rounded-xl border border-zinc-200 bg-white p-4 dark:border-zinc-800/80 dark:bg-[#111114]">
          <h3 className="mb-3 flex items-center gap-2 text-xs font-semibold">
            <span className="h-2 w-2 rounded-full bg-blue-500" />
            {t.routing.vipPorts}
          </h3>
          <div className="space-y-2">
            {vipList.length === 0 ? (
              <p className="text-xs text-zinc-500">{m.common.none}</p>
            ) : (
              vipList.map((p) => (
                <div
                  key={p.port}
                  className="rounded-lg border border-blue-500/30 bg-blue-50 p-2 text-xs text-blue-800 dark:bg-blue-500/10 dark:text-blue-300"
                >
                  <LtrMetric>
                    :{p.port} → :{p.targetPort ?? p.port} (2x Zero-Drop)
                  </LtrMetric>
                </div>
              ))
            )}
          </div>
        </div>

        {/* Safety-Locked Bypassed */}
        <div className="rounded-xl border border-zinc-200 bg-white p-4 dark:border-zinc-800/80 dark:bg-[#111114]">
          <h3 className="mb-1 flex items-center gap-2 text-xs font-semibold">
            <LockIcon className="h-3.5 w-3.5 text-amber-500" />
            {t.routing.bypassPorts}
          </h3>
          <p className="mb-3 text-[11px] text-zinc-500 dark:text-zinc-400">{t.routing.bypassNote}</p>
          <div className="space-y-2">
            {[`:22/TCP — OpenSSH Daemon`, `:${panelPort}/TCP — Marmot Web Panel`].map((item) => (
              <div
                key={item}
                className="flex items-center justify-between rounded-lg border border-amber-200 bg-amber-50 p-2 text-xs text-amber-900 dark:border-amber-500/30 dark:bg-amber-500/10 dark:text-amber-300"
              >
                <LtrMetric>{item}</LtrMetric>
                <LockIcon className="h-3 w-3 shrink-0" />
              </div>
            ))}
          </div>
        </div>
      </div>

      {/* Live Steering Rule Editor */}
      <div className="rounded-xl border border-zinc-200 bg-white p-4 sm:p-5 dark:border-zinc-800/80 dark:bg-[#111114]">
        <ErrorMessage error={q.error} />
        {rows === null ? (
          <Loading />
        ) : (
          <form onSubmit={onSubmit} className="space-y-4">
            {saved && <Alert tone="success">{m.common.saved}</Alert>}
            <ApplyWarnings warnings={warnings} />
            <ValidationIssues result={validationOf(save.error)} />
            {!validationOf(save.error) && <ErrorMessage error={save.error} />}

            <div className="overflow-x-auto">
              <table className="w-full text-xs">
                <thead className="border-b border-zinc-200 text-zinc-500 dark:border-zinc-800 dark:text-zinc-400">
                  <tr>
                    <th className="px-3 py-2 text-start">{m.ports.port}</th>
                    <th className="px-3 py-2 text-start">{m.ports.class}</th>
                    <th className="px-3 py-2 text-start">{m.ports.protocols}</th>
                    <th className="px-3 py-2 text-start">{m.ports.targetPort}</th>
                    <th className="px-3 py-2 text-end" />
                  </tr>
                </thead>
                <tbody className="divide-y divide-zinc-200 dark:divide-zinc-800/70">
                  {rows.map((r, i) => (
                    <tr key={i}>
                      <td className="px-3 py-2.5">
                        <input
                          dir="ltr"
                          type="number"
                          min={1}
                          max={65535}
                          required
                          disabled={!writable}
                          value={r.port}
                          onChange={(e) => {
                            update(i, { port: e.target.value });
                          }}
                          className="w-24 rounded-lg border border-zinc-200 bg-zinc-50 px-2.5 py-1.5 font-mono text-xs dark:border-zinc-800 dark:bg-[#18181B]"
                        />
                      </td>
                      <td className="px-3 py-2.5">
                        <select
                          disabled={!writable}
                          value={r.class}
                          onChange={(e) => {
                            update(i, { class: e.target.value as Rule['class'] });
                          }}
                          className="rounded-lg border border-zinc-200 bg-zinc-50 px-2.5 py-1.5 text-xs dark:border-zinc-800 dark:bg-[#18181B]"
                        >
                          <option value="tunneled">{m.ports.classes.tunneled}</option>
                          <option value="vip">{m.ports.classes.vip}</option>
                        </select>
                      </td>
                      <td className="px-3 py-2.5">
                        <div className="flex gap-3" dir="ltr">
                          <label className="flex items-center gap-1.5">
                            <input
                              type="checkbox"
                              disabled={!writable}
                              checked={r.tcp}
                              onChange={(e) => {
                                update(i, { tcp: e.target.checked });
                              }}
                            />
                            TCP
                          </label>
                          <label className="flex items-center gap-1.5">
                            <input
                              type="checkbox"
                              disabled={!writable}
                              checked={r.udp}
                              onChange={(e) => {
                                update(i, { udp: e.target.checked });
                              }}
                            />
                            UDP
                          </label>
                        </div>
                      </td>
                      <td className="px-3 py-2.5">
                        <input
                          dir="ltr"
                          type="number"
                          min={1}
                          max={65535}
                          disabled={!writable}
                          placeholder={r.port || '—'}
                          value={r.targetPort}
                          onChange={(e) => {
                            update(i, { targetPort: e.target.value });
                          }}
                          className="w-28 rounded-lg border border-zinc-200 bg-zinc-50 px-2.5 py-1.5 font-mono text-xs dark:border-zinc-800 dark:bg-[#18181B]"
                        />
                      </td>
                      <td className="px-3 py-2.5 text-end">
                        {writable && (
                          <button
                            type="button"
                            onClick={() => {
                              setSaved(false);
                              setRows((cur) => (cur ?? []).filter((_, idx) => idx !== i));
                            }}
                            className="cursor-pointer rounded p-1 text-zinc-500 hover:text-red-500"
                          >
                            <TrashIcon className="h-4 w-4" />
                          </button>
                        )}
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>

            {writable && (
              <div className="flex flex-wrap gap-2 pt-2">
                <button
                  type="button"
                  onClick={() => {
                    setSaved(false);
                    setRows((cur) => [
                      ...(cur ?? []),
                      { port: '', class: 'tunneled', tcp: true, udp: true, targetPort: '' },
                    ]);
                  }}
                  className="flex cursor-pointer items-center gap-1.5 rounded-lg border border-zinc-200 bg-zinc-50 px-3 py-1.5 text-xs font-medium dark:border-zinc-800 dark:bg-[#18181B]"
                >
                  <PlusIcon className="h-3.5 w-3.5" />
                  {m.ports.add}
                </button>
                <button
                  type="submit"
                  disabled={save.isPending}
                  className="cursor-pointer rounded-lg bg-emerald-500 px-4 py-1.5 text-xs font-semibold text-zinc-950 hover:bg-emerald-400 disabled:opacity-50"
                >
                  {m.common.save}
                </button>
              </div>
            )}
          </form>
        )}
      </div>
    </div>
  );
}
