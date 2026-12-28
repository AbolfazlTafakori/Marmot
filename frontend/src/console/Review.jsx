import { useState } from 'react';
import { usePanel, B, get, ErrorBox, Mirror, command } from './kit';
let warned = false;
export function Review({
  section,
  version,
  body,
  onSaved,
  disabled,
  children,
  accept,
  customLabel,
  secondary,
}) {
  const { t, refresh, notify } = usePanel();
  const [checked, remember] = useState(null),
    [error, fail] = useState(null),
    [busy, wait] = useState(false),
    [revision, rebase] = useState(null);
  const path = '/config/sections/' + section,
    rev = revision || version;
  const signature = JSON.stringify([section, rev, body]);
  const ready = checked?.signature === signature;
  async function run() {
    wait(true);
    fail(null);
    try {
      const result = await get(path, ready ? 'PUT' : 'POST', body, rev);
      if (!ready) {
        remember({ signature, result });
        return;
      }
      if (checked.result.comments) warned = true;
      remember(null);
      rebase(null);
      notify(t('Changes saved', 'تغییرات ذخیره شد'));
      onSaved?.(result);
      if (!result.accessPath) await refresh();
    } catch (err) {
      remember(null);
      fail(err);
    } finally {
      wait(false);
    }
  }
  async function reload() {
    try {
      const current = await get(path);
      rebase(current.version);
      remember(null);
      fail(null);
    } catch (err) {
      fail(err);
    }
  }
  return (
    <div className="stack">
      <Mirror text={command(path, ready ? 'PUT' : 'POST', undefined, rev)} />
      {ready && (
        <>
          <strong className="green">{t('Server validation passed', 'اعتبارسنجی سرور موفق بود')}</strong>
          {checked.result.certificateNames && (
            <div className={checked.result.hostnameMismatch ? 'warn amber' : 'stack'}>
              {checked.result.hostnameMismatch && (
                <strong>
                  {t('Certificate name differs from this address.', 'نام گواهی با نشانی فعلی متفاوت است.')}
                </strong>
              )}
              <div>
                {t('Certificate names', 'نام‌های گواهی')}{' '}
                <bdi>{checked.result.certificateNames.join(', ') || '—'}</bdi>
              </div>
              <div>
                {t('After restart open', 'پس از راه‌اندازی دوباره باز کنید')}{' '}
                <bdi>{checked.result.panelURL || t('A matching domain', 'دامنهٔ منطبق با گواهی')}</bdi>
              </div>
            </div>
          )}
          {checked.result.comments && !warned && (
            <div className="warn amber">
              {t(
                'Saving structured settings removes hand-written TOML comments. Keep a backup.',
                'ذخیرهٔ ساختاریافته توضیح‌های دستی TOML را حذف می‌کند. ابتدا نسخهٔ پشتیبان بگیرید.',
              )}
            </div>
          )}
          {!!checked.result.affected?.length && (
            <div className="warn amber">
              {t(
                'The old listener closes first. Possible interruptions',
                'شنوندهٔ قبلی ابتدا بسته می‌شود. احتمال قطع ارتباط',
              )}{' '}
              · <bdi>{checked.result.affected.join(', ')}</bdi>
            </div>
          )}
          {!!checked.result.onlyRoute?.length && (
            <div className="warn red">
              {t('Only known inbound route for', 'تنها راه ورودی شناخته‌شده برای')} ·{' '}
              <bdi>{checked.result.onlyRoute.join(', ')}</bdi>
            </div>
          )}
          {children}
        </>
      )}
      {error?.code === 'reload_failed' ? (
        <div className="warn red">
          {t('Apply failed. Previous settings remain active.', 'اعمال نشد و تنظیمات قبلی برقرار است.')}
        </div>
      ) : (
        <ErrorBox e={error} />
      )}
      {error?.status === 409 && (
        <div className="bar wrap">
          <small>
            {t(
              'Draft kept. Check current values before validating again.',
              'پیش‌نویس حفظ شد. پیش از اعتبارسنجی دوباره، مقادیر فعلی را بررسی کنید.',
            )}
          </small>
          <B onClick={reload}>{t('Load latest revision', 'دریافت نسخهٔ تازه')}</B>
        </div>
      )}
      <div className="formactions">
        <B
          kind={ready && body.operation === 'delete' ? 'danger' : 'primary'}
          disabled={busy || disabled || !rev || (ready && accept === false)}
          onClick={run}
        >
          {busy
            ? t('Checking…', 'در حال بررسی…')
            : ready
              ? customLabel || t('Confirm and apply', 'تأیید و اعمال')
              : t('Preview changes', 'پیش‌نمایش تغییرات')}
        </B>
        {secondary}
      </div>
    </div>
  );
}
