import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useEffect, useState, type FormEvent } from 'react';
import { api, call, validationOf, type Schemas } from '@/shared/api/client';
import { useAuth } from '@/shared/auth/context';
import { usePanelText } from '@/shared/i18n/panelText';
import { useI18n } from '@/shared/i18n/useI18n';
import { Alert, ApplyWarnings, Button, ErrorMessage, Field, Input, Loading, Select, Td } from '@/shared/ui';
import { LockIcon, PlusIcon, TrashIcon } from '@/shared/ui/icons';
import { LtrMetric } from '@/shared/ui/Sparkline';
import { ValidationIssues } from '@/shared/ui/ValidationIssues';
import { formatTargets, parseTargets } from './targets';

type Rule = Schemas['PortRule'];

interface Row {
  port: string;
  class: Rule['class'];
  tcp: boolean;
  udp: boolean;
  targetPort: string;
  quotaGb: string;
  rateMbps: string;
}

function toRows(rules: Rule[]): Row[] {
  return rules.map((r) => ({
    port: String(r.port),
    class: r.class,
    tcp: r.protocols.includes('tcp'),
    udp: r.protocols.includes('udp'),
    targetPort: r.targetPort ? String(r.targetPort) : '',
    quotaGb: r.quotaBytes ? String(Number((r.quotaBytes / 1e9).toFixed(2))) : '',
    rateMbps: r.rateBps ? String(Number(((r.rateBps * 8) / 1e6).toFixed(1))) : '',
  }));
}

function fromRows(rows: Row[]): Rule[] {
  return rows.map((r) => {
    const protocols: Rule['protocols'] = [];
    if (r.tcp) protocols.push('tcp');
    if (r.udp) protocols.push('udp');
    const rule: Rule = { port: Number(r.port), class: r.class, protocols };
    if (r.targetPort.trim() !== '') rule.targetPort = Number(r.targetPort);
    const q = Number(r.quotaGb);
    if (q > 0) rule.quotaBytes = Math.round(q * 1e9);
    const rate = Number(r.rateMbps);
    if (rate > 0) rule.rateBps = Math.round((rate * 1e6) / 8);
    return rule;
  });
}

/**
 * The port the server listens on. The address bar is wrong behind a proxy or a
 * forwarded port, and only an owner may read the configured address.
 */
function usePanelPort(): string | undefined {
  const { can } = useAuth();
  const q = useQuery({
    queryKey: ['panel-listen'],
    enabled: can('owner'),
    retry: false,
    queryFn: () => call(api.GET('/config/sections/{section}', { params: { path: { section: 'security' } } })),
  });
  const listen = q.data?.values?.['listen'];
  return typeof listen === 'string' ? /:(\d+)$/.exec(listen)?.[1] : undefined;
}

