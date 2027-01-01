import { displayLabel } from '@/shared/i18n/display';
import { describe, quotaChanges, ruleFor, initialFeed, appendEvent } from './events';
import { useGuardNavigation } from '@/shared/drafts';
import { leaveThen, setLeavePrompt } from './drafts';
import { Suspense, useEffect, useRef, useState } from 'react';
import { useLocation, useNavigate } from 'react-router-dom';
import { useQueryClient } from '@tanstack/react-query';
import {
  LayoutDashboard,
  Server,
  Waypoints,
  Layers3,
  Network,
  ChartNoAxesCombined,
  Users,
  FileChartColumn,
  Activity,
  Stethoscope,
  Bell,
  Braces,
  UserRound,
  ShieldCheck,
  KeyRound,
  DatabaseBackup,
  Settings,
  PanelLeft,
  ChevronRight,
  Search,
  Sun,
  Moon,
  Languages,
  Plus,
  Menu,
  ChevronsUpDown,
  RefreshCw,
  RotateCcw,
  ScrollText,
  ArrowDownLeft,
  ArrowUpRight,
  TriangleAlert,
  Unplug,
  Gauge,
  Route,
  CircleCheck,
  ArrowRightLeft,
} from 'lucide-react';
import { useI18n } from '@/shared/i18n/useI18n';
import { useTheme, isThemeDark } from '@/shared/theme';
import { PageActionsContext } from '@/shared/ui';
import { useAuth } from '@/shared/auth/context';
import { useLiveEvents } from '@/shared/hooks/useLiveEvents';
import {
  C,
  usePanel,
  usePref,
  useGet,
  useText,
  useTask,
  Modal,
  Brand,
  Box,
  Icon,
  Mirror,
  B,
  Dot,
  Spark,
  Empty,
  Skeleton,
  ErrorBox,
  command,
  LeaveDialog,
  bytes,
  get,
  esc,
  sum,
  demo,
  When,
} from './kit';
import { count } from './format';
import { lazyPage, preloadPages } from './lazyPage';
import { Colony } from './Phoenix';
import { Sentinel } from './Sentinel';

