import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useEffect, useRef, useState } from 'react';
import { NavLink, Outlet, useNavigate } from 'react-router-dom';
import { CreateTunnelWizard } from '@/features/tunnels/CreateTunnelWizard';
import { api, call } from '@/shared/api/client';
import { meKey, useAuth } from '@/shared/auth/context';
import { statusKey, useLiveEvents } from '@/shared/hooks/useLiveEvents';
import { usePanelText } from '@/shared/i18n/panelText';
import { useI18n } from '@/shared/i18n/useI18n';
import { isThemeDark, useTheme } from '@/shared/theme';
import {
  ActivityIcon,
  CpuIcon,
  FlaskIcon,
  HardDriveIcon,
  LanguagesIcon,
  LayersIcon,
  LogOutIcon,
  MoonIcon,
  NetworkIcon,
  PlusIcon,
  SettingsIcon,
  SplitIcon,
  SunIcon,
} from '@/shared/ui/icons';
import { LtrMetric, SparklineSVG } from '@/shared/ui/Sparkline';
import { LiveContext } from './live';

export function Layout() {
  const { locale, setLocale, m, f } = useI18n();
  const t = usePanelText(locale);
  const { me, can } = useAuth();
  const [theme, setTheme] = useTheme();
  const dark = isThemeDark(theme);
  const qc = useQueryClient();
  const navigate = useNavigate();
  const live = useLiveEvents(true);
  const [wizardOpen, setWizardOpen] = useState(false);

  const status = useQuery({
    queryKey: statusKey,
    queryFn: () => call(api.GET('/node/status')),
    refetchInterval: 4000,
  });

  // Compute real live Rx/Tx Mbps from consecutive bytesIn/bytesOut samples.
  const prevSample = useRef<{ t: number; inB: number; outB: number } | null>(null);
  const [rxMbps, setRxMbps] = useState(0);
  const [txMbps, setTxMbps] = useState(0);
  const [rxHistory, setRxHistory] = useState<number[]>([0, 0, 0, 0, 0, 0, 0, 0]);
  const [rttHistory, setRttHistory] = useState<number[]>([0, 0, 0, 0, 0, 0, 0, 0]);

  const s = status.data;
  useEffect(() => {
    if (!s) return;
    const now = Date.now();
    if (prevSample.current) {
      const dtSec = (now - prevSample.current.t) / 1000;
      if (dtSec > 0.25) {
        const dIn = Math.max(0, s.bytesIn - prevSample.current.inB);
        const dOut = Math.max(0, s.bytesOut - prevSample.current.outB);
        const rx = Number(((dIn * 8) / dtSec / 1e6).toFixed(2));
        const tx = Number(((dOut * 8) / dtSec / 1e6).toFixed(2));
        setRxMbps(rx);
        setTxMbps(tx);
        setRxHistory((h) => [...h.slice(-11), rx]);
        setRttHistory((h) => [...h.slice(-11), Number((s.bestRttMs ?? 0).toFixed(1))]);
        prevSample.current = { t: now, inB: s.bytesIn, outB: s.bytesOut };
      }
    } else {
      prevSample.current = { t: now, inB: s.bytesIn, outB: s.bytesOut };
    }
  }, [s]);

  const logout = useMutation({
    mutationFn: () => call(api.POST('/auth/logout')),
    onSettled: () => {
      qc.clear();
      qc.setQueryData(meKey, null);
    },
  });

  const navItems = [
    { to: '/', label: t.nav.overview, icon: ActivityIcon },
    { to: '/tunnels', label: t.nav.tunnels, icon: NetworkIcon },
    { to: '/lab', label: t.nav.lab, icon: FlaskIcon },
    { to: '/routing', label: t.nav.routing, icon: SplitIcon },
    { to: '/system', label: t.nav.system, icon: SettingsIcon },
  ];

  const cpuPct = Math.round(s?.cpuPct ?? 0);
  const memPct = Math.round(s?.memPct ?? 0);

  return (
    <div className="flex min-h-dvh flex-col bg-[#FAFAFA] text-zinc-900 transition-colors duration-200 dark:bg-[#09090B] dark:text-zinc-100">
      {/* PERSISTENT TOP TELEMETRY STRIP */}
      <header className="sticky top-0 z-30 flex h-12 items-center justify-between gap-2 border-b border-zinc-200 bg-white/90 px-3 backdrop-blur-md sm:px-4 dark:border-zinc-800/80 dark:bg-[#09090B]/90">
        {/* Start: Brand & Node Identity */}
        <div className="flex min-w-0 items-center gap-2.5">
          <div className="flex shrink-0 items-center gap-2">
            <div className="flex h-7 w-7 items-center justify-center rounded-lg border border-emerald-500/30 bg-emerald-500/15">
              <LayersIcon className="h-4 w-4 text-emerald-500" />
            </div>
            <span className="hidden text-sm font-bold sm:inline">{t.brand}</span>
          </div>

          <div className="hidden h-4 w-px bg-zinc-200 sm:block dark:bg-zinc-800" />

          <div className="flex items-center gap-2 rounded-md border border-zinc-200 bg-zinc-50 px-2 py-1 text-xs dark:border-zinc-800 dark:bg-[#18181B]">
            <span className="relative flex h-2 w-2 shrink-0">
              {live.connected && (
                <span className="absolute inline-flex h-full w-full animate-ping rounded-full bg-emerald-400 opacity-75" />
              )}
              <span
                className={`relative inline-flex h-2 w-2 rounded-full ${
                  live.connected ? 'bg-emerald-500' : 'bg-amber-500'
                }`}
              />
            </span>
            <LtrMetric className="text-[11px] font-semibold">{s?.nodeId ?? '...'}</LtrMetric>
            {s && (
              <span className="rounded border border-emerald-500/25 bg-emerald-500/15 px-1.5 py-0.5 text-[10px] font-semibold text-emerald-500 uppercase">
                {m.roles.node[s.role]}
              </span>
            )}
            {s && (
              <span className="hidden text-[11px] text-zinc-500 md:inline dark:text-zinc-400">
                · <LtrMetric>{f.duration(s.uptimeSec)}</LtrMetric>
              </span>
            )}
          </div>
        </div>

        {/* Center: Real CPU / RAM Micro-bars + Kernel Badge + Live Throughput Sparkline */}
        <div className="hidden items-center gap-4 xl:flex">
          <div className="flex items-center gap-3 text-[11px]">
            <div className="flex items-center gap-1.5">
              <CpuIcon className="h-3.5 w-3.5 text-zinc-500 dark:text-zinc-400" />
              {s?.parallelism && (
                <span
                  dir="ltr"
                  title={
                    (locale === 'fa' ? 'ظرفیت پردازش هم‌زمان هسته' : 'Go scheduler parallelism') +
                    (s.dialCapacity
                      ? (locale === 'fa' ? ' · اتصال مجدد هم‌زمان ' : ' · Concurrent reconnects ') +
                        String(s.dialCapacity)
                      : '')
                  }
                >
                  ×{s.parallelism}
                </span>
              )}
              <LtrMetric className="w-8 text-end">{cpuPct}%</LtrMetric>
              <div className="h-1.5 w-12 overflow-hidden rounded-full bg-zinc-200 dark:bg-zinc-800">
                <div
                  className="h-full bg-emerald-500 transition-all duration-500"
                  style={{ width: `${Math.min(100, cpuPct)}%` }}
                />
              </div>
            </div>
            <div className="flex items-center gap-1.5">
              <HardDriveIcon className="h-3.5 w-3.5 text-zinc-500 dark:text-zinc-400" />
              <span
                className={s?.memoryPressure ? 'text-amber-600' : undefined}
                title={
                  s?.memoryLimit
                    ? (locale === 'fa' ? 'سقف نرم حافظهٔ پردازش ' : 'Process soft memory limit ') +
                      String(Math.round(s.memoryLimit / 1048576)) +
                      ' MiB'
                    : undefined
                }
              >
                <LtrMetric className="w-8 text-end">{memPct}%</LtrMetric>
              </span>
              <div className="h-1.5 w-12 overflow-hidden rounded-full bg-zinc-200 dark:bg-zinc-800">
                <div
                  className="h-full bg-blue-500 transition-all duration-500"
                  style={{ width: `${Math.min(100, memPct)}%` }}
                />
              </div>
            </div>
          </div>

          <span
            className={`rounded border px-2 py-0.5 font-mono text-[10px] font-medium ${
              s?.kernelBbr
                ? 'border-emerald-500/25 bg-emerald-500/10 text-emerald-600 dark:text-emerald-400'
                : 'border-zinc-200 bg-zinc-100 text-zinc-600 dark:border-zinc-800 dark:bg-zinc-900 dark:text-zinc-400'
            }`}
          >
            {s?.kernelBbr ? t.kernelBadge : t.kernelStd}
          </span>

          <div className="flex items-center gap-2.5 rounded-md border border-zinc-200 bg-zinc-50 px-2.5 py-1 dark:border-zinc-800 dark:bg-[#18181B]">
            <div className="flex items-center gap-2 text-[11px]">
              <LtrMetric className="font-semibold text-emerald-500">↓ {rxMbps} Mbps</LtrMetric>
              <LtrMetric className="font-semibold text-blue-400">↑ {txMbps} Mbps</LtrMetric>
            </div>
            <SparklineSVG data={rxHistory} color="#10B981" width={54} height={18} filled={false} />
          </div>
        </div>

        {/* End: + New Tunnel CTA + Language + Theme + Logout */}
        <div className="flex shrink-0 items-center gap-1.5 sm:gap-2">
          {can('operator') && (
            <button
              type="button"
              onClick={() => {
                setWizardOpen(true);
              }}
              className="flex cursor-pointer items-center gap-1.5 rounded-lg bg-emerald-500 px-2.5 py-1.5 text-xs font-semibold text-zinc-950 shadow-[0_0_15px_rgba(16,185,129,0.25)] transition-colors hover:bg-emerald-400 sm:px-3"
            >
              <PlusIcon className="h-3.5 w-3.5 stroke-[2.5]" />
              <span>{t.newTunnel}</span>
            </button>
          )}

          <button
            type="button"
            onClick={() => {
              setLocale(locale === 'en' ? 'fa' : 'en');
            }}
            className="flex cursor-pointer items-center gap-1 rounded-lg border border-zinc-200 bg-zinc-50 px-2 py-1.5 text-xs font-semibold transition-colors hover:border-emerald-500/50 dark:border-zinc-800 dark:bg-[#18181B]"
            title={m.settings.language}
          >
            <LanguagesIcon className="h-3.5 w-3.5 text-emerald-500" />
            <LtrMetric>{locale === 'en' ? 'FA' : 'EN'}</LtrMetric>
          </button>

          <button
            type="button"
            onClick={() => {
              setTheme(dark ? 'light' : 'dark');
            }}
            className="cursor-pointer rounded-lg border border-zinc-200 bg-zinc-50 p-1.5 transition-colors hover:border-emerald-500/50 dark:border-zinc-800 dark:bg-[#18181B]"
            title={m.settings.theme}
          >
            {dark ? (
              <SunIcon className="h-3.5 w-3.5 text-amber-400" />
            ) : (
              <MoonIcon className="h-3.5 w-3.5 text-zinc-700" />
            )}
          </button>
        </div>
      </header>

      {/* SHELL: 5-VIEW NAVIGATION RAIL + MAIN WORKSPACE */}
      <div className="flex min-h-0 flex-1 flex-col md:flex-row">
        <aside className="flex shrink-0 gap-1 overflow-x-auto border-b border-zinc-200 bg-white p-2 sm:p-3 md:w-56 md:flex-col md:justify-between md:border-e md:border-b-0 dark:border-zinc-800/80 dark:bg-[#0C0C0E]">
          <nav className="flex gap-1 md:flex-col">
            {navItems.map((item) => {
              const Icon = item.icon;
              return (
                <NavLink
                  key={item.to}
                  to={item.to}
                  end={item.to === '/'}
                  className={({ isActive }) =>
                    `flex items-center gap-2.5 rounded-lg px-3 py-2 text-xs font-medium whitespace-nowrap transition-all ${
                      isActive
                        ? 'bg-zinc-900 text-white shadow-sm dark:border dark:border-zinc-700/80 dark:bg-zinc-800/90'
                        : 'text-zinc-600 hover:bg-zinc-100 hover:text-zinc-900 dark:text-zinc-400 dark:hover:bg-zinc-900 dark:hover:text-zinc-100'
                    }`
                  }
                >
                  {({ isActive }) => (
                    <>
                      <Icon className={`h-4 w-4 shrink-0 ${isActive ? 'text-emerald-400' : ''}`} />
                      <span>{item.label}</span>
                    </>
                  )}
                </NavLink>
              );
            })}
          </nav>

          <div className="hidden border-t border-zinc-200 pt-3 text-xs md:block dark:border-zinc-800/80">
            <div className="flex items-center justify-between px-2">
              <div className="min-w-0">
                <p className="truncate font-semibold">{me?.username}</p>
                <p className="text-[11px] text-zinc-500 dark:text-zinc-400">
                  {me ? m.admins.roles[me.role] : ''}
                </p>
              </div>
              <button
                type="button"
                onClick={() => {
                  logout.mutate();
                }}
                className="cursor-pointer rounded-lg p-1.5 text-zinc-500 hover:bg-zinc-100 hover:text-zinc-900 dark:text-zinc-400 dark:hover:bg-zinc-800 dark:hover:text-zinc-100"
                title={m.nav.logout}
              >
                <LogOutIcon className="h-4 w-4" />
              </button>
            </div>
          </div>
        </aside>

        <main className="mx-auto w-full max-w-7xl flex-1 space-y-5 overflow-y-auto p-4 sm:p-6">
          <LiveContext.Provider
            value={{
              events: live.events,
              connected: live.connected,
              rxMbps,
              txMbps,
              rxHistory,
              rttHistory,
              openWizard: () => {
                setWizardOpen(true);
              },
            }}
          >
            <Outlet />
          </LiveContext.Provider>
        </main>
      </div>

      {wizardOpen && (
        <CreateTunnelWizard
          onClose={() => {
            setWizardOpen(false);
          }}
          onCreated={() => {
            void navigate('/tunnels');
          }}
        />
      )}
    </div>
  );
}
