import { readOpenVPN } from './openvpn';
import { useEffect, useState } from 'react';
import QRCode from 'qrcode';
import { useMutation, useQuery } from '@tanstack/react-query';
import { api, call, type Schemas } from '@/shared/api/client';
import { ErrorMessage, Loading } from '@/shared/ui';

type Props = { name: string; fa: boolean };
type RecordView = Schemas['UnitProfile'];
type Fields = RecordView['profile'];

/** Kernel links. key: the identifier each needs or accepts; port: carried in UDP. */
const KERNEL_MODES: Record<string, { key?: 'required' | 'optional'; port?: boolean }> = {
  gre: {},
  xgre: { key: 'required' },
  ip6gre: {},
  'gre-ecmp': { key: 'required' },
  'xgre-ipip': { key: 'required' },
  gretap: { key: 'optional' },
  ip6gretap: { key: 'optional' },
  erspan: { key: 'required' },
  ip6erspan: { key: 'required' },
  ipip: {},
  sit: {},
  '6to4': {},
  '6to4-gre': {},
  '6to4-ipip': {},
  isatap: {},
  ip4ip6: {},
  ip6ip6: {},
  'fou-gre': { key: 'optional', port: true },
  'fou-ipip': { port: true },
  'gue-ipip': { port: true },
  bareudp: { port: true },
  vxlan: { key: 'required', port: true },
  geneve: { key: 'required', port: true },
  l2tpv3: { key: 'required', port: true },
  eoip: { key: 'required' },
  etherip: {},
  ipsec: { key: 'required', port: true },
  'ipsec-udp': { key: 'required', port: true },
};

export function UnitEditor({ name, fa }: Props) {
  const [open, setOpen] = useState(false);
  return (
    <>
      <button
        type="button"
        className="rounded border px-3 py-1"
        aria-expanded={open}
        onClick={() => {
          setOpen(!open);
        }}
      >
        {open ? (fa ? 'بستن' : 'Close') : fa ? 'پروفایل' : 'Profile'}
      </button>
      {open && <LoadProfile name={name} fa={fa} />}
    </>
  );
}

function LoadProfile({ name, fa }: Props) {
  const query = useQuery({
    queryKey: ['unit-profile', name],
    queryFn: () => call(api.GET('/system/units/{name}/profile', { params: { path: { name } } })),
    refetchOnWindowFocus: false,
    retry: false,
    gcTime: 0,
  });
  return (
    <div className="w-full">
      {query.error ? (
        <ErrorMessage error={query.error} />
      ) : query.data ? (
        <Editor key={name} name={name} fa={fa} initial={query.data} />
      ) : (
        <Loading />
      )}
    </div>
  );
}

