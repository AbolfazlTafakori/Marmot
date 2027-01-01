import { useState } from 'react';
import { useDraft } from '@/shared/drafts';
import { listenerOptions, looks, datagramTransport } from '@/shared/catalog';
import { Review } from './Review';
import { usePanel, useGet, Box, B, Dot, Field, ErrorBox, Empty, Load, demo } from './kit';
import { choices } from './labels';
const endpoint = '/config/sections/listeners';
const flags = [
  'ignore_ping',
  'loopback_only',
  'tls',
  'decoy_index',
  'tls_record',
  'text',
  'kcp_fec',
  'chameleon',
];
function Options({ carrier, values, set }) {
  const { t } = usePanel();
  return (
    <div className="fields">
      {(listenerOptions[carrier] || [])
        .filter((k) => k !== 'ech')
        .map((k) => {
          const opts =
            k === 'decoy'
              ? ['', 'none', 'nginx']
              : k === 'look'
                ? looks
                : flags.includes(k)
                  ? ['', 'true', 'false']
                  : undefined;
          return (
            <Field
              key={k}
              label={k}
              value={values[k] ?? ''}
              opts={opts && choices(opts, t(false, true))}
              type={k === 'mask' ? 'password' : 'text'}
              autoComplete="off"
              on={(v) =>
                set(k, v === '' ? null : flags.includes(k) ? v === 'true' : k === 'pad_max' ? Number(v) : v)
              }
            />
          );
        })}
    </div>
  );
}
export function ListenerForm({ row, action = 'create', carrier = 'tls', close, done }) {
  const { t } = usePanel(),
    query = useGet(endpoint);
  const [initial] = useState(query.data?.version),
    [name, pick] = useState(row?.transport || carrier),
    [values, edit] = useState({}),
    [port, P] = useState(row?.port || ''),
    [range, R] = useState(row?.portRange || ''),
    [echName, E] = useState(''),
    [generate, G] = useState(false);
  const guard = useDraft(),
    remove = action === 'delete';
  const opts = name === row?.transport ? row?.options || {} : {};
  const fields = listenerOptions[name] || [];
  const tlsOn =
    !fields.includes('tls') ||
    ((Object.hasOwn(values, 'tls') ? values.tls : opts.tls) ?? !['cover', 'tide'].includes(name));
  const body = {
    operation: action,
    identity: row?.identity,
    transport: name,
    ...(port ? { port: +port } : {}),
    ...(range ? { portRange: range } : {}),
    values,
    ...(generate && tlsOn ? { echName } : {}),
  };
  const unsupported = Object.keys(opts).filter((k) => !fields.includes(k));
  if (query.error) return <ErrorBox e={query.error} />;
  return (
    <Box
      title={
        remove
          ? t('Delete listener', 'حذف شنونده')
          : row
            ? t('Edit listener', 'ویرایش شنونده')
            : t('Create listener', 'ساخت شنونده')
      }
    >
      <div className="pad stack" onChangeCapture={guard.mark}>
        <small>{t('This server only · Applies immediately', 'فقط همین سرور · اعمال فوری')}</small>
        {remove ? (
          <bdi>{row.identity}</bdi>
        ) : (
          <>
            <div className="fields">
              <Field
                label={t('Listener transport', 'حامل شنونده')}
                opts={Object.keys(listenerOptions)}
                value={name}
                on={(v) => {
                  pick(v);
                  edit({});
                  G(false);
                  E('');
                  if (!datagramTransport(v)) R('');
                }}
              />
              <Field
                label={t('Listener port', 'پورت شنونده')}
                type="number"
                value={port}
                on={(v) => {
                  P(v);
                  if (v) R('');
                }}
              />
              {datagramTransport(name) && (
                <Field
                  label={t('Port range (up to 256)', 'بازهٔ پورت (تا ۲۵۶)')}
                  placeholder="2000-2099"
                  value={range}
                  on={(v) => {
                    R(v);
                    if (v) P('');
                  }}
                />
              )}
            </div>
            <Options
              carrier={name}
              values={{ ...opts, ...values }}
              set={(k, v) => edit({ ...values, [k]: v })}
            />
            {unsupported.map((k) => (
              <small key={k}>
                {t('Other option (preserved)', 'گزینهٔ دیگر (حفظ می‌شود)')} · <bdi>{k}</bdi>
              </small>
            ))}
            {fields.includes('ech') && tlsOn && (
              <>
                <B onClick={() => G(!generate)}>
                  {generate
                    ? t('Cancel generation', 'لغو ساخت کلید')
                    : t('Generate ECH key', 'ساخت کلید ECH')}
                </B>
                {generate && (
                  <Field
                    label={t('Public ECH name', 'نام عمومی ECH')}
                    value={echName}
                    on={E}
                    hint={
                      <small>
                        {t('Private material stays on the server.', 'بخش خصوصی روی سرور می‌ماند.')}
                      </small>
                    }
                  />
                )}
              </>
            )}
            {demo && (
              <small>
                {t(
                  'Simulation only. Certificate files and key generation require the real server.',
                  'در دمو گواهی و ساخت کلید به سرور واقعی نیاز دارند.',
                )}
              </small>
            )}
          </>
        )}
        {!!row && (
          <div className="warn amber">
            {t(
              'This closes the previous listener first. Existing paths may disconnect.',
              'ابتدا شنوندهٔ قبلی بسته می‌شود. مسیرهای فعلی ممکن است قطع شوند.',
            )}
          </div>
        )}
        <Review
          section="listeners"
          version={initial || query.data?.version}
          body={body}
          disabled={generate && tlsOn && !echName}
          onSaved={(result) => {
            guard.clear();
            done(result, name);
          }}
          secondary={<B onClick={() => guard.leave(close)}>{t('Cancel', 'انصراف')}</B>}
        />
      </div>
    </Box>
  );
}
export function Listeners() {
  const { t, write } = usePanel(),
    q = useGet(endpoint, true, endpoint, 12000);
  const [form, set] = useState(null);
  if (q.error) return <ErrorBox e={q.error} retry={q.refetch} />;
  if (!q.data) return <Load q={q} />;
  if (form)
    return (
      <ListenerForm
        {...form}
        close={() => set(null)}
        done={() => {
          set(null);
          void q.refetch();
        }}
      />
    );
  return (
    <Box
      title={t('Listeners on this server', 'شنونده‌های همین سرور')}
      tools={
        write && (
          <B kind="primary" onClick={() => set({})}>
            {t('Create listener', 'ساخت شنونده')}
          </B>
        )
      }
    >
      <div className="pad stack">
        <small>
          {t(
            'Changes take effect immediately. Dependencies are estimated from matching endpoints.',
            'اعمال فوری است. وابستگی‌ها بر اساس نقاط اتصال منطبق برآورد می‌شوند.',
          )}
        </small>
        <div className="records">
          {q.data.listeners.map((row) => (
            <div key={row.identity} className="record">
              <div className="bar wrap">
                <strong>
                  <bdi>{row.identity}</bdi>
                </strong>
                <Dot tone={row.listening ? 'green' : 'red'}>
                  {row.listening ? t('Listening', 'در حال گوش دادن') : t('Not listening', 'شنونده فعال نیست')}
                </Dot>
              </div>
              <p>
                {t('Related peers', 'همتاهای وابسته')} · <bdi>{row.peers?.join(', ') || '—'}</bdi>
              </p>
              {row.options?.ech && (
                <Field label={t('Public ECH', 'ECH عمومی')} value={row.options.ech} readOnly />
              )}
              {write && (
                <div className="recordfoot">
                  <B onClick={() => set({ row, action: 'update' })}>{t('Edit', 'ویرایش')}</B>
                  <B kind="danger" onClick={() => set({ row, action: 'delete' })}>
                    {t('Delete', 'حذف')}
                  </B>
                </div>
              )}
            </div>
          ))}
        </div>
        {!q.data.listeners.length && (
          <Empty title={t('No listeners on this server yet', 'هنوز شنونده‌ای روی این سرور نیست')} />
        )}
      </div>
    </Box>
  );
}
