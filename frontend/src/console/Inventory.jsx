import { TunnelSchedule } from './Restarts';
import { displayLabel } from '@/shared/i18n/display';
import { ServerMemberships } from '@/features/tunnels/ServerMemberships';
import { useState } from 'react';
import {
  Server,
  Play,
  Square,
  RotateCcw,
  Copy,
  Trash2,
  Pencil,
  Waypoints,
  UserRound,
  Stethoscope,
  RefreshCw,
  Link2,
  SlidersHorizontal,
  QrCode,
} from 'lucide-react';
import {
  usePanel,
  Box,
  B,
  Icon,
  Dot,
  Empty,
  Toggle,
  Meter,
  Rates,
  useFilter,
  get,
  command,
  esc,
  demo,
  When,
} from './kit';
import { count } from './format';
import { optionLabel } from './labels';
import { QuickPorts } from '@/features/tunnels/QuickPorts';
import { Limits } from './Limits';
import { QR } from './PairDialogs';
import { Quota } from './Quota';

export function Inventory() {
  const {
      page,
      nodes,
      tunnels,
      peers,
      t,
      fa,
      write,
      owner,
      open,
      go,
      rates,
      rev,
      confirm,
      tunnelAction,
      refresh,
      notify,
    } = usePanel(),
    fleet = page === 'nodes',
    tun = page === 'tunnels',
    list = fleet ? nodes : tun ? tunnels : peers;
  const [ids, select] = useState([]),
    { rows, tools, reset, search } = useFilter(list, page, (r) =>
      [
        r.id,
        r.name,
        r.state,
        r.region,
        r.role,
        r.health?.state,
        r.endpoints?.[0]?.transport,
        r.members?.map((m) => m.peerId),
      ].join(' '),
    ),
    picked = rows.filter((r) => ids.includes(r.id));
  const del = (targets) => {
    const passed = new Set();
    const requests = targets.map((r) => [
      (fleet ? '/fleet/' : '/peers/') + esc(r.id),
      'DELETE',
      undefined,
      fleet ? r.publicKey : undefined,
    ]);
    confirm(
      t('Remove', 'حذف') + ' · ' + targets.map((r) => r.id).join(', '),
      requests.map((r) => command(...r)).join('\n'),
      async () => {
        try {
          const failed = [];
          for (const [i, r] of requests.entries()) {
            const id = targets[i].id;
            if (passed.has(id)) continue;
            try {
              await get(...r);
              passed.add(id);
            } catch (e) {
              failed.push(id + ' · ' + e.message);
            }
          }
          select(targets.map((r) => r.id).filter((id) => !passed.has(id)));
          if (failed.length)
            throw Error(
              t('Succeeded', 'موفق') +
                ' · ' +
                ([...passed].join(', ') || '—') +
                ' / ' +
                t('Failed', 'ناموفق') +
                ' · ' +
                failed.join(', '),
            );
          return targets.length > 1 ? t('Succeeded', 'موفق') + ' · ' + [...passed].join(', ') : undefined;
        } finally {
          void refresh();
        }
      },
      <p>
        {fleet
          ? t(
              'Revokes signed fleet reporting. Peer access is managed separately.',
              'گزارش‌دهی سرور لغو می‌شود. دسترسی همتا جداست.',
            )
          : t(
              'This immediately revokes the selected peer sessions.',
              'نشست‌های انتخاب‌شده فوراً لغو می‌شوند.',
            )}
      </p>,
    );
  };
  const choice = rows.filter((r) => !r.local),
    all = choice.length && choice.every((r) => ids.includes(r.id));
  const canEdit = fleet ? owner : write;
  return (
    <div className="stack">
      <div className="bar wrap">
        {canEdit && (
          <Toggle
            label={t('Select all', 'انتخاب همه')}
            value={all}
            disabled={!choice.length}
            on={(v) => select(v ? choice.map((r) => r.id) : [])}
          />
        )}
        <div className="spacer" />
        {tools}
      </div>
      {!!picked.length && (
        <div className="box bar wrap pad">
          <strong>
            {count(picked.length, fa)} {t('selected', 'انتخاب شده')}
          </strong>
          {tun ? (
            <>
              {['start', 'stop', 'restart', 'delete'].map((a, i) => (
                <B key={a} onClick={() => tunnelAction(a, picked)}>
                  {t(a, ['شروع', 'توقف', 'راه‌اندازی مجدد', 'حذف'][i])}
                </B>
              ))}
            </>
          ) : (
            <>
              {!fleet && write && (
                <B
                  icon={QrCode}
                  onClick={() =>
                    open(
                      'access',
                      picked.map((r) => r.id),
                    )
                  }
                >
                  {t('Bulk QR', 'کد گروهی')}
                </B>
              )}
              <B kind="danger" icon={Trash2} onClick={() => del(picked)}>
                {t('Remove', 'حذف')}
              </B>
            </>
          )}
        </div>
      )}
      {!rows.length && (
        <Box>
          <Empty
            title={search ? t('No matches', 'بدون نتیجه') : t('Nothing here yet', 'هنوز موردی نیست')}
            hint={
              search
                ? undefined
                : fleet
                  ? t('Servers you enrol appear here.', 'سرورهای ثبت‌شده اینجا دیده می‌شوند.')
                  : tun
                    ? t('Tunnels you create appear here.', 'تونل‌های ساخته‌شده اینجا دیده می‌شوند.')
                    : t('Paired servers appear here.', 'سرورهای همتا اینجا دیده می‌شوند.')
            }
            action={search ? t('Clear filter', 'پاک کردن فیلتر') : t('Add', 'افزودن')}
            on={search ? reset : canEdit ? () => open(fleet ? 'add' : tun ? 'wizard' : 'peer') : undefined}
          />
        </Box>
      )}
      <div className="records">
        {rows.map((r) => {
          const state = fleet
              ? ['stale', 'pending'].includes(r.state)
                ? r.state
                : r.off
                  ? 'offline'
                  : 'online'
              : tun
                ? r.state
                : r.health?.state || 'pending',
            rate = r.off
              ? null
              : fleet && !r.local
                ? rates['node:' + r.id] || (demo ? rates[r.id] : undefined)
                : rates[tun ? 'tunnel:' + r.id : r.id] ||
                  (demo && tun && r.enabled ? rates[r.members?.[0]?.peerId] : undefined);
          const tone = ['online', 'up', 'ready'].includes(state)
            ? 'green'
            : ['down', 'offline', 'error'].includes(state)
              ? 'red'
              : ['stopped', 'inactive'].includes(state)
                ? 'muted'
                : 'amber';
          const edit = () => open(fleet ? 'node' : tun ? 'edit' : 'peer', r.id);
          return (
            <Box key={r.id} cls="record">
              <div className="bar wrap">
                {canEdit && !r.local && (
                  <label className="pick">
                    <input
                      aria-label={r.id}
                      type="checkbox"
                      checked={ids.includes(r.id)}
                      onChange={(e) =>
                        select(e.target.checked ? [...ids, r.id] : ids.filter((x) => x !== r.id))
                      }
                    />
                  </label>
                )}
                <span className="badge cyan">{fleet ? <Server /> : tun ? <Waypoints /> : <UserRound />}</span>
                <button className="name" disabled={!canEdit && !fleet} onClick={edit}>
                  <bdi>{r.name || r.id}</bdi>
                </button>
                <Dot tone={tone}>{displayLabel(state, fa)}</Dot>
              </div>
              <div className="pad stack">
                {fleet ? (
                  <>
                    <span className="muted">
                      {[
                        r.local ? t('This node', 'سرور محلی') : r.region,
                        displayLabel(r.role, fa),
                        r.version,
                        r.endpoint,
                      ]
                        .filter(Boolean)
                        .join(' · ')}
                    </span>
                    <Resources r={r} />
                    {r.missingResources && (
                      <small>
                        {t(
                          'Install the console extension for disk usage.',
                          'برای نمایش مصرف دیسک افزونهٔ پنل لازم است.',
                        )}
                      </small>
                    )}
                    {r.off && !!r.lastSeen && (
                      <small>
                        {t('Last report', 'آخرین گزارش')} · <When at={r.lastSeen * 1000} />
                      </small>
                    )}
                    <small>
                      {count(r.sessions, fa)} {t('sessions', 'نشست')} · {count(r.streams, fa)}{' '}
                      {t('streams', 'جریان')}
                    </small>
                  </>
                ) : tun ? (
                  <>
                    <span className="muted" dir="ltr">
                      {r.members.map((m) => m.peerId).join(', ')} · {r.services.map((s) => s.port).join(', ')}{' '}
                      · <bdi>{optionLabel(r.routing, fa)}</bdi>
                    </span>
                    <small>
                      {count(r.activeLanes, fa)} {t('active lanes', 'مسیر فعال')} ·{' '}
                      <bdi>
                        {count(r.readyMembers, fa)}/{count(r.totalMembers, fa)}
                      </bdi>{' '}
                      {t('ready', 'آماده')}
                    </small>
                    {r.state === 'starting' && (
                      <small className="amber">
                        {t(
                          'Waiting for live lanes. Verify this tunnel ID and complementary roles on the other node.',
                          'شناسهٔ یکسان و نقش مکمل را در سرور دیگر بررسی کنید.',
                        )}
                      </small>
                    )}
                    <Quota row={r} />
                  </>
                ) : (
                  <>
                    <span className="muted" dir="ltr">
                      {r.endpoints?.map((e) => e.transport).join(' · ')} · {r.health?.rttMs ?? '—'} ms ·{' '}
                      {count(r.health?.activePaths, fa)} {t('paths', 'مسیر')}
                    </span>
                    <Quota row={r} />
                  </>
                )}
                <Rates rate={rate} />
              </div>
              <div className="recordfoot">
                {tun && write && (
                  <>
                    <B
                      icon={r.enabled ? Square : Play}
                      onClick={() => tunnelAction(r.enabled ? 'stop' : 'start', [r])}
                    >
                      {r.enabled ? t('Stop', 'توقف') : t('Start', 'شروع')}
                    </B>
                    <Icon
                      i={RotateCcw}
                      label={t('Restart', 'راه‌اندازی مجدد')}
                      disabled={!r.enabled}
                      onClick={() => tunnelAction('restart', [r])}
                    />
                    <Icon i={Copy} label={t('Clone', 'کپی')} onClick={() => open('clone', r.id, r)} />
                    {rev && (
                      <div className="legacy quickports">
                        <QuickPorts onEdit={edit} tunnel={r} fa={fa} revision={rev} busy={false} />
                      </div>
                    )}
                  </>
                )}
                {fleet && write && (
                  <Icon
                    i={Stethoscope}
                    label={t('Diagnostics', 'عیب‌یابی سرور')}
                    onClick={() => go('doctor?peer=' + esc(r.id))}
                  />
                )}
                {fleet && r.local && write && (
                  <Icon
                    i={RefreshCw}
                    label={t('Reload', 'بازخوانی تنظیمات')}
                    onClick={() =>
                      confirm(t('Reload node', 'بازخوانی'), command('/node/reload', 'POST'), () =>
                        get('/node/reload', 'POST'),
                      )
                    }
                  />
                )}
                {!fleet && !tun && write && (
                  <B icon={QrCode} onClick={() => open('access', [r.id])}>
                    {t('Pairing link', 'لینک اتصال')}
                  </B>
                )}
                {!fleet && write && (
                  <Icon
                    i={SlidersHorizontal}
                    label={t('Limits', 'محدودیت')}
                    onClick={() => open('limits', tun ? 'tunnel' : 'peer', r)}
                  />
                )}
                <div className="spacer" />
                <Icon i={Pencil} label={t('Edit', 'ویرایش')} disabled={!canEdit && !fleet} onClick={edit} />
                {canEdit && !r.local && (
                  <Icon
                    i={Trash2}
                    label={t('Remove', 'حذف')}
                    onClick={() => (tun ? tunnelAction('delete', [r]) : del([r]))}
                  />
                )}
              </div>
              {tun && <TunnelSchedule row={r} />}
            </Box>
          );
        })}
      </div>
      {!tun && !fleet && rev && tunnels.length > 0 && (
        <div className="legacy">
          <ServerMemberships
            tunnels={tunnels}
            revision={rev}
            fa={fa}
            writable={write}
            onSaved={(a) => notify(a?.join(' · ') || t('Membership saved', 'عضویت ذخیره شد'))}
          />
        </div>
      )}
      {tun && write && peers.length > 0 && (
        <Box title={t('Peer links', 'پیوند همتا')} icon={Link2}>
          {peers.map((p) => (
            <div key={p.id} className="line">
              <strong>{p.id}</strong>
              <Dot tone={p.health?.state === 'up' ? 'green' : 'amber'}>
                {displayLabel(p.health?.state || 'pending', fa)}
              </Dot>
              <B icon={Link2} onClick={() => open('pair', p.id)}>
                {t('Pairing link', 'لینک اتصال')}
              </B>
            </div>
          ))}
        </Box>
      )}
    </div>
  );
}
export function Resources({ r }) {
  return (
    <div className="resources">
      {[
        ['CPU', r.cpuPct],
        ['RAM', r.memPct],
        ['Disk', r.diskPct],
      ].map(([label, v]) => (
        <div key={label}>
          <small>
            {label} <bdi>{v == null ? '—' : Math.round(v) + '%'}</bdi>
          </small>
          {v != null && <Meter n={v} />}
        </div>
      ))}
    </div>
  );
}
