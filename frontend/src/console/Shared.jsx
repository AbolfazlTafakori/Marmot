import { useEffect, useState } from 'react';
import { B, Toggle, ErrorBox, Field, esc, usePanel, useGet, get, demo, Disclosure } from './kit';

const endpoint = (id) => '/peers/' + esc(id) + '/shared';
const roles = (t) => [
  ['entry', t('Entry · listener', 'ورودی · شنونده')],
  ['exit', t('Exit · destination only', 'خروجی · فقط تحویل به مقصد')],
];
const warning = (t) =>
  t(
    'This port will accept external traffic on all addresses. Check the firewall before you confirm.',
    'این پورت روی همهٔ نشانی‌ها ترافیک بیرونی می‌پذیرد. پیش از تأیید دیوارهٔ آتش را بررسی کنید.',
  );
export function SharedGrant({ peer }) {
  const { t, owner, peers } = usePanel(),
    [selected, select] = useState(''),
    [opened, open] = useState(false);
  const id = peer || selected || peers[0]?.id;
  if (!owner || !id) return null;
  return (
    <Disclosure
      className="record"
      summary={t('Shared tunnel permission', 'اجازهٔ تنظیم مشترک تونل')}
      onToggle={(e) => open(e.currentTarget.open)}
    >
      {opened && (
        <div className="pad stack">
          {!peer && (
            <Field
              label={t('Peer server', 'سرور همتا')}
              value={id}
              opts={peers.map((p) => p.id)}
              on={select}
            />
          )}
          <GrantForm key={id} id={id} />
        </div>
      )}
    </Disclosure>
  );
}
function GrantForm({ id }) {
  const { t, notify } = usePanel(),
    path = endpoint(id),
    q = useGet(path);
  const [draft, set] = useState(null),
    [busy, wait] = useState(false),
    [error, fail] = useState(null);
  const grant = q.data?.grant,
    data = draft ?? (grant?.enabled ? grant : { id: '', low: 8443, high: 8443, target: 443 });
  async function save(enabled) {
    wait(true);
    fail(null);
    try {
      await get(path, 'PUT', enabled ? { ...data, enabled: true } : { enabled: false });
      set(null);
      await q.refetch();
      notify(enabled ? t('Permission saved', 'مجوز ذخیره شد') : t('Permission revoked', 'مجوز لغو شد'));
    } catch (e) {
      fail(e);
    } finally {
      wait(false);
    }
  }
  return (
    <>
      <p>
        {t(
          'This peer can create, edit or delete one relay. Choose a dedicated local service. Revoking stops pending changes.',
          'این همتا می‌تواند یک تونل را بسازد، ویرایش یا حذف کند. یک سرویس محلی اختصاصی انتخاب کنید. لغو مجوز، تغییر در حال اجرا را متوقف می‌کند.',
        )}
      </p>
      <small>
        {id} · {grant?.enabled ? t('Allowed', 'مجاز') : t('Off', 'خاموش')}
      </small>
      {grant && (
        <>
          <Field label={t('Tunnel ID', 'شناسهٔ تونل')} value={data.id} on={(v) => set({ ...data, id: v })} />
          <Field
            label={t('Role of this server', 'نقش این سرور')}
            value={data.role || 'exit'}
            opts={roles(t)}
            on={(role) => set({ ...data, role, public: false, privileged: false })}
          />
          {data.role === 'entry' && (
            <>
              <Toggle
                label={t('Allow public listening on this server', 'اجازهٔ شنود عمومی روی این سرور')}
                value={data.public}
                on={(v) => set({ ...data, public: v })}
              />
              <Toggle
                label={t('Allow ports below 1024', 'اجازهٔ پورت‌های زیر ۱۰۲۴')}
                value={data.privileged}
                on={(v) => set({ ...data, privileged: v })}
              />
              {data.public && <p className="warn">{warning(t)}</p>}
            </>
          )}
          {Object.entries({
            low: t('First listen port', 'ابتدای بازهٔ شنود'),
            high: t('Last listen port', 'انتهای بازهٔ شنود'),
            target: t('Destination port on 127.0.0.1', 'پورت مقصد روی 127.0.0.1'),
          }).map(([k, label]) => (
            <Field
              key={k}
              type="number"
              min={k === 'target' || data.role !== 'entry' || data.privileged ? 1 : 1024}
              max={65535}
              label={label}
              value={data[k]}
              on={(v) => set({ ...data, [k]: Number(v) })}
            />
          ))}
          <div className="formactions">
            <B
              kind="primary"
              disabled={
                busy ||
                !data.id ||
                data.low < 1 ||
                (data.role === 'entry' && !data.privileged && data.low < 1024) ||
                data.high < data.low ||
                data.high > 65535 ||
                data.target < 1 ||
                data.target > 65535 ||
                !/^[a-z][a-z0-9-]{0,47}$/.test(data.id)
              }
              onClick={() => save(true)}
            >
              {t('Allow shared changes', 'اجازهٔ تغییر مشترک')}
            </B>
            {grant.enabled && (
              <B kind="danger" disabled={busy} onClick={() => save(false)}>
                {t('Revoke permission', 'لغو مجوز')}
              </B>
            )}
          </div>
        </>
      )}
      <ErrorBox e={error || q.error} />
    </>
  );
}

