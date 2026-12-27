import { panelDate } from '@/shared/i18n/display';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useState } from 'react';
import { ManagedUnits } from './ManagedUnits';
import { AdminsPage } from '@/features/admins/AdminsPage';
import { AuditPage } from '@/features/audit/AuditPage';
import { ConfigPage } from '@/features/config/ConfigPage';
import { SettingsPage } from '@/features/settings/SettingsPage';
import { api, call } from '@/shared/api/client';
import { useAuth } from '@/shared/auth/context';
import { usePanelText } from '@/shared/i18n/panelText';
import { useI18n } from '@/shared/i18n/useI18n';
import { ErrorMessage, Loading } from '@/shared/ui';
import { RotateCcwIcon } from '@/shared/ui/icons';
import { LtrMetric } from '@/shared/ui/Sparkline';

type Tab = 'config' | 'security' | 'admins' | 'audit';

export function SystemPage({ initialTab = 'config' }: { initialTab?: Tab }) {
  const { locale } = useI18n();
  const t = usePanelText(locale);
  const { can } = useAuth();
  const qc = useQueryClient();
  const [tab, setTab] = useState<Tab>(initialTab);

  const sysctl = useQuery({
    queryKey: ['sysctl'],
    queryFn: () => call(api.GET('/system/sysctl')),
    enabled: tab === 'config',
  });

  const history = useQuery({
    queryKey: ['config-history'],
    queryFn: () => call(api.GET('/config/history')),
    enabled: tab === 'config',
  });

  const tuneMut = useMutation({
    mutationFn: () => call(api.POST('/system/sysctl')),
    onSuccess: (data) => {
      qc.setQueryData(['sysctl'], data);
      void qc.invalidateQueries({ queryKey: ['status'] });
    },
  });

  const rollbackMut = useMutation({
    mutationFn: (version: string) =>
      call(
        api.POST('/config/rollback', {
          params: { header: { 'If-Match': history.data?.find((r) => r.active)?.version ?? '' } },
          body: { version },
        }),
      ),
    onSuccess: () => {
      void qc.invalidateQueries();
    },
  });

  const tabs: { id: Tab; label: string; show: boolean }[] = [
    { id: 'config', label: t.system.tabs.config, show: true },
    { id: 'security', label: t.system.tabs.security, show: true },
    { id: 'admins', label: t.system.tabs.admins, show: can('owner') },
    { id: 'audit', label: t.system.tabs.audit, show: can('operator') },
  ];

  return (
    <div className="space-y-5">
      <div className="flex flex-col justify-between gap-3 sm:flex-row sm:items-center">
        <div>
          <h1 className="text-lg font-bold">{t.system.title}</h1>
          <p className="mt-0.5 text-xs text-zinc-500 dark:text-zinc-400">{t.system.subtitle}</p>
        </div>

        <div className="flex flex-wrap rounded-lg border border-zinc-200 bg-zinc-50 p-1 text-xs dark:border-zinc-800 dark:bg-[#18181B]">
          {tabs
            .filter((x) => x.show)
            .map((x) => (
              <button
                key={x.id}
                type="button"
                onClick={() => {
                  setTab(x.id);
                }}
                className={`cursor-pointer rounded-md px-3 py-1.5 font-medium transition-colors ${
                  tab === x.id
                    ? 'bg-emerald-500 font-semibold text-zinc-950'
                    : 'text-zinc-500 hover:text-zinc-900 dark:text-zinc-400 dark:hover:text-zinc-100'
                }`}
              >
                {x.label}
              </button>
            ))}
        </div>
      </div>

      {tab === 'config' && (
        <div className="space-y-5">
          {can('owner') && <ManagedUnits fa={locale === 'fa'} />}
          <div className="grid grid-cols-1 gap-4 lg:grid-cols-12">
            {/* 1-Click Kernel Optimizer */}
            <div className="space-y-3 rounded-xl border border-zinc-200 bg-white p-4 lg:col-span-7 dark:border-zinc-800/80 dark:bg-[#111114]">
              <div className="flex items-center justify-between gap-2">
                <h2 className="text-sm font-semibold">{t.system.kernelTitle}</h2>
                {can('operator') && (
                  <button
                    type="button"
                    disabled={tuneMut.isPending}
                    onClick={() => {
                      tuneMut.mutate();
                    }}
                    className="cursor-pointer rounded-lg bg-emerald-500 px-3 py-1.5 text-xs font-semibold text-zinc-950 transition-colors hover:bg-emerald-400 disabled:opacity-50"
                  >
                    {t.system.applySysctl}
                  </button>
                )}
              </div>

              <ErrorMessage error={sysctl.error ?? tuneMut.error} />
              {!sysctl.data ? (
                <Loading />
              ) : (
                <div className="overflow-x-auto">
                  <table className="w-full text-xs">
                    <thead className="border-b border-zinc-200 text-zinc-500 dark:border-zinc-800 dark:text-zinc-400">
                      <tr>
                        <th className="px-2 py-2 text-start">{t.system.colParam}</th>
                        <th className="px-2 py-2 text-start">{t.system.colBefore}</th>
                        <th className="px-2 py-2 text-start">{t.system.colAfter}</th>
                        <th className="px-2 py-2 text-end">{t.system.colStatus}</th>
                      </tr>
                    </thead>
                    <tbody className="divide-y divide-zinc-200 dark:divide-zinc-800/70">
                      {sysctl.data.items.map((item) => (
                        <tr key={item.key}>
                          <td className="px-2 py-2">
                            <LtrMetric>{item.key}</LtrMetric>
                          </td>
                          <td className="px-2 py-2 text-zinc-500 dark:text-zinc-400">
                            <LtrMetric>{item.before}</LtrMetric>
                          </td>
                          <td className="px-2 py-2">
                            <LtrMetric className="font-semibold text-emerald-500">{item.after}</LtrMetric>
                          </td>
                          <td className="px-2 py-2 text-end">
                            <span className="rounded bg-zinc-100 px-1.5 py-0.5 font-mono text-[10px] uppercase dark:bg-zinc-800">
                              {item.status}
                            </span>
                          </td>
                        </tr>
                      ))}
                    </tbody>
                  </table>
                </div>
              )}
            </div>

            {/* Config Revision History & Instant Rollback */}
            <div className="space-y-3 rounded-xl border border-zinc-200 bg-white p-4 lg:col-span-5 dark:border-zinc-800/80 dark:bg-[#111114]">
              <h2 className="text-sm font-semibold">{t.system.historyTitle}</h2>
              <ErrorMessage error={history.error ?? rollbackMut.error} />
              {!history.data ? (
                <Loading />
              ) : (
                <div className="max-h-64 space-y-2 overflow-y-auto">
                  {history.data.map((rev) => (
                    <div
                      key={rev.version}
                      className="flex items-center justify-between gap-2 rounded-lg border border-zinc-200 bg-zinc-50 p-2.5 dark:border-zinc-800 dark:bg-[#18181B]"
                    >
                      <div>
                        <LtrMetric className="text-xs font-semibold">{rev.version}</LtrMetric>
                        <div className="mt-0.5 text-[11px] text-zinc-500 dark:text-zinc-400">
                          <LtrMetric>{panelDate(rev.at, locale === 'fa')}</LtrMetric>
                        </div>
                      </div>
                      {rev.active ? (
                        <span className="rounded bg-emerald-500/15 px-2 py-0.5 text-[10px] font-semibold text-emerald-500">
                          {t.system.activeVer}
                        </span>
                      ) : (
                        can('operator') && (
                          <button
                            type="button"
                            disabled={rollbackMut.isPending}
                            onClick={() => {
                              rollbackMut.mutate(rev.version);
                            }}
                            className="flex cursor-pointer items-center gap-1 rounded border border-zinc-300 px-2 py-1 text-[11px] hover:border-emerald-500/50 dark:border-zinc-700"
                          >
                            <RotateCcwIcon className="h-3 w-3" />
                            {t.system.rollback}
                          </button>
                        )
                      )}
                    </div>
                  ))}
                </div>
              )}
            </div>
          </div>

          {/* Identity + Backup/Restore + Raw TOML Power-Editor */}
          <ConfigPage />
        </div>
      )}

      {tab === 'security' && <SettingsPage />}
      {tab === 'admins' && can('owner') && <AdminsPage />}
      {tab === 'audit' && can('operator') && <AuditPage />}
    </div>
  );
}
