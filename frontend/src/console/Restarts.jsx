import { useEffect, useState } from 'react';
import {
  Box,
  B,
  Field,
  ErrorBox,
  Toggle,
  get,
  useGet,
  usePanel,
  Mirror,
  demo,
  esc,
  When,
  Disclosure,
} from './kit';
import { getPanelBasePath } from '@/shared/api/client';
export function ServiceRestart() {
  const { t } = usePanel(),
    path = '/node/restart',
    info = useGet(path),
    [state, set] = useState(null),
    [err, fail] = useState(null),
    [busy, wait] = useState(false);
  useEffect(() => {
    if (!state?.confirmed || state.done || state.timeout) return;
    let ended = false,
      task;
    const end = Date.now() + 60000;
    const target = new URL(state.panelURL, location.href);
    const same =
      target.origin === location.origin && target.pathname === getPanelBasePath().replace(/\/$/, '') + '/';
    const expired = setTimeout(() => {
      ended = true;
      clearTimeout(task);
      set({ ...state, timeout: true });
    }, 60000);
    async function check() {
      try {
        let back = demo;
        if (!demo && same) {
          const r = await get(path);
          back = r.started !== state.started;
        }
        if (!demo && !same && target.protocol === 'https:') {
          await fetch(new URL('boot.js', target), {
            mode: 'no-cors',
            credentials: 'omit',
            cache: 'no-store',
            signal: AbortSignal.timeout(3000),
          });
          back = true;
        }
        if (!ended && back) {
          set({ ...state, done: true });
          return;
        }
      } catch {
        /* the listener is still starting */
      }
      if (!ended && Date.now() < end) task = setTimeout(check, 1800);
    }
    task = setTimeout(check, 2000);
    return () => {
      ended = true;
      clearTimeout(task);
      clearTimeout(expired);
    };
  }, [state]);
  async function request(confirm) {
    wait(true);
    fail(null);
    try {
      set(await get(path, 'POST', { confirm }));
    } catch (e) {
      fail(e);
      set(null);
    } finally {
      wait(false);
    }
  }
  return (
    <Box title={t('Restart Marmot', 'راه‌اندازی دوبارهٔ مارموت')}>
      <div className="pad stack">
        {demo && <small>{t('Offline simulation', 'شبیه‌سازی آفلاین')}</small>}
        {!info.data?.supervised ? (
          <>
            <small>{t('Manual restart on the host', 'راه‌اندازی دستی روی میزبان')}</small>
            <Mirror text="systemctl restart marmot" />
          </>
        ) : (
          <>
            <div className="warn amber">
              {t('All tunnels will disconnect for a few seconds.', 'همهٔ تونل‌ها چند ثانیه قطع می‌شوند.')}
            </div>
            {state?.insecure && (
              <div className="warn amber">
                {t(
                  'This public panel still uses HTTP without TLS.',
                  'پنل عمومی فعلی بدون TLS و روی HTTP است.',
                )}
              </div>
            )}
            {state?.panelURL && <bdi>{state.panelURL}</bdi>}
            {!state?.confirmed ? (
              <B disabled={busy} kind={state ? 'danger' : ''} onClick={() => request(Boolean(state))}>
                {state
                  ? t('Confirm service restart', 'تأیید راه‌اندازی دوبارهٔ سرویس')
                  : t('Check before restart', 'بررسی پیش از راه‌اندازی')}
              </B>
            ) : state.done ? (
              <strong>
                {t(
                  'Panel responded. Open the address above to verify access.',
                  'پنل پاسخ داد. دسترسی را در نشانی بالا بررسی کنید.',
                )}
              </strong>
            ) : state.timeout ? (
              <div className="warn red">
                {t(
                  'No confirmation in 60 seconds. Check the URL and service logs. Restore a backup with the service stopped if necessary.',
                  'پس از ۶۰ ثانیه تأیید نشد. نشانی و لاگ سرویس را بررسی کنید. در صورت لزوم با سرویس متوقف پشتیبان را بازیابی کنید.',
                )}
                <Mirror text="systemctl status marmot && journalctl -u marmot -n 50" />
                <Mirror text="marmot restore -in BACKUP -force" />
              </div>
            ) : (
              <small>{t('Waiting for the panel to return…', 'در انتظار بازگشت پنل…')}</small>
            )}
          </>
        )}
        {err && <ErrorBox e={err} />}
      </div>
    </Box>
  );
}
export function TunnelSchedule({ row }) {
  const { t, write } = usePanel(),
    [opened, open] = useState(false),
    [draft, set] = useState(null),
    [ack, accept] = useState(false),
    [err, fail] = useState(null),
    [busy, wait] = useState(false);
  const path = '/tunnels/' + esc(row.id) + '/restart',
    q = useGet(path, opened, path, opened ? 10000 : false),
    job = q.data?.schedule || {};
  const d = draft || {
    mode: job.hours ? 'hours' : job.daily ? 'daily' : 'off',
    hours: job.hours || 1,
    daily: job.daily || '04:00',
    zone: job.zone || Intl.DateTimeFormat().resolvedOptions().timeZone,
  };
  const change = (k, v) => {
    set({ ...d, [k]: v });
    accept(false);
  };
  const date = (v) =>
    v && !v.startsWith('0001') ? <When at={v} options={{ dateStyle: 'short', timeStyle: 'short' }} /> : '—';
  const result =
    {
      started: t('Started', 'شروع شد'),
      skipped: t('Skipped', 'رد شد'),
      retrying: t('Retrying', 'تلاش دوباره'),
      stop_failed: t('Stop failed', 'توقف ناموفق'),
    }[job.result] || '—';
  async function save() {
    wait(true);
    fail(null);
    try {
      await get(path, 'PUT', {
        hours: d.mode === 'hours' ? Number(d.hours) : 0,
        daily: d.mode === 'daily' ? d.daily : '',
        zone: d.mode === 'daily' ? d.zone : '',
        confirm: true,
      });
      await q.refetch();
      accept(false);
      set(null);
    } catch (e) {
      fail(e);
    } finally {
      wait(false);
    }
  }
  return (
    <Disclosure
      className="inCard"
      summary={t('Restart schedule', 'زمان‌بندی راه‌اندازی دوباره')}
      onToggle={(e) => open(e.currentTarget.open)}
    >
      {opened && (
        <div className="pad stack">
          {q.error ? (
            <ErrorBox e={q.error} />
          ) : (
            q.data && (
              <>
                <small>
                  {t('Next', 'نوبت بعد')} {date(job.next)} · {t('Last result', 'نتیجهٔ آخر')} {result}{' '}
                  {date(job.last)}
                </small>
                {!q.data.otherHealthy && (
                  <div className="warn amber">
                    {t('No other healthy tunnel is currently visible.', 'تونل سالم دیگری در دسترس نیست.')}
                  </div>
                )}
                <Field
                  label={t('Schedule', 'زمان‌بندی')}
                  value={d.mode}
                  disabled={!write}
                  opts={[
                    ['off', t('Off', 'خاموش')],
                    ['hours', t('Every N hours', 'هر چند ساعت')],
                    ['daily', t('Daily', 'روزانه')],
                  ]}
                  on={(v) => change('mode', v)}
                />
                {d.mode === 'hours' && (
                  <Field
                    type="number"
                    min={1}
                    label={t('Hours', 'ساعت')}
                    value={d.hours}
                    disabled={!write}
                    on={(v) => change('hours', v)}
                  />
                )}
                {d.mode === 'daily' && (
                  <>
                    <Field
                      label={t('Local time', 'ساعت محلی')}
                      type="time"
                      value={d.daily}
                      disabled={!write}
                      on={(v) => change('daily', v)}
                    />
                    <Field
                      label={t('IANA time zone', 'منطقهٔ زمانی IANA')}
                      value={d.zone}
                      disabled={!write}
                      on={(v) => change('zone', v)}
                    />
                  </>
                )}
                {write && (
                  <>
                    <Toggle
                      label={t(
                        'I understand open connections will close',
                        'می‌دانم اتصال‌های باز قطع می‌شوند',
                      )}
                      value={ack}
                      on={accept}
                    />
                    <B
                      kind="primary"
                      onClick={save}
                      disabled={
                        !ack ||
                        busy ||
                        (d.mode === 'hours' && !(Number.isInteger(+d.hours) && +d.hours >= 1)) ||
                        (d.mode === 'daily' && (!d.zone || !d.daily))
                      }
                    >
                      {t('Save schedule', 'ذخیرهٔ زمان‌بندی')}
                    </B>
                  </>
                )}
                {err && <ErrorBox e={err} />}
              </>
            )
          )}
        </div>
      )}
    </Disclosure>
  );
}
