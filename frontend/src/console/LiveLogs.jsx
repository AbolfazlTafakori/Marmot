import { useEffect, useRef, useState } from 'react';
import { getPanelBasePath } from '@/shared/api/client';
import { Box, B, Field, Dot, Empty, ErrorBox, csv, demo, get, usePanel, useGet, When } from './kit';
import { count } from './format';
import { clean } from './events';
const scrub = (r) => ({
  ...r,
  message: clean(r.message),
  attrs: Object.fromEntries(
    Object.entries(r.attrs || {})
      .filter(([k]) => !/key|mask|password|token|secret/i.test(k))
      .map(([k, v]) => [k, clean(v)]),
  ),
});
export function LiveLogs() {
  const { t, go } = usePanel(),
    [feed, setFeed] = useState([]),
    [paused, pause] = useState(null),
    [lost, lose] = useState(0),
    [online, connect] = useState(false),
    [error, fail] = useState(null);
  const [filter, change] = useState({ level: '', tunnel: '', peer: '', text: '' }),
    last = useRef(null),
    follow = useRef(false),
    settings = useGet('/config/sections/telemetry');
  useEffect(() => {
    let stopped = false,
      ws,
      timer,
      epoch = '',
      after = 0,
      delay = 600;
    function consume(batch) {
      if (stopped || !Array.isArray(batch.records)) return;
      const reset = epoch !== batch.epoch;
      if (!reset && batch.through <= after) return;
      const incoming = batch.records.filter((row) => reset || row.seq > after).map(scrub);
      epoch = batch.epoch;
      after = batch.through;
      lose((old) => (reset ? 0 : old) + batch.lost);
      setFeed((old) => [...(reset ? [] : old), ...incoming].slice(-2000));
      fail(null);
    }
    function open() {
      if (stopped) return;
      const base =
        (location.protocol === 'https:' ? 'wss:' : 'ws:') + '//' + location.host + getPanelBasePath();
      ws = new WebSocket(base + '/api/v1/logs/live?' + new URLSearchParams({ epoch, after: String(after) }));
      ws.onopen = () => {
        connect(true);
        delay = 600;
      };
      ws.onmessage = (e) => {
        try {
          consume(JSON.parse(e.data));
        } catch {
          ws.close();
        }
      };
      ws.onclose = () => {
        if (!stopped) {
          connect(false);
          timer = setTimeout(open, delay);
          delay = Math.min(15000, delay * 2);
        }
      };
    }
    if (demo) {
      const sample = () => {
        const seq = after + 1;
        consume({
          epoch: 'demo',
          lost: 0,
          through: seq,
          records: [
            {
              seq,
              at: new Date().toISOString(),
              level: ['DEBUG', 'INFO', 'WARN', 'ERROR'][(seq - 1) % 4],
              message: ['Probe sent', 'Session ready', 'Probe delayed', 'Connection lost'][(seq - 1) % 4],
              attrs: { peer: 'exit-1', tunnel: 'web' },
            },
          ],
        });
      };
      for (let i = 0; i < 4; i++) sample();
      connect(true);
      timer = setInterval(sample, 2500);
    } else
      get('/logs')
        .then(consume)
        .catch((err) => {
          if (!stopped) fail(err);
        })
        .finally(open);
    return () => {
      stopped = true;
      clearTimeout(timer);
      clearInterval(timer);
      ws?.close();
    };
  }, []);
  const rows = (paused || feed).filter((r) =>
    Object.entries(filter).every(
      ([key, v]) =>
        !v ||
        (key === 'text'
          ? [r.message, JSON.stringify(r.attrs)].join(' ')
          : String(key === 'level' ? r.level : (r.attrs[key] ?? r.attrs[key + 'Id'] ?? ''))
        )
          .toLowerCase()
          .includes(v.toLowerCase()),
    ),
  );
  useEffect(() => {
    const watch = () => {
      if (last.current)
        follow.current = last.current.getBoundingClientRect().bottom <= window.innerHeight + 40;
    };
    const up = (e) => {
      if (e.deltaY < 0) follow.current = false;
    };
    window.addEventListener('scroll', watch, true);
    window.addEventListener('wheel', up);
    return () => {
      window.removeEventListener('scroll', watch, true);
      window.removeEventListener('wheel', up);
    };
  }, []);
  useEffect(() => {
    if (!paused && follow.current) last.current?.scrollIntoView({ block: 'nearest' });
  }, [feed, paused]);
  return (
    <Box
      title={t('Server log', 'لاگ سرور')}
      cls="sentinel"
      tools={
        <>
          <Dot tone={online && !paused ? 'green' : 'amber'}>
            {paused ? t('Paused', 'مکث') : online ? t('Live', 'زنده') : t('Reconnecting', 'اتصال دوباره')}
          </Dot>
          <B onClick={() => pause(paused ? null : feed)}>
            {paused ? t('Resume', 'ادامه') : t('Pause', 'مکث')}
          </B>
          <B onClick={() => csv(rows, 'logs')}>CSV</B>
        </>
      }
    >
      <div className="pad stack">
        <small>
          {demo
            ? t('Offline simulation', 'شبیه‌سازی آفلاین')
            : t('This server only, since service startup.', 'فقط همین سرور، از زمان شروع سرویس.')}{' '}
          · {t('Lost records', 'رکوردهای ازدست‌رفته')} {count(lost, t(false, true))}
        </small>
        <div className="bar wrap">
          {settings.data?.values?.log_level === 'debug' && (
            <small className="amber">{t('Debug logging is enabled', 'لاگ debug روشن است')}</small>
          )}
          <B kind="link" onClick={() => go('settings')}>
            {t('Change log level in Settings', 'تغییر سطح لاگ در تنظیمات')}
          </B>
          <B
            kind="link"
            onClick={() => {
              follow.current = true;
              last.current?.scrollIntoView({ block: 'end' });
            }}
          >
            {t('Follow latest', 'پیگیری انتهای فهرست')}
          </B>
        </div>
        <div className="fields">
          {[
            ['level', t('Level', 'سطح')],
            ['tunnel', t('Tunnel', 'تونل')],
            ['peer', t('Peer', 'همتا')],
            ['text', t('Search', 'جستجو')],
          ].map(([k, label]) => (
            <Field
              key={k}
              label={label}
              value={filter[k]}
              opts={k === 'level' ? [['', t('All', 'همه')], 'DEBUG', 'INFO', 'WARN', 'ERROR'] : undefined}
              on={(v) => change({ ...filter, [k]: v })}
            />
          ))}
        </div>
        {error && <ErrorBox e={error} />}
      </div>
      {rows.map((r) => (
        <div key={r.seq} className="record">
          {' '}
          <div className="bar wrap">
            <time>
              <When at={r.at} options={{ timeStyle: 'medium', hour12: false }} />
            </time>
            <Dot tone={r.level === 'ERROR' ? 'red' : r.level === 'WARN' ? 'amber' : 'cyan'}>{r.level}</Dot>
            <bdi>#{r.seq}</bdi>
          </div>
          <div className="pad">
            <bdi>{r.message}</bdi>{' '}
            <bdi>
              {Object.entries(r.attrs)
                .map(([k, v]) => k + '=' + v)
                .join(' · ')}
            </bdi>
          </div>
        </div>
      ))}
      {!rows.length &&
        (Object.values(filter).some(Boolean) ? (
          <Empty
            title={t('No matching logs', 'لاگی پیدا نشد')}
            action={t('Clear filter', 'پاک کردن فیلتر')}
            on={() => change({ level: '', tunnel: '', peer: '', text: '' })}
          />
        ) : (
          <Empty
            title={t('No log lines yet', 'هنوز لاگی ثبت نشده')}
            hint={t(
              'New lines from this server appear here as they happen.',
              'خط‌های تازهٔ این سرور هم‌زمان اینجا دیده می‌شوند.',
            )}
          />
        ))}
      <div ref={last} />
    </Box>
  );
}