export function SharedReview({ draft, editing, setOpen, onCommitted }) {
  useEffect(() => () => setOpen(false), [setOpen]);
  const { t, done, go, refresh } = usePanel(),
    member = draft.members[0],
    service = draft.services[0];
  const path = endpoint(member.peerId),
    q = useGet(path);
  const [busy, wait] = useState(false),
    [result, show] = useState(null),
    [error, fail] = useState(null),
    [role, setRole] = useState(member.role === 'entry' ? 'exit' : 'entry'),
    [bind, setBind] = useState(service.bind === '0.0.0.0' ? '0.0.0.0' : '127.0.0.1');
  const status = {
    denied: t(
      'Ask the other owner to open Diagnostics → Shared tunnel permission for this peer.',
      'مالک سرور مقابل باید از عیب‌یابی ← اجازهٔ تنظیم مشترک تونل، این همتا را مجاز کند.',
    ),
    unsupported: t(
      'Older node. Use the manual JSON or link.',
      'گره قدیمی است. از JSON یا لینک دستی استفاده کنید.',
    ),
    offline: t('No active session. Use the manual method.', 'نشستی برقرار نیست. از روش دستی استفاده کنید.'),
    unchanged: t('Unchanged', 'بدون تغییر'),
    stale: t('Changed. Preview again.', 'تغییر کرده است. دوباره پیش‌نمایش بگیرید.'),
    conflict: t(
      'Conflict. Check both configurations and ports.',
      'تعارض رخ داد. پورت‌ها و تنظیمات هر دو طرف را بررسی کنید.',
    ),
    scope: t(
      'Only tunnels created together can be changed.',
      'فقط تونل ساخته‌شده با همین مجوز قابل تغییر است.',
    ),
    limited: t('Rate limit reached', 'محدودیت تعداد درخواست'),
    busy: t('Another change is pending', 'تغییر دیگری در انتظار است'),
    invalid: t('Check the ID and ports.', 'شناسه و پورت‌ها را بررسی کنید.'),
    failed: t('Apply failed', 'اعمال نشد'),
    reverted: t('Reverted', 'برگشت انجام شد'),
    committed: t('Committed', 'نهایی شد'),
    preview: t('Preview', 'پیش‌نمایش'),
    ready: t('Ready', 'آماده'),
    waiting: t('Waiting for connection', 'در انتظار اتصال'),
  };
  const describe = (code) =>
    status[code] ||
    t(
      'Unconfirmed. Check this node before retrying.',
      'تأیید نرسید. پیش از تلاش دوباره وضعیت این سرور را بررسی کنید.',
    );
  async function run(op) {
    wait(true);
    fail(null);
    show(null);
    try {
      const response = await get(
        path,
        'POST',
        op
          ? {
              action: 'preview',
              spec: {
                role,
                bind,
                id: draft.id,
                op,
                port: Number(service.port),
                target: Number(service.targetPort),
                protocol: [...service.protocols].sort().join('+'),
              },
            }
          : { action: 'apply', token: result.token },
      );
      if (response.local.code === 'committed' && response.remote.code === 'committed') {
        await refresh();
        onCommitted?.();
        done(t('Both servers confirmed', 'هر دو سرور تأیید کردند'));
        go('tunnels');
      } else show(response);
    } catch (e) {
      if (e.body?.local) show(e.body);
      else fail(e);
    } finally {
      wait(false);
    }
  }
  if (q.error && !q.data) return <ErrorBox e={q.error} />;
  if (!q.data) return null;
  if (!result && q.data.remote?.code !== 'allowed') return <p>{describe(q.data.remote?.code)}</p>;
  const summary = (x) =>
    x?.id && x.op !== 'delete'
      ? x.id +
        ' · ' +
        x.protocol +
        ' · ' +
        (x.role === 'exit'
          ? t('Exit · no listener', 'خروجی · بدون شنونده') + ' → 127.0.0.1:' + x.target
          : t('Entry', 'ورودی') + ' · ' + (x.bind || '127.0.0.1') + ':' + x.port)
      : '—';
  const preview = result?.local?.code === 'preview' && result.remote?.code === 'preview';
  return (
    <Disclosure
      className="handoff"
      summary={t('Configure both servers', 'هر دو سرور را تنظیم کن')}
      onToggle={(e) => setOpen(e.currentTarget.open)}
    >
      <div className="stack">
        <p>
          {t(
            'One stable relay. Only the entry listens. The exit delivers to its local service. Peer endpoints stay unchanged.',
            'یک تونل پایدار ساخته می‌شود. فقط ورودی شنود دارد. خروجی به سرویس محلی تحویل می‌دهد. مسیر اتصال همتاها تغییر نمی‌کند.',
          )}
        </p>
        {demo && <small>{t('Local simulation only', 'فقط شبیه‌سازی محلی')}</small>}
        <Field
          label={t('Role of this server', 'نقش این سرور')}
          value={role}
          opts={roles(t)}
          disabled={busy}
          on={(v) => {
            setRole(v);
            show(null);
            setBind('127.0.0.1');
          }}
        />
        <Field
          label={t('Entry bind address', 'نشانی شنود ورودی')}
          opts={['127.0.0.1', '0.0.0.0']}
          value={bind}
          disabled={busy}
          on={(v) => {
            setBind(v);
            show(null);
          }}
        />
        <p dir="ltr">
          {bind}:{service.port} → 127.0.0.1:{service.targetPort}
        </p>
        {bind === '0.0.0.0' && <p className="warn">{warning(t)}</p>}
        <div className="formactions">
          <B disabled={busy} onClick={() => run(editing ? 'edit' : 'create')}>
            {t('Preview both servers', 'پیش‌نمایش هر دو سرور')}
          </B>
          {editing && (
            <B kind="danger" disabled={busy} onClick={() => run('delete')}>
              {t('Preview removal on both', 'پیش‌نمایش حذف از هر دو')}
            </B>
          )}
        </div>
        {busy && <p role="status">{t('Checking both servers…', 'در حال بررسی هر دو سرور…')}</p>}
        {result &&
          ['local', 'remote'].map((k) => (
            <div key={k} role="status">
              <strong>{k === 'local' ? t('This server', 'این سرور') : member.peerId}</strong> ·{' '}
              {describe(result[k]?.code)}
              {result[k]?.after && (
                <>
                  <p dir="ltr">{summary(result[k].before)}</p>
                  <p>{t('After', 'پس از تغییر')}</p>
                  <p dir="ltr">{summary(result[k].after)}</p>
                </>
              )}
            </div>
          ))}
        {preview && (
          <B disabled={busy} kind="primary" onClick={() => run()}>
            {result.local.after.op === 'delete'
              ? t('Confirm removal on both', 'تأیید حذف از هر دو')
              : t('Confirm both changes', 'تأیید تغییر هر دو سرور')}
          </B>
        )}
        <ErrorBox e={error} />
      </div>
    </Disclosure>
  );
}