// Pages and dialogs load when first opened. The dashboard is part of the start.
const Carriers = lazyPage(() => import('./Carriers'), 'Carriers');
const Traffic = lazyPage(() => import('./Traffic'), 'Traffic');
const Doctor = lazyPage(() => import('./Doctor'), 'Doctor');
const Audit = lazyPage(() => import('./Audit'), 'Audit');
const Operations = lazyPage(() => import('./Operations'), 'Operations');
const Inventory = lazyPage(() => import('./Inventory'), 'Inventory');
const Wizard = lazyPage(() => import('./Wizard'), 'Wizard');
const NodeEditor = lazyPage(() => import('./NodeDialogs'), 'NodeEditor');
const Enroll = lazyPage(() => import('./NodeDialogs'), 'Enroll');
const PeerEditor = lazyPage(() => import('./PeerEditor'), 'PeerEditor');
const Access = lazyPage(() => import('./PairDialogs'), 'Access');
const Pair = lazyPage(() => import('./PairDialogs'), 'Pair');
const Limits = lazyPage(() => import('./Limits'), 'Limits');
const CloneTunnel = lazyPage(() => import('@/features/tunnels/CloneTunnel'), 'CloneTunnel');
function LiveValue({ value }) {
  const el = useRef(null),
    prev = useRef(Number(value));
  useEffect(() => {
    const n = Number(value),
      start = prev.current;
    prev.current = n;
    if (
      !el.current ||
      start === n ||
      !Number.isFinite(n) ||
      !Number.isFinite(start) ||
      matchMedia('(prefers-reduced-motion: reduce)').matches
    )
      return;
    const begin = performance.now(),
      digits = String(value).split('.')[1]?.length || 0;
    let id;
    function frame(tm) {
      if (!el.current) return;
      const x = Math.min(1, Math.max(0, (tm - begin) / 350));
      el.current.textContent = (start + (n - start) * (1 - (1 - x) ** 3)).toFixed(digits);
      if (x < 1) id = requestAnimationFrame(frame);
    }
    id = requestAnimationFrame(frame);
    return () => cancelAnimationFrame(id);
  }, [value]);
  return <b ref={el}>{value}</b>;
}
const groups = [
  ['Overview', 'نمای کلی', [['', 'Dashboard', 'داشبورد', LayoutDashboard, '/node/status']]],
  [
    'Network',
    'شبکه',
    [
      ['nodes', 'Nodes', 'سرورها', Server, '/fleet'],
      ['tunnels', 'Tunnels', 'تونل‌ها', Waypoints, '/tunnels'],
      ['carriers', 'Carriers', 'حامل‌ها', Layers3, '/system/units'],
      ['failover', 'Failover', 'تغییر مسیر', Network, '/entry-failover', 'operator'],
    ],
  ],
  [
    'Traffic',
    'ترافیک',
    [
      ['usage', 'Usage & quotas', 'مصرف و سهمیه', Gauge, '/steering'],
      ['peers', 'Peer servers', 'سرورهای همتا', Users, '/peers'],
      ['reports', 'Reports', 'گزارش‌ها', FileChartColumn, '/stats/traffic?range=24h'],
    ],
  ],
  [
    'Operate',
    'عملیات',
    [
      ['logs', 'Sentinel logs', 'رویدادها', Activity, '/ws'],
      ['doctor', 'Diagnostics', 'عیب‌یابی', Stethoscope, 'marmot doctor', 'operator'],
      ['alerts', 'Alerts', 'هشدارها', Bell, '/alerts', 'operator'],
      ['config', 'Config', 'پیکربندی', Braces, '/config'],
    ],
  ],
  [
    'Admin',
    'مدیریت',
    [
      ['account', 'Account', 'حساب کاربری', UserRound, '/auth/me'],
      ['admins', 'Admins & roles', 'مدیران و نقش‌ها', ShieldCheck, '/admins', 'owner'],
      ['tokens', 'API tokens', 'توکن‌های API', KeyRound, '/console/grants', 'owner'],
      ['backup', 'Backup', 'پشتیبان‌گیری', DatabaseBackup, 'marmot backup', 'owner'],
      ['settings', 'Settings', 'تنظیمات', Settings, '/system/sysctl'],
    ],
  ],
];
const more = [
  ['audit', 'Audit log', 'ممیزی', ScrollText, '/audit', 'operator'],
  ['updates', 'Update center', 'مرکز به‌روزرسانی', RefreshCw, 'marmot update -check', 'owner'],
  ['system', 'Managed units', 'سرویس‌ها', Layers3, '/system/units', 'owner'],
  ['ports', 'Port rules', 'قوانین پورت', Network, '/steering'],
];
const all = groups.flatMap((g) => g[2]).concat(more);
const empty = [];
function useRates(status, tunnels, fleet) {
  const ref = useRef({}),
    [data, set] = useState({});
  useEffect(() => {
    if (!status) return;
    const now = performance.now(),
      next = { ...ref.current };
    function update(k, a, b, nowMs = now) {
      if (a == null || b == null) return;
      const p = next[k],
        sec = p ? (nowMs - p.now) / 1e3 : 0;
      if (p && sec < 0.5) return;
      const rx = sec ? Math.max(0, ((a - p.a) * 8) / sec / 1e6) : null,
        tx = sec ? Math.max(0, ((b - p.b) * 8) / sec / 1e6) : null;
      next[k] = {
        a,
        b,
        now: nowMs,
        rx,
        tx,
        history: [...(p?.history || []), ...(rx == null ? [] : [rx + tx])].slice(-40),
      };
    }
    update(status.nodeId, status.bytesIn, status.bytesOut);
    for (const p of status.peers || []) update(p.id, p.bytesRecv, p.bytesSent);
    for (const n of fleet?.nodes || []) {
      const key = 'node:' + n.id,
        v = n.report?.resources;
      if (n.state !== 'fresh' || !n.report?.running) {
        delete next[key];
        continue;
      }
      if (v?.bytesIn == null || v.bytesOut == null || !n.report.at) {
        delete next[key];
        continue;
      }
      const prior = next[key];
      if (prior && (v.bytesIn < prior.a || v.bytesOut < prior.b || n.report.at * 1000 < prior.now))
        delete next[key];
      update(key, v.bytesIn, v.bytesOut, n.report.at * 1000);
    }
    ref.current = next;
    set(next);
  }, [status, fleet]);
  const paths = useRef({}),
    [rates, rate] = useState({});
  useEffect(() => {
    const now = performance.now(),
      out = {};
    for (const row of tunnels) {
      const lanes = row.members.flatMap((m) => m.paths || []),
        prev = paths.current[row.id],
        a = sum(lanes, (p) => p.receivedBytesText),
        b = sum(lanes, (p) => p.sentBytesText);
      if (lanes.length && prev) {
        const dt = Math.max(0.1, (now - prev.now) / 1000),
          rx = Math.max(0, ((a - prev.a) * 8e-6) / dt),
          tx = Math.max(0, ((b - prev.b) * 8e-6) / dt);
        out[row.id] = { rx, tx, history: [...prev.history, rx + tx].slice(-30) };
      }
      paths.current[row.id] = { now, a, b, history: out[row.id]?.history || [] };
    }
    rate(out);
  }, [tunnels]);
  return { ...data, ...Object.fromEntries(Object.entries(rates).map(([k, v]) => ['tunnel:' + k, v])) };
}
export function Console() {
  const { locale, setLocale } = useI18n(),
    fa = locale === 'fa',
    t = useText(),
    [theme, setTheme] = useTheme(),
    { can, me } = useAuth(),
    qc = useQueryClient(),
    navigate = useNavigate(),
    loc = useLocation();
  const key = loc.pathname.split('/')[1],
    page = { lab: 'doctor', routing: 'ports' }[key] || key;
  const current = all.find((p) => p[0] === page) || all[0],
    group = groups.find((g) => g[2].includes(current)) || groups.at(-1),
    owner = can('owner'),
    write = can('operator');
  const [small, collapse] = usePref('compact', false),
    [mobile, menu] = useState(false),
    [modal, show] = useState(null),
    [notice, notify] = useState(''),
    [meta, setMeta] = usePref('regions.' + me.id + '.' + demo, {}),
    [alerts, setAlerts] = usePref('rules', ['node', 'cap', 'failover']);
  const [palette, pal] = useState(false),
    [{ events, discarded, counts }, change] = useState(() => initialFeed([])),
    [unread, setUnread] = useState(false),
    [paused, pause] = useState(false);
  const quotas = useRef({}),
    lastNotice = useRef({}),
    [notifications, record] = useState([]);
  function receive(e) {
    change((old) => appendEvent(old, e));
    const rule = ruleFor(e);
    if (e.type === 'config.applied' ? e.data?.ok !== false : !alerts.includes(rule)) return;
    if (modal?.name !== 'triage') setUnread(true);
    const row = describe(e, t),
      now = Date.now(),
      key = rule === 'node' ? rule + row.peer : row.type + row.at;
    const count =
      lastNotice.current.key === key && now - lastNotice.current.time < 3800
        ? lastNotice.current.count + 1
        : 1;
    lastNotice.current = { key, time: now, count };
    record((old) => [{ e, key, count }, ...old.filter((n) => count === 1 || n.key !== key)].slice(0, 30));
    notify(row.message + (count > 1 ? ' ×' + count : ''));
  }
  const task = useTask(),
    live = useLiveEvents(!demo, receive);
  const steering = useGet('/steering', alerts.includes('cap'), 'steering', 15000);
  const sq = useGet('/node/status', true, 'status', live.connected || demo ? false : 8000),
    fq = useGet('/fleet', true, 'fleet', 10000),
    pq = useGet('/peers', true, 'peers', 15000),
    tq = useGet('/tunnels', true, 'tunnels', 5000);
  const resources = useGet('/console/resources', true, 'console-resources', 30000);
  const status = sq.data,
    peers = pq.data || empty,
    tunnels = tq.data?.tunnels || empty,
    rev = tq.data?.version,
    rates = useRates(status, tunnels, fq.data),
    online = demo || (live.connected && !sq.isError);
  const nodes = status
    ? [
        {
          ...status,
          id: status.nodeId,
          local: true,
          role: status.role,
          diskPct: resources.data?.diskPct ?? status.diskPct,
          missingResources: resources.error?.status === 404,
        },
        ...(fq.data?.nodes || []).map((n) => ({
          ...n,
          ...n.report,
          ...n.report?.resources,
          off: n.state !== 'fresh' || !n.report?.running,
        })),
      ].map((n) => ({ ...n, ...meta[n.id] }))
    : [];
  useGuardNavigation();
  const [leaving, ask] = useState(null);
  // The header's action area, for pages that place their own buttons there.
  const [pageActions, setPageActions] = useState(null);
  // The rest of the panel follows once the first page is up.
  useEffect(() => {
    const timer = setTimeout(() => void preloadPages(), 1500);
    return () => clearTimeout(timer);
  }, []);
  useEffect(() => setLeavePrompt((proceed) => ask(() => proceed)), []);
  const go = (p) =>
    leaveThen(() => {
      show(null);
      menu(false);
      pal(false);
      navigate('/' + p);
      window.dispatchEvent(new Event('marmot:navigate'));
    });
  const open = (name, id, data) => {
    const enter = () => {
      menu(false);
      pal(false);
      task.error(null);
      if (name === 'triage') setUnread(false);
      show({ name, id, data });
    };
    if (['wizard', 'edit', 'peer'].includes(modal?.name)) leaveThen(enter);
    else enter();
  };
  const close = () => show(null);
  const refresh = () => qc.invalidateQueries({ predicate: (q) => q.queryKey[0] !== 'me' });
  const done = (message = t('Changes saved', 'تغییرات ذخیره شد')) => {
    close();
    notify(message);
    void refresh();
  };
  const confirm = (title, text, fn, detail) => open('confirm', title, { fn, text, detail });
  const tunnelAction = async (a, targets) => {
    let modern = false;
    if (a === 'restart' && targets.length) {
      if (targets.some((r) => r.enabled === false)) {
        notify(t('Start disabled tunnels explicitly', 'تونل خاموش را جداگانه شروع کنید'));
        return;
      }
      try {
        modern = !!(await get('/tunnels/' + esc(targets[0].id) + '/restart'))?.schedule;
      } catch (err) {
        if (err.status !== 404) {
          notify(err.message);
          return;
        }
      }
    }
    if (!targets.length) return;
    let version = rev;
    const completed = new Set(),
      stopped = new Set();
    const plan = (r) => {
      const path = '/tunnels/' + esc(r.id);
      if (a === 'delete') return [[path, 'DELETE']];
      if (a === 'restart' && modern) return [[path + '/restart', 'POST', { confirm: true }]];
      if (a === 'restart')
        return [...(stopped.has(r.id) ? [] : [[path + '/stop', 'POST']]), [path + '/start', 'POST']];
      return [[path, 'PUT', { enabled: a === 'start' }, version]];
    };
    const requests = targets.flatMap(plan);
    const title =
      t(
        { start: 'Start', stop: 'Stop', restart: 'Restart', delete: 'Delete' }[a],
        { start: 'شروع', stop: 'توقف', restart: 'راه‌اندازی مجدد', delete: 'حذف' }[a],
      ) +
      ' · ' +
      targets.map((x) => x.id).join(', ');
    confirm(
      title,
      requests.map((x) => command(...x)).join('\n'),
      async () => {
        await qc.cancelQueries({ queryKey: ['tunnels'] });

        qc.setQueryData(['tunnels'], (prev) => ({
          ...prev,
          tunnels: prev.tunnels.map((v) =>
            targets.some((r) => r.id === v.id)
              ? { ...v, state: ['stop', 'delete'].includes(a) ? 'draining' : 'starting' }
              : v,
          ),
        }));
        const failed = [];
        try {
          for (const r of targets) {
            if (completed.has(r.id)) continue;
            try {
              for (const step of plan(r)) {
                if (step[1] === 'PUT' && !version)
                  throw Error(t('Reload tunnel list', 'فهرست تونل‌ها را دوباره بخوانید'));
                const result = await get(...step);
                if (step[0].endsWith('/restart') && result.schedule?.result !== 'started')
                  throw Error(
                    result.schedule?.result === 'retrying'
                      ? t(
                          'Start failed. Server retry scheduled.',
                          'شروع ناموفق بود. سرور دوباره تلاش می‌کند.',
                        )
                      : t('Restart failed', 'راه‌اندازی دوباره ناموفق بود'),
                  );
                if (step[1] === 'PUT') version = result.version;
                if (step[0].endsWith('/stop')) stopped.add(r.id);
              }
              stopped.delete(r.id);
              completed.add(r.id);
            } catch (e) {
              failed.push(r.id + ' · ' + e.message);
            }
          }
          if (failed.length) {
            const warning = stopped.size
              ? t('Stop succeeded. Tunnel remains stopped', 'توقف انجام شد. تونل متوقف مانده') +
                ' · ' +
                [...stopped].join(', ') +
                ' / '
              : '';
            show((prev) =>
              prev?.name === 'confirm'
                ? {
                    ...prev,
                    data: {
                      ...prev.data,
                      text: targets
                        .filter((r) => !completed.has(r.id))
                        .flatMap(plan)
                        .map((x) => command(...x))
                        .join('\n'),
                      resume: stopped.size === failed.length ? t('Start', 'شروع') : t('Continue', 'ادامه'),
                    },
                  }
                : prev,
            );
            throw Error(
              warning +
                t('Succeeded', 'موفق') +
                ' · ' +
                ([...completed].join(', ') || '—') +
                ' / ' +
                t('Failed', 'ناموفق') +
                ' · ' +
                failed.join(', '),
            );
          }
          return (
            (a === 'restart' ? t('Stopped and started', 'توقف و شروع انجام شد') : t('Succeeded', 'موفق')) +
            ' · ' +
            [...completed].join(', ')
          );
        } finally {
          void refresh();
        }
      },
      a === 'restart' ? (
        <p>
          {t('Open connections will close.', 'اتصال‌های باز قطع می‌شوند.')}{' '}
          {!tunnels.some((r) => !targets.some((x) => x.id === r.id) && r.enabled && r.readyMembers > 0) &&
            t('No other healthy tunnel is currently visible.', 'تونل سالم دیگری در دسترس نیست.')}
        </p>
      ) : a === 'stop' ? (
        <p>
          {t(
            'It stays off, even after a server restart, until you start it again.',
            'تا وقتی دوباره شروعش نکنی، حتی بعد از راه‌اندازی سرور، خاموش می‌ماند.',
          )}
        </p>
      ) : undefined,
    );
  };
  const issues = [
    ...nodes
      .filter((n) => n.off)
      .map((n) => [
        Unplug,
        'red',
        t('Node offline', 'سرور قطع است'),
        n.id,
        t('No heartbeat', 'بدون پاسخ'),
        () => open('node', n.id),
      ]),
    ...peers
      .filter(
        (p) =>
          p.quotaBytes && ((p.health?.bytesRecv || 0) + (p.health?.bytesSent || 0)) / p.quotaBytes >= 0.8,
      )
      .map((p) => [
        Gauge,
        'amber',
        t('Quota warning', 'هشدار سهمیه'),
        p.id,
        Math.round(((p.health.bytesRecv + p.health.bytesSent) * 100) / p.quotaBytes) +
          '% ' +
          t('used', 'مصرف'),
        () => open('limits', 'peer', p),
      ]),
    ...tunnels
      .filter((r) => r.quotaExceeded || ['degraded', 'error'].includes(r.state))
      .map((r) => [
        Route,
        r.quotaExceeded ? 'red' : 'amber',
        r.quotaExceeded ? t('Cap reached', 'پایان سهمیه') : t('Degraded tunnel', 'افت کیفیت تونل'),
        r.id,
        r.lastError || count(r.activeLanes, fa) + ' ' + t('active lanes', 'مسیر فعال'),
        () => (write ? open('edit', r.id) : go('tunnels')),
      ]),
  ];
  // Effects call the handlers of the current render without re-subscribing for each one.
  const latest = useRef(null);
  latest.current = { receive, open };
  const h = useRef(null);
  useEffect(() => {
    window.scrollTo(0, 0);
    h.current?.focus({ preventScroll: true });
    menu(false);
    show(null);
  }, [loc.pathname]);
  useEffect(() => {
    if (!notice) return;
    const id = setTimeout(() => notify(''), 3800);
    return () => clearTimeout(id);
  }, [notice]);
  useEffect(() => {
    const crossings = quotaChanges(quotas.current, {
      peer: pq.data,
      tunnel: tq.data?.tunnels,
      port: steering.data?.ports,
    });
    for (const ev of crossings) latest.current.receive(ev);
  }, [pq.data, tq.data, steering.data]);
  useEffect(() => {
    function press(e) {
      if (e.defaultPrevented) return;
      if (e.key === 'Escape') {
        menu(false);
        return;
      }
      if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === 'k') {
        e.preventDefault();
        if (!modal) pal((v) => !v);
        return;
      }
      if (
        modal ||
        palette ||
        e.metaKey ||
        e.ctrlKey ||
        e.altKey ||
        e.target.matches('input,textarea,select,[contenteditable]')
      )
        return;
      if (e.key === '/') {
        e.preventDefault();
        pal(true);
      }
      if (e.key === 'n' && owner) latest.current.open('add');
      if (e.key === 't' && write) latest.current.open('wizard');
    }
    window.addEventListener('keydown', press);
    return () => window.removeEventListener('keydown', press);
  }, [modal, palette, write, owner]);
  const ctx = {
    fa,
    t,
    owner,
    write,
    me,
    page,
    go,
    open,
    close,
    confirm,
    tunnelAction,
    notify,
    done,
    refresh,
    status,
    peers,
    tunnels,
    rev,
    nodes,
    events,
    discarded,
    counts,
    notifications,
    rates,
    issues,
    online,
    lastSample: sq.dataUpdatedAt,
    meta,
    setMeta,
    pageActions,
    alerts,
    setAlerts,
    paused,
    pause,
    fq,
    pq,
    tq,
  };
  const primary = page === '' || page === 'tunnels',
    title = current[fa ? 2 : 1],
    dark = isThemeDark(theme);
  const screen = () => {
    switch (page) {
      case '':
        return <Dashboard />;
      case 'nodes':
      case 'tunnels':
      case 'peers':
        return <Inventory />;
      case 'carriers':
        return <Carriers />;
      case 'usage':
      case 'reports':
        return <Traffic />;
      case 'logs':
        return <Sentinel />;
      case 'doctor':
        return <Doctor />;
      case 'audit':
        return <Audit />;
      default:
        return <Operations />;
    }
  };
  const sel = modal?.id;
  const dialogue = () => {
    switch (modal?.name) {
      case 'confirm':
        return (
          <Modal title={sel} close={task.busy ? () => {} : close}>
            {modal.data.detail}
            <Mirror text={modal.data.text} />
            <ErrorBox e={task.err} />
            <div className="actions">
              <B disabled={task.busy} onClick={close}>
                {t('Cancel', 'انصراف')}
              </B>
              <B
                kind="primary"
                disabled={task.busy}
                onClick={() =>
                  task.run(async () => {
                    const msg = await modal.data.fn();
                    done(typeof msg === 'string' ? msg : t('Request completed', 'درخواست انجام شد'));
                  })
                }
              >
                {task.busy ? t('Applying…', 'در حال اجرا') : modal.data.resume || t('Confirm', 'تأیید')}
              </B>
            </div>
          </Modal>
        );
      case 'node':
        return <NodeEditor id={sel} />;
      case 'add':
        return <Enroll />;
      case 'peer':
        return <PeerEditor id={sel} />;
      case 'access':
        return <Access ids={sel} />;
      case 'pair':
        return <Pair id={sel} result={modal.data} />;
      case 'limits':
        return <Limits kind={sel} row={modal.data} />;
      case 'clone':
        return <CloneTunnel fa={fa} tunnel={modal.data} close={close} />;
      case 'wizard':
      case 'edit':
        if (!pq.data || !tq.data)
          return (
            <Modal title={t('Tunnels', 'تونل‌ها')} close={close}>
              {pq.isError || tq.isError ? (
                <ErrorBox e={pq.error || tq.error} retry={refresh} />
              ) : (
                <Skeleton />
              )}
            </Modal>
          );
        return (
          <Wizard
            edit={modal.name === 'edit' ? tunnels.find((r) => r.id === sel) : null}
            preset={modal.data}
          />
        );
      case 'triage':
        return (
          <Modal title={t('Triage', 'بررسی رخدادها')} close={close}>
            <Triage />
          </Modal>
        );
    }
  };
  const resource = page === 'nodes' ? fq : page === 'peers' ? pq : page === 'tunnels' ? tq : null;
  return (
    <C.Provider value={ctx}>
      <PageActionsContext.Provider value={pageActions}>
        <div className={'shell ' + (small ? 'compact ' : '') + (mobile ? 'mobileopen' : '')}>
          {mobile && (
            <button
              className="veil"
              aria-label={t('Close navigation', 'بستن فهرست')}
              onClick={() => menu(false)}
            />
          )}
          <aside>
            <div className="brandrow">
              <Brand />
              <Icon
                i={PanelLeft}
                label={t('Collapse menu', 'جمع کردن فهرست')}
                onClick={() => {
                  collapse(!small);
                  menu(false);
                }}
              />
            </div>
            <nav>
              {groups.map(([en, ir, links]) => (
                <div key={en} className="navgroup">
                  <h3>{t(en, ir)}</h3>
                  {links
                    .filter((r) => !r[5] || can(r[5]))
                    .map(([p, en, ir, I]) => (
                      <button
                        key={p}
                        title={t(en, ir)}
                        className={p === page ? 'active' : ''}
                        aria-current={p === page ? 'page' : undefined}
                        onClick={() => go(p)}
                      >
                        <I />
                        <span>{t(en, ir)}</span>
                        {p === 'alerts' && issues.length > 0 && <b>{count(issues.length, fa)}</b>}
                      </button>
                    ))}
                </div>
              ))}
            </nav>
            <button className="profile" onClick={() => go('account')}>
              <span className="avatar">
                {me.username
                  .split(' ')
                  .map((w) => w[0])
                  .join('')
                  .slice(0, 2)
                  .toUpperCase()}
              </span>
              <strong>
                {me.username}
                <small>{displayLabel(me.role, fa)}</small>
              </strong>
              <ChevronsUpDown />
            </button>
          </aside>
          <div className="viewport">
            <header className="top">
              <div className="crumb">
                <Icon
                  i={small ? PanelLeft : Menu}
                  label={t('Menu', 'فهرست')}
                  onClick={() => (innerWidth <= 950 ? menu(true) : collapse(!small))}
                />
                <Brand />
                <span>{group[fa ? 1 : 0]}</span>
                <ChevronRight />
                <strong>{title}</strong>
              </div>
              <button
                className="global"
                onClick={() => pal(true)}
                aria-label={t('Search commands', 'جستجوی فرمان')}
              >
                <Search />
                <span>{t('Search or run a command…', 'جستجو یا اجرای فرمان…')}</span>
                <kbd>⌘ K</kbd>
              </button>
              <div className="topicons">
                <Dot tone={online ? 'green' : 'amber'}>
                  {demo ? (
                    t('Demo', 'نمونه')
                  ) : online ? (
                    t('Connected', 'متصل')
                  ) : sq.dataUpdatedAt ? (
                    <>
                      {t('Last known', 'آخرین وضعیت') + ' · '}
                      <When at={sq.dataUpdatedAt} options={{ timeStyle: 'medium' }} />
                    </>
                  ) : (
                    t('Reconnecting', 'اتصال مجدد')
                  )}
                </Dot>
                <Icon
                  i={Languages}
                  label={fa ? 'English' : 'فارسی'}
                  onClick={() => setLocale(fa ? 'en' : 'fa')}
                />
                <Icon
                  i={dark ? Sun : Moon}
                  label={t('Toggle theme', 'تغییر پوسته')}
                  onClick={() => setTheme(dark ? 'light' : 'dark')}
                />
                <button
                  className="ic bell"
                  aria-label={t('Notifications', 'اعلان‌ها')}
                  onClick={() => open('triage')}
                >
                  <Bell />
                  {(!!issues.length || unread) && <i />}
                </button>
              </div>
            </header>
            <main key={page}>
              {!demo && <RecoveryWarnings />}
              <div className="heading">
                <div>
                  <h1 ref={h} tabIndex={-1}>
                    {title}
                  </h1>
                  <Mirror text={command(current[4])} mini />
                </div>
                <div className="actions" ref={setPageActions}>
                  {!page || page === 'nodes' ? (
                    <B
                      kind={page ? 'primary' : ''}
                      icon={Server}
                      disabled={!owner}
                      onClick={() => open('add')}
                    >
                      {t('Add node', 'افزودن سرور')}
                    </B>
                  ) : null}
                  {page === 'tunnels' && (
                    <B icon={Network} disabled={!write} onClick={() => open('pair')}>
                      {t('Join tunnel', 'پیوستن')}
                    </B>
                  )}
                  {primary && (
                    <B kind="primary" icon={Plus} disabled={!write} onClick={() => open('wizard')}>
                      {t('Create tunnel', 'ساخت تونل')}
                    </B>
                  )}
                  {page === 'peers' && (
                    <>
                      <B icon={Plus} kind="primary" disabled={!write} onClick={() => open('peer')}>
                        {t('Add peer', 'افزودن همتا')}
                      </B>
                    </>
                  )}
                  {page === 'logs' && write && (
                    <B icon={ScrollText} onClick={() => go('audit')}>
                      {t('Audit log', 'ممیزی')}
                    </B>
                  )}
                  {page === 'settings' && owner && (
                    <B icon={RefreshCw} onClick={() => go('updates')}>
                      {t('Update center', 'به‌روزرسانی')}
                    </B>
                  )}
                  {page === 'usage' && (
                    <B icon={Route} onClick={() => go('ports')}>
                      {t('Port rules', 'قوانین پورت')}
                    </B>
                  )}
                </div>
              </div>
              {current[5] && !can(current[5]) ? (
                <Empty
                  title={t('Insufficient permissions', 'دسترسی ندارید')}
                  action={t('Dashboard', 'داشبورد')}
                  on={() => go('')}
                />
              ) : sq.isPending || resource?.isPending ? (
                <Skeleton />
              ) : sq.error || resource?.error ? (
                <ErrorBox e={sq.error || resource?.error} retry={refresh} />
              ) : (
                <Suspense fallback={<Skeleton />}>{screen()}</Suspense>
              )}
            </main>
          </div>
          {notice && (
            <div role="status" className="toast">
              <CircleCheck />
              {notice}
            </div>
          )}
          {palette && <Palette items={all.filter((r) => !r[5] || can(r[5]))} close={() => pal(false)} />}
          <Suspense fallback={null}>{dialogue()}</Suspense>
          {leaving && (
            <LeaveDialog
              stay={() => ask(null)}
              discard={() => {
                ask(null);
                leaving();
              }}
            />
          )}
        </div>
      </PageActionsContext.Provider>
    </C.Provider>
  );
}
function Palette({ items, close }) {
  const { t, write, owner, peers, nodes, tunnels, go, open, tunnelAction } = usePanel(),
    [q, s] = useState(''),
    [index, set] = useState(0);
  const entries = [
    ...(owner ? [[t('Add node', 'افزودن سرور'), Server, () => open('add')]] : []),
    ...(write
      ? [
          [t('Create tunnel', 'ساخت تونل'), Plus, () => open('wizard')],
          [t('Run doctor', 'اجرای عیب‌یابی'), Stethoscope, () => go('doctor?run=1')],
          [t('Join tunnel', 'پیوستن'), Network, () => open('pair')],
          [t('Add peer', 'افزودن همتا'), Users, () => open('peer')],
          ...tunnels.flatMap((r) => [
            [
              t('Restart tunnel', 'راه‌اندازی مجدد') + ' · ' + r.id,
              RotateCcw,
              () => tunnelAction('restart', [r]),
            ],
            [
              t('Swap carrier', 'تغییر حامل') + ' · ' + r.id,
              ArrowRightLeft,
              () => open('edit', r.id, { step: 1 }),
            ],
            [
              t('Failover policy', 'سیاست انتقال') + ' · ' + r.id,
              Network,
              () => open('edit', r.id, { step: 3 }),
            ],
          ]),
        ]
      : []),
    ...items.map(([p, en, ir, I]) => [t(en, ir), I, () => go(p), en]),
    ...nodes.map((n) => [n.id, Server, () => open('node', n.id)]),
    ...(write ? peers : []).map((p) => [p.id, Users, () => open('peer', p.id)]),
  ].filter((r) => (r[0] + ' ' + (r[3] || '')).toLowerCase().includes(q.toLowerCase()));
  useEffect(() => {
    document.getElementById('cmd-' + index)?.scrollIntoView({ block: 'nearest' });
  }, [index]);
  return (
    <Modal title={t('Command palette', 'فرمان‌ها')} close={close}>
      <label className="search big">
        <Search />
        <input
          autoFocus
          aria-label="Command"
          placeholder={t('Find a screen, action, node or peer', 'صفحه، عملیات، سرور یا همتا')}
          value={q}
          onChange={(e) => {
            s(e.target.value);
            set(0);
          }}
          onKeyDown={(e) => {
            if (e.key === 'Enter') {
              e.preventDefault();
              entries[index]?.[2]();
            }
            if (e.key === 'ArrowDown' || e.key === 'ArrowUp') {
              e.preventDefault();
              set((index + (e.key === 'ArrowDown' ? 1 : -1) + entries.length) % (entries.length || 1));
            }
          }}
        />
      </label>
      <div className="commands">
        {entries.map(([label, I, fn], i) => (
          <button id={'cmd-' + i} key={i} className={i === index ? 'chosen' : ''} onClick={fn}>
            <I />
            {label}
          </button>
        ))}
        {!entries.length && (
          <Empty title={t('No matches', 'بدون نتیجه')} on={() => s('')} action={t('Clear', 'پاک کردن')} />
        )}
      </div>
      <small dir="ltr">
        ↑ ↓ &nbsp; Enter &nbsp; Esc &nbsp; · &nbsp; N {t('Node', 'سرور')} &nbsp; T {t('Tunnel', 'تونل')}
      </small>
    </Modal>
  );
}
function Triage({ limit }) {
  const { issues: current, notifications, t, go } = usePanel();
  const issues = limit
    ? current
    : [
        ...notifications.map(({ e, count: n }) => {
          const r = describe(e, t);
          const times = n > 1 ? '×' + count(n, t(false, true)) : r.detail;
          return [Bell, r.tone, r.message, r.node, times, () => go('logs')];
        }),
        ...current,
      ];
  return issues.length ? (
    <div className="triage">
      {issues.slice(0, limit).map(([I, tone, text, id, sub, fn], i) => (
        <button key={i} onClick={fn}>
          <span className={'badge ' + tone}>
            <I />
          </span>
          <span>
            <strong>{text}</strong>
            <small>
              <bdi>{id}</bdi> · {sub}
            </small>
          </span>
          <ChevronRight />
        </button>
      ))}
    </div>
  ) : (
    <Empty
      icon={CircleCheck}
      title={t('No open issues', 'مشکلی نیست')}
      action={t('View logs', 'گزارش‌ها')}
      on={() => go('logs')}
    />
  );
}
function Metric({ name, value, unit, desc, color, icon: I, values, on }) {
  return (
    <button className="box metric" onClick={on}>
      <span className="metricName">
        <I className={color} />
        {name}
      </span>
      <div className="metricRow">
        <div dir="ltr">
          <LiveValue value={value} /> <span>{unit}</span>
        </div>
        {values?.length > 1 && <Spark values={values} color={color} />}
      </div>
      <small>{desc}</small>
    </button>
  );
}
export function Dashboard() {
  const { nodes, peers, tunnels, status, issues, t, go, open, rates, tq, pq, fq, refresh, owner } =
      usePanel(),
    up = nodes.filter((n) => !n.off).length,
    active = tunnels.filter((r) => r.enabled && r.state === 'ready').length,
    rate = rates[status.nodeId],
    total = bytes(status.bytesIn + status.bytesOut).split(' ');
  const [history, remember] = useState([[], [], []]);
  useEffect(() => {
    remember((v) => [up, active, status.bytesIn + status.bytesOut].map((k, i) => [...v[i], k].slice(-32)));
  }, [up, active, status.bytesIn, status.bytesOut]);
  const wave = (i) => (history[i].length < 2 ? [] : history[i]);
  return (
    <div className="stack">
      <ErrorBox e={tq.error || fq.error || pq.error} retry={refresh} />
      {!peers.length && !tunnels.length && !pq.isPending && !tq.isPending && (
        <Box cls="pad starter">
          <div>
            <h2>{t('Connect your first server', 'اتصال اولین سرور')}</h2>
            <p>
              {t(
                'Install a pair over SSH or exchange signed links between two nodes.',
                'دو سرور را با SSH نصب کنید یا لینک امضاشده رد و بدل کنید.',
              )}
            </p>
          </div>
          <B kind="primary" onClick={() => open(owner ? 'add' : 'wizard')}>
            {t('Get started', 'شروع')}
          </B>
        </Box>
      )}
      <div className="metrics">
        <Metric
          name={t('Nodes online', 'سرورهای آنلاین')}
          icon={Server}
          color="green"
          value={up}
          unit={'/ ' + nodes.length}
          desc={
            <Dot tone={nodes.length === up ? 'green' : 'red'}>
              {count(nodes.length - up, t(false, true))} {t('offline', 'آفلاین')}
            </Dot>
          }
          values={wave(0)}
          on={() => go('nodes')}
        />
        <Metric
          name={t('Active tunnels', 'تونل‌های فعال')}
          icon={Waypoints}
          color="purple"
          value={active}
          unit={'/ ' + tunnels.length}
          desc={
            count(
              sum(tunnels, (r) => (r.enabled ? r.activeLanes : 0)),
              t(false, true),
            ) +
            ' ' +
            t('active lanes', 'مسیر فعال')
          }
          values={wave(1)}
          on={() => go('tunnels')}
        />
        <Metric
          name={t('Throughput', 'گذر‌دهی')}
          icon={Activity}
          color="cyan"
          value={rate?.rx == null ? '—' : ((rate.rx + rate.tx) / 1000).toFixed(2)}
          unit="Gbps"
          desc={
            <span className="duplex" dir="ltr">
              <ArrowDownLeft />
              {rate?.rx?.toFixed(0) ?? '—'}
              <ArrowUpRight />
              {rate?.tx?.toFixed(0) ?? '—'} Mbps
            </span>
          }
          values={rate?.history}
          on={() => go('usage')}
        />
        <Metric
          name={t('Data transferred', 'دادهٔ منتقل‌شده')}
          icon={ChartNoAxesCombined}
          color="coral"
          value={total[0]}
          unit={total[1]}
          desc={t('Since node start', 'از شروع سرور')}
          values={wave(2)}
          on={() => go('reports')}
        />
      </div>
      <div className="overview">
        <Colony />
        <Box
          cls="trbox"
          icon={TriangleAlert}
          title={t('Triage', 'نیازمند بررسی')}
          tools={<span className="count">{count(issues.length, t(false, true))}</span>}
        >
          <Triage limit={3} />
          <button className="triFoot" onClick={() => open('triage')}>
            {t('View all issues', 'همهٔ موارد')}
            <ChevronRight />
          </button>
        </Box>
      </div>
      <Sentinel compact />
    </div>
  );
}

