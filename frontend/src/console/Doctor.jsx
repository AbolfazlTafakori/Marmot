import { SharedGrant } from './Shared';
import { CarrierTrials } from './CarrierTrials';
import { diagnosticStatus, diagnosticFields, hintFa } from './diagnostics';
import { useEffect, useRef, useState } from 'react';
import { Play, Gauge, Stethoscope, ShieldCheck } from 'lucide-react';
import {
  usePanel,
  Box,
  B,
  Mirror,
  Dot,
  Field,
  ErrorBox,
  Empty,
  Skeleton,
  useTask,
  get,
  command,
  csv,
  Disclosure,
} from './kit';

export function Doctor() {
  const { peers, t } = usePanel(),
    params = new URLSearchParams(location.search || location.hash.split('?')[1]),
    [peer, P] = useState(peers.find((p) => p.id === params.get('peer'))?.id || ''),
    [transport, T] = useState(''),
    [seconds, S] = useState(5),
    [streams, N] = useState(4),
    [report, set] = useState(null),
    [speed, meter] = useState(null),
    job = useTask(),
    ran = useRef(false),
    autorun = useRef(null);
  const req = ['/node/doctor', 'POST', { peer, transport }],
    test = ['/node/speedtest', 'POST', { peer, seconds, streams }];
  const run = () =>
    job.run(async () => {
      set(null);
      set(await get(...req));
    });
  // A ?run=1 link starts diagnostics once, on arrival.
  autorun.current = () => {
    if (!ran.current && (params.has('run') || location.hash.includes('?run=1'))) {
      ran.current = true;
      run();
    }
  };
  useEffect(() => {
    autorun.current();
  }, []);
  const results = [...(report?.results || [])].sort(
      (a, b) => Number(b.ok) - Number(a.ok) || (a.score || 0) - (b.score || 0),
    ),
    best = results.find((v) => v.ok);
  return (
    <div className="stack">
      <Box title={t('Path diagnostics', 'عیب‌یابی مسیر')} icon={Stethoscope}>
        <div className="pad stack">
          <div className="fields">
            <Field
              label={t('Peer', 'همتا')}
              opts={[['', t('All peers', 'همه')], ...peers.map((p) => p.id)]}
              value={peer}
              on={(v) => {
                P(v);
                set(null);
                meter(null);
              }}
            />
            <Field
              label={t('Carrier', 'حامل')}
              opts={[
                ['', t('All configured', 'همه')],
                ...new Set(peers.flatMap((p) => p.endpoints.map((e) => e.transport))),
              ]}
              value={transport}
              on={(v) => {
                T(v);
                set(null);
              }}
            />
            <B kind="primary" disabled={job.busy} onClick={run} icon={Play}>
              {t('Run doctor', 'اجرای عیب‌یابی')}
            </B>
          </div>
          <Mirror text={command(...req)} />
          <ErrorBox e={job.err} />
          {job.busy && <Skeleton />}
          {report && (
            <>
              {best && (
                <div className="warn green">
                  <ShieldCheck />
                  {t('Highest ranked', 'بهترین مسیر')} · {best.peer} · {best.transport} ·{' '}
                  {best.rtt_ms?.toFixed(1)} ms
                </div>
              )}
              {report.skipped_transports?.length > 0 && (
                <small className="amber">
                  {t('These transports were not tested', 'این حامل‌ها آزمایش نشدند')} ·{' '}
                  <bdi>{report.skipped_transports.join(', ')}</bdi>
                </small>
              )}
              {(results.length > 0 || report.skipped_transports?.length > 0) && (
                <B
                  onClick={() =>
                    csv(
                      (results.length ? results : [{}]).map((r) => ({
                        ...diagnosticFields(r),
                        skipped_transports: report.skipped_transports?.join(', '),
                      })),
                      'doctor',
                    )
                  }
                >
                  CSV
                </B>
              )}
              {results.length ? (
                <>
                  {results.map((r, i) => {
                    const v = diagnosticFields(r);
                    const weak = r.loss > 0 || r.jitter_ms > 30;
                    return (
                      <Disclosure
                        key={i}
                        summaryClass="line wrap"
                        summary={
                          <>
                            <Dot tone={!r.ok ? 'red' : weak ? 'amber' : 'green'}>
                              {diagnosticStatus(r, t)}
                            </Dot>
                            <b>
                              {r.peer} · {r.transport}
                            </b>
                            <bdi>{r.remote}</bdi>
                            <small dir="ltr">{r.rtt_ms?.toFixed(1) ?? '—'} ms</small>
                            <small>{t('Details', 'جزئیات')}</small>
                          </>
                        }
                      >
                        <div className="pad stack">
                          {r.hint && (
                            <span>
                              <bdi>{r.hint}</bdi> {t('', hintFa(r.hint))}
                            </span>
                          )}
                          {r.error && <bdi className="red">{r.error}</bdi>}
                          {[
                            [t('Dial', 'اتصال'), v.dial_ms, ' ms'],
                            [t('Handshake', 'دست‌دادن'), v.noise_ms, ' ms'],
                            [t('Latency', 'تأخیر'), v.rtt_ms, ' ms'],
                            [t('Jitter', 'جیتر'), v.jitter_ms, ' ms'],
                            [t('Loss', 'افت'), v.loss_pct, '%'],
                            [t('Score', 'امتیاز'), v.score],
                            [t('Local address', 'آدرس محلی'), v.local],
                            [t('Destination', 'مقصد'), v.remote],
                            ...(v.datagram
                              ? [[t('Largest UDP packet', 'بزرگ‌ترین بستهٔ UDP'), v.max_datagram_size, ' B']]
                              : []),
                          ].map(([label, value, unit = '']) => (
                            <div className="line wrap" key={label}>
                              <small>{label}</small>
                              <bdi>{value == null ? '—' : value + unit}</bdi>
                            </div>
                          ))}
                        </div>
                      </Disclosure>
                    );
                  })}
                </>
              ) : (
                <Empty title={t('No eligible paths', 'مسیر معتبری نیست')} on={run} />
              )}
              <small>
                {t(
                  'Compare ports on the same address before attributing a failure to the IP. Check clock synchronization if authentication fails across all carriers.',
                  'قبل از نسبت دادن خطا به IP، پورت‌ها و همگامی ساعت دو سرور را بررسی کنید.',
                )}
              </small>
            </>
          )}
        </div>
      </Box>
      <CarrierTrials peer={peer} />
      <SharedGrant peer={peer} />
      <Box title={t('Speed test', 'آزمایش سرعت')} icon={Gauge}>
        <div className="pad stack">
          <div className="fields">
            <Field
              label={t('Seconds per direction', 'ثانیه در هر جهت')}
              type="number"
              value={seconds}
              on={(v) => S(+v)}
            />
            <Field label={t('Streams', 'جریان‌ها')} type="number" value={streams} on={(v) => N(+v)} />
            <B
              icon={Play}
              disabled={!peer || job.busy || seconds < 1 || seconds > 15 || streams < 1 || streams > 16}
              onClick={() => job.run(async () => meter(await get(...test)))}
            >
              {t('Test speed', 'آزمایش سرعت')}
            </B>
          </div>
          <Mirror text={command(...test)} />
          {!peer && (
            <small>
              {t(
                'Choose one peer above. This test transfers data.',
                'یک همتا انتخاب کنید. آزمایش ترافیک مصرف می‌کند.',
              )}
            </small>
          )}
          {speed && (
            <div className="totals" dir="ltr">
              <strong className="cyan">↓ {(speed.downBps / 1e6).toFixed(2)} Mbps</strong>
              <strong className="purple">↑ {(speed.upBps / 1e6).toFixed(2)} Mbps</strong>
              <strong>
                {speed.idlePingMs} / {speed.loadPingMs} ms
              </strong>
            </div>
          )}
        </div>
      </Box>
    </div>
  );
}
