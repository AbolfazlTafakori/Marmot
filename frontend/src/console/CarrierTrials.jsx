import { useState, useEffect, useRef } from 'react';
import { usePanel, B, Field, Toggle, ErrorBox, esc, useGet, get, demo, Dot, Disclosure } from './kit';
import { count } from './format';
export function CarrierTrials({ peer, pick }) {
  const { write, t, peers } = usePanel(),
    [opened, open] = useState(false),
    [selected, select] = useState('');
  const id = peer || selected || peers[0]?.id;
  if (!write || !id) return null;
  return (
    <Disclosure
      className="record"
      summary={t('Test carriers and compare', 'آزمایش و مقایسهٔ حامل‌ها')}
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
          <TrialForm key={id} id={id} pick={pick} />
        </div>
      )}
    </Disclosure>
  );
}
function TrialForm({ id, pick }) {
  const { t, fa, owner, open, notify } = usePanel(),
    path = '/peers/' + esc(id) + '/trials',
    [busy, wait] = useState(false),
    [tied, tie] = useState(false),
    q = useGet(path, true, path, busy ? 300 : false);
  const [range, set] = useState(null),
    [sel, choose] = useState(null),
    [direction, change] = useState('forward'),
    [rows, show] = useState([]),
    [error, fail] = useState(null),
    [saving, save] = useState(false);
  const grant = q.data || {},
    bounds = range || { low: grant.low || 39000, high: grant.high || 39031 };
  const options = grant.carriers || [],
    names = sel ?? options;
  const active = useRef(false);
  useEffect(
    () => () => {
      if (active.current) {
        active.current = false;
        void get(path, 'DELETE').catch(() => {});
      }
    },
    [path],
  );
  async function permit(enabled) {
    save(true);
    fail(null);
    try {
      await get(path, 'PUT', { ...bounds, enabled });
      await q.refetch();
      notify(t('Peer permission saved', 'اجازهٔ همتا ذخیره شد'));
    } catch (e) {
      fail(e);
    } finally {
      save(false);
    }
  }
  async function start() {
    wait(true);
    fail(null);
    show([]);
    tie(false);
    active.current = true;
    try {
      const answer = await get(path, 'POST', { ...bounds, carriers: names, direction });
      if (active.current) {
        show(answer.rows || []);
        tie(!!answer.tied);
      }
    } catch (e) {
      if (active.current) fail(e);
    } finally {
      active.current = false;
      wait(false);
    }
  }
  async function stop() {
    active.current = false;
    try {
      await get(path, 'DELETE');
      notify(t('Test stopped', 'آزمایش متوقف شد'));
    } catch (e) {
      fail(e);
    }
  }
  function apply(row) {
    if (pick) pick(row.carrier, row.direction);
    else
      open('wizard', null, {
        carrier: row.carrier,
        trialPeer: id,
        step: 1,
        listener: row.direction === 'reverse',
      });
  }
  const explain = {
    managed: t('Managed carrier needs its own service', 'حامل مدیریت‌شده به سرویس جدا نیاز دارد'),
    disconnected: t('Control session ended', 'نشست کنترل قطع شد'),
    no_sample: t('No direct echo sample', 'نمونهٔ رفت‌وبرگشت دریافت نشد'),
    permission: t(
      'On the other server open Diagnostics → Test carriers, select this peer and allow incoming trials.',
      'در سرور مقابل، عیب‌یابی ← آزمایش و مقایسهٔ حامل‌ها را باز کنید، این همتا را انتخاب کنید و اجازهٔ آزمایش ورودی بدهید.',
    ),
    unsupported: t(
      'This version does not support carrier trials.',
      'این نسخه از آزمایش حامل پشتیبانی نمی‌کند.',
    ),
    busy: t('A test is already running.', 'آزمایشی در حال اجراست.'),
    offline: t(
      'An authenticated session with this peer is required.',
      'ابتدا نشست احرازشده با این همتا لازم است.',
    ),
    range: t('Port outside the approved range or reserved', 'پورت خارج از بازهٔ مجاز یا رزرو شده'),
    certificate: t('Certificate required', 'گواهی لازم است'),
    privileges: t('Special privileges required', 'دسترسی ویژه لازم است'),
    unavailable_port: t('No available listener port', 'پورت قابل استفاده نیست'),
    address: t('No configured peer address', 'همتا نشانی تنظیم‌شده ندارد'),
    speed_unavailable: t('No speed sample', 'نمونهٔ سرعت در دسترس نبود'),
    timeout: t('Time limit reached', 'مهلت تمام شد'),
    quality: t('Loss or jitter', 'افت یا نوسان'),
  };
  const label = {
    ok: t('Passed', 'موفق'),
    unstable: t('Unstable', 'ناپایدار'),
    failed: t('Did not pass', 'عبور نکرد'),
    unmeasured: t('Not measured', 'سنجیده نشد'),
    skipped: t('Skipped', 'ردشده'),
    unsupported: t('Unsupported', 'پشتیبانی نمی‌شود'),
  };
  const problem = error || q.error,
    reason = problem?.status === 404 ? 'unsupported' : problem?.code;
  const valid =
    Number.isInteger(bounds.low) &&
    Number.isInteger(bounds.high) &&
    bounds.low >= 1024 &&
    bounds.high <= 65535 &&
    bounds.high >= bounds.low &&
    bounds.high - bounds.low < 256;
  return (
    <>
      {demo && <small>{t('Simulated measurements', 'اندازه‌گیری شبیه‌سازی‌شده')}</small>}
      <small>
        {t(
          'Only this authenticated peer. Up to 256 ports. Failure can also mean a server or datacenter firewall. A test port cannot predict port 443.',
          'فقط برای همین همتای احرازشده و حداکثر ۲۵۶ پورت. عبور نکردن می‌تواند ناشی از فایروال سرور یا دیتاسنتر باشد و اثبات فیلترینگ نیست. نتیجهٔ پورت آزمایشی برای ۴۴۳ تضمین نیست.',
        )}
      </small>
      <fieldset disabled={busy || saving} className="stack">
        <div className="fields">
          {['low', 'high'].map((k, i) => (
            <Field
              key={k}
              type="number"
              label={i ? t('Last port', 'پورت پایان') : t('First port', 'پورت آغاز')}
              value={bounds[k]}
              on={(v) => set({ ...bounds, [k]: Number(v) })}
            />
          ))}
          <Field
            label={t('Direction', 'جهت')}
            value={direction}
            on={change}
            opts={[
              ['forward', t('Direct', 'مستقیم')],
              ['reverse', t('Reverse', 'معکوس')],
              ['both', t('Both', 'هر دو')],
            ]}
          />
        </div>
        {owner && q.data && (
          <div className="bar wrap">
            <Dot tone={grant.enabled ? 'green' : 'muted'}>
              {t('Incoming trials from', 'آزمایش ورودی از')} {id} ·{' '}
              {grant.enabled ? t('Allowed', 'مجاز') : t('Off', 'خاموش')}
            </Dot>
            <B disabled={!valid} onClick={() => permit(true)}>
              {grant.enabled
                ? t('Update allowed range', 'تغییر بازهٔ مجاز')
                : t('Allow incoming trials', 'اجازهٔ آزمایش ورودی')}
            </B>
            {grant.enabled && (
              <B kind="danger" onClick={() => permit(false)}>
                {t('Revoke', 'لغو اجازه')}
              </B>
            )}
          </div>
        )}
        <Toggle
          label={t('All carriers', 'همهٔ حامل‌ها')}
          value={names.length === options.length}
          on={(v) => choose(v ? null : [])}
        />
        <div className="fields">
          {options.map((k) => (
            <Toggle
              key={k}
              label={k}
              value={names.includes(k)}
              on={(v) => choose(v ? [...names, k] : names.filter((n) => n !== k))}
            />
          ))}
        </div>
      </fieldset>
      {busy ? (
        <B kind="danger" onClick={stop}>
          {t('Stop test', 'توقف آزمایش')}
        </B>
      ) : (
        <B kind="primary" disabled={!valid || !names.length || saving} onClick={start}>
          {t('Start carrier test', 'شروع آزمایش حامل')}
        </B>
      )}
      {problem &&
        (explain[reason] ? <div className="warn amber">{explain[reason]}</div> : <ErrorBox e={problem} />)}
      {busy && (
        <small>
          {grant.progress?.stage === 'speed' ? t('Throughput', 'سرعت') : t('Probing', 'در حال سنجش')} ·{' '}
          <bdi>
            {count(grant.progress?.rows?.length || 0, fa)} /{' '}
            {count(grant.progress?.total || names.length * (direction === 'both' ? 2 : 1), fa)}
          </bdi>
        </small>
      )}
      {tied && !busy && (
        <strong>{t('The two leading results are nearly equal', 'دو نتیجهٔ برتر تقریباً برابرند')}</strong>
      )}
      {(busy ? grant.progress?.rows || [] : rows).map((r, i) => (
        <div className="record" key={r.carrier + r.direction}>
          <strong>
            {r.carrier} · {r.direction === 'forward' ? t('Direct', 'مستقیم') : t('Reverse', 'معکوس')} ·{' '}
            {t('Port', 'پورت')} {r.port || '—'}
          </strong>
          <div>
            <Dot tone={r.status === 'ok' ? 'green' : 'amber'}>{label[r.status]}</Dot>{' '}
            {explain[r.reason] || r.reason}
          </div>
          {r.rttMs > 0 && (
            <>
              <bdi>
                RTT {r.rttMs.toFixed(2)} ms · Jitter {r.jitterMs.toFixed(2)} ms · {(r.loss * 100).toFixed(2)}%
                · {r.bps ? (r.bps / 1e6).toFixed(2) + ' Mbps' : '—'}
              </bdi>
              <div className="bar wrap">
                {!busy && !tied && i === 0 && r.status === 'ok' && (
                  <strong>{t('Recommended', 'پیشنهاد')}</strong>
                )}{' '}
                {t('Cost, lower is better', 'هزینه، کمتر بهتر است')} {r.score.toFixed(2)}
                <B disabled={busy} onClick={() => apply(r)}>
                  {t('Use in wizard', 'استفاده در ویزارد')}
                </B>
              </div>
            </>
          )}
        </div>
      ))}
    </>
  );
}
