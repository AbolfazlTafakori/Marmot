import { usePanel, Meter, bytes } from './kit';

// Null while the node reported no counters: unknown is not zero.
export const used = (p) =>
  p.bytesUsed ?? (p.health ? (p.health.bytesSent || 0) + (p.health.bytesRecv || 0) : null);
export function Quota({ row: r }) {
  const { t } = usePanel(),
    val = used(r),
    pct = r.quotaBytes ? (val / r.quotaBytes) * 100 : 0;
  return (
    <div className="quota">
      <span dir="ltr">
        {bytes(val)} / {r.quotaBytes ? bytes(r.quotaBytes) : '∞'}{' '}
        <b className={pct >= 100 ? 'red' : pct >= 80 ? 'amber' : ''}>{pct ? Math.floor(pct) + '%' : ''}</b>
      </span>
      <Meter n={val ?? 0} max={r.quotaBytes || 0} />
      {(r.quotaExceeded || r.health?.quotaExceeded || pct >= 100) && (
        <small className="red">{t('Cap reached', 'پایان سهمیه')}</small>
      )}
      {r.rateBps > 0 && <small>{bytes(r.rateBps)}/s</small>}
    </div>
  );
}
