import { SharedReview } from './Shared';
import { CarrierTrials } from './CarrierTrials';
import { ListenerForm, Listeners } from './Listeners';
import { displayLabel } from '@/shared/i18n/display';
import { useState } from 'react';
import { Plus, Trash2, Check, Layers3, Bookmark } from 'lucide-react';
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
  Empty,
  Tabs,
  Toggle,
  Diff,
  useTask,
  useFilter,
  usePref,
  get,
  command,
  esc,
  demo,
  Disclosure,
} from './kit';
import { choices, optionLabel } from './labels';
import { count } from './format';
import { peerBody } from './Inventory';
import {
  catalog,
  looks,
  fields,
  fingerprints,
  advancedOptions,
  alias,
  fromEndpoint,
  pairAllowed,
} from '@/shared/catalog';
import { validId, idHint, newMask, requestKey } from '@/shared/drafts';
import { useDraft } from './drafts';
import { useGet, editWithVersion } from './kit';
import { draftFromTunnel, validateTunnelDraft } from '@/features/tunnels/tunnelFormMapper';
function Catalog({ pick, active, pair = false, listeners = [] }) {
  const { t, owner, go, fa } = usePanel(),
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
const clean = (o) => Object.fromEntries(Object.entries(o).filter(([k, v]) => v !== undefined && v !== ''));
const service = (port) => ({
  id: 'svc-' + port,
  kind: 'port',
  port,
  targetPort: 443,
  bind: '',
  class: 'tunneled',
  protocols: ['tcp'],
});
const member = (id, priority = 0) => ({ peerId: id, role: 'exit', weight: 1, priority, sourceIPs: [] });
const serviceRules = {
  mixed: ['tcp', 'udp'],
  socks5: ['tcp', 'udp'],
  http_connect: ['tcp'],
  split_dns: ['udp'],
};
function normalize(s) {
  if (s.kind === 'port') return s;
  const { targetPort, ...other } = s;
  return {
    ...other,
    protocols: serviceRules[s.kind],
    bind: ['http_connect', 'mixed'].includes(s.kind) ? '127.0.0.1' : s.bind || '127.0.0.1',
  };
}
export function Wizard({ edit, preset = {} }) {
  const { t, fa, peers: livePeers, status, tunnels, rev, open, close, done, go, refresh, me } = usePanel(),
    job = useTask();
  const [peers] = useState(livePeers),
    [base] = useState(edit),
    [revision, version] = useState(rev),
    [peerApplied, applied] = useState(false),
    [keyFor] = useState(() => requestKey()),
    [reveal, showMask] = useState(false),
    [mode, choose] = useState('append'),
    [slot, selectSlot] = useState(0),
    [accepted, accept] = useState(false),
    [sharedOpen, setSharedOpen] = useState(false),
    [step, S] = useState(preset?.step || 0),
    [pair, P] = useState(!base && (preset?.pair || !peers.length)),
    [templates, save] = usePref('templates.' + me.id + '.' + demo, []);
  const guard = useDraft();
  const [previewing, setPreviewing] = useState(false);
  const cancel = () => {
    if (!job.busy || previewing)
      guard.leave(() => {
        if (peerApplied) void refresh();
        close();
      });
  };
  const caps = useGet('/tunnels/capabilities', pair);
  const listeners = caps.data?.listeners || [];
  const [adding, addListener] = useState(preset?.listener ? preset.carrier : null);
  const [remoteJSON, paste] = useState(''),
    [loadError, issue] = useState('');
  const [name, N] = useState(base?.name || ''),
    [key, K] = useState(base?.id || ''),
    [topo, T] = useState('reverse'),
    [host, H] = useState(''),
    [remote, R] = useState(''),
    [proxy, Proxy] = useState(false),
    [stack, Stack] = useState(!base && !preset?.carrier && !peers.length ? 'allweather' : 'custom');
  const [members, M] = useState(
      base ? draftFromTunnel(base).members : [member(preset?.trialPeer || peers[0]?.id || '')],
    ),
    [draftServices, V] = useState(
      base ? base.services.map(({ quotaBytes, rateBps, ...s }) => s) : [service(8443)],
    );
  const services = draftServices.map(normalize);
  const [policy, L] = useState(() => {
    let { name, members, ...other } = base ? draftFromTunnel(base) : {};
    return base
      ? other
      : {
          profile: 'stable',
          routing: 'standby',
          minReadyLanes: 1,
          targetActiveLanes: 2,
          warmStandbyLanes: 1,
          maxTotalLanes: 4,
          failoverAfterSeconds: 6,
          failbackAfterSeconds: 15,
          failoverLossPercent: 20,
          adaptiveLanes: true,
        };
  });
  const peer = peers.find((x) => x.id === members[0]?.peerId),
    prior = peer?.endpoints || [],
    existing = prior[mode === 'append' ? 0 : slot];

  const [transport, C] = useState(preset?.carrier || ''),
    [options, O] = useState(null),
    [port, U] = useState(''),
    [range, G] = useState(null),
    [interval, I] = useState(null),
    [family, setFamily] = useState(null),
    [direction, setDirection] = useState(null),
    [checked, A] = useState(false),
    [issues, J] = useState([]),
    [saved, Z] = useState(false);
  const carrier = transport || fromEndpoint(existing),
    ep = transport
      ? mode === 'replace' && existing && fromEndpoint(existing) === transport
        ? existing
        : prior.find((e) => fromEndpoint(e) === transport)
      : existing,
    opts = options ?? ep?.options ?? {},
    hop = range ?? ep?.portRange ?? '',
    period = interval ?? ep?.hopInterval ?? '30s',
    targetPort = Number(port || ep?.ports?.[0] || 443);
  const endpoint = clean({
    transport: transport ? (carrier === 'ws' ? 'ws' : alias(carrier)) : ep?.transport || alias(carrier),
    direction: direction || ep?.direction || 'outbound',
    family: family || ep?.family,
    ...(hop
      ? { portRange: hop, hopInterval: period }
      : { ports: port || !ep?.ports ? [targetPort] : ep.ports }),
    options: clean({
      ...opts,
      ...(['ws', 'h2c'].includes(carrier) ? { tls: false } : carrier === 'wss' ? { tls: true } : {}),
    }),
  });
  const id = key,
    label = name.trim() || id,
    independent = {
      id,
      name: label,
      mode:
        (base &&
        services.every((s, i) => s.kind === base.services[i]?.kind) &&
        services.length === base.services.length
          ? base.mode
          : null) ||
        (services.every((s) => s.kind === 'port')
          ? 'relay'
          : services.some((s) => s.kind === 'port')
            ? 'hybrid'
            : 'exit'),
      ...policy,
      members,
      services,
    },
    before = base
      ? { ...draftFromTunnel(base), services: base.services.map(({ quotaBytes, rateBps, ...s }) => s) }
      : {};
  const patch = Object.fromEntries(
    Object.entries(independent).filter(
      ([k, v]) =>
        k !== 'id' && (k !== 'mode' || v !== base?.mode) && JSON.stringify(v) !== JSON.stringify(before[k]),
    ),
  );
  const pairSpec = clean({
    name: id,
    topology: topo,
    preset: stack,
    carriers:
      stack === 'custom'
        ? [
            carrier === 'udp' && opts.look
              ? 'udp-' + opts.look
              : carrier === 'kcp' && opts.kcp_fec
                ? 'kcp-fec'
                : alias(carrier),
          ]
        : undefined,
    publicHost: host.trim(),
    remoteHost: topo === 'reverse' ? '' : remote.trim(),
    proxyV2: proxy,
    ports: services.map((s) => ({
      port: s.port,
      ...(s.kind === 'port' ? { targetPort: s.targetPort } : {}),
      protocols: s.protocols,
      vip: s.class === 'vip',
    })),
  });
  const counterpart = {
    format: 'marmot-counterpart-1',
    id,
    from: status.nodeId,
    members: members.map((m) => ({
      node: m.peerId,
      role: m.role === 'entry' ? 'exit' : m.role === 'relay' ? 'relay' : 'entry',
    })),
    services: services.map((s) => ({
      id: s.id,
      class: s.class,
      kind: s.kind,
      port: s.port,
      ...(s.kind === 'port' ? { targetPort: s.targetPort } : {}),
      protocols: s.protocols,
    })),
  };
  function applyCounterpart() {
    try {
      const v = JSON.parse(remoteJSON);
      if (
        v.format !== 'marmot-counterpart-1' ||
        typeof v.id !== 'string' ||
        !Array.isArray(v.services) ||
        !v.services.length ||
        v.services.length > 128 ||
        !v.services.every(
          (s) =>
            typeof s.id === 'string' &&
            /^[a-zA-Z0-9_.-]{1,63}$/.test(s.id) &&
            ['port', 'socks5', 'http_connect', 'mixed', 'split_dns'].includes(s.kind) &&
            Number.isInteger(s.port) &&
            (s.kind !== 'port' || Number.isInteger(s.targetPort)) &&
            Array.isArray(s.protocols) &&
            s.protocols.length &&
            s.protocols.every((p) => ['tcp', 'udp'].includes(p)),
        )
      )
        throw Error(t('Invalid counterpart document', 'اطلاعات سمت مقابل معتبر نیست'));
      const role = v.members?.find((m) => m.node === status.nodeId)?.role;
      if (!['entry', 'relay', 'exit'].includes(role) || !peers.some((p) => p.id === v.from))
        throw Error(
          t(
            'Pair with the source node first and check the destination ID.',
            'اول به مبدأ متصل شوید و شناسه مقصد را بررسی کنید.',
          ),
        );
      K(v.id);
      N(v.id);
      M([{ ...member(v.from), role }]);
      V(
        v.services.map((s) => ({
          ...service(s.port),
          ...(role === 'entry' && s.kind === 'port' ? { direction: 'exit', bind: '127.0.0.1' } : {}),
          id: s.id,
          class: s.class === 'vip' ? 'vip' : 'tunneled',
          kind: s.kind,
          targetPort: s.targetPort,
          protocols: s.protocols,
        })),
      );
      C('');
      O(null);
      G(null);
      U('');
      I(null);
      setDirection(null);
      setFamily(null);
      paste('');
      issue('');
      P(false);
    } catch (e) {
      issue(e.message);
    }
  }
  const primary = pair
    ? ['/tunnels/wizard', 'POST', pairSpec]
    : base
      ? ['/tunnels/' + esc(id), 'PUT', patch, revision]
      : ['/tunnels', 'POST', independent];
  const affected = tunnels.filter((t) => t.members.some((m) => m.peerId === peer?.id)).map((t) => t.id);
  const replace = mode === 'replace' && existing;
  const update =
    !pair &&
    peer &&
    (transport || options || port || direction || family || range !== null || interval !== null);
  const peerReq = update
    ? [
        '/peers/' + esc(peer.id),
        'PUT',
        {
          ...peerBody(peer),
          endpoints: replace ? prior.map((e, i) => (i === slot ? endpoint : e)) : [...prior, endpoint],
        },
        revision,
      ]
    : null;
  primary[3] = revision;
  if (primary[1] === 'POST') primary[4] = keyFor(primary.slice(0, 3));
  const restricted = pair && stack === 'custom' && !pairAllowed(carrier, listeners);
  const exits = members.filter((m) => m.role === 'exit');
  const tie = policy.routing === 'standby' && new Set(exits.map((m) => m.priority ?? 0)).size < exits.length;

  const reqs = [
    ...(update && !peerApplied ? [peerReq] : []),
    ...(!base || Object.keys(patch).length ? [primary] : []),
  ];
  const mirror = reqs.map((r) => command(...r)).join('\n\n') || command('/tunnels');
  const ids = peers.map((p) => p.id),
    steps = [
      t('Endpoints', 'نقاط اتصال'),
      t('Carrier', 'حامل'),
      t('Options', 'گزینه‌ها'),
      t('Reliability', 'پایداری'),
      t('Review', 'بازبینی'),
    ];
  const invalid =
    !validId(id) ||
    (pair && id === status.nodeId) ||
    (!base && (pair ? ids.includes(id) : tunnels.some((r) => r.id === id))) ||
    (!pair &&
      (!members.length ||
        members.some(
          (m) => !ids.includes(m.peerId) || !Number.isInteger(m.priority ?? 0) || m.priority < 0,
        ) ||
        new Set(members.map((m) => m.peerId)).size !== members.length)) ||
    !services.length ||
    services.some(
      (s) =>
        (!pair &&
          s.kind === 'port' &&
          !s.bind &&
          !base?.services.some((o) => o.id === s.id && o.kind === 'port' && !o.bind)) ||
        ![s.port, s.kind === 'port' ? s.targetPort : s.port].every(
          (v) => Number.isInteger(v) && v > 0 && v <= 65535,
        ),
    ) ||
    new Set(services.map((s) => s.id)).size !== services.length;
  const badOption =
    !pair &&
    update &&
    (((opts.look || opts.tls_record || opts.text) && !opts.mask) ||
      (opts.tls_record && opts.text) ||
      (hop && !/^\d{1,5}-\d{1,5}$/.test(hop)) ||
      (!hop && (targetPort < 1 || targetPort > 65535)));
  const errors = pair ? [] : validateTunnelDraft({ ...independent });
  const move = (i) => {
    setSharedOpen(false);
    S(i);
    Z(false);
    A(false);
    job.error(null);

    document.querySelector('dialog')?.scrollTo(0, 0);
  };
  const change = (key, v) => {
    accept(false);
    guard.mark();
    O({ ...opts, [key]: v });
  };
  const validate = async () => {
    if (invalid || restricted || badOption || errors.length)
      throw Error(t('Review the highlighted fields', 'فیلدها را بررسی کنید'));
    if (!revision)
      throw Error(t('Reload the tunnel list before editing.', 'فهرست تونل‌ها را دوباره بارگیری کنید.'));
    const preview = pair
      ? { wizard: pairSpec }
      : {
          ...(update && !peerApplied ? { peer: peerReq[2] } : {}),
          ...(base
            ? Object.keys(patch).length
              ? { tunnelId: id, update: patch }
              : {}
            : { create: independent }),
        };
    A(false);
    const check = await get('/tunnels/preview', 'POST', preview, revision);

    J(check.issues || []);
    if (!check.valid) throw Error(t('Validation failed', 'اعتبارسنجی ناموفق'));
    A(true);
  };
  const apply = async () => {
    let next = revision;
    if (update && !peerApplied) {
      next = await editWithVersion(...peerReq);
      applied(true);
      version(next);
    }
    if (!base || Object.keys(patch).length) {
      if (!next)
        throw Error(
          t('Missing revision. Reopen this editor.', 'نسخه در دسترس نیست. ویرایشگر را دوباره باز کنید.'),
        );
      const res = await get(primary[0], primary[1], primary[2], next, primary[4]);
      guard.clear();
      if (pair) {
        void refresh();
        open('pair', null, res);
        return;
      }
      if (res?.warnings?.length) {
        done(res.warnings.join(' · '));
        return;
      }
    }
    guard.clear();
    done(
      base ? t('Tunnel updated', 'تونل ویرایش شد') : t('Tunnel created and enabled', 'تونل ساخته و فعال شد'),
    );
    go('tunnels');
  };
  function feedback(pattern) {
    return issues
      .filter((e) => e.severity !== 'warning' && pattern.test(e.path + ' ' + e.message))
      .map((e, i) => (
        <small role="alert" key={i} className="red">
          {e.path} {e.message}
        </small>
      ));
  }
  function opt(k) {
    if (k === 'ca_pem')
      return (
        <Field key={k} label="CA (PEM)">
          <textarea
            className="editor"
            dir="ltr"
            rows={4}
            value={opts[k] ?? ''}
            onChange={(e) => change(k, e.target.value)}
          />
        </Field>
      );
    if (k === 'fingerprint')
      return (
        <Field
          key={k}
          label={k}
          opts={['', ...fingerprints]}
          value={opts[k] || ''}
          on={(v) => change(k, v)}
        />
      );
    if (k === 'datagrams')
      return <Toggle key={k} label={k} value={opts[k] ?? true} on={(v) => change(k, v)} />;
    if (k === 'mask')
      return (
        <div className="stack" key={k}>
          <Field
            label="mask"
            autoComplete="new-password"
            type={reveal ? 'text' : 'password'}
            value={opts.mask}
            on={(v) => change(k, v)}
          />
          <small>{t('Use the same value at both ends', 'در دو سمت یکسان')}</small>
          <div className="tools">
            <B onClick={() => showMask(!reveal)}>{reveal ? t('Hide', 'پنهان') : t('Show', 'نمایش')}</B>
            <B onClick={() => change(k, newMask())}>{t('Generate', 'ساخت تصادفی')}</B>
          </div>
        </div>
      );

    if (['tls', 'frag_sni', 'chameleon', 'text', 'tls_record', 'kcp_fec'].includes(k))
      return <Toggle key={k} label={k} value={opts[k]} on={(v) => change(k, v || undefined)} />;
    const numeric = ['frag_bytes', 'pad_max'].includes(k);
    return (
      <Field
        key={k}
        label={k}
        opts={k === 'look' ? looks : undefined}
        type={numeric ? 'number' : 'text'}
        placeholder={{ desync: 'fake-ttl', socks: 'host:port', dscp: 'ef', sni: 'example.net' }[k]}
        value={opts[k]}
        on={(v) => change(k, numeric && v ? Number(v) : v)}
      />
    );
  }
  function patchRow(arr, set, i, o) {
    set(arr.map((s, j) => (i === j ? { ...s, ...o } : s)));
  }
  return (
    <Modal
      title={base ? t('Edit tunnel', 'ویرایش تونل') : t('Create tunnel', 'ساخت تونل')}
      wide
      close={cancel}
      mark={guard.mark}
    >
      <div className="steps">
        {steps.map((s, i) => (
          <button
            key={i}
            disabled={i > step || job.busy || peerApplied}
            className={i === step ? 'now' : i < step ? 'past' : ''}
            onClick={() => {
              if (i !== step) move(i);
            }}
          >
            <b>{i < step ? <Check /> : count(i + 1, fa)}</b>
            {s}
          </button>
        ))}
      </div>
      {step === 0 && (
        <>
          {!base && (
            <>
              <Tabs
                value={pair ? 'new' : 'known'}
                on={(v) => {
                  guard.mark();
                  P(v === 'new');
                  if (v === 'new')
                    V(services.map((s) => ({ ...s, kind: 'port', targetPort: s.targetPort || s.port })));
                }}
                items={[
                  ['known', t('Existing peers', 'همتاهای موجود')],
                  ['new', t('Pair new node', 'اتصال سرور جدید')],
                ]}
              />
              {!pair && (
                <Disclosure summary={t('Import counterpart settings', 'ورود تنظیمات سمت مقابل')}>
                  <div className="stack pad">
                    <p>
                      {t(
                        'Import the peer and service IDs, then review the local bind and destination before applying.',
                        'شناسه‌ها را وارد کنید و پیش از اعمال، آدرس و سرویس مقصد را بررسی کنید.',
                      )}
                    </p>
                    <textarea
                      aria-label="Counterpart JSON"
                      className="editor"
                      dir="ltr"
                      rows={4}
                      value={remoteJSON}
                      onChange={(e) => paste(e.target.value)}
                    />
                    <ErrorBox e={loadError} />
                    <B disabled={!remoteJSON.trim()} onClick={applyCounterpart}>
                      {t('Load counterpart', 'بارگیری تنظیمات')}
                    </B>
                  </div>
                </Disclosure>
              )}
              {templates.length > 0 && (
                <div className="tools">
                  {templates.map((v, i) => (
                    <div className="tools" key={v.name}>
                      <B
                        icon={Bookmark}
                        onClick={() => {
                          guard.mark();
                          P(v.pair);
                          O(null);
                          G(null);
                          U('');
                          I(null);
                          setDirection(null);
                          setFamily(null);
                          choose('append');
                          V(v.services.map((s) => (s.kind === 'port' ? { ...s, bind: '' } : s)));
                          L(v.policy);
                          M(v.members);
                          C(v.carrier);
                          T(v.topo);
                          Stack(v.stack);
                          N(v.name + ' copy');
                          K('');
                        }}
                      >
                        {v.name}
                      </B>
                      <Icon
                        i={Trash2}
                        label={t('Delete template', 'حذف الگو')}
                        onClick={() => save(templates.filter((_, k) => k !== i))}
                      />
                    </div>
                  ))}
                </div>
              )}
            </>
          )}
          <div className="fields" style={key && !validId(id) ? { alignItems: 'flex-start' } : undefined}>
            <Field
              label={pair ? t('Remote peer ID', 'شناسه همتای مقصد') : t('Tunnel ID', 'شناسه تونل')}
              placeholder="edge-01"
              value={key}
              aria-invalid={!!key && !validId(id)}
              disabled={!!base}
              on={K}
              hint={
                <>
                  {key && !validId(id) && (
                    <small role="alert" className="red">
                      {idHint(fa)}
                    </small>
                  )}
                  {feedback(/name|\bid\b/i)}
                </>
              }
            />
            {!pair && <Field label={t('Display name', 'نام نمایشی')} value={name} on={N} placeholder={id} />}
            <Field label={t('Local node', 'این سرور')} value={status.nodeId} disabled />
          </div>
          {pair ? (
            <div className="fields">
              <Field
                label={t('Topology', 'توپولوژی')}
                value={topo}
                on={T}
                opts={choices(['reverse', 'bidir', 'multihop', 'smartexit'], fa)}
              />
              <Field label={t('Public IP', 'آدرس عمومی')} value={host} on={H} />
              {topo !== 'reverse' && <Field label={t('Remote IP', 'آدرس مقصد')} value={remote} on={R} />}
            </div>
          ) : ids.length ? (
            <>
              <h2>{t('Exit & relay members', 'خروجی و واسطه')}</h2>
              {members.map((m, i) => (
                <div key={i} className="fields">
                  <Field
                    label={t('Peer', 'همتا')}
                    value={m.peerId}
                    opts={ids}
                    on={(v) => {
                      patchRow(members, M, i, { peerId: v });
                      if (!i) {
                        choose('append');
                        accept(false);
                        selectSlot(0);
                        I(null);
                        setDirection(null);
                        setFamily(null);
                        O(null);
                        C('');
                        G(null);
                        U('');
                      }
                    }}
                  />
                  <Field
                    label={t('Role', 'نقش')}
                    value={m.role}
                    opts={['exit', 'relay', 'entry'].map((k) => [k, displayLabel(k, fa)])}
                    on={(v) => patchRow(members, M, i, { role: v })}
                  />
                  <Field
                    type="number"
                    label={t('Weight', 'وزن')}
                    value={m.weight}
                    on={(v) => patchRow(members, M, i, { weight: +v })}
                  />
                  <Field
                    data-priority=""
                    label={t('Priority (lower first)', 'اولویت (عدد کمتر، زودتر)')}
                    type="number"
                    min={0}
                    value={m.priority ?? 0}
                    on={(v) => patchRow(members, M, i, { priority: v === '' ? -1 : +v })}
                  />{' '}
                  <Disclosure className="record" summary={t('Member lane policy', 'سیاست مسیر عضو')}>
                    <Toggle
                      label={t('Custom lanes', 'مسیرهای اختصاصی')}
                      value={!!m.lanePolicy}
                      on={(on) =>
                        patchRow(
                          members,
                          M,
                          i,
                          on
                            ? {
                                inheritLanes: undefined,
                                lanePolicy: { active: 2, ready: 1, warm: 1, adaptive: false },
                              }
                            : { lanePolicy: undefined, inheritLanes: true },
                        )
                      }
                    />
                    {m.lanePolicy && (
                      <div className="stack">
                        {[
                          ['active', 'Active', 'فعال'],
                          ['ready', 'Ready', 'آماده'],
                          ['warm', 'Warm standby', 'ذخیره'],
                        ].map(([k, en, fa]) => (
                          <Field
                            key={k}
                            type="number"
                            min={k === 'warm' ? 0 : 1}
                            max={64}
                            value={m.lanePolicy[k]}
                            label={t(en, fa)}
                            on={(v) => patchRow(members, M, i, { lanePolicy: { ...m.lanePolicy, [k]: +v } })}
                          />
                        ))}
                        <Toggle
                          label={t('Adaptive', 'تطبیقی')}
                          value={m.lanePolicy.adaptive}
                          on={(adaptive) =>
                            patchRow(members, M, i, { lanePolicy: { ...m.lanePolicy, adaptive } })
                          }
                        />
                        <small>
                          {t(
                            'Ready ≤ active. Active + standby ≤ 64. Adaptive needs at least 2 active.',
                            'آماده تا سقف فعال، مجموع فعال و ذخیره تا ۶۴. تطبیقی حداقل دو مسیر فعال لازم دارد.',
                          )}
                        </small>
                      </div>
                    )}
                  </Disclosure>
                  <Icon
                    i={Trash2}
                    label={t('Remove member', 'حذف عضو')}
                    disabled={members.length === 1}
                    onClick={() => {
                      guard.mark();
                      M(members.filter((_, j) => j !== i));
                      if (!i) {
                        O(null);
                        C('');
                        G(null);
                        I(null);
                        setDirection(null);
                        setFamily(null);
                        U('');
                        choose('append');
                        accept(false);
                      }
                    }}
                  />
                </div>
              ))}
              <B
                icon={Plus}
                disabled={members.length >= ids.length}
                onClick={() => (
                  guard.mark(),
                  M([
                    ...members,
                    member(
                      ids.find((id) => !members.some((m) => m.peerId === id)),
                      members.length,
                    ),
                  ])
                )}
              >
                {t('Add member', 'افزودن عضو')}
              </B>
            </>
          ) : (
            <Empty
              title={t('No peer identities yet', 'هیچ همتایی ثبت نشده')}
              on={() => P(true)}
              action={t('Pair new node', 'اتصال سرور')}
            />
          )}
          {!pair && tie && (
            <small className="amber">
              {t(
                'Standby exits have equal priority. Set different values to choose a primary.',
                'اولویت خروجی‌ها یکسان است. برای تعیین خروجی اصلی مقادیر متفاوت انتخاب کنید.',
              )}
            </small>
          )}
          {feedback(/member|peer/i)}
          <h2>{t('Forwarded services', 'سرویس‌های هدایت‌شده')}</h2>
          {services.map((r, i) => {
            const u = (o) => patchRow(services, V, i, o);
            return (
              <div key={i} className="fields">
                {!pair && (
                  <>
                    <Field
                      label={t('Service', 'سرویس')}
                      value={r.kind}
                      opts={choices(['port', 'socks5', 'http_connect', 'mixed', 'split_dns'], fa)}
                      on={(kind) =>
                        u({
                          kind,
                          direction: undefined,
                          bind: kind === 'port' ? '' : '127.0.0.1',
                          protocols: serviceRules[kind] || ['tcp'],
                          targetPort: kind === 'port' ? 443 : undefined,
                        })
                      }
                    />
                    {r.kind === 'port' ? (
                      <Field
                        data-bind-choice=""
                        label={t('Bind IP', 'آدرس محلی')}
                        value={r.bind}
                        on={(bind) =>
                          u({
                            bind,
                            ...(bind !== '127.0.0.1' && r.direction === 'exit'
                              ? { direction: undefined }
                              : {}),
                          })
                        }
                        opts={[
                          [
                            '',
                            base?.services.some((o) => o.id === r.id && o.kind === 'port' && !o.bind)
                              ? t('All addresses · unchanged', 'همهٔ آدرس‌ها، بدون تغییر')
                              : t('Choose access', 'انتخاب دسترسی'),
                          ],
                          ['127.0.0.1', t('This server only', 'فقط همین سرور')],
                          [
                            '0.0.0.0',
                            t('All addresses · external access', 'همهٔ آدرس‌ها، برای ورود کاربران از بیرون'),
                          ],
                          ...(r.bind && !['127.0.0.1', '0.0.0.0'].includes(r.bind) ? [r.bind] : []),
                        ]}
                      />
                    ) : (
                      <>
                        <Field
                          label={t('Bind IP', 'آدرس محلی')}
                          value={r.bind}
                          disabled={['mixed', 'http_connect'].includes(r.kind)}
                          on={(bind) => u({ bind })}
                        />
                        <small dir="ltr">{r.protocols.join(' + ').toUpperCase()}</small>
                      </>
                    )}
                  </>
                )}
                <Disclosure className="record" summary={t('More options', 'گزینه‌های بیشتر')}>
                  {!pair && r.kind === 'port' && members.every((m) => m.role === 'entry') && (
                    <Toggle
                      label={t(
                        'Exit only · deliver locally without listening',
                        'فقط خروجی · تحویل محلی بدون شنود',
                      )}
                      value={r.direction === 'exit'}
                      on={(v) => u({ direction: v ? 'exit' : undefined, bind: '127.0.0.1' })}
                    />
                  )}
                  <Toggle
                    label="VIP"
                    value={r.class === 'vip'}
                    on={(v) => u({ class: v ? 'vip' : 'tunneled' })}
                  />
                </Disclosure>
                <Field
                  label={t('Listen port', 'پورت ورودی')}
                  type="number"
                  value={r.port}
                  on={(v) => u({ port: +v })}
                />
                {r.kind === 'port' && (
                  <>
                    {' '}
                    <Field
                      label={t('Target port', 'پورت هدف')}
                      type="number"
                      value={r.targetPort}
                      on={(v) => u({ targetPort: +v })}
                    />
                    <Field
                      label={t('Protocol', 'پروتکل')}
                      value={r.protocols?.join('+')}
                      opts={['tcp', 'udp', 'tcp+udp']}
                      on={(v) => u({ protocols: v.split('+') })}
                    />
                  </>
                )}
                {feedback(new RegExp('services?\\[' + i + '\\]|port|bind|protocol', 'i'))}

                <Icon
                  i={Trash2}
                  label={t('Remove port', 'حذف پورت')}
                  disabled={services.length === 1}
                  onClick={() => {
                    guard.mark();
                    V(services.filter((_, j) => i !== j));
                  }}
                />
              </div>
            );
          })}
          <B
            icon={Plus}
            onClick={() => {
              let n = 8443;
              while (services.some((s) => s.port === n || s.id === 'svc-' + n)) n++;
              guard.mark();
              V([...services, service(n)]);
            }}
          >
            {t('Add service', 'افزودن سرویس')}
          </B>
          {invalid && key && (
            <small className="amber">
              {t('Check the ID, unique members and ports.', 'شناسه، اعضا و پورت‌ها را بررسی کنید.')}
            </small>
          )}
        </>
      )}
      {step === 1 && (
        <>
          {pair && (
            <Field
              label={t('Carrier preset', 'پیش‌تنظیم حامل')}
              opts={choices(['custom', 'allweather', 'maxspeed', 'stealth', 'cdn'], fa)}
              value={stack}
              on={Stack}
            />
          )}
          <p>
            {pair
              ? t(
                  'Managed transports require a registered unit.',
                  'حامل‌های مدیریت‌شده نیاز به سرویس ثبت‌شده دارند.',
                )
              : t(
                  'New paths keep existing endpoints in order.',
                  'با افزودن مسیر جدید، ترتیب مسیرهای قبلی حفظ می‌شود.',
                )}
          </p>
          {!pair && prior.length > 0 && (
            <div className="fields">
              <Field
                data-path-mode=""
                label={t('Endpoint change', 'تغییر مسیر')}
                opts={[
                  ['append', t('Add as a new path', 'افزودن به‌عنوان مسیر جدید')],
                  ['replace', t('Replace current path', 'جایگزینی مسیر فعلی')],
                ]}
                value={mode}
                on={(v) => {
                  choose(v);
                  accept(false);
                }}
              />
              {replace && (
                <Field
                  label={t('Existing endpoint', 'مسیر موجود')}
                  value={slot}
                  opts={prior.map((e, i) => [
                    i,
                    i + 1 + ' · ' + fromEndpoint(e) + ' · ' + (e.portRange || e.ports?.join(',')),
                  ])}
                  on={(v) => {
                    selectSlot(+v);
                    accept(false);
                    C('');
                    O(null);
                    G(null);
                    I(null);
                    setDirection(null);
                    setFamily(null);
                    U('');
                  }}
                />
              )}
            </div>
          )}
          {!pair && peer?.id && (
            <CarrierTrials
              peer={peer.id}
              pick={(name, direction) => {
                guard.mark();
                Stack('custom');
                C(name);
                O(null);
                G(null);
                U('');
                I(null);
                accept(false);
                setFamily(null);
                setDirection(direction === 'reverse' ? 'inbound' : 'outbound');
                if (direction === 'reverse') addListener(name);
              }}
            />
          )}
          {pair && stack === 'custom' && (
            <div className="bar wrap">
              {['https', 'http2', 'masque']
                .filter((id) => !listeners.includes(id))
                .map((id) => (
                  <B key={id} onClick={() => addListener(id)}>
                    {t('Create listener', 'ساخت شنونده')} · {id}
                  </B>
                ))}
            </div>
          )}
          {adding && (
            <ListenerForm
              key={adding}
              carrier={adding}
              close={() => addListener(null)}
              done={async (res, name) => {
                addListener(null);
                version(res.version);
                await caps.refetch();
                C(name);
                O(null);
                guard.mark();
              }}
            />
          )}
          {pair && caps.error && <ErrorBox e={caps.error} retry={caps.refetch} />}
          {(!pair || stack === 'custom') && (
            <Catalog
              active={carrier}
              pair={pair}
              listeners={listeners}
              pick={(v) => {
                guard.mark();
                C(v);
                O(null);
                G(null);
                U('');
                accept(false);
                I(null);
                setDirection(null);
                setFamily(null);
              }}
            />
          )}
        </>
      )}
      {step === 2 && (
        <>
          <h2 dir="ltr">
            {pair && stack !== 'custom' ? optionLabel(stack, fa) : carrier.toUpperCase()} ·{' '}
            {t('Options', 'گزینه‌ها')}
          </h2>
          {pair ? (
            <>
              <Toggle label="PROXY protocol v2" value={proxy} on={Proxy} />
              {stack === 'custom' && carrier === 'udp' && opt('look')}
              {stack === 'custom' && carrier === 'kcp' && opt('kcp_fec')}
              <p>
                {t(
                  'Pairing signs the listener settings. After pairing, edit peer endpoints for transport-specific options.',
                  'تنظیمات شنونده امضا می‌شود. گزینه‌های هر حامل بعد از اتصال در ویرایش همتا در دسترس است.',
                )}
              </p>
            </>
          ) : (
            <>
              <div className="fields">
                <Field
                  label={t('Carrier port', 'پورت حامل')}
                  type="number"
                  value={port || ep?.ports?.[0] || 443}
                  on={U}
                />
                {(fields[carrier] || []).filter((k) => !advancedOptions.includes(k)).map(opt)}
                {feedback(/endpoint|options?|transport|carrier|port/i)}
              </div>
              <div className="fields">
                <Field
                  label={t('Port hopping range', 'بازهٔ پورت')}
                  value={hop}
                  placeholder="40000-40100"
                  on={G}
                />
                {hop && <Field label={t('Hop interval', 'فاصلهٔ پرش')} value={period} on={I} />}
              </div>
              <Disclosure className="record" summary={t('More options', 'گزینه‌های بیشتر')}>
                <div className="fields">
                  <Field
                    label={t('Address family', 'خانوادهٔ آدرس')}
                    value={family || ep?.family || 'any'}
                    opts={choices(['any', 'ipv4', 'ipv6'], fa)}
                    on={setFamily}
                  />
                  <Field
                    label={t('Direction', 'جهت')}
                    value={direction || ep?.direction || 'outbound'}
                    opts={choices(['outbound', 'inbound', 'both'], fa)}
                    on={setDirection}
                  />
                  {(fields[carrier] || []).filter((k) => advancedOptions.includes(k)).map(opt)}
                </div>
              </Disclosure>
              {badOption && (
                <p className="amber">
                  {t(
                    'Check the port range and mask. Text and TLS records are mutually exclusive.',
                    'بازه و ماسک را بررسی کنید. متن و TLS هم‌زمان مجاز نیستند.',
                  )}
                </p>
              )}
            </>
          )}
        </>
      )}
      {step === 3 && feedback(/lanes?|policy|fail|quota|routing/i)}
      {step === 3 &&
        (pair ? (
          <>
            <h2>{t('Pairing policy', 'سیاست اتصال')}</h2>
            <p>
              {t(
                'The pairing API creates listeners and a peer. Select a multi-carrier preset for redundancy. Lane targets and failover apply to independent tunnels after pairing.',
                'لینک، همتا و شنونده می‌سازد. برای افزونگی از چند حامل استفاده کنید. تنظیم مسیرها در تونل مستقل است.',
              )}
            </p>
            <Field
              label={t('Preset', 'الگو')}
              opts={choices(['custom', 'allweather', 'maxspeed', 'stealth', 'cdn'], fa)}
              value={stack}
              on={Stack}
            />
          </>
        ) : (
          <>
            <div className="fields">
              {[
                ['routing', 'Routing', 'مسیریابی', choices(['standby', 'balanced', 'low_latency'], fa)],
                ['profile', 'Profile', 'پروفایل', choices(['stable', 'low_latency', 'bulk'], fa)],
                ['targetActiveLanes', 'Active lanes', 'مسیرهای فعال'],
                ['warmStandbyLanes', 'Warm standby', 'آماده‌به‌کار'],
                ['minReadyLanes', 'Minimum ready', 'حداقل آماده'],
                ['maxTotalLanes', 'Maximum lanes', 'سقف مسیرها'],
                ['failoverAfterSeconds', 'Failover (s)', 'انتقال (ثانیه)'],
                ['failbackAfterSeconds', 'Auto-revert (s)', 'بازگشت (ثانیه)'],
                ['failoverLossPercent', 'Loss threshold (%)', 'آستانه افت (%)'],
              ].map(([k, en, per, opts]) => (
                <Field
                  key={k}
                  label={t(en, per)}
                  type="number"
                  value={policy[k]}
                  opts={opts}
                  on={(v) => L({ ...policy, [k]: opts ? v : +v })}
                />
              ))}
            </div>
            <Toggle
              label={t('Adaptive lanes', 'مسیرهای تطبیقی')}
              value={policy.adaptiveLanes}
              on={(v) => L({ ...policy, adaptiveLanes: v })}
            />
            {members.map((m, i) => (
              <Field
                key={i}
                label={m.peerId + ' · ' + t('Source IPs, comma separated', 'آدرس‌های مبدأ با ویرگول')}
                value={(m.sourceIPs || []).join(',')}
                on={(v) => patchRow(members, M, i, { sourceIPs: v ? v.split(',').map((a) => a.trim()) : [] })}
              />
            ))}
            <p>
              {t(
                'Global FEC is set in Config. KCP offers endpoint FEC. Check path MTU in Diagnostics.',
                'FEC سراسری در پیکربندی است. MTU را در عیب‌یابی بررسی کنید.',
              )}
            </p>
            {errors.map((v) => (
              <small className="red" key={v}>
                {v}
              </small>
            ))}
          </>
        ))}
      {step === 4 && (
        <>
          <h2>
            {label} · {optionLabel(pair ? topo : policy.routing, fa)}
          </h2>
          <p>
            {t('Review the exact requests below. ', 'درخواست‌های زیر را بررسی کنید. ')}
            {pair
              ? t('The remote node must return a signed reply.', 'پاسخ امضاشدهٔ سرور مقابل لازم است.')
              : update
                ? t(
                    'The peer update and tunnel write are separate operations. Match the remote listener first.',
                    'تغییر همتا و تونل جدا اجرا می‌شوند. تنظیمات مقصد را هماهنگ کنید.',
                  )
                : null}
          </p>
          {!pair &&
            !update &&
            members.length === 1 &&
            ['entry', 'exit'].includes(members[0].role) &&
            services.length === 1 &&
            services[0].kind === 'port' &&
            services[0].class !== 'vip' && (
              <SharedReview
                setOpen={setSharedOpen}
                onCommitted={guard.clear}
                key={JSON.stringify(independent)}
                draft={independent}
                editing={!!base}
              />
            )}
          {!pair && !base && (
            <Disclosure className="handoff" open summary={t('Configure both ends', 'تنظیم هر دو سمت')}>
              <p>
                {t(
                  'Use the same ID on both nodes. On the other panel, choose Create tunnel → Existing peers → Import counterpart settings. Paste this JSON and review the local ports. The tunnel stays in starting until both nodes authorize it.',
                  'شناسه تونل باید یکسان باشد. در پنل دیگر از ساخت تونل، همتاهای موجود و ورود تنظیمات سمت مقابل استفاده کنید. JSON زیر را وارد کنید و پورت‌ها را بررسی کنید.',
                )}
              </p>
              <Mirror text={JSON.stringify(counterpart, null, 2)} />
            </Disclosure>
          )}
          {base && <Diff before={before} after={{ ...before, ...patch }} />}
          {!pair &&
            services.map((s) => (
              <small key={s.id} dir="ltr">
                {s.direction === 'exit' ? t('Exit · no listener', 'خروجی · بدون شنونده') : s.bind || '*'} ·{' '}
                {s.port} · {s.protocols.join('+')}
              </small>
            ))}
          {update && <Diff before={replace ? existing : {}} after={endpoint} />}
          {update && replace && (
            <>
              <small className="amber">
                {t('Affected tunnels', 'تونل‌های تحت تأثیر')} · {affected.join(', ') || '—'}
              </small>
              <Toggle
                label={t('Confirm endpoint replacement', 'جایگزینی مسیر را تأیید می‌کنم')}
                value={accepted}
                on={accept}
                disabled={peerApplied}
              />
            </>
          )}
          {peerApplied && (
            <>
              <Dot>{t('Peer saved', 'همتا ذخیره شد')}</Dot>
              <small className="amber">
                {t(
                  'Tunnel pending. Continue retries only the tunnel.',
                  'تونل ذخیره نشده است. ادامه فقط تونل را دوباره می‌فرستد.',
                )}
              </small>
            </>
          )}
          <B
            icon={Bookmark}
            disabled={saved}
            onClick={() => {
              save(
                [
                  { name: label, pair, topo, carrier, stack, policy, services, members },
                  ...templates.filter((v) => v.name !== label),
                ].slice(0, 30),
              );
              Z(true);
            }}
          >
            {saved
              ? t('Template saved', 'الگو ذخیره شد')
              : t('Save routing template', 'ذخیره الگوی مسیریابی')}
          </B>
          <p>
            {t('The server checks these changes without saving.', 'سرور تغییرات را بدون ذخیره بررسی می‌کند.')}
          </p>
          {checked && <Dot>{t('Preflight passed', 'بررسی موفق')}</Dot>}
          {issues.map((v, i) => (
            <small key={i} className="amber">
              {v.path} {v.message}
            </small>
          ))}
        </>
      )}
      <Mirror text={mirror} />
      <ErrorBox e={job.err} />
      {!sharedOpen && (
        <div className="actions stickyfoot">
          <B disabled={job.busy} onClick={() => (step && !peerApplied ? move(step - 1) : cancel())}>
            {!step || peerApplied ? t('Cancel', 'انصراف') : t('Back', 'بازگشت')}
          </B>
          {step < 4 ? (
            <B
              kind="primary"
              disabled={
                (!step && invalid) ||
                (step === 1 && restricted) ||
                (step === 2 && badOption) ||
                (step === 3 && !!errors.length)
              }
              onClick={() => move(step + 1)}
            >
              {t('Continue', 'ادامه')}
            </B>
          ) : (
            <>
              <B
                disabled={job.busy || !reqs.length || peerApplied}
                onClick={() =>
                  job.run(async () => {
                    setPreviewing(true);
                    try {
                      await validate();
                    } finally {
                      setPreviewing(false);
                    }
                  })
                }
              >
                {t('Validate', 'اعتبارسنجی')}
              </B>
              <B
                kind="primary"
                disabled={!checked || job.busy || !reqs.length || !!(update && replace && !accepted)}
                onClick={() => job.run(apply)}
              >
                {peerApplied
                  ? t('Continue', 'ادامه')
                  : pair
                    ? t('Create pairing link', 'ساخت لینک')
                    : base
                      ? t('Apply changes', 'اعمال تغییرات')
                      : t('Create & start', 'ایجاد و شروع')}
              </B>
            </>
          )}
        </div>
      )}
    </Modal>
  );
}
