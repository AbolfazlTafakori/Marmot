import { Field, Toggle } from './kit';
import { choices } from './labels';

/** One step of the tunnel wizard; w is the wizard's state and actions. */
export function ReliabilityStep({ w }) {
  const { L, M, Stack, errors, fa, feedback, members, pair, patchRow, policy, stack, t } = w;
  return (
    <>
      {feedback(/lanes?|policy|fail|quota|routing/i)}
      {pair ? (
        <>
          <h2>{t('Pairing policy', 'سیاست اتصال')}</h2>
          <p>
            {t(
              'The pairing API creates listeners and a peer. Select a multi-carrier preset for redundancy. Lane targets and failover apply to independent tunnels after pairing.',
              'لینک، همتا و شنونده می‌سازد. برای افزونگی از چند حامل استفاده کنید. تنظیم مسیرها در تونل مستقل است.',
            )}
          </p>
          <Field
            label={t('Preset', 'الگو')}
            opts={choices(['custom', 'allweather', 'maxspeed', 'stealth', 'cdn'], fa)}
            value={stack}
            on={Stack}
          />
        </>
      ) : (
        <>
          <div className="fields">
            {[
              ['routing', 'Routing', 'مسیریابی', choices(['standby', 'balanced', 'low_latency'], fa)],
              ['profile', 'Profile', 'پروفایل', choices(['stable', 'low_latency', 'bulk'], fa)],
              ['targetActiveLanes', 'Active lanes', 'مسیرهای فعال'],
              ['warmStandbyLanes', 'Warm standby', 'آماده‌به‌کار'],
              ['minReadyLanes', 'Minimum ready', 'حداقل آماده'],
              ['maxTotalLanes', 'Maximum lanes', 'سقف مسیرها'],
              ['failoverAfterSeconds', 'Failover (s)', 'انتقال (ثانیه)'],
              ['failbackAfterSeconds', 'Auto-revert (s)', 'بازگشت (ثانیه)'],
              ['failoverLossPercent', 'Loss threshold (%)', 'آستانه افت (%)'],
            ].map(([k, en, per, opts]) => (
              <Field
                key={k}
                label={t(en, per)}
                type="number"
                value={policy[k]}
                opts={opts}
                on={(v) => L({ ...policy, [k]: opts ? v : +v })}
              />
            ))}
          </div>
          <Toggle
            label={t('Adaptive lanes', 'مسیرهای تطبیقی')}
            value={policy.adaptiveLanes}
            on={(v) => L({ ...policy, adaptiveLanes: v })}
          />
          {members.map((m, i) => (
            <Field
              key={i}
              label={m.peerId + ' · ' + t('Source IPs, comma separated', 'آدرس‌های مبدأ با ویرگول')}
              value={(m.sourceIPs || []).join(',')}
              on={(v) => patchRow(members, M, i, { sourceIPs: v ? v.split(',').map((a) => a.trim()) : [] })}
            />
          ))}
          <p>
            {t(
              'Global FEC is set in Config. KCP offers endpoint FEC. Check path MTU in Diagnostics.',
              'FEC سراسری در پیکربندی است. MTU را در عیب‌یابی بررسی کنید.',
            )}
          </p>
          {errors.map((v) => (
            <small className="red" key={v}>
              {v}
            </small>
          ))}
        </>
      )}
    </>
  );
}
