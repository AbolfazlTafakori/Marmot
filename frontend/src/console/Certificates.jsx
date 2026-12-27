import { useState } from 'react';
import { Box, B, Field, Toggle, usePanel, useGet, get, demo, ErrorBox } from './kit';
import { panelDate } from '@/shared/i18n/display';
export function Certificates() {
  const { t } = usePanel(),
    path = '/node/certificates',
    q = useGet(path);
  const [domain, set] = useState(''),
    [zone, setZone] = useState(''),
    [method, pick] = useState('http-01'),
    [consent, agree] = useState(false),
    [busy, wait] = useState(false),
    [error, fail] = useState(null);
  const plans = q.data?.plans || {},
    name = domain.trim().toLowerCase(),
    selected = plans[name];
  const input = { domain: name, method, consent, zone: method === 'http-01' ? '' : zone };
  const staged = selected?.staged === method + '.' + input.zone;
  const date = (v) =>
    v && !v.startsWith('0001')
      ? panelDate(v, t(false, true), { dateStyle: 'medium', timeStyle: 'short' })
      : '—';
  const reason = (k) =>
    ({
      port80: t('Port 80 is busy or reserved by a tunnel.', 'پورت ۸۰ اشغال یا در اختیار تونل است.'),
      token: t(
        'Renewal paused. Restore the private token file, then stage and issue again.',
        'تمدید متوقف شد. فایل خصوصی توکن را برگردانید و آزمایش و صدور را دوباره اجرا کنید.',
      ),
      rate_limited: t(
        'The issuer has limited requests. Wait for the next permitted attempt.',
        'صادرکننده تعداد درخواست‌ها را محدود کرده است. تا نوبت مجاز بعدی صبر کنید.',
      ),
      challenge: t(
        'Challenge failed. Check public DNS, firewall and permissions.',
        'اعتبارسنجی ناموفق بود. DNS، فایروال و مجوزها را بررسی کنید.',
      ),
      invalid_certificate: t('Certificate verification failed.', 'اعتبار گواهی تأیید نشد.'),
      storage: t('Cannot save the certificate.', 'ذخیرهٔ گواهی ممکن نیست.'),
      issuer: t('The issuer is unreachable.', 'ارتباط با صادرکننده برقرار نشد.'),
      consent: t('Check the domain, zone and terms.', 'دامنه، ناحیه و پذیرش شرایط را بررسی کنید.'),
      busy: t('An order is in progress.', 'یک سفارش در حال اجراست.'),
    })[k] ||
    t(
      'Could not complete the order. The existing certificate is retained.',
      'صدور تکمیل نشد. گواهی قبلی حفظ شده است.',
    );
  async function send(action, request = input) {
    wait(true);
    fail(null);
    try {
      await get(path, 'POST', { ...request, action });
      await q.refetch();
      agree(false);
    } catch (e) {
      fail(e);
    } finally {
      wait(false);
    }
  }
  return (
    <Box title={t('Automatic certificates', 'گواهی خودکار')}>
      <div className="pad stack">
        {demo && <small>{t('Offline simulation', 'شبیه‌سازی آفلاین')}</small>}
        <div className="fields">
          <Field label={t('Domain', 'دامنه')} value={domain} on={set} placeholder="panel.example.com" />
          <Field label={t('Challenge', 'روش تأیید')} opts={['http-01', 'dns-01']} value={method} on={pick} />
        </div>
        {method === 'dns-01' ? (
          <>
            <Field label={t('Cloudflare zone ID', 'شناسهٔ ناحیهٔ Cloudflare')} value={zone} on={setZone} />
            <small>
              {t(
                'Place the DNS token in data_dir/acme/cloudflare.token, mode 0600.',
                'توکن DNS را در data_dir/acme/cloudflare.token با مجوز ۰۶۰۰ قرار دهید.',
              )}
            </small>
          </>
        ) : (
          <small>
            {t(
              'HTTP validation needs a public route to port 80.',
              'تأیید HTTP به دسترسی عمومی به پورت ۸۰ نیاز دارد.',
            )}
          </small>
        )}
        <a href="https://letsencrypt.org/repository/" target="_blank" rel="noreferrer">
          {t('Issuer terms', 'شرایط صادرکننده')}
        </a>
        <Toggle
          label={t(
            'I accept the issuer terms and request validation of this domain',
            'شرایط صادرکننده را می‌پذیرم و تأیید این دامنه را درخواست می‌کنم',
          )}
          value={consent}
          on={agree}
        />
        <div className="bar wrap">
          <B disabled={!name || !consent || busy} onClick={() => send('stage')}>
            {t('Test in staging', 'آزمایش در محیط آزمایشی')}
          </B>
          {staged && (
            <B disabled={!consent || busy} kind="primary" onClick={() => send('issue')}>
              {t('Issue and renew automatically', 'صدور و تمدید خودکار')}
            </B>
          )}
        </div>
        {busy && <small>{t('Validating domain…', 'در حال بررسی دامنه…')}</small>}
        {q.error && <ErrorBox e={q.error} />}
        {error && <div className="warn amber">{reason(error.code)}</div>}
        {Object.values(plans).map((p) => (
          <div key={p.domain} className="record stack">
            <strong>{p.domain}</strong>
            <small>
              {p.enabled
                ? t('Renewal enabled', 'تمدید روشن است')
                : p.staged
                  ? t(
                      'Staging passed. Confirm terms again for production.',
                      'آزمایش موفق بود. برای صدور واقعی دوباره شرایط را تأیید کنید.',
                    )
                  : t('Off', 'خاموش')}
            </small>
            {p.file && (
              <>
                <bdi>{p.file}</bdi>
                <p>
                  {t(
                    'Use this private path for both certificate and key in panel security or listener settings. First enabling HTTPS requires restart.',
                    'این مسیر خصوصی را برای هر دو فیلد گواهی و کلید در امنیت پنل یا تنظیمات شنونده وارد کنید. فعال‌سازی اولیهٔ HTTPS نیاز به راه‌اندازی دوباره دارد.',
                  )}
                </p>
                <small>
                  {t('Expires', 'انقضا')} {date(p.expires)} · {t('Next renewal', 'تمدید بعدی')} {date(p.next)}
                </small>
              </>
            )}
            {p.error && <p>{reason(p.error)}</p>}
            {p.enabled && (
              <B disabled={busy} onClick={() => send('disable', { domain: p.domain })}>
                {t('Stop renewal', 'توقف تمدید')}
              </B>
            )}
          </div>
        ))}
      </div>
    </Box>
  );
}
