import { useRef, useState } from 'react';
import { B, Box, ErrorBox, Field, Mirror, Tabs, demo, get, quote, useGet, usePanel, Disclosure } from './kit';
import { choices } from './labels';
function ManualUpdate() {
  const { t } = usePanel();
  const [channel, select] = useState('stable');
  const [source, setSource] = useState('');
  const valid =
    /^https:\/\/[a-z0-9.-]+(?::[0-9]+)?(?:\/[a-z0-9._~+/-]*)?$/i.test(source) && URL.canParse(source);
  const arg = channel === 'dev' && valid ? ' -from ' + quote(source) : '';
  return (
    <>
      <Tabs value={channel} on={select} items={choices(['stable', 'dev'], t(false, true))} />
      {channel === 'dev' && (
        <Field
          value={source}
          on={setSource}
          dir="ltr"
          autoComplete="off"
          label={t('Signed development release URL', 'نشانی نسخهٔ آزمایشی امضاشده')}
          hint={t(
            'Use a public HTTPS folder without credentials. This changes only the commands below.',
            'نشانی عمومی پوشه را با HTTPS و بدون اطلاعات ورود وارد کنید. فقط فرمان‌های زیر تغییر می‌کنند.',
          )}
          placeholder="https://…"
        />
      )}
      {(channel === 'stable' || valid) && (
        <>
          <Mirror text={'marmot update -check' + arg} />
          <Mirror text={'marmot update -restart marmot.service' + arg} />
        </>
      )}
      <Mirror text="marmot update -rollback -restart marmot.service" />
    </>
  );
}
export function Updates() {
  const { owner, t } = usePanel();
  const q = useGet('/node/update', owner, 'updates', 4000);
  const password = useRef(null);
  const [checked, check] = useState(null),
    [backup, save] = useState(''),
    [err, fail] = useState(null),
    [busy, wait] = useState(false),
    [choice, pick] = useState(''),
    [pending, queue] = useState(null);
  const d = q.data || {},
    result = d.result || {};
  const waiting = pending && result.generation === pending.generation;
  const state =
    d.helperTimeout || (waiting && Date.now() - pending.at >= 90000)
      ? 'inactive'
      : d.queued || waiting
        ? 'queued'
        : result.state;
  const status = {
    inactive: t(
      'The update helper did not respond. Check the service and restart the watcher.',
      'سرویس کمکی پاسخ نداد. وضعیت سرویس را بررسی و پایشگر را فعال کنید.',
    ),
    rejected_source: t('No trusted release source.', 'منبع معتبر انتشار در دسترس نیست.'),
    rejected_file: t('The helper rejected the request file.', 'سرویس کمکی فایل درخواست را رد کرد.'),
    rejected_expired: t(
      'Invalid or expired request. Check again.',
      'درخواست نامعتبر یا منقضی بود. دوباره بررسی کنید.',
    ),
    rejected_rollback: t('No previous release is available.', 'نسخهٔ قبلی در دسترس نیست.'),
    rejected_stale: t('The release is no longer newer.', 'نسخهٔ درخواستی جدیدتر نیست.'),
    queued: t('Waiting for the helper', 'در انتظار سرویس کمکی'),
    running: t('Installing and checking health', 'نصب و بررسی سلامت'),
    healthy: t('Health check passed', 'سلامت تأیید شد'),
    rolled_back_unhealthy: t('Health check failed. Restored', 'بررسی سلامت ناموفق بود. نسخهٔ بازیابی‌شده'),
    recovery_required: t(
      'Automatic recovery failed. Check the service and backup.',
      'بازیابی خودکار ناموفق بود. سرویس و پشتیبان را بررسی کنید.',
    ),
    update_failed: t(
      'Update failed. Check network and release signature.',
      'به‌روزرسانی شکست خورد. شبکه و امضا را بررسی کنید.',
    ),
    release_changed: t('Signed version changed. Check again.', 'نسخهٔ امضاشده تغییر کرد. دوباره بررسی کنید.'),
  };
  const reason = {
    container: t('Container deployment', 'نصب کانتینری'),
    no_key: t('No release key in this build', 'این نسخه کلید انتشار ندارد'),
    no_helper: t('Update helper is unavailable', 'سرویس کمکی نصب یا فعال نیست'),
  };
  async function action(name) {
    wait(true);
    fail(null);
    try {
      const input = { action: name };
      if (name === 'backup') {
        input.password = password.current.value;
        password.current.value = '';
      }
      if (['install', 'rollback'].includes(name)) {
        input.confirm = true;
        if (name === 'install') input.version = checked.latest;
      }
      const res = await get('/node/update', 'POST', input);
      if (name === 'check') {
        check(res);
        save('');
        pick('');
      }
      if (res.backup) save(res.backup);
      if (res.queued) {
        queue({ generation: result.generation, at: Date.now() });
        save('');
        pick('');
        check(null);
      }
      await q.refetch();
    } catch (e) {
      fail(e);
    } finally {
      wait(false);
    }
  }
  return (
    <Box title={t('Signed release', 'نسخهٔ امضاشده')}>
      <div className="pad stack">
        {demo && <small>{t('Offline simulation', 'شبیه‌سازی آفلاین')}</small>}
        <small>
          {t('Current version', 'نسخهٔ فعلی')} <bdi>{d.current || '—'}</bdi>
        </small>
        {status[state] && (
          <p>
            {status[state]} <bdi>{state === 'rolled_back_unhealthy' ? result.from : result.target}</bdi>
          </p>
        )}
        {owner && state === 'inactive' && (
          <Mirror text="sudo systemctl reset-failed marmot-update.service marmot-update.path && sudo systemctl restart marmot-update.path && sudo systemctl start marmot-update.service" />
        )}
        {owner &&
          !d.reason &&
          q.data &&
          !['inactive', 'queued', 'running', 'recovery_required'].includes(state) && (
            <>
              <B disabled={busy} onClick={() => action('check')}>
                {t('Check signed release', 'بررسی نسخهٔ امضاشده')}
              </B>
              {checked && (
                <div>
                  {t('Latest signed version', 'آخرین نسخهٔ امضاشده')} <bdi>{checked.latest}</bdi>{' '}
                  {!checked.newer && t('No newer version', 'نسخهٔ جدیدتری نیست')}
                </div>
              )}
              {(checked?.newer || result.previous) && !backup && (
                <>
                  <label className="field">
                    {t('Backup password (12+ characters)', 'رمز پشتیبان (حداقل ۱۲ نویسه)')}
                    <input ref={password} autoComplete="new-password" type="password" />
                  </label>
                  <B disabled={busy} onClick={() => action('backup')}>
                    {t('Back up configuration and database', 'پشتیبان‌گیری از تنظیمات و پایگاه داده')}
                  </B>
                </>
              )}
              {backup && (
                <>
                  <bdi>{backup}</bdi>
                  <small>
                    {t(
                      'Encrypted file in data_dir. Keep the password safe.',
                      'فایل رمزگذاری‌شده در data_dir است. رمز آن را نگه دارید.',
                    )}
                  </small>
                  <div className="bar wrap">
                    {checked?.newer && (
                      <B disabled={busy} onClick={() => pick('install')}>
                        {t('Install', 'نصب')} {checked.latest}
                      </B>
                    )}
                    {result.previous && (
                      <B disabled={busy} onClick={() => pick('rollback')}>
                        {t('Roll back', 'بازگشت')} {result.previous}
                      </B>
                    )}
                  </div>
                  {choice && (
                    <>
                      <div className="warn amber">
                        {t(
                          'All tunnels will disconnect. An older binary may require database restoration.',
                          'همهٔ تونل‌ها قطع می‌شوند. نسخهٔ قدیمی ممکن است به بازیابی پایگاه داده نیاز داشته باشد.',
                        )}
                      </div>
                      <B kind="danger" disabled={busy} onClick={() => action(choice)}>
                        {choice === 'install'
                          ? t('Confirm installation', 'تأیید نصب')
                          : t('Confirm rollback', 'تأیید بازگشت')}
                      </B>
                    </>
                  )}
                </>
              )}
            </>
          )}
        {err?.code === 'release_unavailable' ? (
          <p>
            {t(
              'Cannot reach or verify the release. Check GitHub access.',
              'دریافت یا تأیید انتشار ممکن نشد. دسترسی به گیت‌هاب را بررسی کنید.',
            )}
          </p>
        ) : (
          (err || q.error) && <ErrorBox e={err || q.error} />
        )}
        {owner && (
          <Disclosure open={!!d.reason || !!err} summary={reason[d.reason] || t('Manual method', 'روش دستی')}>
            {d.reason === 'container' ? (
              <Mirror text="docker compose pull && docker compose up -d" />
            ) : (
              <ManualUpdate />
            )}
            <p>
              {t(
                'Offline host: transfer the signed release folder and use the trusted public key.',
                'برای میزبان آفلاین، پوشهٔ انتشار امضاشده را منتقل کنید و کلید عمومی معتبر را به کار ببرید.',
              )}
            </p>
            <Mirror text="marmot update -from /srv/release -key PUBLIC_KEY -restart marmot.service" />
          </Disclosure>
        )}
      </div>
    </Box>
  );
}
