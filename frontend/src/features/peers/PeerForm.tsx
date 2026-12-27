import { useState, type FormEvent } from 'react';
import { validId, idHint, newMask } from '@/shared/drafts';
import { fields, fingerprints, looks, peerCarrier, peerModes as transports } from '@/shared/catalog';
import type { Schemas } from '@/shared/api/client';
import { usePanelText } from '@/shared/i18n/panelText';
import { useI18n } from '@/shared/i18n/useI18n';
import { Button, Field, Input, Select } from '@/shared/ui';

type Peer = Schemas['Peer'];
type Endpoint = Schemas['Endpoint'];

interface EndpointDraft {
  base?: Endpoint;
  family?: Endpoint['family'];
  hopInterval?: string;
  ca?: string;
  options?: Record<string, unknown>;
  reveal?: boolean;
  transport: string;
  /** A list ("9443, 2083") or a range ("40000-40099"). */
  ports: string;
  sni: string;
  /** ws path, grpc service or quic ALPN; other transports have none. */
  extra: string;
  direction: Direction;
}

type Direction = 'outbound' | 'inbound' | 'both';
const directions: Direction[] = ['outbound', 'inbound', 'both'];

const extraOption: Record<string, string | undefined> = Object.fromEntries(
  transports.map((id) => [
    id,
    fields[peerCarrier(id)]?.find((k) => ['path', 'domain', 'service', 'alpn', 'look'].includes(k)),
  ]),
);
const extraKeys = new Set(Object.values(extraOption));

const extraPlaceholder: Record<string, string | undefined> = {
  https: '/marmot',
  http2: '/marmot',
  grpc: 'marmot.Tunnel',
  quic: 'h3',
  quicv2: 'h3',
  dns: 'example.com',
  udp: 'srtp',
};

const usesTLS = (t: string) => fields[peerCarrier(t)]?.includes('sni') ?? false;

function optionString(e: Endpoint, key: string | undefined): string {
  const v = key ? e.options?.[key] : undefined;
  return typeof v === 'string' ? v : '';
}

function toDraft(e: Endpoint): EndpointDraft {
  return {
    base: e,
    family: e.family,
    hopInterval: e.hopInterval,
    ca: optionString(e, 'ca_pem'),
    transport:
      e.transport === 'http2' && e.options?.tls === false
        ? 'h2c'
        : e.transport === 'ws' && e.options?.tls === false
          ? 'ws-plain'
          : e.transport === 'kcp' && e.options?.kcp_fec === true
            ? 'kcp-fec'
            : e.transport,
    ports: e.portRange ?? (e.ports ?? []).join(', '),
    sni: optionString(e, 'sni'),
    extra: optionString(e, extraOption[e.transport]),
    direction: e.direction,
  };
}

function fromDraft(d: EndpointDraft): Endpoint {
  const base = d.base;
  if (base && !d.options && JSON.stringify({ ...d, reveal: undefined }) === JSON.stringify(toDraft(base)))
    return base;
  const transport =
    d.transport === 'h2c'
      ? 'http2'
      : d.transport === 'ws-plain'
        ? 'ws'
        : d.transport === 'kcp-fec'
          ? 'kcp'
          : d.transport;
  // Keep options this form does not edit; drop path/service/alpn of
  // another transport so a changed transport carries none of them.
  const options: Record<string, unknown> = Object.fromEntries(
    Object.entries(base && toDraft(base).transport === d.transport ? (base.options ?? {}) : {}).filter(
      ([k]) => !extraKeys.has(k),
    ),
  );
  if (transport === 'http2') {
    if (d.transport === 'h2c') options.tls = false;
    else if (options.tls === false) delete options.tls;
  }
  Object.assign(options, d.options);
  for (const k of Object.keys(options))
    if (options[k] === '' || options[k] === undefined) Reflect.deleteProperty(options, k);
  if (transport === 'ws') options.tls = d.transport === 'ws';
  if (transport === 'kcp') options.kcp_fec = d.transport === 'kcp-fec';
  if (fields[peerCarrier(d.transport)]?.includes('ca_pem')) {
    if (d.ca?.trim()) options.ca_pem = d.ca.trim();
    else delete options.ca_pem;
  }
  if (d.sni && usesTLS(d.transport)) options.sni = d.sni;
  else delete options.sni;
  const extraKey = extraOption[d.transport];
  if (extraKey && d.extra) options[extraKey] = d.extra;
  const range = /^\s*(\d{1,5})\s*-\s*(\d{1,5})\s*$/.exec(d.ports);
  return {
    transport,
    direction: d.direction,
    family: d.family ?? base?.family ?? 'any',
    ...(range
      ? {
          portRange: `${range[1]}-${range[2]}`,
          ...(d.hopInterval ? { hopInterval: d.hopInterval } : {}),
        }
      : {
          ports: d.ports
            .split(/[,\s]+/)
            .filter(Boolean)
            .map(Number),
        }),
    ...(Object.keys(options).length ? { options } : {}),
  };
}

