import { Listeners } from './Listeners';
import { useState } from 'react';
import { Check, Layers3 } from 'lucide-react';
import { usePanel, Box, B, Empty, Tabs, useFilter } from './kit';
import { catalog, pairAllowed } from '@/shared/catalog';
import { service } from './wizardModel';

export function Catalog({ pick, active, pair = false, listeners = [] }) {
  const { t, owner, go } = usePanel(),
    [group, set] = useState('all');
  const { rows, tools, reset } = useFilter(
    catalog.filter(
      (r) =>
        group === 'all' ||
        (group === 'managed'
          ? r.managed
          : group === 'raw'
            ? r.id.startsWith('raw-')
            : !r.managed && !r.id.startsWith('raw-')),
    ),
    'carriers',
    (r) => r.id + ' ' + r.line + ' ' + r.faLine,
  );
  return (
    <div className="stack">
      <div className="bar wrap">
        <Tabs
          items={[
            ['all', t('All', 'همه')],
            ['native', t('Native', 'بومی')],
            ['raw', 'Raw IP'],
            ['managed', t('Managed', 'مدیریت‌شده')],
          ]}
          value={group}
          on={set}
        />
        {tools}
      </div>
      <div className="catalog">
        {rows.map((c) => (
          <button
            type="button"
            className={'choice ' + (active === c.id ? 'picked' : '')}
            key={c.id}
            disabled={(c.managed && !owner) || (pair && !pairAllowed(c.id, listeners))}
            onClick={() => (c.managed ? go('system') : pick(c.id))}
          >
            <strong>
              {c.id.toUpperCase()} {c.managed ? <Layers3 /> : active === c.id ? <Check /> : null}
            </strong>
            <small>{t(c.line, c.faLine).split(' · ')[0]}</small>
            <small className="wire">{t(c.line, c.faLine).split(' · ')[1]}</small>
            {pair && !c.managed && !pairAllowed(c.id, listeners) && (
              <small className="amber">
                {c.id === 'h2c'
                  ? t('Unavailable for pairing', 'برای اتصال در دسترس نیست')
                  : t('Requires a listener with a certificate', 'شنونده با گواهی لازم است')}
              </small>
            )}
          </button>
        ))}
      </div>
      {!rows.length && (
        <Empty
          title={t('No matches', 'بدون نتیجه')}
          action={t('Clear filter', 'پاک کردن فیلتر')}
          on={() => {
            reset();
            set('all');
          }}
        />
      )}
    </div>
  );
}
export function Carriers() {
  const { t, open, go, write, owner } = usePanel();
  const [tab, select] = useState('catalog');
  const tabs = (
    <Tabs
      value={tab}
      on={select}
      items={[
        ['catalog', t('Catalog', 'فهرست')],
        ['listeners', t('Listeners', 'شنونده‌ها')],
      ]}
    />
  );
  if (tab === 'listeners')
    return (
      <div className="stack">
        {tabs}
        <Listeners />
      </div>
    );
  return (
    <Box
      title={t('Transport catalog', 'فهرست حامل‌ها')}
      icon={Layers3}
      tools={owner && <B onClick={() => go('system')}>{t('Managed units', 'سرویس‌ها')}</B>}
    >
      <div className="pad stack">
        <p>
          {t(
            'Select a transport to start a tunnel. Managed families open registered service profiles.',
            'حامل را برای ساخت تونل انتخاب کنید. سرویس‌های مدیریت‌شده در بخش پروفایل باز می‌شوند.',
          )}
        </p>
        {tabs}
        <Catalog pick={(carrier) => write && open('wizard', null, { carrier })} />
      </div>
    </Box>
  );
}