export function Editor({
  name,
  fa,
  initial,
  stage,
}: Props & { initial: RecordView; stage?: (v: RecordView) => void }) {
  const datagram = name.startsWith('marmot-shabdiz@');
  const kernel = name.startsWith('marmot-kernel@');
  const awg = name.startsWith('marmot-awg@');
  const openvpn = name.startsWith('marmot-openvpn@');
  const naive = name.startsWith('marmot-naive@');
  const vpn = awg || openvpn;
  const tun = kernel || vpn || name.startsWith('marmot-tun@');
  const carrier = !tun && !datagram && !naive;
  const blank: Fields = {
    mode: datagram
      ? 'shabdiz-udp'
      : naive
        ? 'naive-server'
        : kernel
          ? 'gre'
          : awg
            ? 'awg'
            : openvpn
              ? 'openvpn-udp'
              : tun
                ? 'tun'
                : 'xhttp',
    role: 'client',
    addr: '',
    ...(tun && !vpn && !kernel ? { mtu: 1400 } : {}),
  };
  const [draft, setDraft] = useState<RecordView>(
    initial.revision ? initial : { revision: '', profile: blank },
  );
  const form = draft.profile;
  const exportable =
    (awg && form.role === 'client' && (form.mode === 'awg' || form.mode === 'wireguard')) ||
    (carrier &&
      form.role === 'server' &&
      (form.mode === 'reality' || form.mode === 'vision' || form.mode === 'xhttp'));
  const [importState, setImportState] = useState<'reading' | 'ok' | 'failed'>();
  async function importSettings(file: File) {
    setImportState('reading');
    try {
      if (file.size > 16384) throw new Error();
      const profile = readOpenVPN(await file.text());
      save.reset();
      setDraft({ revision: draft.revision, profile });
      setImportState('ok');
    } catch {
      setImportState('failed');
    }
  }
  const save = useMutation({
    mutationFn: () =>
      call(api.PUT('/system/units/{name}/profile', { params: { path: { name } }, body: draft })),
    onSuccess: (result) => {
      setDraft(result);
    },
  });
  function update(patch: Partial<Fields>) {
    if (
      form.mode === 'direct-masque' &&
      patch.local !== undefined &&
      patch.local.includes(':') !== (form.local ?? '').includes(':')
    )
      patch.mtu = patch.local.includes(':') ? 1280 : 1150;
    save.reset();
    const next = { ...draft, profile: { ...form, ...patch } };
    setDraft(next);
    stage?.(next);
  }
  const field = (
    key: Exclude<keyof Fields, 'tlsCrypt' | 'psk' | 'reverse'>,
    en: string,
    ir: string,
    hint = '',
    required = true,
  ) => (
    <label className="grid gap-1">
      {fa ? ir : en}
      <input
        className="rounded border bg-transparent p-2"
        dir="ltr"
        type={
          key === 'id'
            ? 'password'
            : ['mtu', 'keepalive', 'greKey', 'kernelPort'].includes(key)
              ? 'number'
              : 'text'
        }
        autoComplete={key === 'id' ? 'new-password' : 'off'}
        required={required}
        placeholder={hint}
        value={form[key] ?? ''}
        onChange={(e) => {
          update({
            [key]: ['mtu', 'keepalive', 'greKey', 'kernelPort'].includes(key)
              ? Number(e.target.value) || (key === 'mtu' ? undefined : 0)
              : e.target.value,
          });
        }}
      />
    </label>
  );
  const server = form.role === 'server';
  const direct = form.mode.startsWith('direct-');
  const body = (
    <form
      className="space-y-3 rounded-lg border p-3"
      onSubmit={(e) => {
        e.preventDefault();
        if (!stage && !save.isPending && importState !== 'reading') save.mutate();
      }}
    >
      <p>
        {fa
          ? 'ذخیره، اتصال فعال را تغییر نمی‌دهد. برای اعمال، سرویس را شروع یا دوباره راه‌اندازی کنید.'
          : 'Changes apply on the next service start or restart.'}
      </p>
      <fieldset disabled={save.isPending || importState === 'reading'} className="grid gap-3 md:grid-cols-2">
        {openvpn && !stage && (
          <div className="space-y-2 md:col-span-2">
            <label>
              {fa ? 'خواندن تنظیمات شبکهٔ OpenVPN' : 'Import OpenVPN network settings'}
              <input
                type="file"
                accept=".ovpn,.conf"
                className="block"
                onChange={(e) => {
                  const file = e.target.files?.[0];
                  e.target.value = '';
                  if (file) void importSettings(file);
                }}
              />
            </label>
            <p>
              {fa
                ? 'فقط پروفایل نقطه‌به‌نقطهٔ بدون کلید و اسکریپت. فایل روی مرورگر خوانده می‌شود و جای پیش‌نویس را می‌گیرد.'
                : 'Local network-only point-to-point file. Replaces this draft. Keys and scripts are rejected.'}
            </p>
            {importState === 'failed' && (
              <p role="alert">
                {fa ? 'فایل پشتیبانی نمی‌شود. پیش‌نویس تغییر نکرد.' : 'Unsupported file. Draft unchanged.'}
              </p>
            )}
            {importState === 'ok' && (
              <p role="status">
                {fa ? 'پیش‌نویس را پیش از ذخیره بررسی کنید.' : 'Review the draft before saving.'}
              </p>
            )}
          </div>
        )}
        {tun && !vpn && !kernel && (
          <label>
            {fa ? 'روش' : 'Mode'}{' '}
            <select
              value={form.mode}
              onChange={(e) => {
                const mode = e.target.value;
                update({
                  mode,
                  addr: '',
                  mtu: mode === 'direct-masque' && !form.local?.includes(':') ? 1150 : 1400,
                });
              }}
            >
              <option value="tun">Local TCP</option>
              <option value="direct-ws">Direct WebSocket</option>
              <option value="direct-tls">Direct TLS</option>
              <option value="direct-masque">Direct MASQUE (IPv4 / IPv6)</option>
            </select>
          </label>
        )}
        {(!tun || openvpn) && (
          <label>
            {fa ? 'روش' : 'Mode'}{' '}
            <select
              value={form.mode}
              onChange={(e) => {
                update({ mode: e.target.value, path: '' });
              }}
            >
              {datagram ? (
                <>
                  <option value="shabdiz-udp">Shabdiz UDP</option>
                  <option value="shabdiz-tcp">Shabdiz TCP</option>
                </>
              ) : openvpn ? (
                <>
                  <option value="openvpn-udp">OpenVPN UDP</option>
                  <option value="openvpn-tcp">OpenVPN TCP</option>
                </>
              ) : (
                <>
                  {naive ? (
                    <>
                      <option value="naive-server">Naive server</option>
                      <option value="naive-client">Naive client</option>
                    </>
                  ) : (
                    <>
                      <option value="xhttp">XHTTP</option>
                      <option value="vision">Vision</option>
                      <option value="reality">Reality</option>
                    </>
                  )}
                </>
              )}
            </select>
          </label>
        )}
        <label>
          {fa ? 'نقش' : 'Role'}{' '}
          <select
            value={form.role}
            onChange={(e) => {
              update({ role: e.target.value, source: '', addr: '', peer: '', keepalive: undefined });
            }}
          >
            <option value="client">{fa ? 'کلاینت' : 'Client'}</option>
            <option value="server">{fa ? 'سرور' : 'Server'}</option>
          </select>
        </label>
        {datagram ? (
          <>
            {field(
              'addr',
              server ? 'Tunnel listener' : 'Tunnel endpoint',
              server ? 'شنود تونل' : 'مقصد تونل',
              server ? '0.0.0.0:24000' : '192.0.2.1:24000',
            )}
            {field(
              'peer',
              server ? 'Local UDP listener' : 'Local UDP target',
              server ? 'شنود محلی UDP' : 'مقصد محلی UDP',
              server ? '127.0.0.1:22100' : '127.0.0.1:22101',
            )}
            <p>
              {fa
                ? 'هر نمونه یک سرویس UDP روی آدرس محلی را منتقل می‌کند.'
                : 'One loopback UDP service per instance.'}
            </p>
          </>
        ) : tun ? (
          <>
            {field('device', 'Interface', 'رابط', 'mt0')}
            {kernel ? (
              <>
                <label>
                  {fa ? 'روش' : 'Mode'}{' '}
                  <select
                    value={form.mode}
                    onChange={(e) => {
                      update({ mode: e.target.value, greKey: undefined, kernelPort: undefined });
                    }}
                  >
                    {Object.keys(KERNEL_MODES).map((m) => (
                      <option key={m} value={m}>
                        {m.toUpperCase()}
                      </option>
                    ))}
                  </select>
                </label>
                <p>
                  {fa
                    ? 'ارتباط کرنل رمزنگاری ندارد. فقط روی شبکهٔ مورد اعتماد استفاده کنید.'
                    : 'Unencrypted kernel link. Use only on trusted networks.'}
                </p>
                {field('source', 'Local underlay IP', 'آدرس بیرونی محلی', '192.0.2.1')}
                {field('addr', 'Remote underlay IP', 'آدرس بیرونی همتا', '192.0.2.2')}
                {KERNEL_MODES[form.mode]?.key &&
                  field(
                    'greKey',
                    form.mode.includes('gre') ? 'GRE key' : 'Link ID',
                    form.mode.includes('gre') ? 'شناسه GRE' : 'شناسهٔ لینک',
                    '',
                    KERNEL_MODES[form.mode]?.key === 'required',
                  )}
                {KERNEL_MODES[form.mode]?.port && field('kernelPort', 'UDP port', 'پورت UDP', '41005')}
              </>
            ) : vpn || direct ? (
              field(
                'addr',
                server ? 'Listen' : 'Server address',
                server ? 'شنود' : 'آدرس سرور',
                server ? '0.0.0.0:1194' : '192.0.2.1:1194',
              )
            ) : (
              field('addr', 'Local TCP mapping', 'نگاشت محلی TCP', '127.0.0.1:9000')
            )}
            {field('local', 'Local IP', 'آدرس محلی', vpn || direct ? '10.77.0.1' : 'fd44::1')}
            {field('peer', 'Peer IP', 'آدرس همتا', vpn || direct ? '10.77.0.2' : 'fd44::2')}
            {vpn || kernel
              ? field('mtu', 'MTU', 'MTU', fa ? 'خودکار' : 'automatic', false)
              : field('mtu', 'MTU', 'MTU')}
            {awg && (
              <label>
                {fa ? 'روش' : 'Mode'}{' '}
                <select
                  value={form.mode}
                  onChange={(e) => {
                    update({ mode: e.target.value, obfuscation: undefined });
                  }}
                >
                  <option value="awg">AmneziaWG</option>
                  <option value="wireguard">WireGuard</option>
                </select>
              </label>
            )}
            {form.mode === 'awg' &&
              field(
                'obfuscation',
                'Hiding word (same on both sides)',
                'کلمهٔ پنهان‌سازی (در دو سمت یکسان)',
                '',
                false,
              )}
            {awg &&
              !server &&
              field('keepalive', 'Keepalive (seconds)', 'فاصلهٔ نگه‌داری اتصال (ثانیه)', '25', false)}
            {awg && (
              <label>
                <input
                  type="checkbox"
                  checked={form.psk ?? false}
                  onChange={(e) => {
                    update({ psk: e.target.checked });
                  }}
                />{' '}
                PSK (preshared.key)
              </label>
            )}
            {(form.mode === 'direct-tls' || form.mode === 'direct-ws') && (
              <label>
                <input
                  type="checkbox"
                  checked={form.reverse ?? false}
                  onChange={(e) => {
                    update({ reverse: e.target.checked });
                  }}
                />{' '}
                {fa ? 'معکوس (خارج بیرون می‌زند)' : 'Reverse (exit dials out)'}
              </label>
            )}
            {openvpn && !server && field('source', 'Source IP', 'آدرس مبدأ', '', false)}
            {openvpn && (
              <label>
                <input
                  type="checkbox"
                  checked={form.tlsCrypt ?? false}
                  onChange={(e) => {
                    update({ tlsCrypt: e.target.checked });
                  }}
                />{' '}
                TLS Crypt (tls-crypt.key)
              </label>
            )}
            {!kernel &&
              field('near', 'Local networks', 'شبکه‌های محلی', vpn ? '10.5.0.0/24' : 'fd55::/64', false)}
            {!kernel &&
              field('far', 'Remote networks', 'شبکه‌های دور', vpn ? '10.6.0.0/24' : 'fd66::/64', false)}
          </>
        ) : (
          <>
            {field('addr', 'Listen', 'شنود', server ? '0.0.0.0:443' : '127.0.0.1:9000')}
            {!naive &&
              field(
                'peer',
                server ? 'Local backend' : 'Remote endpoint',
                server ? 'سرویس محلی' : 'مقصد',
                server ? '127.0.0.1:9000' : '192.0.2.1:443',
              )}
            {field('serverName', 'TLS name', 'نام TLS', 'example.org')}
            {form.mode === 'xhttp' && field('path', 'Path', 'مسیر', '/link')}
            {!server && field('source', 'Source IP', 'آدرس مبدأ', '', false)}
            {field(
              'id',
              'UUID',
              'شناسه UUID',
              draft.revision ? (fa ? 'خالی برای حفظ مقدار فعلی' : 'Leave blank to keep current') : '',
              !draft.revision,
            )}
          </>
        )}
        {!stage && (
          <button type="submit" className="rounded bg-emerald-700 px-3 py-2 text-white">
            {fa ? 'ذخیره پروفایل' : 'Save profile'}
          </button>
        )}
      </fieldset>
      {save.isSuccess && (
        <p role="status">
          {fa ? 'ذخیره شد. برای اعمال سرویس را راه‌اندازی کنید.' : 'Saved. Start or restart to apply.'}
        </p>
      )}
      <ErrorMessage error={save.error} />
    </form>
  );
  return (
    <>
      {body}
      {exportable && <ClientExport name={name} fa={fa} />}
    </>
  );
}

