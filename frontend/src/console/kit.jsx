import React, { createContext, useContext, useState, useEffect, useRef } from 'react';
import {
  Copy,
  Check,
  X,
  Terminal,
  ArrowDownLeft,
  ArrowUpRight,
  RefreshCw,
  Search,
  Bookmark,
  Download,
  Inbox,
  AlertTriangle,
  ChevronRight,
} from 'lucide-react';
import { api, call, getPanelBasePath } from '@/shared/api/client';
import { useQuery } from '@tanstack/react-query';
import { readPref, writePref } from '@/shared/prefs';
import { useI18n } from '@/shared/i18n/useI18n';
import { panelDate } from '@/shared/i18n/display';
import { requestView } from './format';
export const demo = false;
export const C = createContext(null),
  usePanel = () => useContext(C);
export function useText() {
  const { locale } = useI18n();
  return (en, fa) => (locale === 'fa' && fa ? fa : en);
}
export function Brand() {
  return (
    <span dir="ltr" className="brand">
      <svg className="mark" viewBox="0 0 40 36" aria-hidden="true">
        <path
          d="M3 28V17L12 8l8 8 8-8 9 9v11M10 28v-8l2-2 8 8 8-8 2 2v8"
          fill="none"
          stroke="currentColor"
          strokeWidth="3.6"
          strokeLinejoin="round"
          strokeLinecap="round"
        />
        <circle cx="20" cy="6" r="2.6" fill="currentColor" />
      </svg>
      Marmot
    </span>
  );
}
export const esc = encodeURIComponent;
export const get = (path, method = 'GET', body, rev, key) =>
  call(
    api[method](path, {
      ...(body !== undefined ? { body } : {}),
      headers: { ...(rev ? { 'If-Match': rev } : {}), ...(key ? { 'X-Idempotency-Key': key } : {}) },
    }),
  );
export async function editWithVersion(path, method, body, rev) {
  const result = await api[method](path, { body, headers: { 'If-Match': rev } });
  await call(Promise.resolve(result));
  return demo ? rev : result.response.headers.get('ETag')?.replaceAll('"', '');
}
export function useGet(path, enabled = true, key = path, refresh = false) {
  return useQuery({
    queryKey: [key],
    enabled,
    queryFn: () => get(path),
    refetchInterval: refresh,
    staleTime: 8000,
    retry: false,
  });
}
export function usePref(key, initial) {
  const [v, set] = useState(() => {
    try {
      return JSON.parse(readPref(key)) ?? initial;
    } catch {
      return initial;
    }
  });
  return [
    v,
    (a) => {
      writePref(key, JSON.stringify(a));
      set(a);
    },
  ];
}
export function save(text, filename, mime = 'text/plain') {
  const a = document.createElement('a');
  a.href = URL.createObjectURL(new Blob([text], { type: mime }));
  a.download = filename;
  a.click();
  setTimeout(() => URL.revokeObjectURL(a.href), 1000);
}
export function csv(rows, file = 'marmot') {
  const keys = [...new Set(rows.flatMap((r) => Object.keys(r)))].filter(
    (k) => !/mask|key|token|password|webhook|secret|options|uri|raw|toml|endpoints/i.test(k),
  );
  const cell = (v) => {
    let s = typeof v === 'object' ? JSON.stringify(v) : String(v ?? '');
    return '"' + (/^[\s]*[=+@-]/.test(s) ? "'" : '') + s.replaceAll('"', '""') + '"';
  };
  save(
    '\ufeff' +
      [keys, ...rows.map((r) => keys.map((k) => r[k]))].map((r) => r.map(cell).join(',')).join('\r\n'),
    file + '.csv',
    'text/csv;charset=utf-8',
  );
}
export const bytes = (n = 0) => {
  if (n == null) return '—';
  const i = Math.min(4, Math.floor(Math.log(Math.max(1, n)) / Math.log(1024)));
  return (n / 1024 ** i).toFixed(i === 0 ? 0 : 2) + ' ' + ['B', 'KiB', 'MiB', 'GiB', 'TiB'][i];
};
export const sum = (rows, f) => rows.reduce((s, r) => s + (Number(f(r)) || 0), 0);
export const quote = (v) => "'" + String(v).replaceAll("'", "'\\''") + "'";
/** @param {string} path
 * @param {string} [method]
 * @param {unknown} [body]
 * @param {string} [rev]
 * @param {string} [key]
 * @returns {string}
 */
