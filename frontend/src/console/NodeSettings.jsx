import { useState } from 'react';
import { useDraft } from '@/shared/drafts';
import { B, Box, Field, Load, Toggle, usePanel, useGet, demo, Disclosure } from './kit';
import { choices, optionLabel } from './labels';
import { groups } from './nodeGroups';
import { Review } from './Review';
const list = (s) =>
  String(s)
    .split(/[,،\s]+/)
    .filter(Boolean);
function pairs(name, v) {
  if (Array.isArray(v) && v.length && Array.isArray(v[0])) return v;
  return name === 'routes'
    ? v.map((r) => [r.target, r.hops.join(', ')])
    : Object.entries(v).map(([k, a]) => [k, a.join(', ')]);
}
function pack(k, v) {
  if (v == null) return null;
  if (k === 'routes') return v.map(([target, hops]) => ({ target, hops: list(hops) }));
  if (k === 'targets') return Object.fromEntries(v.map(([port, hosts]) => [port, list(hosts)]));
  if (k === 'proxy_v2_ports') return list(v).map(Number);
  return v;
}
function Rows({ name, value, on, disabled }) {
  const { t } = usePanel(),
    route = name === 'routes',
    rows = pairs(name, value);
  return (
    <div className="stack">
      {rows.map(([key, v], i) => (
        <div key={i} className="record">
          <Field
            disabled={disabled}
            label={route ? t('Target peer', 'همتای مقصد') : t('Target port', 'پورت مقصد')}
            value={key}
            on={(s) => on(rows.with(i, [s, v]))}
          />
          <Field
            disabled={disabled}
            label={
              route
                ? t('Intermediate peers, in order', 'واسطه‌ها به ترتیب')
                : t('Servers (host:port)', 'سرورها (host:port)')
            }
            value={v}
            on={(s) => on(rows.with(i, [key, s]))}
          />
          {!disabled && <B onClick={() => on(rows.filter((_, j) => j !== i))}>{t('Remove', 'حذف')}</B>}
        </div>
      ))}
      {!disabled && <B onClick={() => on([...rows, ['', '']])}>{t('Add row', 'افزودن ردیف')}</B>}
    </div>
  );
}
function GroupForm({ name, data, done }) {
  const { t, write } = usePanel(),
    [draft, set] = useState({}),
    [ack, accept] = useState(false),
    [initial, keep] = useState(null);
  const dirty = Object.keys(draft).length > 0,
    guard = useDraft(dirty);
  const { values, defaults, version, explicit = [] } = initial || data;
  const [, , en, fa, fields] = groups[name];
  const val = (k) => (Object.hasOwn(draft, k) ? (draft[k] ?? defaults[k]) : (values[k] ?? defaults[k]));
  const proxy = val('preserve_client_ip') === 'proxy_v2',
    exposed = name === 'socks5' && !/^(127\.\d+\.\d+\.\d+|\[::1\]):/.test(val('listen'));
  const changes = Object.fromEntries(
    Object.entries(draft).map(([k, v]) => [
      k,
      Array.isArray(fields[k][2]) && k !== 'routes' && k !== 'proxy_v2_ports' && v != null
        ? list(v)
        : pack(k, v),
    ]),
  );
  const duplicate = draft.targets && Object.keys(changes.targets).length !== draft.targets.length;
  return (
    <div className="stack pad">
      <p>{t(en, fa)}</p>
      {demo && (
        <small>
          {t(
            'Offline simulation. Real validation requires a server.',
            'شبیه‌سازی آفلاین است. اعتبارسنجی واقعی به سرور نیاز دارد.',
          )}
        </small>
      )}
      {['session', 'relay', 'fec', 'local'].includes(name) && (
        <small>
          {t(
            'Zero in a numeric field with a non-zero default selects that default.',
            'برای گزینه‌های عددی دارای پیش‌فرض غیرصفر، صفر همان پیش‌فرض را فعال می‌کند.',
          )}
        </small>
      )}
      <div className="fields">
        {Object.entries(fields).map(([k, [eng, per, kind, range]]) => {
          const current = val(k),
            def = defaults[k],
            label = t(eng, per),
            disabled = !write || k === 'version';
          const setField = (v) => {
            keep(initial || data);
            set({ ...draft, [k]: v });
            accept(false);
          };
          const pretty = (v) =>
            typeof v === 'boolean'
              ? v
                ? t('On', 'روشن')
                : t('Off', 'خاموش')
              : typeof v === 'object' || v === ''
                ? t('Empty', 'خالی')
                : optionLabel(String(v), t(false, true));
          return (
            <div key={k} className="stack">
              {['targets', 'routes'].includes(k) ? (
                <>
                  <strong>{label}</strong>
                  <Rows name={k} value={current} disabled={disabled} on={setField} />
                </>
              ) : typeof kind === 'boolean' ? (
                <Toggle label={label} disabled={disabled} value={current} on={setField} />
              ) : (
                <Field
                  label={label}
                  disabled={disabled}
                  opts={Array.isArray(range) ? choices(range, t(false, true)) : undefined}
                  type={typeof kind === 'number' ? 'number' : undefined}
                  value={Array.isArray(current) ? current.join(', ') : current}
                  on={(v) => setField(typeof kind === 'number' && v !== '' ? Number(v) : v)}
                />
              )}
              <small>
                <bdi>{k}</bdi> · {t('Default', 'پیش‌فرض')} <bdi>{pretty(def)}</bdi>{' '}
                {typeof range === 'string' && <bdi>{range}</bdi>}{' '}
                {Array.isArray(kind) && k !== 'routes' && t('Separate with commas', 'با ویرگول جدا کنید')}
              </small>
              {!disabled && (explicit.includes(k) || JSON.stringify(current) !== JSON.stringify(def)) && (
                <B disabled={draft[k] === null} onClick={() => setField(null)}>
                  {draft[k] === null
                    ? t('Override will be removed', 'مقدار از فایل حذف می‌شود')
                    : t('Reset to default', 'بازگشت به پیش‌فرض')}
                </B>
              )}
            </div>
          );
        })}
      </div>
      {duplicate && <div className="warn red">{t('Duplicate target port', 'پورت مقصد تکراری است')}</div>}
      {(proxy || exposed) && (
        <div className="warn red">
          {proxy
            ? t(
                'Enable PROXY v2 at the destination (e.g. W-ui inbound) first. Otherwise every connection on the selected ports will fail.',
                'ابتدا پذیرش PROXY v2 را در مقصد مانند اینباند W-ui فعال کنید. در غیر این صورت همهٔ اتصال‌های پورت‌های انتخابی قطع می‌شوند.',
              )
            : t(
                'This address exposes an open proxy to anyone who can reach the server.',
                'این آدرس برای هر کسی که به سرور دسترسی دارد پروکسی باز ایجاد می‌کند.',
              )}
          {write && (
            <Toggle
              label={t('I understand and accept this risk', 'خطر را می‌پذیرم')}
              value={ack}
              on={accept}
            />
          )}
        </div>
      )}
      {write && dirty && (
        <Review
          section={name}
          body={{ values: changes, confirmProxy: proxy && ack, confirmPublic: exposed && ack }}
          version={version}
          disabled={duplicate || ((proxy || exposed) && !ack)}
          onSaved={() => {
            guard.clear();
            set({});
            keep(null);
            accept(false);
            done();
          }}
        />
      )}
    </div>
  );
}
function NodeGroup({ name }) {
  const { t } = usePanel(),
    [open, show] = useState(false),
    [visited, visit] = useState(false),
    q = useGet('/config/sections/' + name, open);
  return (
    <Disclosure
      className="record"
      summary={t(groups[name][0], groups[name][1])}
      onToggle={(e) => {
        show(e.currentTarget.open);
        visit(true);
      }}
    >
      {visited && <Load q={q}>{(data) => <GroupForm name={name} data={data} done={q.refetch} />}</Load>}
    </Disclosure>
  );
}
export function NodeSettings() {
  const { t } = usePanel();
  return (
    <Box title={t('Settings for this server', 'تنظیمات همین سرور')}>
      <div className="pad stack">
        {Object.keys(groups).map((k) => (
          <NodeGroup key={k} name={k} />
        ))}
      </div>
    </Box>
  );
}