function ClientExport({ name, fa }: Props) {
  const [host, setHost] = useState('');
  const [qr, setQr] = useState('');
  const fetchConfig = useMutation({
    mutationFn: () =>
      call(
        api.GET('/system/units/{name}/client-config', {
          params: { path: { name }, query: host.trim() ? { host: host.trim() } : {} },
        }),
      ),
    onSuccess: () => setQr(''),
  });
  const data = fetchConfig.data;
  useEffect(() => {
    if (!data?.content) return;
    let live = true;
    void QRCode.toDataURL(data.content, { margin: 1, width: 200 }).then((u) => {
      if (live) setQr(u);
    });
    return () => {
      live = false;
    };
  }, [data?.content]);
  function download() {
    if (!data?.content || !data.filename) return;
    const url = URL.createObjectURL(new Blob([data.content], { type: 'text/plain' }));
    const a = document.createElement('a');
    a.href = url;
    a.download = data.filename;
    a.click();
    URL.revokeObjectURL(url);
  }
  return (
    <section className="mt-3 rounded border border-slate-300 p-3 dark:border-slate-700">
      <h3 className="mb-2 font-medium">{fa ? 'خروجی برای اپ موبایل' : 'Mobile client config'}</h3>
      <p className="mb-2 text-sm text-slate-500">
        {fa
          ? 'کانفیگ یا لینک اشتراک برای اپ استاندارد (WireGuard/AmneziaWG یا v2rayNG/Hiddify).'
          : 'A config or share link for a stock app (WireGuard/AmneziaWG or v2rayNG/Hiddify).'}
      </p>
      <div className="mb-2 flex flex-wrap items-center gap-2">
        <input
          value={host}
          onChange={(e) => setHost(e.target.value)}
          placeholder={fa ? 'آدرس عمومی سرور (اختیاری) host:port' : 'Public server host:port (optional)'}
          className="min-w-[14rem] flex-1 rounded border border-slate-300 px-2 py-1 dark:border-slate-700 dark:bg-slate-900"
        />
        <button
          type="button"
          onClick={() => fetchConfig.mutate()}
          disabled={fetchConfig.isPending}
          className="rounded bg-emerald-700 px-3 py-2 text-white"
        >
          {fa ? 'ساخت خروجی' : 'Generate'}
        </button>
      </div>
      {data?.content && (
        <div className="grid gap-3 md:grid-cols-[1fr_auto]">
          <div>
            <textarea
              readOnly
              value={data.content}
              onFocus={(e) => e.currentTarget.select()}
              className="h-40 w-full rounded border border-slate-300 p-2 font-mono text-xs dark:border-slate-700 dark:bg-slate-900"
            />
            <div className="mt-2 flex gap-2">
              <button
                type="button"
                onClick={() => void navigator.clipboard?.writeText(data.content)}
                className="rounded border border-slate-300 px-3 py-1 dark:border-slate-700"
              >
                {fa ? 'کپی' : 'Copy'}
              </button>
              {data.filename && (
                <button
                  type="button"
                  onClick={download}
                  className="rounded border border-slate-300 px-3 py-1 dark:border-slate-700"
                >
                  {fa ? 'دانلود ' + data.filename : 'Download ' + data.filename}
                </button>
              )}
            </div>
          </div>
          {qr && <img src={qr} alt="client config QR" className="h-48 w-48 self-start" />}
        </div>
      )}
      <ErrorMessage error={fetchConfig.error} />
    </section>
  );
}