function RecoveryWarnings() {
  const { t, owner } = usePanel(),
    q = useGet('/recovery', true, 'recovery', 30000);
  const [busy, wait] = useState(false),
    [error, fail] = useState(null);
  const titles = {
    shared: t(
      'Shared change conflicted or was damaged. Current settings were kept. Shared permissions are off.',
      'تغییر مشترک خراب یا متعارض بود. تنظیمات فعلی حفظ و مجوزهای مشترک خاموش شدند.',
    ),
    access: t(
      'Access recovery failed. Only local access is possible. Verify allowed addresses and the panel path before acknowledging.',
      'بازیابی دسترسی انجام نشد. پنل فقط به‌صورت محلی در دسترس است. پیش از تأیید، نشانی‌های مجاز و مسیر پنل را بررسی کنید.',
    ),
    certificates: t('Certificate renewal plans need review.', 'برنامه‌های تمدید گواهی را بررسی کنید.'),
    alerts: t('Alert rules need review.', 'قواعد هشدار را بررسی کنید.'),
    restarts: t('Restart schedules need review.', 'زمان‌بندی راه‌اندازی را بررسی کنید.'),
    carriers: t('Carrier permissions were disabled.', 'مجوزهای سنجش حامل غیرفعال شدند.'),
  };
  async function acknowledge(file) {
    wait(true);
    fail(null);
    try {
      await get('/recovery', 'POST', { file });
      await q.refetch();
    } catch (e) {
      fail(e);
    } finally {
      wait(false);
    }
  }
  if (!Array.isArray(q.data) || !q.data.length) return null;
  return (
    <div className="warn">
      {q.data.map((file) => (
        <div key={file}>
          {titles[file]}
          {owner && (
            <B disabled={busy} onClick={() => acknowledge(file)}>
              {t('Reviewed, dismiss', 'بررسی کردم، بستن هشدار')}
            </B>
          )}
        </div>
      ))}
      <ErrorBox e={error} />
    </div>
  );
}