export const command = (path, method = 'GET', body, rev, key) =>
  path.startsWith('marmot ')
    ? path
    : method +
      ' ' +
      getPanelBasePath() +
      '/api/v1' +
      path +
      (rev ? '\nIf-Match: ' + rev : '') +
      (key ? '\nX-Idempotency-Key: ' + key : '') +
      (body !== undefined ? '\n' + JSON.stringify(body, null, 2) : '');
const masked = (text) =>
  text?.replace(/("(?:mask|ech_key|password|joinToken)"\s*:\s*)"(?:[^"\\]|\\.)*"/g, '$1"••••"');
export function Mirror({ text, mini = false }) {
  const [ok, set] = useState(false),
    t = useText(),
    [err, error] = useState(false),
    [open, show] = useState(false),
    view = requestView(text || '');
  return (
    <div dir="ltr" className={'mirror ' + (mini ? 'mini' : '')}>
      <Terminal size={15} />
      <div className="mirrorText">
        <code>{masked(view.body && open ? text : view.short)}</code>
        {view.body && (
          <button type="button" className="reveal" aria-expanded={open} onClick={() => show(!open)}>
            {open ? t('Hide request', 'بستن درخواست') : t('Show request', 'نمایش درخواست')}
          </button>
        )}
      </div>
      <button
        className="ic"
        aria-label={t('Copy command', 'کپی فرمان')}
        title={t('Copy command', 'کپی فرمان')}
        onClick={async () => {
          try {
            await navigator.clipboard.writeText(text);
            set(true);
            setTimeout(() => set(false), 1400);
          } catch {
            error(true);
          }
        }}
        type="button"
      >
        {ok ? <Check className="green" /> : <Copy />}
      </button>
      {err && <small>{t('Select text to copy', 'متن را برای کپی انتخاب کنید')}</small>}
    </div>
  );
}
/** The one collapsible section: a chevron that turns, padded, keyboard focusable. */
export function Disclosure({ summary, children, className = '', summaryClass = '', ...rest }) {
  return (
    <details className={'disclosure ' + className} {...rest}>
      <summary className={summaryClass}>
        <ChevronRight className="chevron" aria-hidden="true" />
        {summary}
      </summary>
      {children}
    </details>
  );
}
/** A date in the reader's calendar that keeps its own direction inside any line. */
export function When({ at, options }) {
  const fa = useI18n().locale === 'fa';
  return <bdi dir={fa ? 'rtl' : 'ltr'}>{panelDate(at, fa, options)}</bdi>;
}
export function LeaveDialog({ stay, discard }) {
  const t = useText();
  return (
    <Modal title={t('Discard unsaved changes?', 'تغییرات ذخیره‌نشده دور ریخته شود؟')} close={stay}>
      <p>{t('What you typed in this form will be lost.', 'آنچه در این فرم نوشته‌اید از بین می‌رود.')}</p>
      <div className="actions">
        <B onClick={stay}>{t('Cancel', 'انصراف')}</B>
        <B kind="primary" onClick={discard}>
          {t('Discard changes', 'دور ریختن')}
        </B>
      </div>
    </Modal>
  );
}
export function Box({ title, icon: Icon, tools, children, cls = '' }) {
  return (
    <section className={'box ' + cls}>
      {(title || tools) && (
        <header className="bar">
          {Icon && <Icon />}
          <h2>{title}</h2>
          {tools}
        </header>
      )}
      {children}
    </section>
  );
}
export function B({ children, icon: Icon, kind = '', ...rest }) {
  return (
    <button type="button" className={'btn ' + kind} {...rest}>
      {Icon && <Icon />}
      {children}
    </button>
  );
}
export function Icon({ i: I, label, ...props }) {
  return (
    <button type="button" className="ic" title={label} aria-label={label} {...props}>
      <I />
    </button>
  );
}
export function Dot({ tone = 'green', children }) {
  return (
    <span className={'dotwrap ' + tone}>
      <i className="dot" />
      {children}
    </span>
  );
}
export function Field({ label, value, on, opts, children, hint, ...rest }) {
  const props = { value: value ?? '', onChange: (e) => on(e.target.value), ...rest };
  return (
    <label className="field">
      {label}
      {children ??
        (opts ? (
          <select {...props}>
            {opts.map((o) => {
              const [k, v] = Array.isArray(o) ? o : [o, o];
              return (
                <option value={k} key={k}>
                  {v}
                </option>
              );
            })}
          </select>
        ) : (
          <input dir="ltr" {...props} />
        ))}
      {hint}
    </label>
  );
}
export function Toggle({ label, on, value, disabled }) {
  return (
    <label className={'toggle' + (disabled ? ' off' : '')}>
      <input type="checkbox" checked={!!value} onChange={(e) => on(e.target.checked)} disabled={disabled} />
      {label}
    </label>
  );
}
export function Tabs({ items, value, on }) {
  return (
    <div className="tabs">
      {items.map((o) => {
        const [id, label] = Array.isArray(o) ? o : [o, o];
        return (
          <button type="button" aria-pressed={id === value} key={id} onClick={() => on(id)}>
            {label}
          </button>
        );
      })}
    </div>
  );
}
// What had the focus when each dialog opened.
const openers = new WeakMap();
export function Modal({ title, children, close, wide = false, mark }) {
  const ref = useRef(null),
    t = useText();
  // A layout effect: its cleanup runs while the dialog is still in the document,
  // and before a dialog that replaces this one notes its own opener.
  React.useLayoutEffect(() => {
    const d = ref.current;
    openers.set(d, document.activeElement);
    d.showModal();
    d.focus({ preventScroll: true });
    return () => {
      d.close();
      // While another dialog is open the page under it takes no focus. The last
      // one to close returns it, past dialogs that closed along with it.
      let opener = openers.get(d);
      for (let host; (host = opener?.closest?.('dialog')) && !host.open;) opener = openers.get(host);
      if (opener && opener !== document.body && opener.isConnected && !opener.disabled)
        opener.focus({ preventScroll: true });
      else document.querySelector('main h1')?.focus({ preventScroll: true });
    };
  }, []);
  // Escape is taken at the keydown: left to the browser, a repeated press closes
  // the dialog without asking React, and it cannot be opened again.
  const onEscape = useRef(close);
  onEscape.current = close;
  useEffect(() => {
    const press = (e) => {
      if (e.key !== 'Escape' || [...document.querySelectorAll('dialog')].at(-1) !== ref.current) return;
      e.preventDefault();
      e.stopImmediatePropagation();
      onEscape.current();
    };
    document.addEventListener('keydown', press, true);
    return () => document.removeEventListener('keydown', press, true);
  }, []);
  React.useLayoutEffect(() => {
    const dialog = ref.current;
    const active = document.activeElement;
    if (
      dialog.open &&
      (active === document.body || (dialog.contains(active) && active.matches(':disabled')))
    ) {
      dialog.focus({ preventScroll: true });
    }
  });
  return (
    <dialog
      tabIndex={-1}
      className={wide ? 'wide' : ''}
      aria-label={title}
      onChangeCapture={mark}
      ref={ref}
      onCancel={(e) => {
        e.preventDefault();
        close();
      }}
      onClick={(e) => {
        if (e.target === ref.current) close();
      }}
    >
      <div className="dialogbody">
        <header className="bar">
          <h2>{title}</h2>
          <Icon i={X} label={t('Close', 'بستن')} onClick={close} />
        </header>
        <div className="pad stack">{children}</div>
      </div>
    </dialog>
  );
}
export function Empty({ title, hint, action, on, icon: I = Inbox }) {
  const t = useText();
  return (
    <div className="empty">
      <I />
      <strong>{title || t('No entries yet', 'موردی وجود ندارد')}</strong>
      {hint && <small>{hint}</small>}
      {on && <B onClick={on}>{action || t('Refresh', 'بازخوانی')}</B>}
    </div>
  );
}
export function Skeleton() {
  return (
    <div aria-busy="true" className="stack">
      {[1, 2, 3].map((i) => (
        <div key={i} className="sk" />
      ))}
    </div>
  );
}
export function ErrorBox({ e, retry }) {
  const t = useText();
  return e ? (
    <div className="warn red" role="alert">
      <AlertTriangle />
      {e.message || String(e)} {e.body?.issues?.map((x) => x.message).join(' ')}
      {retry && (
        <B icon={RefreshCw} onClick={retry}>
          {t('Retry', 'دوباره')}
        </B>
      )}
    </div>
  ) : null;
}
export function Load({ q, children }) {
  return q.isPending ? (
    <Skeleton />
  ) : q.isError ? (
    <ErrorBox e={q.error} retry={() => q.refetch()} />
  ) : typeof children === 'function' ? (
    children(q.data)
  ) : (
    children
  );
}
export function useTask() {
  const [busy, set] = useState(false),
    [err, error] = useState(null),
    lock = useRef(false);
  return {
    busy,
    err,
    error,
    run: async (fn) => {
      if (lock.current) return;
      lock.current = true;
      set(true);
      error(null);
      try {
        await fn();
      } catch (e) {
        error(e);
      } finally {
        set(false);
        lock.current = false;
      }
    },
  };
}
export function useFilter(list, id, match) {
  const [search, s] = useState(''),
    [saved, store] = usePref('filters.' + id, []),
    t = useText();
  const rows = list.filter((a) => match(a).toLowerCase().includes(search.toLowerCase().trim()));
  return {
    rows,
    search,
    reset: () => s(''),
    filtered: !!search.trim(),
    tools: (
      <div className="tools">
        <label className="search">
          <Search />
          <input placeholder={t('Filter…', 'فیلتر…')} value={search} onChange={(e) => s(e.target.value)} />
        </label>
        {saved.length > 0 && (
          <select aria-label="Saved views" value="" onChange={(e) => s(e.target.value)}>
            <option value="">{t('Saved views', 'فیلترها')}</option>
            {saved.map((v) => (
              <option key={v}>{v}</option>
            ))}
          </select>
        )}
        <Icon
          i={Bookmark}
          label={saved.includes(search) ? t('Remove filter', 'حذف فیلتر') : t('Save filter', 'ذخیرهٔ فیلتر')}
          disabled={!search.trim()}
          onClick={() =>
            store(
              saved.includes(search) ? saved.filter((v) => v !== search) : [search, ...saved].slice(0, 20),
            )
          }
        />
        <B icon={Download} disabled={!rows.length} onClick={() => csv(rows, id)}>
          CSV
        </B>
      </div>
    ),
  };
}
export function Meter({ n, max = 100 }) {
  const pct = max ? Math.min(100, (n * 100) / max) : 0;
  return (
    <div
      className={'meter ' + (pct >= 100 ? 'red' : pct >= 80 ? 'amber' : 'green')}
      role="meter"
      aria-label="Usage"
      aria-valuenow={Math.round(pct)}
      aria-valuemin={0}
      aria-valuemax={100}
    >
      <i style={{ width: pct + '%' }} />
    </div>
  );
}
export function Spark({ values, color = 'cyan' }) {
  const id = React.useId().replaceAll(':', ''),
    min = Math.min(...values) * 0.94,
    max = Math.max(...values),
    points = values.map((v, i) => [
      (i * 120) / Math.max(values.length - 1, 1),
      37 - (32 * (v - min)) / (max - min || 1),
    ]),
    d = 'M' + points.join(' L');
  return (
    <svg aria-hidden="true" viewBox="0 0 120 44" className={'spark ' + color} preserveAspectRatio="none">
      <defs>
        <linearGradient id={id} x2="0" y2="1">
          <stop stopColor="currentColor" stopOpacity=".33" />
          <stop offset="1" stopColor="currentColor" stopOpacity="0" />
        </linearGradient>
      </defs>
      <path d={d + ' L120 44 H0Z'} fill={'url(#' + id + ')'} />
      <path
        d={d}
        stroke="currentColor"
        fill="none"
        strokeWidth="1.8"
        vectorEffect="non-scaling-stroke"
        strokeLinejoin="round"
      />
    </svg>
  );
}
export function Rates({ rate }) {
  return (
    <div dir="ltr" className="rates">
      <span className="cyan">
        <ArrowDownLeft />
        {rate?.rx?.toFixed(2) ?? '—'}
      </span>
      <span className="purple">
        <ArrowUpRight />
        {rate?.tx?.toFixed(2) ?? '—'}
      </span>{' '}
      Mb/s{rate?.history?.length > 1 && <Spark values={rate.history} />}
    </div>
  );
}
export function Diff({ before, after }) {
  const [a, b] = [before, after].map((o) =>
    (typeof o === 'string'
      ? o
      : JSON.stringify(o, (k, v) => (/^(mask|ech_key|password|token)$/i.test(k) && v ? '••••' : v), 2)
    ).split('\n'),
  );
  return (
    <pre dir="ltr" className="diff">
      {Array.from(
        { length: Math.max(a.length, b.length) },
        (_, i) =>
          a[i] !== b[i] && (
            <React.Fragment key={i}>
              {a[i] != null && (
                <span className="red">
                  − {a[i]}
                  {'\n'}
                </span>
              )}
              {b[i] != null && (
                <span className="green">
                  + {b[i]}
                  {'\n'}
                </span>
              )}
            </React.Fragment>
          ),
      )}
    </pre>
  );
}
