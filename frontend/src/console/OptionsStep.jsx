import { Disclosure, Field, Toggle } from './kit';
import { advancedOptions, fields } from '@/shared/catalog';
import { choices, optionLabel } from './labels';

/** One step of the tunnel wizard; w is the wizard's state and actions. */
export function OptionsStep({ w }) {
  const {
    G,
    I,
    U,
    badOption,
    carrier,
    direction,
    ep,
    fa,
    family,
    feedback,
    hop,
    opt,
    pair,
    period,
    port,
    proxy,
    setDirection,
    setFamily,
    stack,
    t,
  } = w;
  return (
    <>
      <h2 dir="ltr">
        {pair && stack !== 'custom' ? optionLabel(stack, fa) : carrier.toUpperCase()} ·{' '}
        {t('Options', 'گزینه‌ها')}
      </h2>
      {pair ? (
        <>
          <Toggle label="PROXY protocol v2" value={proxy} on={Proxy} />
          {stack === 'custom' && carrier === 'udp' && opt('look')}
          {stack === 'custom' && carrier === 'kcp' && opt('kcp_fec')}
          <p>
            {t(
              'Pairing signs the listener settings. After pairing, edit peer endpoints for transport-specific options.',
              'تنظیمات شنونده امضا می‌شود. گزینه‌های هر حامل بعد از اتصال در ویرایش همتا در دسترس است.',
            )}
          </p>
        </>
      ) : (
        <>
          <div className="fields">
            <Field
              label={t('Carrier port', 'پورت حامل')}
              type="number"
              value={port || ep?.ports?.[0] || 443}
              on={U}
            />
            {(fields[carrier] || []).filter((k) => !advancedOptions.includes(k)).map(opt)}
            {feedback(/endpoint|options?|transport|carrier|port/i)}
          </div>
          <div className="fields">
            <Field
              label={t('Port hopping range', 'بازهٔ پورت')}
              value={hop}
              placeholder="40000-40100"
              on={G}
            />
            {hop && <Field label={t('Hop interval', 'فاصلهٔ پرش')} value={period} on={I} />}
          </div>
          <Disclosure className="record" summary={t('More options', 'گزینه‌های بیشتر')}>
            <div className="fields">
              <Field
                label={t('Address family', 'خانوادهٔ آدرس')}
                value={family || ep?.family || 'any'}
                opts={choices(['any', 'ipv4', 'ipv6'], fa)}
                on={setFamily}
              />
              <Field
                label={t('Direction', 'جهت')}
                value={direction || ep?.direction || 'outbound'}
                opts={choices(['outbound', 'inbound', 'both'], fa)}
                on={setDirection}
              />
              {(fields[carrier] || []).filter((k) => advancedOptions.includes(k)).map(opt)}
            </div>
          </Disclosure>
          {badOption && (
            <p className="amber">
              {t(
                'Check the port range and mask. Text and TLS records are mutually exclusive.',
                'بازه و ماسک را بررسی کنید. متن و TLS هم‌زمان مجاز نیستند.',
              )}
            </p>
          )}
        </>
      )}
    </>
  );
}
