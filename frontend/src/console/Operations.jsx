import { Certificates } from './Certificates';
import { IncidentRules } from './IncidentRules';
import { ServiceRestart } from './Restarts';
import { Security } from './Security';
import { NodeSettings } from './NodeSettings';
import { displayLabel } from '@/shared/i18n/display';
import { Grants, Sessions } from './AccessControl';
import { ChevronRight, Settings, ShieldCheck, Network } from 'lucide-react';
import { usePanel, Box, B, Dot, Empty, Load, Toggle, useGet, get, command } from './kit';
import { optionLabel } from './labels';
import { SettingsPage } from '@/features/settings/SettingsPage';
import { EntryFailoverCard } from '@/features/settings/EntryFailoverCard';
import { AlertsCard } from '@/features/settings/AlertsCard';
import { AdminsPage } from '@/features/admins/AdminsPage';
import { ManagedUnits } from '@/features/system/ManagedUnits';
import { PortsPage } from '@/features/ports/PortsPage';
import { AdminTools } from './AdminTools';
import { Audit } from './Audit';
import { Config } from './Config';
import { Sentinel } from './Sentinel';

function Rules() {
  const { t, alerts, setAlerts } = usePanel();
  return (
    <Box title={t('In-panel notifications', 'اعلان‌های پنل')}>
      <div className="pad stack">
        <p>
          {t(
            'Show a notification for matching Sentinel events while this console is open.',
            'نمایش اعلان برای رخدادهای مرتبط هنگام باز بودن پنل.',
          )}
        </p>
        {[
          ['node', 'Node state', 'وضعیت سرور'],
          ['cap', 'Cap reached', 'پایان سهمیه'],
          ['failover', 'Failover', 'انتقال مسیر'],
        ].map(([k, en, fa]) => (
          <Toggle
            key={k}
            label={t(en, fa)}
            value={alerts.includes(k)}
            on={(v) => setAlerts(v ? [...alerts, k] : alerts.filter((a) => a !== k))}
          />
        ))}
      </div>
    </Box>
  );
}
function Elsewhere() {
  const { t, write, owner, go } = usePanel();
  const links = [
    ['account', t('Language and theme', 'زبان و پوسته'), t('In your account.', 'در حساب کاربری شما.')],
    owner && [
      'system',
      t('Managed units', 'سرویس‌ها'),
      t('Linux services Marmot may start and stop.', 'سرویس‌های لینوکسی که مارموت روشن و خاموش می‌کند.'),
    ],
    write && [
      'audit',
      t('Audit log', 'ممیزی'),
      t('Who changed what, and when.', 'چه کسی، چه چیزی را، کی تغییر داده است.'),
    ],
  ].filter(Boolean);
  return (
    <Box title={t('On other pages', 'در صفحه‌های دیگر')} icon={Settings}>
      {links.map(([page, label, text]) => (
        <div key={page} className="line">
          <small>{text}</small>
          <B kind="link" onClick={() => go(page)}>
            {label}
            <ChevronRight />
          </B>
        </div>
      ))}
    </Box>
  );
}
function Preferences() {
  const { t, write, owner, confirm } = usePanel(),
    q = useGet('/system/sysctl');
  return (
    <div className="stack">
      <div className="columns">
        <Rules />
        <Elsewhere />
      </div>
      <NodeSettings />
      {owner && <ServiceRestart />}
      {owner && <Certificates />}
      <Security />
      <Box
        title={t('Kernel tuning', 'تنظیمات کرنل')}
        tools={
          <B
            disabled={!write || !q.data}
            onClick={() =>
              confirm(
                t('Apply system tuning', 'اعمال تنظیمات'),
                command('/system/sysctl', 'POST'),
                async () => {
                  await get('/system/sysctl', 'POST');
                },
              )
            }
          >
            {t('Apply recommendations', 'اعمال پیشنهادها')}
          </B>
        }
      >
        <Load q={q}>
          {(r) =>
            r.items?.length ? (
              r.items.map((k) => (
                <div key={k.key} className="line wrap">
                  <code>{k.key}</code>
                  <span>
                    {k.before} → {k.after}
                  </span>
                  <small>{k.error || k.status}</small>
                </div>
              ))
            ) : (
              <Empty
                title={t('No tuning to report', 'تنظیمی برای نمایش نیست')}
                hint={t(
                  'Recommended kernel values appear here on a Linux server.',
                  'مقادیر پیشنهادی کرنل روی سرور لینوکسی اینجا دیده می‌شوند.',
                )}
              />
            )
          }
        </Load>
      </Box>
    </div>
  );
}
export function Operations() {
  const { page, t, owner, fa, write, go, tunnels, open, me } = usePanel();
  switch (page) {
    case 'config':
      return <Config />;
    case 'tokens':
      return <Grants />;
    case 'settings':
      return <Preferences />;
    case 'system':
      return (
        <div className="legacy stack">
          <ManagedUnits fa={fa} />
        </div>
      );
    case 'ports':
      return (
        <div className="legacy">
          <PortsPage />
        </div>
      );
    case 'admins':
      return (
        <div className="legacy">
          <AdminsPage />
        </div>
      );
    case 'account':
      return (
        <div className="stack">
          <Box title={t('Current session', 'نشست جاری')} icon={ShieldCheck}>
            <div className="line">
              <strong>{me.username}</strong>
              <Dot>{displayLabel(me.role, fa)}</Dot>
              <small>{location.hostname || 'Offline'}</small>
            </div>
          </Box>
          <Sessions />
          <div className="legacy">
            <SettingsPage />
          </div>
        </div>
      );
    case 'alerts':
      return (
        <div className="stack">
          <Box>
            <div className="line">
              <small>{t('Notifications inside this panel', 'اعلان‌های داخل همین پنل')}</small>
              <B kind="link" onClick={() => go('settings')}>
                {t('Set in Settings', 'تنظیم در بخش تنظیمات')}
                <ChevronRight />
              </B>
            </div>
          </Box>
          <IncidentRules />
          <fieldset className="legacy" disabled={!owner}>
            <AlertsCard />
          </fieldset>
        </div>
      );
    case 'failover':
      return (
        <div className="stack">
          <fieldset className="legacy" disabled={!owner}>
            <EntryFailoverCard />
          </fieldset>
          <Box title={t('Exit recovery', 'بازیابی خروجی')} icon={Network}>
            {tunnels.length ? (
              tunnels.map((r) => (
                <div className="line wrap" key={r.id}>
                  <strong>{r.id}</strong>
                  <span>{optionLabel(r.routing, fa)}</span>
                  <small>
                    {r.failoverAfterSeconds}s / {r.failbackAfterSeconds}s
                  </small>
                  <B disabled={!write} onClick={() => open('edit', r.id, { step: 3 })}>
                    {t('Edit policy', 'ویرایش سیاست')}
                  </B>
                </div>
              ))
            ) : (
              <Empty
                title={t('No tunnels yet', 'هنوز تونلی نیست')}
                on={() => go('tunnels')}
                action={t('Tunnels', 'تونل‌ها')}
              />
            )}
          </Box>
        </div>
      );
    default:
      return <AdminTools />;
  }
}
