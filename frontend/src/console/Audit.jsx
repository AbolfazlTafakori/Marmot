import { useState } from 'react';
import { ScrollText } from 'lucide-react';
import { usePanel, Box, B, Mirror, Empty, Load, useFilter, useGet, command, esc, When } from './kit';
import { auditLabel } from './labels';

function equivalent(r) {
  const [kind, action] = r.action.split('.'),
    target = esc(String(r.target).split(' ')[0]),
    paths = {
      admin: 'admins',
      peer: 'peers',
      tunnel: 'tunnels',
      config: 'config',
      grant: 'console/grants',
      session: 'console/sessions',
      fleet: 'fleet',
    };
  if (/^(GET|POST|DELETE|PUT) \//.test(r.action)) {
    const [method, path] = r.action.split(' ');
    return command(path, method);
  }
  const known = {
    'config.update': ['/config', 'PUT'],
    'config.rollback': ['/config/rollback', 'POST'],
    'login.ok': ['/auth/login', 'POST'],
    'login.fail': ['/auth/login', 'POST'],
    'node.reload': ['/node/reload', 'POST'],
    'tunnel.wizard': ['/tunnels/wizard', 'POST'],
    'tunnel.join': ['/tunnels/join', 'POST'],
    'system.sysctl': ['/system/sysctl', 'POST'],
    'steering.update': ['/steering', 'PUT'],
    'alerts.update': ['/alerts', 'PUT'],
    'alerts.test': ['/alerts/test', 'POST'],
  };
  if (known[r.action]) return command(...known[r.action]);
  if (!paths[kind]) return null;
  const path = '/' + paths[kind];
  if (action === 'create') return command(path, 'POST');
  if (action === 'memberships') return command(path + '/' + target + '/memberships', 'PUT');
  if (kind === 'grant') return command(path + '/' + target + '/' + action, 'POST');
  if (kind === 'tunnel' && ['start', 'stop', 'clone'].includes(action))
    return command(path + '/' + esc(String(r.target).split('->')[0]) + '/' + action, 'POST');
  if (
    ['delete', 'revoke', 'update'].includes(action) &&
    ['peer', 'tunnel', 'session', 'fleet'].includes(kind)
  )
    return command(path + '/' + target, action === 'update' ? 'PUT' : 'DELETE');
  return null;
}
export function Audit() {
  const { t } = usePanel(),
    [cursor, set] = useState(''),
    q = useGet('/audit?limit=100' + (cursor ? '&cursor=' + esc(cursor) : '')),
    { rows, tools, reset, filtered } = useFilter(q.data?.items || [], 'audit', (r) =>
      [...Object.values(r), auditLabel(r.action, t(false, true))].join(' '),
    );
  return (
    <Box title={t('Administrative changes', 'تغییرات مدیران')} icon={ScrollText}>
      <div className="pad stack">
        {tools}
        <Load q={q}>
          {rows.length ? (
            rows.map((r, i) => (
              <div className="line wrap" key={i}>
                <small>
                  <When at={r.at} />
                </small>
                <b>{r.admin}</b>
                <div className="action">
                  {auditLabel(r.action, t(false, true)) && (
                    <span>{auditLabel(r.action, t(false, true))}</span>
                  )}
                  <bdi className="code">{r.action}</bdi>
                </div>
                <bdi>{r.target}</bdi>
                <small>{r.sourceIp}</small>
                {equivalent(r) && <Mirror text={equivalent(r)} mini />}
              </div>
            ))
          ) : (
            <Empty
              title={
                filtered ? t('No matches', 'بدون نتیجه') : t('No changes recorded', 'تغییری ثبت نشده است')
              }
              hint={
                filtered
                  ? undefined
                  : t(
                      'Sign-ins and changes made by administrators appear here.',
                      'ورودها و تغییرهای مدیران اینجا دیده می‌شوند.',
                    )
              }
              action={t('Clear filter', 'پاک کردن فیلتر')}
              on={filtered ? reset : undefined}
            />
          )}
        </Load>
        <div className="actions">
          {cursor && <B onClick={() => set('')}>{t('Latest', 'تازه‌ترین')}</B>}
          {q.data?.nextCursor && <B onClick={() => set(q.data.nextCursor)}>{t('Older', 'قدیمی‌تر')}</B>}
        </div>
      </div>
    </Box>
  );
}
