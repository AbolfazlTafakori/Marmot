import { useState } from 'react';
import { useDraft } from '@/shared/drafts';
import {
  B,
  Box,
  Field,
  Load,
  Toggle,
  usePanel,
  useGet,
  useTask,
  ErrorBox,
  demo,
  get,
  When,
  Disclosure,
} from './kit';
import { Review } from './Review';
const path = '/config/sections/security';
export function accessURL(path) {
  const u = new URL(location.origin);
  u.pathname = path;
  return u.href;
}
export function movePanel(r) {
  if (r?.accessPath) window.location.assign(accessURL(r.accessPath));
}
function OwnerForm({ data, refetch }) {
  const { t, go } = usePanel(),
    job = useTask();
  const [draft, set] = useState({}),
    [initial, keep] = useState(null);
  const dirty = Object.keys(draft).length > 0,
    guard = useDraft(dirty);
  const { version, values } = initial || data;
  const merged = { ...values, ...draft };
  const change = (k, v) => {
    keep(initial || data);
    set({ ...draft, [k]: v });
  };
  const temporary = 'base_path' in draft || 'allow_ips' in draft;
  const address = accessURL((merged.base_path || '').replace(/\/$/, '') + '/settings');
  if (data.pendingUntil)
    return (
      <div className="pad stack">
        <div className="warn amber">
          {t('Confirm access here before', 'دسترسی را از همین نشانی تا این زمان تأیید کنید')}{' '}
          <When at={data.pendingUntil} options={{ timeStyle: 'medium' }} /> ·{' '}
          {t(
            'Otherwise the server restores the previous path and IP list.',
            'در غیر این صورت سرور مسیر و فهرست قبلی را بازمی‌گرداند.',
          )}
        </div>
        <B
          kind="primary"
          disabled={job.busy}
          onClick={() =>
            job.run(async () => {
              await get(path, 'PUT', { operation: 'confirm' }, data.version);
              await refetch();
            })
          }
        >
          {t('Confirm access', 'تأیید دسترسی')}
        </B>
        <ErrorBox e={job.err} />
      </div>
    );
  return (
    <Disclosure className="record" summary={t('Panel access', 'دسترسی به پنل')}>
      <div className="pad stack">
        <p>
          {t(
            'Path, permitted IP addresses, TOTP and web root apply immediately.',
            'مسیر، IPهای مجاز، ورود دومرحله‌ای و ریشهٔ وب فوری اعمال می‌شوند.',
          )}
        </p>
        <strong>
          {t('Your connection', 'اتصال شما')} · <bdi>{data.remoteIP}</bdi>
        </strong>
        {data.loopback && (
          <div className="warn amber">
            {t(
              'Behind a local nginx proxy all requests may appear as 127.0.0.1. IP rules cannot distinguish clients. Forwarding headers are ignored.',
              'پشت nginx محلی، همه ممکن است با 127.0.0.1 دیده شوند. محدودیت IP کاربران را جدا نمی‌کند. هدرهای ارسالی نادیده گرفته می‌شوند.',
            )}
          </div>
        )}
        <div className="fields">
          <Field
            label={t('Allowed IPs or CIDRs, comma separated', 'IP یا CIDR مجاز، با ویرگول')}
            value={Array.isArray(merged.allow_ips) ? merged.allow_ips.join(', ') : merged.allow_ips}
            on={(v) => change('allow_ips', v)}
          />
          <Field
            label={t('Panel base path', 'مسیر پایهٔ پنل')}
            value={merged.base_path}
            on={(v) => change('base_path', v)}
          />
        </div>
        {temporary && (
          <div className="warn amber">
            {t(
              'Confirm on the new page within 60 seconds. Keep the old URL for recovery.',
              'تا ۶۰ ثانیه در صفحهٔ تازه تأیید کنید. نشانی قبلی را برای بازیابی نگه دارید.',
            )}{' '}
            <bdi>{address}</bdi>
          </div>
        )}
        <Toggle
          label={t('Require TOTP', 'الزام ورود دومرحله‌ای')}
          value={merged.require_totp}
          disabled={!data.enrolled}
          on={(v) => change('require_totp', v)}
        />
        {!data.enrolled && (
          <B onClick={() => go('account')}>
            {t('Enable TOTP in your account first', 'ابتدا ورود دومرحله‌ای حساب خود را فعال کنید')}
          </B>
        )}
        {!!data.missing?.length && (
          <p>
            {t('Other accounts without TOTP', 'سایر حساب‌های بدون ورود دومرحله‌ای')} ·{' '}
            <bdi>{data.missing.join(', ')}</bdi>
          </p>
        )}
        <div className="warn red">
          {t(
            'Listen address, TLS files and data directory apply after restart. An invalid pair or a busy port can prevent the service and all tunnels from starting. Keep a backup before saving.',
            'آدرس شنیدن، فایل‌های TLS و پوشهٔ داده پس از راه‌اندازی مجدد اعمال می‌شوند. گواهی خراب یا پورت اشغال ممکن است مانع شروع سرویس و همهٔ تونل‌ها شود. پیش از ذخیره پشتیبان بگیرید.',
          )}
        </div>
        <div className="fields">
          {[
            ['listen', 'Panel listen address', 'آدرس شنیدن پنل'],
            ['tls_cert', 'Certificate file', 'مسیر گواهی'],
            ['tls_key', 'Key file', 'مسیر کلید'],
          ].map(([k, en, fa]) => (
            <Field key={k} label={t(en, fa)} value={merged[k]} on={(v) => change(k, v)} />
          ))}
        </div>
        <small>
          {t(
            'Recover from an encrypted backup on this host after stopping the service. Replace the filename.',
            'برای بازیابی روی همین سرور پس از توقف سرویس، نام فایل پشتیبان رمزگذاری‌شده را جایگزین کنید.',
          )}
        </small>
        <code dir="ltr">marmot restore -in BACKUP -force</code>
        {dirty && (
          <Review
            section="security"
            version={version}
            body={{
              values: {
                ...draft,
                ...('allow_ips' in draft
                  ? { allow_ips: draft.allow_ips.split(/[,،\s]+/).filter(Boolean) }
                  : {}),
              },
            }}
            onSaved={(r) => {
              guard.clear();
              set({});
              keep(null);
              if (r.accessPath) movePanel(r);
              else void refetch();
            }}
          />
        )}
      </div>
    </Disclosure>
  );
}
export function Security() {
  const { t, owner } = usePanel(),
    q = useGet(path, owner && !demo);
  if (!owner) return null;
  return (
    <Box title={t('Panel security on this server', 'امنیت پنل همین سرور')}>
      <div className="pad stack">
        {demo ? (
          <small>
            {t('Access changes require the real server.', 'تغییر دسترسی به سرور واقعی نیاز دارد.')}
          </small>
        ) : (
          <Load q={q}>{(data) => <OwnerForm data={data} refetch={q.refetch} />}</Load>
        )}
      </div>
    </Box>
  );
}
