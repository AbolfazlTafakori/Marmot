import { useState } from 'react';
import { Check } from 'lucide-react';
import {
  usePanel,
  B,
  Mirror,
  Modal,
  Field,
  ErrorBox,
  Toggle,
  useTask,
  usePref,
  get,
  command,
  esc,
  demo,
  useGet,
  editWithVersion,
} from './kit';
import { count, omit } from './format';
import { looks, fields, fingerprints, alias, fromEndpoint, pairAllowed } from '@/shared/catalog';
import { validId, newMask, requestKey, useDraft } from '@/shared/drafts';
import { draftFromTunnel, validateTunnelDraft } from '@/features/tunnels/tunnelFormMapper';
import { Pair } from './PairDialogs';
import { peerBody } from './peerBody';
import { clean, member, normalize, service } from './wizardModel';
import { EndpointsStep } from './EndpointsStep';
import { CarrierStep } from './CarrierStep';
import { OptionsStep } from './OptionsStep';
import { ReliabilityStep } from './ReliabilityStep';
import { ReviewStep } from './ReviewStep';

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
      base ? base.services.map((s) => omit(s, 'quotaBytes', 'rateBps')) : [service(8443)],
    );
  const services = draftServices.map(normalize);
  const [policy, L] = useState(() => {
    return base
      ? omit(draftFromTunnel(base), 'name', 'members')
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
      ? { ...draftFromTunnel(base), services: base.services.map((s) => omit(s, 'quotaBytes', 'rateBps')) }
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
  const w = {
    C,
    G,
    H,
    I,
    K,
    L,
    M,
    N,
    O,
    P,
    R,
    Stack,
    T,
    U,
    V,
    Z,
    accept,
    accepted,
    addListener,
    adding,
    affected,
    applyCounterpart,
    badOption,
    base,
    before,
    caps,
    carrier,
    checked,
    choose,
    counterpart,
    direction,
    endpoint,
    ep,
    errors,
    existing,
    fa,
    family,
    feedback,
    guard,
    hop,
    host,
    id,
    ids,
    independent,
    invalid,
    issues,
    key,
    label,
    listeners,
    loadError,
    members,
    mode,
    opt,
    pair,
    paste,
    patch,
    patchRow,
    peer,
    peerApplied,
    period,
    policy,
    port,
    prior,
    proxy,
    remote,
    remoteJSON,
    replace,
    save,
    saved,
    selectSlot,
    services,
    setDirection,
    setFamily,
    setSharedOpen,
    slot,
    stack,
    t,
    templates,
    tie,
    topo,
    update,
    version,
  };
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
      {step === 0 && <EndpointsStep w={w} />}
      {step === 1 && <CarrierStep w={w} />}
      {step === 2 && <OptionsStep w={w} />}
      {step === 3 && <ReliabilityStep w={w} />}
      {step === 4 && <ReviewStep w={w} />}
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