export function PortsPage() {
  const { locale, m } = useI18n();
  const t = usePanelText(locale);
  const { can } = useAuth();
  const qc = useQueryClient();
  const q = useQuery({ queryKey: ['steering'], queryFn: () => call(api.GET('/steering')) });
  const panelPort = usePanelPort();

  const [rows, setRows] = useState<Row[] | null>(null);
  const [splitListen, setSplitListen] = useState('');
  const [tunnelDns, setTunnelDns] = useState('');
  const [directDns, setDirectDns] = useState('');
  const [directDomains, setDirectDomains] = useState('');
  const [directCidrs, setDirectCidrs] = useState('');
  const [maxConns, setMaxConns] = useState('0');
  const [targets, setTargets] = useState('');
  const [targetsBad, setTargetsBad] = useState(false);
  const [saved, setSaved] = useState(false);
  const [warnings, setWarnings] = useState<string[] | null>(null);

  useEffect(() => {
    if (q.data && rows === null) {
      setRows(toRows(q.data.ports));
      setMaxConns(String(q.data.maxConnsPerIp ?? 0));
      setTargets(formatTargets(q.data.targets));
      const sr = q.data.splitRouting;
      if (sr) {
        setSplitListen(sr.splitDnsListen ?? '');
        setTunnelDns(sr.dnsUpstream ?? '');
        setDirectDns(sr.directDnsUpstream ?? '');
        setDirectDomains((sr.directDomains ?? []).join(', '));
        setDirectCidrs((sr.directCidrs ?? []).join(', '));
      }
    }
  }, [q.data, rows]);

  const save = useMutation({
    mutationFn: (payload: Schemas['Steering']) => call(api.PUT('/steering', { body: payload })),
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
    if (!rows) return;
    const parsed = parseTargets(targets);
    setTargetsBad(parsed === null);
    if (parsed === null) return;
    const hasSplit =
      splitListen.trim() ||
      tunnelDns.trim() ||
      directDns.trim() ||
      directDomains.trim() ||
      directCidrs.trim() ||
      q.data?.splitRouting;
    save.mutate({
      ports: fromRows(rows),
      maxConnsPerIp: Number(maxConns) || 0,
      targets: parsed,
      ...(hasSplit
        ? {
            splitRouting: {
              splitDnsListen: splitListen.trim() || undefined,
              dnsUpstream: tunnelDns.trim() || undefined,
              directDnsUpstream: directDns.trim() || undefined,
              directDomains: directDomains
                .split(/[,\s]+/)
                .map((s) => s.trim())
                .filter(Boolean),
              directCidrs: directCidrs
                .split(/[,\s]+/)
                .map((s) => s.trim())
                .filter(Boolean),
            },
          }
        : {}),
    });
  };

  const writable = can('operator');
  const currentPorts = q.data?.ports ?? [];
  const tunneledList = currentPorts.filter((p) => p.class === 'tunneled');
  const vipList = currentPorts.filter((p) => p.class === 'vip');
  // The server's own list. Who may read the panel's address sees which is it.
  const protectedPorts = q.data?.protectedPorts ?? [];
  const locked = protectedPorts.map((port) => ({
    address: `:${port}/TCP`,
    name: String(port) === panelPort ? t.routing.panelName : '',
  }));

  return (
    <div className="space-y-5">
      {/* The console prints the page title. */}
      <p className="text-xs text-zinc-500 dark:text-zinc-400">{t.routing.subtitle}</p>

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
                  <bdi dir="ltr">
                    <LtrMetric>
                      :{p.port} → :{p.targetPort ?? p.port} ({p.protocols.join('/').toUpperCase()})
                    </LtrMetric>
                  </bdi>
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
                  <bdi dir="ltr">
                    <LtrMetric>
                      :{p.port} → :{p.targetPort ?? p.port} ({t.routing.zeroDrop})
                    </LtrMetric>
                  </bdi>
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
            {locked.map(({ address, name }) => (
              <div
                key={address}
                className="flex items-center justify-between rounded-lg border border-amber-200 bg-amber-50 p-2 text-xs text-amber-900 dark:border-amber-500/30 dark:bg-amber-500/10 dark:text-amber-300"
              >
                <span>
                  <bdi dir="ltr">
                    <LtrMetric>{address}</LtrMetric>
                  </bdi>
                  {name && (
                    <>
                      {' — '}
                      <bdi>{name}</bdi>
                    </>
                  )}
                </span>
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
              <table className="cards w-full text-xs">
                <thead className="border-b border-zinc-200 text-zinc-500 dark:border-zinc-800 dark:text-zinc-400">
                  <tr>
                    <th className="px-3 py-2 text-start">{m.ports.port}</th>
                    <th className="px-3 py-2 text-start">{m.ports.class}</th>
                    <th className="px-3 py-2 text-start">{m.ports.protocols}</th>
                    <th className="px-3 py-2 text-start">{m.ports.targetPort}</th>
                    <th className="px-3 py-2 text-start">{t.routing.colQuotaGb}</th>
                    <th className="px-3 py-2 text-start">{t.routing.colRateMbps}</th>
                    <th className="px-3 py-2 text-end" />
                  </tr>
                </thead>
                <tbody className="divide-y divide-zinc-200 dark:divide-zinc-800/70">
                  {rows.map((r, i) => (
                    <tr key={i}>
                      <Td label={m.ports.port}>
                        <input
                          dir="ltr"
                          type="number"
                          min={1}
                          max={65535}
                          required
                          disabled={!writable}
                          aria-label={m.ports.port}
                          value={r.port}
                          onChange={(e) => {
                            update(i, { port: e.target.value });
                          }}
                          className="w-24 rounded-lg border border-zinc-200 bg-zinc-50 px-2.5 py-1.5 font-mono text-xs dark:border-zinc-800 dark:bg-[#18181B]"
                        />
                      </Td>
                      <Td label={m.ports.class}>
                        <Select
                          aria-label={m.ports.class}
                          disabled={!writable}
                          value={r.class}
                          onChange={(e) => {
                            update(i, { class: e.target.value as Rule['class'] });
                          }}
                          className="!w-auto"
                        >
                          <option value="tunneled">{m.ports.classes.tunneled}</option>
                          <option value="vip">{m.ports.classes.vip}</option>
                        </Select>
                      </Td>
                      <Td label={m.ports.protocols}>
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
                      </Td>
                      <Td label={m.ports.targetPort}>
                        <input
                          dir="ltr"
                          type="number"
                          min={1}
                          max={65535}
                          disabled={!writable}
                          placeholder={r.port || '—'}
                          aria-label={m.ports.targetPort}
                          value={r.targetPort}
                          onChange={(e) => {
                            update(i, { targetPort: e.target.value });
                          }}
                          className="w-24 rounded-lg border border-zinc-200 bg-zinc-50 px-2.5 py-1.5 font-mono text-xs dark:border-zinc-800 dark:bg-[#18181B]"
                        />
                      </Td>
                      <Td label={t.routing.colQuotaGb}>
                        <input
                          dir="ltr"
                          type="number"
                          min={0}
                          step="any"
                          disabled={!writable}
                          placeholder="∞"
                          aria-label={t.routing.colQuotaGb}
                          value={r.quotaGb}
                          onChange={(e) => {
                            update(i, { quotaGb: e.target.value });
                          }}
                          className="w-24 rounded-lg border border-zinc-200 bg-zinc-50 px-2.5 py-1.5 font-mono text-xs dark:border-zinc-800 dark:bg-[#18181B]"
                        />
                      </Td>
                      <Td label={t.routing.colRateMbps}>
                        <input
                          dir="ltr"
                          type="number"
                          min={0}
                          step="any"
                          disabled={!writable}
                          placeholder="∞"
                          aria-label={t.routing.colRateMbps}
                          value={r.rateMbps}
                          onChange={(e) => {
                            update(i, { rateMbps: e.target.value });
                          }}
                          className="w-24 rounded-lg border border-zinc-200 bg-zinc-50 px-2.5 py-1.5 font-mono text-xs dark:border-zinc-800 dark:bg-[#18181B]"
                        />
                      </Td>
                      <Td className="text-end">
                        {writable && (
                          <button
                            type="button"
                            aria-label={m.common.delete}
                            onClick={() => {
                              setSaved(false);
                              setRows((cur) => (cur ?? []).filter((_, idx) => idx !== i));
                            }}
                            className="btn danger"
                          >
                            <TrashIcon className="h-4 w-4" />
                          </button>
                        )}
                      </Td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>

            {/* Limits and destinations */}
            <div className="space-y-3 border-t border-zinc-200 pt-4 dark:border-zinc-800">
              <h3 className="text-xs font-semibold">{t.routing.limitsTitle}</h3>
              <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
                <Field label={t.routing.maxConns} hint={t.routing.maxConnsHint}>
                  <Input
                    ltr
                    type="number"
                    min={0}
                    disabled={!writable}
                    value={maxConns}
                    onChange={(e) => {
                      setSaved(false);
                      setMaxConns(e.target.value);
                    }}
                  />
                </Field>
                <Field label={t.routing.targets} hint={t.routing.targetsHint}>
                  <textarea
                    dir="ltr"
                    rows={3}
                    disabled={!writable}
                    value={targets}
                    onChange={(e) => {
                      setSaved(false);
                      setTargets(e.target.value);
                    }}
                    className="w-full rounded-lg border border-zinc-200 bg-zinc-50 px-2.5 py-1.5 font-mono text-xs dark:border-zinc-800 dark:bg-[#18181B]"
                  />
                </Field>
              </div>
              {targetsBad && <Alert tone="error">{t.routing.targetsBad}</Alert>}
            </div>

            {/* Anti-Leak Split-DNS & Domestic Direct Routing */}
            <div className="space-y-3 border-t border-zinc-200 pt-4 dark:border-zinc-800">
              <div>
                <h3 className="text-xs font-semibold">{t.routing.splitDnsTitle}</h3>
                <p className="mt-0.5 text-[11px] text-zinc-500 dark:text-zinc-400">
                  {t.routing.splitDnsDesc}
                </p>
              </div>
              <div className="grid grid-cols-1 gap-3 sm:grid-cols-3">
                <div>
                  <label className="mb-1 block text-[11px] text-zinc-500">{t.routing.splitListen}</label>
                  <input
                    dir="ltr"
                    disabled={!writable}
                    placeholder="127.0.0.1:5353"
                    value={splitListen}
                    onChange={(e) => {
                      setSaved(false);
                      setSplitListen(e.target.value);
                    }}
                    className="w-full rounded-lg border border-zinc-200 bg-zinc-50 px-2.5 py-1.5 font-mono text-xs dark:border-zinc-800 dark:bg-[#18181B]"
                  />
                </div>
                <div>
                  <label className="mb-1 block text-[11px] text-zinc-500">{t.routing.tunnelDns}</label>
                  <input
                    dir="ltr"
                    disabled={!writable}
                    placeholder="1.1.1.1:53"
                    value={tunnelDns}
                    onChange={(e) => {
                      setSaved(false);
                      setTunnelDns(e.target.value);
                    }}
                    className="w-full rounded-lg border border-zinc-200 bg-zinc-50 px-2.5 py-1.5 font-mono text-xs dark:border-zinc-800 dark:bg-[#18181B]"
                  />
                </div>
                <div>
                  <label className="mb-1 block text-[11px] text-zinc-500">{t.routing.directDns}</label>
                  <input
                    dir="ltr"
                    disabled={!writable}
                    placeholder="9.9.9.9:53"
                    value={directDns}
                    onChange={(e) => {
                      setSaved(false);
                      setDirectDns(e.target.value);
                    }}
                    className="w-full rounded-lg border border-zinc-200 bg-zinc-50 px-2.5 py-1.5 font-mono text-xs dark:border-zinc-800 dark:bg-[#18181B]"
                  />
                </div>
              </div>
              <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
                <div>
                  <label className="mb-1 block text-[11px] text-zinc-500">{t.routing.directDomains}</label>
                  <input
                    dir="ltr"
                    disabled={!writable}
                    placeholder="ir, shaparak.ir"
                    value={directDomains}
                    onChange={(e) => {
                      setSaved(false);
                      setDirectDomains(e.target.value);
                    }}
                    className="w-full rounded-lg border border-zinc-200 bg-zinc-50 px-2.5 py-1.5 font-mono text-xs dark:border-zinc-800 dark:bg-[#18181B]"
                  />
                </div>
                <div>
                  <label className="mb-1 block text-[11px] text-zinc-500">{t.routing.directCidrs}</label>
                  <input
                    dir="ltr"
                    disabled={!writable}
                    placeholder="10.0.0.0/8"
                    value={directCidrs}
                    onChange={(e) => {
                      setSaved(false);
                      setDirectCidrs(e.target.value);
                    }}
                    className="w-full rounded-lg border border-zinc-200 bg-zinc-50 px-2.5 py-1.5 font-mono text-xs dark:border-zinc-800 dark:bg-[#18181B]"
                  />
                </div>
              </div>
            </div>

            {writable && (
              <div className="flex flex-wrap gap-2 pt-2">
                <Button type="submit" busy={save.isPending}>
                  {m.common.save}
                </Button>
                <Button
                  variant="secondary"
                  onClick={() => {
                    setSaved(false);
                    setRows((cur) => [
                      ...(cur ?? []),
                      {
                        port: '',
                        class: 'tunneled',
                        tcp: true,
                        udp: true,
                        targetPort: '',
                        quotaGb: '',
                        rateMbps: '',
                      },
                    ]);
                  }}
                >
                  <PlusIcon className="h-3.5 w-3.5" />
                  {m.ports.add}
                </Button>
              </div>
            )}
          </form>
        )}
      </div>
    </div>
  );
}