/** Add or edit a peer by hand. Editing keeps the id (renaming = re-adding). */
export function PeerForm({
  initial,
  busy,
  onSubmit,
  onCancel,
  mark,
}: {
  initial?: Peer;
  busy: boolean;
  onSubmit: (p: Peer) => void;
  onCancel: () => void;
  mark?: () => void;
}) {
  const { m, locale } = useI18n();
  const pt = usePanelText(locale);
  const extraLabel = (t: string) =>
    t === 'grpc' ? m.peers.grpcService : t === 'quic' || t === 'quicv2' ? m.peers.quicAlpn : m.peers.wsPath;
  const [id, setId] = useState(initial?.id ?? '');
  const [publicKey, setPublicKey] = useState(initial?.publicKey ?? '');
  const [weight, setWeight] = useState(String(initial?.weight ?? 1));
  const [quotaGb, setQuotaGb] = useState(
    initial?.quotaBytes ? String(Number((initial.quotaBytes / 1e9).toFixed(2))) : '',
  );
  const [rateMbps, setRateMbps] = useState(
    initial?.rateBps ? String(Number(((initial.rateBps * 8) / 1e6).toFixed(1))) : '',
  );
  const [sources, setSources] = useState((initial?.sourceIPs ?? []).join(', '));
  const [pool, setPool] = useState((initial?.ipv4Pool ?? []).join(', '));
  const [pool6, setPool6] = useState((initial?.ipv6Pool ?? []).join(', '));
  const [endpoints, setEndpoints] = useState<EndpointDraft[]>((initial?.endpoints ?? []).map(toDraft));

  const [capsChanged, setCapsChanged] = useState({ quota: false, rate: false });
  const [touched, touch] = useState(false);
  const submit = (e: FormEvent) => {
    e.preventDefault();
    if (!validId(id)) return;
    if (!touched && initial) {
      onSubmit(initial);
      return;
    }
    const ipv6Pool = pool6.split(/[,\s]+/).filter(Boolean);
    const parsedQuota = Number(quotaGb);
    const parsedRate = Number(rateMbps);
    onSubmit({
      id,
      publicKey: publicKey.trim(),
      weight: Number(weight) || 1,
      ...(!capsChanged.quota && initial?.quotaBytes
        ? { quotaBytes: initial.quotaBytes }
        : parsedQuota > 0
          ? { quotaBytes: Math.round(parsedQuota * 1e9) }
          : {}),
      ...(!capsChanged.rate && initial?.rateBps
        ? { rateBps: initial.rateBps }
        : parsedRate > 0
          ? { rateBps: Math.round((parsedRate * 1e6) / 8) }
          : {}),
      sourceIPs: sources.split(/[,،\s]+/).filter(Boolean),
      ipv4Pool: pool.split(/[,\s]+/).filter(Boolean),
      ...(ipv6Pool.length ? { ipv6Pool } : {}),
      ...(initial?.ipv6Subnet ? { ipv6Subnet: initial.ipv6Subnet } : {}),
      endpoints: endpoints.map(fromDraft),
    });
  };
  const setEp = (i: number, patch: Partial<EndpointDraft>) => {
    touch(true);
    mark?.();
    setEndpoints(endpoints.map((d, n) => (n === i ? { ...d, ...patch } : d)));
  };

  return (
    <form
      onSubmit={submit}
      onChangeCapture={() => {
        touch(true);
        mark?.();
      }}
      className="space-y-3"
    >
      <div className="grid gap-3 sm:grid-cols-[2fr_1fr]">
        <Field label={m.peers.id}>
          <Input
            ltr
            required
            pattern="[a-z0-9][a-z0-9\-]{0,62}"
            disabled={!!initial}
            name="peer-id"
            aria-invalid={!!id && !validId(id)}
            value={id}
            onChange={(e) => {
              setId(e.target.value);
            }}
          />
          {id && !validId(id) && <small className="red">{idHint(locale === 'fa')}</small>}
        </Field>
        <Field label={m.peers.weight}>
          <Input
            ltr
            type="number"
            min={1}
            max={100}
            value={weight}
            onChange={(e) => {
              setWeight(e.target.value);
            }}
          />
        </Field>
      </div>
      <Field
        label={locale === 'fa' ? 'IPهای مبدأ این سرور برای اتصال به همتا' : 'Local source IPs for this peer'}
        hint={
          locale === 'fa'
            ? 'آدرس‌های همین سرور را با ویرگول جدا کنید. برای هر خانواده خالی، تنظیم پیش‌فرض نود اعمال می‌شود.'
            : 'Separate local addresses with commas. Each omitted IP family uses node defaults.'
        }
      >
        <Input
          ltr
          name="peer-sources"
          value={sources}
          onChange={(e) => {
            setSources(e.target.value);
          }}
        />
      </Field>
      <Field label={m.peers.publicKey}>
        <Input
          ltr
          required
          placeholder="ed25519:…"
          name="peer-key"
          value={publicKey}
          onChange={(e) => {
            setPublicKey(e.target.value);
          }}
        />
      </Field>
      <div className="grid gap-3 sm:grid-cols-2">
        <Field label={m.peers.ipv4Pool} hint={m.peers.ipv4Hint}>
          <Input
            ltr
            name="peer-address"
            value={pool}
            onChange={(e) => {
              setPool(e.target.value);
            }}
          />
        </Field>
        <Field label={m.peers.ipv6Pool} hint={m.peers.ipv4Hint}>
          <Input
            ltr
            value={pool6}
            onChange={(e) => {
              setPool6(e.target.value);
            }}
          />
        </Field>
      </div>
      <div className="grid gap-3 sm:grid-cols-2">
        <Field label={pt.routing.colQuotaGb}>
          <Input
            ltr
            type="number"
            min={0}
            step="any"
            placeholder="0 (Unlimited)"
            value={quotaGb}
            onChange={(e) => {
              setCapsChanged({ ...capsChanged, quota: true });
              setQuotaGb(e.target.value);
            }}
          />
        </Field>
        <Field label={pt.routing.colRateMbps}>
          <Input
            ltr
            type="number"
            min={0}
            step="any"
            placeholder="0 (Unlimited)"
            value={rateMbps}
            onChange={(e) => {
              setCapsChanged({ ...capsChanged, rate: true });
              setRateMbps(e.target.value);
            }}
          />
        </Field>
      </div>
      <fieldset className="space-y-2">
        <legend className="text-sm font-medium">{m.peers.endpoints}</legend>
        {endpoints.length === 0 && <p className="text-xs text-stone-500">{m.peers.inboundOnly}</p>}
        {endpoints.map((d, i) => (
          <div key={i} className="grid items-end gap-2 sm:grid-cols-[7rem_8rem_1fr_1fr_1fr_auto]">
            <Field label={m.peers.transport}>
              <Select
                name="peer-transport"
                value={d.transport}
                onChange={(e) => {
                  const next = e.target.value;
                  setEp(i, {
                    transport: next,
                    ca: '',
                    sni: '',
                    options: undefined,
                    extra: extraOption[next] === extraOption[d.transport] ? d.extra : '',
                  });
                }}
              >
                {transports.map((t) => (
                  <option key={t} value={t}>
                    {t === 'ws' ? 'WSS' : t === 'ws-plain' ? 'WS' : t === 'kcp-fec' ? 'KCP + FEC' : t}
                  </option>
                ))}
              </Select>
            </Field>
            <Field label={m.peers.endpointPorts}>
              <Input
                ltr
                required
                placeholder="9443, 2083 · 40000-40099"
                name="peer-ports"
                value={d.ports}
                onChange={(e) => {
                  setEp(i, { ports: e.target.value });
                }}
              />
            </Field>
            <Field label={m.peers.sni}>
              <Input
                ltr
                disabled={!usesTLS(d.transport)}
                value={d.sni}
                onChange={(e) => {
                  setEp(i, { sni: e.target.value });
                }}
              />
            </Field>
            <Field label={d.transport === 'udp' ? 'UDP look' : extraLabel(d.transport)}>
              {d.transport === 'udp' ? (
                <Select
                  value={d.extra}
                  onChange={(e) => {
                    setEp(i, { extra: e.target.value });
                  }}
                >
                  {looks.map((v) => (
                    <option key={v} value={v}>
                      {v || '—'}
                    </option>
                  ))}
                </Select>
              ) : (
                <Input
                  ltr
                  disabled={!extraOption[d.transport]}
                  placeholder={extraPlaceholder[d.transport] ?? '/'}
                  value={d.extra}
                  onChange={(e) => {
                    setEp(i, { extra: e.target.value });
                  }}
                />
              )}
            </Field>
            <details className="record">
              <summary>{locale === 'fa' ? 'گزینه‌های بیشتر' : 'More options'}</summary>
              <Field label={m.peers.direction}>
                <Select
                  value={d.direction}
                  onChange={(e) => {
                    setEp(i, { direction: e.target.value as Direction });
                  }}
                >
                  {directions.map((v) => (
                    <option key={v} value={v}>
                      {m.peers.directions[v]}
                    </option>
                  ))}
                </Select>
              </Field>

              <Field label={locale === 'fa' ? 'خانوادهٔ آدرس' : 'Address family'}>
                <Select
                  value={d.family ?? 'any'}
                  onChange={(e) => {
                    setEp(i, { family: e.target.value as Endpoint['family'] });
                  }}
                >
                  {['any', 'ipv4', 'ipv6'].map((v) => (
                    <option key={v}>{v}</option>
                  ))}
                </Select>
              </Field>
              {d.ports.includes('-') && (
                <Field label={locale === 'fa' ? 'فاصلهٔ پرش' : 'Hop interval'}>
                  <Input
                    ltr
                    placeholder="30s"
                    value={d.hopInterval ?? ''}
                    onChange={(e) => {
                      setEp(i, { hopInterval: e.target.value });
                    }}
                  />
                </Field>
              )}
              {(fields[peerCarrier(d.transport)] || [])
                .filter((k) => !extraKeys.has(k) && !['sni', 'ca_pem', 'kcp_fec'].includes(k))
                .map((k) => {
                  const value =
                    d.options && k in d.options
                      ? d.options[k]
                      : d.base && toDraft(d.base).transport === d.transport
                        ? d.base.options?.[k]
                        : undefined;
                  const set = (v: unknown) => {
                    setEp(i, { options: { ...d.options, [k]: v } });
                  };
                  const bool = ['tls', 'datagrams', 'text', 'tls_record', 'chameleon', 'frag_sni'].includes(
                    k,
                  );
                  const num = ['pad_max', 'frag_bytes'].includes(k);
                  const fa = locale === 'fa';
                  return (
                    <div key={k}>
                      <Field label={k}>
                        {k === 'fingerprint' ? (
                          <Select
                            value={typeof value === 'string' ? value : ''}
                            onChange={(e) => {
                              set(e.target.value);
                            }}
                          >
                            {['', ...fingerprints].map((fp) => (
                              <option key={fp}>{fp}</option>
                            ))}
                          </Select>
                        ) : bool ? (
                          <input
                            type="checkbox"
                            checked={value == null ? k === 'datagrams' : !!value}
                            onChange={(e) => {
                              set(e.target.checked);
                            }}
                          />
                        ) : (
                          <Input
                            ltr
                            autoComplete="new-password"
                            type={k === 'mask' && !d.reveal ? 'password' : num ? 'number' : 'text'}
                            value={
                              typeof value === 'number' || typeof value === 'string' ? String(value) : ''
                            }
                            onChange={(e) => {
                              set(num && e.target.value ? Number(e.target.value) : e.target.value);
                            }}
                          />
                        )}
                      </Field>
                      {k === 'mask' && (
                        <>
                          <small>{fa ? 'در دو سمت یکسان' : 'Use the same value at both ends'}</small>
                          <button
                            type="button"
                            className="btn"
                            onClick={() => {
                              setEndpoints(
                                endpoints.map((v, j) => (i === j ? { ...d, reveal: !d.reveal } : v)),
                              );
                            }}
                          >
                            {d.reveal ? (fa ? 'پنهان' : 'Hide') : fa ? 'نمایش' : 'Show'}
                          </button>
                          <button
                            type="button"
                            className="btn"
                            onClick={() => {
                              set(newMask());
                            }}
                          >
                            {fa ? 'ساخت تصادفی' : 'Generate'}
                          </button>
                        </>
                      )}
                    </div>
                  );
                })}

              {fields[peerCarrier(d.transport)]?.includes('ca_pem') && (
                <label className="sm:col-span-full">
                  CA (PEM)
                  <textarea
                    dir="ltr"
                    className="w-full font-mono text-xs"
                    value={d.ca ?? ''}
                    onChange={(e) => {
                      setEp(i, { ca: e.target.value });
                    }}
                  />
                </label>
              )}
            </details>{' '}
            <Button
              variant="ghost"
              onClick={() => {
                touch(true);
                mark?.();
                setEndpoints(endpoints.filter((_, n) => n !== i));
              }}
            >
              {m.common.delete}
            </Button>
          </div>
        ))}
        <Button
          data-testid="add-endpoint"
          variant="secondary"
          onClick={() => {
            touch(true);
            mark?.();
            setEndpoints([
              ...endpoints,
              { transport: 'tls', ports: '', sni: '', extra: '', direction: 'outbound' },
            ]);
          }}
        >
          {m.peers.addEndpoint}
        </Button>
      </fieldset>
      <div className="flex gap-2">
        <Button type="submit" busy={busy}>
          {m.common.save}
        </Button>
        <Button variant="secondary" onClick={onCancel}>
          {m.common.cancel}
        </Button>
      </div>
    </form>
  );
}
