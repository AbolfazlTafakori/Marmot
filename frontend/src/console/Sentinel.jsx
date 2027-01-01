import { LiveLogs } from './LiveLogs';
import { displayLabel } from '@/shared/i18n/display';
import { describe } from './events';
import { useState } from 'react';
import { Activity, ChevronRight, Pause, Play } from 'lucide-react';
import { usePanel, Box, B, Icon, Dot, Field, Empty, Tabs, useFilter, When } from './kit';
import { count } from './format';

export function Sentinel({ compact = false }) {
  const { t, write } = usePanel(),
    [tab, pick] = useState('events');
  if (compact || !write) return <EventList compact={compact} />;
  return (
    <div className="stack">
      <Tabs
        items={[
          ['events', t('Events', 'رویدادها')],
          ['logs', t('Log', 'لاگ')],
        ]}
        value={tab}
        on={pick}
      />
      {tab === 'logs' ? <LiveLogs /> : <EventList />}
    </div>
  );
}
function EventList({ compact = false }) {
  const { t, go, events, discarded, online, nodes, refresh } = usePanel(),
    [freeze, hold] = useState(null),
    [node, N] = useState(''),
    [level, L] = useState('');
  const list = (freeze || events).map((e) => describe(e, t)),
    { rows, tools, reset, filtered } = useFilter(
      list.filter((e) => (!node || e.node === node) && (!level || level === e.tone)),
      'sentinel',
      (e) => Object.values(e).join(' '),
    ),
    narrowed = !!(node || level || filtered || freeze);
  return (
    <Box
      icon={Activity}
      title={t('Sentinel log', 'گزارش رویدادها')}
      cls="sentinel"
      tools={
        <>
          <Dot tone={online && !freeze ? 'green' : 'amber'}>
            {freeze ? t('Paused', 'مکث') : online ? t('Live', 'زنده') : t('Offline', 'قطع')}
          </Dot>
          <div className="spacer" />
          {compact ? (
            <B kind="link" onClick={() => go('logs')}>
              {t('View all', 'نمایش همه')}
              <ChevronRight />
            </B>
          ) : (
            <Icon
              label={freeze ? t('Resume', 'ادامه') : t('Pause', 'مکث')}
              i={freeze ? Play : Pause}
              onClick={() => hold(freeze ? null : events)}
            />
          )}
        </>
      }
    >
      {!compact && (
        <div className="bar wrap pad controls">
          <Field
            label={t('Source', 'منبع')}
            value={node}
            on={N}
            opts={[
              ['', t('All nodes', 'همه')],
              ...new Set([...nodes.map((n) => n.id), ...list.map((e) => e.node)]),
            ]}
          />
          <Field
            label={t('Severity', 'اهمیت')}
            value={level}
            on={L}
            opts={[
              ['', t('All levels', 'همه')],
              ['red', t('Critical', 'خطا و بحرانی')],
              ['amber', t('Warning', 'هشدار')],
              ['cyan', t('Info', 'اطلاع')],
              ['green', t('Success', 'موفق')],
            ]}
          />
          {tools}
        </div>
      )}
      {!compact && discarded > 0 && (
        <small className="pad">
          {t('Older events removed', 'رویدادهای قدیمی حذف‌شده')} · {count(discarded, t(false, true))}
        </small>
      )}
      {(compact ? rows.slice(0, 5) : rows).map((e, i) => (
        <div className="event" data-type={e.type} data-level={e.severity} key={e.at + i}>
          <time>
            <When at={e.at} options={{ timeStyle: 'medium', hour12: false }} />
          </time>
          <Dot tone={e.tone}>{e.message}</Dot>
          <span className="muted">
            {[displayLabel(e.severity, t(false, true)), e.detail].filter(Boolean).join(' · ')}
          </span>
          <bdi>{e.node === 'local' ? t('local', 'محلی') : e.node}</bdi>
        </div>
      ))}
      {!rows.length && (
        <Empty
          title={
            narrowed ? t('No matching events', 'رویدادی پیدا نشد') : t('No events yet', 'هنوز رویدادی نیست')
          }
          hint={
            narrowed
              ? undefined
              : t(
                  'Connections, failovers and configuration changes appear here as they happen.',
                  'وصل و قطع، انتقال مسیر و تغییر تنظیمات هم‌زمان اینجا دیده می‌شوند.',
                )
          }
          on={
            narrowed
              ? () => {
                  N('');
                  L('');
                  reset();
                  hold(null);
                  refresh();
                }
              : undefined
          }
          action={t('Reset filters', 'بازنشانی')}
        />
      )}
    </Box>
  );
}
