import { B, Diff, Disclosure, Dot, Mirror, Toggle } from './kit';
import { Bookmark } from 'lucide-react';
import { SharedReview } from './Shared';
import { optionLabel } from './labels';

/** One step of the tunnel wizard; w is the wizard's state and actions. */
export function ReviewStep({ w }) {
  const {
    Z,
    accept,
    accepted,
    affected,
    base,
    before,
    carrier,
    checked,
    counterpart,
    endpoint,
    existing,
    fa,
    guard,
    independent,
    issues,
    label,
    members,
    pair,
    patch,
    peerApplied,
    policy,
    replace,
    save,
    saved,
    services,
    setSharedOpen,
    stack,
    t,
    templates,
    topo,
    update,
  } = w;
  return (
    <>
      <h2>
        {label} · {optionLabel(pair ? topo : policy.routing, fa)}
      </h2>
      <p>
        {t('Review the exact requests below. ', 'درخواست‌های زیر را بررسی کنید. ')}
        {pair
          ? t('The remote node must return a signed reply.', 'پاسخ امضاشدهٔ سرور مقابل لازم است.')
          : update
            ? t(
                'The peer update and tunnel write are separate operations. Match the remote listener first.',
                'تغییر همتا و تونل جدا اجرا می‌شوند. تنظیمات مقصد را هماهنگ کنید.',
              )
            : null}
      </p>
      {!pair &&
        !update &&
        members.length === 1 &&
        ['entry', 'exit'].includes(members[0].role) &&
        services.length === 1 &&
        services[0].kind === 'port' &&
        services[0].class !== 'vip' && (
          <SharedReview
            setOpen={setSharedOpen}
            onCommitted={guard.clear}
            key={JSON.stringify(independent)}
            draft={independent}
            editing={!!base}
          />
        )}
      {!pair && !base && (
        <Disclosure className="handoff" open summary={t('Configure both ends', 'تنظیم هر دو سمت')}>
          <p>
            {t(
              'Use the same ID on both nodes. On the other panel, choose Create tunnel → Existing peers → Import counterpart settings. Paste this JSON and review the local ports. The tunnel stays in starting until both nodes authorize it.',
              'شناسه تونل باید یکسان باشد. در پنل دیگر از ساخت تونل، همتاهای موجود و ورود تنظیمات سمت مقابل استفاده کنید. JSON زیر را وارد کنید و پورت‌ها را بررسی کنید.',
            )}
          </p>
          <Mirror text={JSON.stringify(counterpart, null, 2)} />
        </Disclosure>
      )}
      {base && <Diff before={before} after={{ ...before, ...patch }} />}
      {!pair &&
        services.map((s) => (
          <small key={s.id} dir="ltr">
            {s.direction === 'exit' ? t('Exit · no listener', 'خروجی · بدون شنونده') : s.bind || '*'} ·{' '}
            {s.port} · {s.protocols.join('+')}
          </small>
        ))}
      {update && <Diff before={replace ? existing : {}} after={endpoint} />}
      {update && replace && (
        <>
          <small className="amber">
            {t('Affected tunnels', 'تونل‌های تحت تأثیر')} · {affected.join(', ') || '—'}
          </small>
          <Toggle
            label={t('Confirm endpoint replacement', 'جایگزینی مسیر را تأیید می‌کنم')}
            value={accepted}
            on={accept}
            disabled={peerApplied}
          />
        </>
      )}
      {peerApplied && (
        <>
          <Dot>{t('Peer saved', 'همتا ذخیره شد')}</Dot>
          <small className="amber">
            {t(
              'Tunnel pending. Continue retries only the tunnel.',
              'تونل ذخیره نشده است. ادامه فقط تونل را دوباره می‌فرستد.',
            )}
          </small>
        </>
      )}
      <B
        icon={Bookmark}
        disabled={saved}
        onClick={() => {
          save(
            [
              { name: label, pair, topo, carrier, stack, policy, services, members },
              ...templates.filter((v) => v.name !== label),
            ].slice(0, 30),
          );
          Z(true);
        }}
      >
        {saved ? t('Template saved', 'الگو ذخیره شد') : t('Save routing template', 'ذخیره الگوی مسیریابی')}
      </B>
      <p>
        {t('The server checks these changes without saving.', 'سرور تغییرات را بدون ذخیره بررسی می‌کند.')}
      </p>
      {checked && <Dot>{t('Preflight passed', 'بررسی موفق')}</Dot>}
      {issues.map((v, i) => (
        <small key={i} className="amber">
          {v.path} {v.message}
        </small>
      ))}
    </>
  );
}
