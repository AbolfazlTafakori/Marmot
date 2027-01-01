import { useState } from 'react';
import { usePanel, B, Mirror, Modal, Field, ErrorBox, useGet, useTask, get, command, esc } from './kit';
import { omit } from './format';
import { Quota } from './Quota';
import { peerBody } from './peerBody';

const Gi = 1024 ** 3;
export function Limits({ kind, row }) {
  const { close, t, rev, done, write } = usePanel(),
    [cap, c] = useState(row.quotaBytes / Gi || 0),
    [rate, r] = useState(row.rateBps / 125000 || 0),
    [reset, s] = useState(row.quotaReset || ''),
    job = useTask(),
    port = kind === 'port',
    tun = kind === 'tunnel',
    q = useGet('/steering', port, 'steering');
  const [initial] = useState(rev),
    patch = { quotaBytes: Math.round(cap * Gi), rateBps: Math.round(rate * 125000) },
    body = tun
      ? { ...patch, quotaReset: reset }
      : port
        ? {
            ...q.data,
            ports: q.data?.ports.map((p) => {
              const o = omit(p, 'bytesUsed', 'quotaExceeded');
              return p.port === row.port ? { ...o, ...patch } : o;
            }),
          }
        : { ...peerBody(row), ...patch };
  const req = [
    tun ? '/tunnels/' + esc(row.id) : port ? '/steering' : '/peers/' + esc(row.id),
    'PUT',
    body,
    tun ? initial : undefined,
  ];
  return (
    <Modal title={t('Limits', 'محدودیت') + ' · ' + (row.id || row.port)} close={close}>
      <Quota row={{ ...row, ...patch }} />
      <div className="fields">
        <Field label={t('Data cap (GiB)', 'سهمیه (GiB)')} value={cap} type="number" min="0" on={c} />
        <Field label={t('Rate (Mbps)', 'سرعت (Mbps)')} value={rate} type="number" min="0" on={r} />
        {tun && (
          <Field
            label={t('Reset', 'بازنشانی')}
            value={reset}
            opts={[['', t('Never', 'هرگز')], 'daily', 'weekly', 'monthly']}
            on={s}
          />
        )}
      </div>
      <p>
        {t(
          'Zero removes a limit. The node enforces the cap. Reset schedules apply to tunnels.',
          'صفر محدودیت را برمی‌دارد. زمان‌بندی بازنشانی برای تونل است.',
        )}
      </p>
      <Mirror text={command(...req)} />
      <ErrorBox e={job.err || q.error} />
      <div className="actions">
        <B onClick={close}>{t('Cancel', 'انصراف')}</B>
        <B
          kind="primary"
          disabled={
            !write || job.busy || cap < 0 || rate < 0 || (port && !q.data) || cap === '' || rate === ''
          }
          onClick={() =>
            job.run(async () => {
              await get(...req);
              done();
            })
          }
        >
          {t('Apply limits', 'اعمال محدودیت')}
        </B>
      </div>
    </Modal>
  );
}
