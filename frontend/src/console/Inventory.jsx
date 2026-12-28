import { TunnelSchedule } from './Restarts';
import { displayLabel } from '@/shared/i18n/display';
import { validId, idHint } from '@/shared/drafts';
import { useDraft } from './drafts';
import { ServerMemberships } from '@/features/tunnels/ServerMemberships';
import { useState, useEffect } from 'react';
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
import QRCode from 'qrcode';
import {
  usePanel,
  Box,
  B,
  Icon,
  Mirror,
  Dot,
  Modal,
  Field,
  ErrorBox,
  Load,
  Empty,
  Tabs,
  Toggle,
  Meter,
  Rates,
  Diff,
  useGet,
  useTask,
  useFilter,
  get,
  command,
  esc,
  quote,
  bytes,
  demo,
  When,
  Disclosure,
} from './kit';
import { count, omit } from './format';
import { optionLabel } from './labels';
import { cities } from './Phoenix';
import { PeerForm } from '@/features/peers/PeerForm';
import { BootstrapPanel } from '@/features/tunnels/BootstrapPanel';
import { QuickPorts } from '@/features/tunnels/QuickPorts';
import { PathsTable } from '@/features/peers/PathsTable';

const Gi = 1024 ** 3;
export function peerBody(p) {
  return Object.fromEntries(
    [
      'id',
      'publicKey',
      'weight',
      'sourceIPs',
      'quotaBytes',
      'rateBps',
      'ipv4Pool',
      'ipv6Pool',
      'ipv6Subnet',
      'endpoints',
    ]
      .filter((k) => p[k] !== undefined)
      .map((k) => [k, p[k]]),
  );
}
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
function Resources({ r }) {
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
export function NodeEditor({ id }) {
  const { nodes, peers, meta, setMeta, go, t, fa, close, open, write, owner } = usePanel(),
    r = nodes.find((x) => x.id === id) || { id },
    peer = peers.find((x) => x.id === id);
  const [a, set] = useState({
      region: r.region || '',
      role: r.role || 'exit',
      endpoint: r.endpoint || peer?.ipv4Pool?.[0] || '',
    }),
    f = (k) => ({ value: a[k], on: (v) => set({ ...a, [k]: v }) });
  return (
    <Modal title={id} close={close}>
      <Resources r={r} />
      <Mirror text={command(r.local ? '/node/status' : '/fleet')} />
      <p>
        {t(
          'Map labels are saved in this browser. Change the actual server role in its node configuration.',
          'برچسب نقشه در مرورگر ذخیره می‌شود. نقش واقعی را در پیکربندی سرور تغییر دهید.',
        )}
      </p>
      <div className="fields">
        <Field
          label={t('Map role', 'نقش روی نقشه')}
          opts={['entry', 'relay', 'exit', 'hybrid'].map((k) => [k, displayLabel(k, fa)])}
          {...f('role')}
        />
        <Field label={t('Region', 'ناحیه')} opts={['', ...Object.keys(cities)]} {...f('region')} />
        <Field label={t('Endpoint label', 'برچسب آدرس')} {...f('endpoint')} />
      </div>
      <div className="tools">
        {write && (
          <B icon={Stethoscope} onClick={() => go('doctor?peer=' + esc(id))}>
            {t('Doctor & speed test', 'عیب‌یابی و سرعت')}
          </B>
        )}
        {peer && write && <B onClick={() => open('peer', id)}>{t('Edit peer endpoint', 'ویرایش همتا')}</B>}
        {r.local && <B onClick={() => go('config')}>{t('Raw config', 'پیکربندی')}</B>}
        {owner && <B onClick={() => go('updates')}>{t('Update', 'به‌روزرسانی')}</B>}
      </div>
      <div className="actions">
        <B onClick={close}>{t('Cancel', 'انصراف')}</B>
        <B
          kind="primary"
          onClick={() => {
            setMeta({ ...meta, [id]: a });
            close();
          }}
        >
          {t('Save map labels', 'ذخیره برچسب‌ها')}
        </B>
      </div>
    </Modal>
  );
}
export function Enroll() {
  const { fa, t, open, close, go, refresh, fq, nodes } = usePanel(),
    [mode, set] = useState('ssh'),
    [id, s] = useState(''),
    [key, k] = useState(''),
    [result, r] = useState(null),
    job = useTask();
  const [url, installer] = useState('');
  const body = mode === 'identity' ? { id: id, publicKey: key.trim() } : { joinToken: key.trim() },
    path = mode === 'identity' ? '/fleet' : '/peers';
  const ready = nodes.some((n) => n.id === result && !n.off),
    info = useGet('/node/identity', mode === 'token', 'identity');
  const { refetch } = fq;
  useEffect(() => {
    if (!result || ready) return;
    const h = setInterval(() => refetch(), 3000);
    return () => clearInterval(h);
  }, [result, ready, refetch]);
  return (
    <Modal title={t('Add node', 'افزودن سرور')} close={close} wide>
      <Tabs
        value={mode}
        on={(m) => {
          set(m);
          k('');
          r(null);
          job.error(null);
        }}
        items={[
          ['ssh', t('SSH install', 'نصب SSH')],
          ['install', t('One-line install', 'نصب تک‌خطی')],
          ['link', t('Pair by link', 'لینک اتصال')],
          ['token', t('Node token', 'توکن سرور')],
          ['identity', t('Fleet identity', 'هویت سرور')],
        ]}
      />
      {mode === 'install' ? (
        <>
          <p>
            {t(
              'Run on each Linux host from a reviewed Marmot checkout. Alternatively, supply your own trusted HTTPS URL for the Bash installer.',
              'در هر سرور لینوکسی از کد بررسی‌شده مارموت استفاده کنید یا آدرس HTTPS نصاب مورد اعتماد خود را بدهید.',
            )}
          </p>
          <Field
            label={t('Trusted install.sh URL (optional)', 'نشانی نصاب مورد اعتماد (اختیاری)')}
            value={url}
            on={installer}
            placeholder="https://…/deploy/install.sh"
          />
          {!url ? (
            <Mirror text="sudo bash deploy/install.sh install" />
          ) : /^https:\/\/[^\s']+$/.test(url) ? (
            <Mirror text={'curl -fsSL ' + quote(url) + ' | sudo bash -s -- install'} />
          ) : (
            <p className="amber">HTTPS required</p>
          )}
          <p>
            {t(
              'If the installer requests setup, initialize the node before creating its owner.',
              'در صورت نیاز ابتدا سرور را راه‌اندازی کنید و سپس مالک بسازید.',
            )}
          </p>
          <Mirror text="sudo -u marmot marmot setup -config /etc/marmot/marmot.toml -key /etc/marmot/identity.key -data /var/lib/marmot -web /usr/share/marmot/web" />
          <Mirror text="sudo marmot admin create -config /etc/marmot/marmot.toml -username admin -role owner -must-change" />
          <Mirror text="sudo systemctl enable --now marmot" />
          <div className="actions">
            <B onClick={close}>{t('Cancel', 'انصراف')}</B>
            <B kind="primary" onClick={() => set('link')}>
              {t('Pair by link', 'لینک اتصال')}
            </B>
          </div>
        </>
      ) : mode === 'ssh' ? (
        <>
          <p>
            {t(
              'Deploy entry and exit hosts from an HTTPS controller. SSH credentials stay on the controller. Only a verified ready result confirms installation.',
              'نصب ورودی و خروجی از کنترل‌کنندهٔ HTTPS انجام می‌شود. اطلاعات SSH روی کنترل‌کننده می‌ماند.',
            )}
          </p>
          <Mirror text={command('/fleet/bootstrap')} />
          <div className="legacy">
            <BootstrapPanel fa={fa} initiallyOpen />
          </div>
        </>
      ) : mode === 'link' ? (
        <>
          <p>
            {t(
              'Create a signed link here, then apply it on the other server. Import its reply to finish pairing.',
              'لینک امضاشده را اینجا بسازید، در سرور دیگر وارد کنید و پاسخ را برگردانید.',
            )}
          </p>
          <Mirror text="marmot link create" />
          <div className="actions">
            <B onClick={close}>{t('Cancel', 'انصراف')}</B>
            <B onClick={() => open('pair')}>{t('Paste signed link', 'ورود لینک')}</B>
            <B kind="primary" onClick={() => open('wizard', null, { pair: true })}>
              {t('Generate link', 'ساخت لینک')}
            </B>
          </div>
        </>
      ) : (
        <>
          {mode === 'token' ? (
            <>
              <p>
                {t(
                  'An mt1 token adds a peer. Exchange tokens on both nodes. Reporting identities are enrolled separately.',
                  'توکن mt1 همتا را اضافه می‌کند. توکن‌ها را در هر دو سمت وارد کنید.',
                )}
              </p>
              <Disclosure summary={t('This node’s token', 'توکن این سرور')}>
                <Load q={info}>{(v) => <Mirror text={v.joinToken} />}</Load>
              </Disclosure>
            </>
          ) : (
            <>
              <p>
                {t(
                  'Use the remote reporting ID and public key. The remote agent requests the challenge and signs its own report.',
                  'شناسه و کلید عمومی سرور را وارد کنید. عامل سرور گزارش را امضا می‌کند.',
                )}
              </p>
              <Field label={t('Remote ID', 'شناسه سرور')} value={id} on={s} />
              {id && !validId(id) && (
                <small role="alert" className="red">
                  {idHint(fa)}
                </small>
              )}
            </>
          )}
          <Field label={mode === 'token' ? 'mt1…' : t('Public key', 'کلید عمومی')} value={key} on={k} />
          <Mirror text={command(path, 'POST', body)} />
          <ErrorBox e={job.err} />
          {result ? (
            <>
              <div className="line">
                <Dot>{t('Enrolled', 'ثبت شد')}</Dot>
                <Dot tone={ready ? 'green' : 'amber'}>{t('Challenge & verification', 'چالش و تأیید')}</Dot>
                <Dot tone={ready ? 'green' : 'muted'}>
                  {ready ? t('Online', 'آنلاین') : t('Waiting for signed report', 'انتظار گزارش امضاشده')}
                </Dot>
              </div>
              <div className="actions">
                <B onClick={close}>{t('Close', 'بستن')}</B>
                <B kind="primary" onClick={() => open('node', result)}>
                  {t('Set map role and region', 'تعیین نقش و ناحیه')}
                </B>
              </div>
            </>
          ) : (
            <div className="actions">
              <B onClick={close}>{t('Cancel', 'انصراف')}</B>
              <B
                kind="primary"
                disabled={job.busy || !key.trim() || (mode === 'identity' && !validId(id))}
                onClick={() =>
                  job.run(async () => {
                    await get(path, 'POST', body);
                    await refresh();
                    if (mode === 'identity') r(id);
                    else go('peers');
                  })
                }
              >
                {t('Enroll', 'ثبت')}
              </B>
            </div>
          )}
        </>
      )}
    </Modal>
  );
}
export function QR({ value }) {
  const [url, set] = useState('');
  useEffect(() => {
    let on = true;
    QRCode.toDataURL(value, { width: 224, margin: 4, errorCorrectionLevel: 'M' })
      .then((v) => on && set(v))
      .catch(() => on && set('error'));
    return () => {
      on = false;
    };
  }, [value]);
  return url === 'error' ? (
    <small>Payload too large for QR</small>
  ) : url ? (
    <a download="marmot-qr.png" href={url}>
      <img className="qr" src={url} alt="QR code" />
    </a>
  ) : null;
}
export function Pair({ id, result }) {
  const { close, t, refresh, go, write } = usePanel(),
    [value, set] = useState(''),
    [out, show] = useState(result),
    q = useGet('/tunnels/' + esc(id) + '/link', !!id && !result),
    job = useTask(),
    link = out || q.data;
  return (
    <Modal title={t('Pair nodes', 'اتصال سرورها')} close={close}>
      <ErrorBox e={q.error || job.err} />
      {link && (
        <>
          <p>
            {t(
              'Apply this signed link on the other node. Keep the link private.',
              'این لینک خصوصی را در سرور دیگر وارد کنید.',
            )}
          </p>
          <QR value={link.uri} />
          <Mirror text={link.command || 'marmot link apply ' + quote(link.uri)} />
          <Mirror text={link.uri} />
          {link.warnings?.map((w) => (
            <p className="amber" key={w}>
              {w}
            </p>
          ))}
        </>
      )}
      {write && (
        <>
          <Field label={t('Remote link or reply', 'لینک یا پاسخ سرور')}>
            <textarea
              dir="ltr"
              value={value}
              onChange={(e) => set(e.target.value)}
              placeholder="marmot://…"
            />
          </Field>
          <Mirror text={command('/tunnels/join', 'POST', { uri: value })} />
          <div className="actions">
            <B onClick={close}>{t('Cancel', 'انصراف')}</B>
            <B onClick={() => go('peers')}>{t('Check peers', 'بررسی همتاها')}</B>
            <B
              kind="primary"
              disabled={!value.trim().startsWith('marmot://') || job.busy}
              onClick={() =>
                job.run(async () => {
                  show(await get('/tunnels/join', 'POST', { uri: value.trim() }));
                  set('');
                  refresh();
                })
              }
            >
              {t('Apply link', 'اعمال لینک')}
            </B>
          </div>
        </>
      )}
    </Modal>
  );
}
export function PeerEditor({ id }) {
  const guard = useDraft();
  const cancel = () => {
    if (!job.busy) guard.leave(close);
  };
  const [batch, report] = useState(null);
  const { t, fa, peers, close, done, refresh } = usePanel(),
    p = peers.find((r) => r.id === id),
    [mode, set] = useState(id ? 'manual' : 'token'),
    [raw, input] = useState(''),
    [review, show] = useState(null),
    job = useTask();
  const path = '/peers' + (id ? '/' + esc(id) : ''),
    method = id ? 'PUT' : 'POST',
    list = raw
      .split('\n')
      .map((s) => s.trim())
      .filter(Boolean)
      .map((joinToken) => ({ joinToken }));
  return (
    <Modal wide title={id || t('Add peer', 'افزودن همتا')} mark={guard.mark} close={cancel}>
      {!id && (
        <Tabs
          value={mode}
          on={(a) => {
            set(a);
            show(null);
          }}
          items={[
            ['token', t('Token / bulk', 'توکن / گروهی')],
            ['manual', t('Manual', 'دستی')],
          ]}
        />
      )}
      {mode === 'token' ? (
        <>
          <Field label={t('One signed peer token per line', 'هر توکن در یک خط')}>
            <textarea
              rows={5}
              dir="ltr"
              placeholder="mt1.…"
              value={raw}
              onChange={(e) => input(e.target.value)}
            />
          </Field>
          {batch && (
            <>
              <small className="green">
                {t('Succeeded', 'موفق')} · {batch.ok || '—'}
              </small>
              <small className="red">
                {t('Failed', 'ناموفق')} · {batch.failed || '—'}
              </small>
            </>
          )}
          <Mirror text={list.map((r) => command(path, 'POST', r)).join('\n') || command(path, 'POST')} />
          <div className="actions">
            <B onClick={cancel}>{t('Cancel', 'انصراف')}</B>
            <B
              kind="primary"
              disabled={job.busy || !list.length}
              onClick={() =>
                job.run(async () => {
                  const failed = [],
                    passed = [];
                  for (const [i, item] of list.entries()) {
                    try {
                      const r = await get(path, 'POST', item);
                      passed.push(r?.id || count(i + 1, fa));
                    } catch (e) {
                      failed.push({ item, index: i + 1, message: e.message });
                    }
                  }
                  input(failed.map((x) => x.item.joinToken).join('\n'));
                  void refresh();
                  report({
                    ok: passed.join(', '),
                    failed: failed.map((x) => count(x.index, fa) + ' · ' + x.message).join(', '),
                  });
                  if (!failed.length) {
                    guard.clear();
                    if (list.length === 1) done();
                  }
                })
              }
            >
              {t('Import peers', 'ورود همتاها')} ({count(list.length, fa)})
            </B>
          </div>
        </>
      ) : (
        <>
          {p && (
            <Disclosure summary={t('Live paths', 'مسیرهای زنده')}>
              <PathsTable peerId={id} />
            </Disclosure>
          )}
          <div hidden={!!review} className="legacy">
            <PeerForm
              initial={p}
              busy={job.busy}
              onCancel={cancel}
              mark={guard.mark}
              onSubmit={(v) => show(peerBody(v))}
            />
          </div>
          {review && <Diff before={peerBody(p || {})} after={review} />}
          <Mirror text={command(path, method, review || undefined)} />
          {review && (
            <div className="actions">
              <B onClick={() => show(null)}>{t('Back', 'بازگشت')}</B>
              <B
                kind="primary"
                disabled={job.busy}
                onClick={() =>
                  job.run(async () => {
                    await get(path, method, review);
                    guard.clear();
                    done();
                  })
                }
              >
                {t('Apply', 'اعمال')}
              </B>
            </div>
          )}
        </>
      )}
      <ErrorBox e={job.err} />
    </Modal>
  );
}
export function Access({ ids = [] }) {
  const { t, close } = usePanel();
  return (
    <Modal wide title={t('Server pairing link', 'لینک اتصال سرور')} close={close}>
      {ids.length > 0 && (
        <>
          <p>{t('Marmot peer links', 'لینک همتای مارموت')}</p>
          <div className="qrgrid">
            {ids.map((id) => (
              <PeerQR id={id} key={id} />
            ))}
          </div>
        </>
      )}
    </Modal>
  );
}
function PeerQR({ id }) {
  const q = useGet('/tunnels/' + esc(id) + '/link');
  return (
    <div className="stack">
      <b>{id}</b>
      <Load q={q}>
        {(r) => (
          <>
            <QR value={r.uri} />
            <Mirror text={r.uri} />
          </>
        )}
      </Load>
    </div>
  );
}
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
