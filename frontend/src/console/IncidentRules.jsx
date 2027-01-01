import { useState } from 'react';
import { Box, B, Field, Toggle, usePanel, useGet, get, ErrorBox, demo } from './kit';
import { isolate } from './format';
export function IncidentRules() {
  const { owner, write, t, notify } = usePanel(),
    path = '/alerts/rules',
    q = useGet(path, write, path, 20000);
  const [draft, set] = useState(null),
    [busy, wait] = useState(false),
    [error, fail] = useState(null);
  if (!write || q.error?.status === 404) return null;
  const data = q.data,
    rules = draft || data?.rules || {};
  const edit = (k, v) => set({ ...rules, [k]: v });
  const flags = [
    ['quota', t('Quota at 80% and 100%', 'سهمیه در ۸۰ و ۱۰۰ درصد')],
    [
      'certificates',
      t(
        'Panel and listener certificates at 14 days, 3 days and expiry',
        'گواهی پنل و شنونده‌ها در ۱۴ روز، ۳ روز و زمان انقضا',
      ),
    ],
    ['failover', t('Switch to backup and return', 'انتقال به پشتیبان و بازگشت')],
    ['restart', t('Tunnel restart failure and recovery', 'شکست و بازیابی راه‌اندازی تونل')],
  ];
  const metrics = [
    ['cpu', t('CPU', 'پردازنده')],
    ['ram', t('Memory', 'حافظه')],
    ['disk', t('Disk', 'دیسک')],
    ['loss', t('Packet loss', 'افت بسته')],
  ];
  async function save() {
    wait(true);
    fail(null);
    try {
      await get(path, 'PUT', rules);
      await q.refetch();
      set(null);
      notify(t('Rules saved', 'قواعد ذخیره شد'));
    } catch (e) {
      fail(e);
    } finally {
      wait(false);
    }
  }
  return (
    <Box title={t('Server alerts', 'هشدارهای سرور')}>
      <div className="pad stack">
        <small>
          {demo
            ? t('Offline simulation', 'شبیه‌سازی آفلاین')
            : t(
                'Uses the saved destinations. Each issue and recovery is reported once.',
                'از مقصدهای ذخیره‌شده استفاده می‌شود. هر مشکل و رفع آن یک بار اعلام می‌شود.',
              )}
        </small>
        {data && (
          <>
            {flags.map(([k, label]) => (
              <Toggle key={k} label={label} value={!!rules[k]} disabled={!owner} on={(v) => edit(k, v)} />
            ))}
            {metrics.map(([k, label]) => {
              const row = rules[k] || {},
                pct = data.values?.[k];
              return (
                <div key={k} className="stack">
                  <Toggle
                    label={
                      label + ' · ' + (pct == null ? t('Unknown', 'نامشخص') : isolate(pct.toFixed(1) + '%'))
                    }
                    value={!!row.enabled}
                    disabled={!owner}
                    on={(enabled) =>
                      edit(k, {
                        enabled,
                        percent: row.percent || (k === 'loss' ? 5 : 85),
                        seconds: row.seconds || 60,
                      })
                    }
                  />
                  {row.enabled && (
                    <div className="fields">
                      <Field
                        type="number"
                        label={t('Threshold (%)', 'آستانه (درصد)')}
                        value={row.percent}
                        min={1}
                        max={100}
                        disabled={!owner}
                        on={(v) => edit(k, { ...row, percent: Number(v) })}
                      />
                      <Field
                        type="number"
                        label={t('Duration (seconds)', 'مدت (ثانیه)')}
                        min={1}
                        max={86400}
                        value={row.seconds}
                        disabled={!owner}
                        on={(v) => edit(k, { ...row, seconds: Number(v) })}
                      />
                    </div>
                  )}
                </div>
              );
            })}
            {owner && (
              <B kind="primary" disabled={busy || !draft} onClick={save}>
                {t('Save server alerts', 'ذخیرهٔ هشدارهای سرور')}
              </B>
            )}
          </>
        )}
        {(error || q.error) && <ErrorBox e={error || q.error} />}
      </div>
    </Box>
  );
}
