import { useState } from 'react';
import { KeyRound, UserRound, RefreshCw, Plus, Trash2, Play, Pause } from 'lucide-react';
import {
  usePanel,
  useGet,
  useTask,
  Box,
  Field,
  Mirror,
  B,
  Icon,
  Modal,
  Load,
  ErrorBox,
  Empty,
  Dot,
  command,
  esc,
  csv,
  demo,
  get,
  When,
} from './kit';
import { currentFirst } from './format';
import { getPanelBasePath } from '@/shared/api/client';
export function Sessions() {
  const { t, confirm } = usePanel(),
    q = useGet('/console/sessions');
  if (q.error?.status === 404)
    return (
      <small>
        {t(
          'Install the console extension to view and revoke other sessions.',
          'برای مدیریت نشست‌های دیگر افزونهٔ پنل لازم است.',
        )}
      </small>
    );
  return (
    <Box title={t('Active sessions', 'نشست‌های فعال')} icon={UserRound}>
      <Load q={q}>
        {(rows) =>
          currentFirst(rows).map((v) => (
            <div className={'line session' + (v.current ? ' current' : '')} key={v.id}>
              <div>
                <bdi>{v.source || '—'}</bdi>
                <small>
                  {t('Signed in', 'ورود')} · <When at={v.created} />
                </small>
                {v.expires > 0 && (
                  <small>
                    {t('Expires', 'انقضا')} · <When at={v.expires} />
                  </small>
                )}
              </div>
              {v.current ? (
                <Dot>{t('This session', 'نشست جاری')}</Dot>
              ) : (
                <B
                  icon={Trash2}
                  kind="danger"
                  onClick={() => {
                    const req = ['/console/sessions/' + esc(v.id), 'DELETE'];
                    confirm(t('Revoke session', 'لغو نشست') + ' · ' + v.source, command(...req), () =>
                      get(...req),
                    );
                  }}
                >
                  {t('Revoke', 'لغو')}
                </B>
              )}
            </div>
          ))
        }
      </Load>
    </Box>
  );
}
export function Grants() {
  const { t, go, refresh, confirm } = usePanel(),
    q = useGet('/console/grants'),
    job = useTask();
  const [name, N] = useState(''),
    [scope, S] = useState('status'),
    [ttl, T] = useState(30),
    [days, D] = useState(0),
    [issued, show] = useState(null),
    [rotation, R] = useState(null);
  const args = { name, scope, ttl, days },
    path = '/console/grants',
    origin = demo ? 'https://demo.invalid' : location.origin,
    base = origin + getPanelBasePath() + '/api/v1/console';
  const make = (item) =>
    job.run(async () => {
      const v = item
        ? await get(path + '/' + esc(item.id) + '/rotate', 'POST')
        : await get(path, 'POST', args);
      if (!v?.secret) throw Error('Missing credential');
      show({ ...v, scope: item?.scope || scope });
      R(null);
      N('');
      void refresh();
    });
  const change = (v, op) => {
    const a = [path + '/' + esc(v.id) + '/' + op, 'POST'];
    const title = {
      enable: t('Enable', 'فعال کردن'),
      disable: t('Disable', 'غیرفعال کردن'),
      revoke: t('Revoke', 'لغو توکن'),
    }[op];
    confirm(title + ' · ' + v.name, command(...a), () => get(...a));
  };
  if (q.error?.status === 404)
    return (
      <Box title={t('Session authentication', 'احراز هویت با نشست')}>
        <div className="pad stack">
          <p>
            {t(
              'This server has the original API. Install the optional console extension to issue scoped credentials.',
              'برای صدور توکن، افزونهٔ پنل را روی سرور نصب کنید.',
            )}
          </p>
          <Mirror text={'curl --cookie "$COOKIE_JAR" "$MARMOT_URL/api/v1/node/status"'} />
          <B onClick={() => go('admins')}>{t('Manage roles', 'مدیریت نقش‌ها')}</B>
        </div>
      </Box>
    );
  return (
    <div className="stack">
      <Load q={q}>
        {(list) => (
          <>
            <Box title={t('Issue access', 'صدور دسترسی')} icon={KeyRound}>
              <div className="pad stack">
                <div className="fields">
                  <Field
                    label={t('Name', 'نام')}
                    value={name}
                    on={N}
                    placeholder="monitor-01"
                    maxLength={80}
                  />
                  <Field
                    label={t('Scope', 'محدوده')}
                    opts={[
                      ['status', t('GET · Node status', 'GET · وضعیت سرور')],
                      ['traffic', t('GET · Traffic', 'GET · ترافیک')],
                      ['tunnels', t('GET · Tunnels', 'GET · تونل‌ها')],
                    ]}
                    value={scope}
                    on={S}
                  />
                  <Field
                    type="number"
                    label={t('Expires in days', 'انقضا به روز')}
                    value={ttl}
                    on={(v) => T(+v)}
                  />
                  <Field
                    type="number"
                    label={t('Days from first use · 0 = off', 'روز از اولین استفاده · ۰ غیرفعال')}
                    value={days}
                    on={(v) => D(+v)}
                  />
                </div>
                <p>
                  {t(
                    'Token reads require direct HTTPS to Marmot. If nginx terminates TLS and forwards plain HTTP, tokens will not work. The earlier expiry wins. Secrets are displayed once.',
                    'خواندن با توکن به HTTPS مستقیم تا مارموت نیاز دارد. اگر nginx اتصال TLS را پایان دهد و درخواست را با HTTP بفرستد، توکن کار نمی‌کند. نزدیک‌ترین انقضا اعمال می‌شود. کلید فقط یک‌بار نمایش داده می‌شود.',
                  )}
                </p>
                <Mirror text={command(path, 'POST', args)} />
                <ErrorBox e={job.err} />
                <B
                  kind="primary"
                  icon={Plus}
                  disabled={
                    job.busy ||
                    !name.trim() ||
                    ttl < 1 ||
                    ttl > 365 ||
                    days < 0 ||
                    days > 365 ||
                    (!demo && location.protocol !== 'https:')
                  }
                  onClick={() => make()}
                >
                  {t('Create', 'ساخت')}
                </B>
              </div>
            </Box>
            <Box
              title={t('API tokens', 'توکن‌ها')}
              tools={
                <B disabled={!list.length} onClick={() => csv(list, 'credentials')}>
                  CSV
                </B>
              }
            >
              {!list.length && (
                <Empty
                  title={t('No credentials issued', 'توکنی ساخته نشده')}
                  action={t('Name a credential', 'انتخاب نام')}
                  on={() => document.querySelector('main .field input')?.focus()}
                />
              )}
              {list.map((v) => {
                const exp = Math.min(v.expires, v.days && v.first ? v.first + 86400000 * v.days : Infinity),
                  expired = exp <= Date.now(),
                  supported = ['status', 'traffic', 'tunnels'].includes(v.scope);
                return (
                  <div className="line wrap" key={v.id}>
                    <div>
                      <strong>{v.name}</strong>
                      <small>
                        {supported
                          ? {
                              status: t('status', 'وضعیت سرور'),
                              traffic: t('traffic', 'ترافیک'),
                              tunnels: t('tunnels', 'تونل‌ها'),
                            }[v.scope]
                          : t('Unsupported scope', 'محدودهٔ پشتیبانی‌نشده')}
                      </small>
                    </div>
                    <Dot tone={supported && !expired && v.enabled ? 'green' : 'amber'}>
                      {!supported
                        ? t('Inactive', 'غیرفعال')
                        : expired
                          ? t('Expired', 'منقضی')
                          : v.enabled
                            ? t('Enabled', 'فعال')
                            : t('Disabled', 'غیرفعال')}
                    </Dot>
                    <small>
                      <When at={exp} />
                    </small>
                    <div className="tools">
                      {supported && (
                        <>
                          <Icon
                            i={v.enabled ? Pause : Play}
                            disabled={expired}
                            label={v.enabled ? t('Disable', 'غیرفعال کردن') : t('Enable', 'فعال کردن')}
                            onClick={() => change(v, v.enabled ? 'disable' : 'enable')}
                          />
                          <Icon
                            i={RefreshCw}
                            label={t('Rotate', 'تعویض کلید')}
                            disabled={expired}
                            onClick={() => R(v)}
                          />
                        </>
                      )}
                      <Icon i={Trash2} label={t('Revoke', 'لغو توکن')} onClick={() => change(v, 'revoke')} />
                    </div>
                  </div>
                );
              })}
            </Box>
          </>
        )}
      </Load>
      {rotation && (
        <Modal title={t('Invalidate the existing key?', 'کلید قبلی باطل شود؟')} close={() => R(null)}>
          <Mirror text={command(path + '/' + esc(rotation.id) + '/rotate', 'POST')} />
          <ErrorBox e={job.err} />
          <div className="actions">
            <B onClick={() => R(null)}>{t('Cancel', 'انصراف')}</B>
            <B kind="primary" disabled={job.busy} onClick={() => make(rotation)}>
              {t('Rotate', 'تعویض')}
            </B>
          </div>
        </Modal>
      )}
      {issued && (
        <Modal title={t('Copy now · shown once', 'همین حالا کپی کنید')} close={() => show(null)}>
          <Mirror text={issued.secret} />
          <Mirror
            text={'curl -H "Authorization: Bearer $MARMOT_TOKEN" "' + base + '/read/' + issued.scope + '"'}
          />
          <div className="actions">
            <B kind="primary" onClick={() => show(null)}>
              {t('Done', 'تمام')}
            </B>
          </div>
        </Modal>
      )}
    </div>
  );
}
