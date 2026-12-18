import { useEffect, useRef, useState, type FormEvent } from 'react';
import { useMutation, useQueryClient } from '@tanstack/react-query';
import { api, call, type Schemas } from '@/shared/api/client';
import { ErrorMessage } from '@/shared/ui';

type Request = Schemas['TunnelCreateRequest'];
const field = 'block mt-1 p-2 w-full rounded-md border border-zinc-300 dark:bg-zinc-900 dark:border-zinc-700';

export function NewIndependentTunnel({
  fa,
  peers,
  close,
}: {
  fa: boolean;
  peers: string[];
  close: () => void;
}) {
  const dialog = useRef<HTMLDialogElement>(null);
  const qc = useQueryClient();
  const [invalid, setInvalid] = useState(false);
  const [conflict, setConflict] = useState(false);
  const [services, setServices] = useState([0]);
  const [types, setTypes] = useState<Record<number, string>>({});
  const nextService = useRef(1);
  const create = useMutation({
    mutationFn: (body: Request) => call(api.POST('/tunnels', { body })),
    onSuccess: () => {
      void qc.invalidateQueries({ queryKey: ['tunnels'] });
      close();
    },
  });
  useEffect(() => {
    const el = dialog.current;
    if (!el) return;
    el.showModal();
    return () => {
      el.close();
    };
  }, []);
  function submit(e: FormEvent<HTMLFormElement>) {
    e.preventDefault();
    if (create.isPending) return;
    const data = new FormData(e.currentTarget);
    const rawId = data.get('id');
    if (typeof rawId !== 'string') return;
    const id = rawId.trim();
    const role = data.get('memberRole') === 'entry' ? ('entry' as const) : ('exit' as const);
    const sourcesFor = (id: string) => {
      const raw = data.get('sources-' + id);
      return typeof raw === 'string' ? raw.split(/[,،\s]+/).filter(Boolean) : [];
    };
    const members = data
      .getAll('peer')
      .filter((v): v is string => typeof v === 'string')
      .map((value) => ({
        peerId: value,
        role,
        weight: Number(data.get('weight-' + value)),
        sourceIPs: sourcesFor(value),
        priority: Number(data.get('priority-' + value)),
      }));
    if (!members.length) {
      setInvalid(true);
      return;
    }
    setInvalid(false);
    const ports = new Set<string>();
    const mappings: Request['services'] = services.map((key, index) => {
      const suffix = key === 0 ? '' : String(key);
      const port = Number(data.get('port' + suffix));
      const value = data.get('kind' + suffix);
      const kind = value === 'mixed' || value === 'http_connect' || value === 'socks5' ? value : 'port';
      const proto = kind === 'port' ? data.get('proto' + suffix) : kind === 'http_connect' ? 'tcp' : 'both';
      const protocols: ('tcp' | 'udp')[] =
        proto === 'both' ? ['tcp', 'udp'] : proto === 'udp' ? ['udp'] : ['tcp'];
      return {
        id: index === 0 ? 'svc-' + id : 'svc-' + id + '-' + String(index + 1),
        kind,
        class: 'tunneled',
        bind: '127.0.0.1',
        port,
        ...(kind === 'port' ? { targetPort: Number(data.get('target' + suffix)) } : {}),
        protocols,
      };
    });
    for (const service of mappings) {
      for (const proto of service.protocols ?? []) {
        const key = String(service.port) + '-' + proto;
        if (ports.has(key)) {
          setConflict(true);
          return;
        }
        ports.add(key);
      }
    }
    setConflict(false);
    create.mutate({
      id,
      name: id,
      mode: mappings.every((s) => s.kind === 'port')
        ? 'relay'
        : mappings.some((s) => s.kind === 'port')
          ? 'hybrid'
          : 'exit',
      profile: data.get('profile') as Request['profile'],
      adaptiveLanes: data.has('adaptiveLanes'),
      targetActiveLanes: Number(data.get('active')),
      warmStandbyLanes: Number(data.get('standby')),
      members,
      services: mappings,
      routing: data.get('routing') as Request['routing'],
    });
  }
  return (
    <dialog
      ref={dialog}
      onCancel={(e) => {
        e.preventDefault();
        if (!create.isPending) close();
      }}
      aria-labelledby="create-independent-title"
      className="m-auto max-h-[90dvh] w-[min(94vw,30rem)] rounded-2xl bg-white p-5 text-zinc-900 backdrop:bg-black/50 dark:bg-zinc-950 dark:text-zinc-100"
    >
      <form onSubmit={submit} className="space-y-4 text-sm">
        <h2 id="create-independent-title" className="text-lg font-semibold">
          {fa ? 'تانل مستقل روی سرورهای موجود' : 'Independent port tunnel'}
        </h2>
        <p>
          {fa
            ? 'ورودی فقط روی 127.0.0.1 است. شناسه تانل و پورت مقصد باید در خروجی هم مجاز باشند.'
            : 'Listens on 127.0.0.1 only. Each exit must allow this tunnel ID and destination port.'}
        </p>
        <label className="block">
          {fa ? 'شناسه تانل' : 'Tunnel ID'}
          <input className={field} name="id" dir="ltr" required pattern="[a-zA-Z0-9_\-]+" />
        </label>
        <fieldset>
          <legend>{fa ? 'نقش سرورهای انتخابی' : 'Selected peer role'}</legend>
          <select className={field} name="memberRole" defaultValue="exit">
            <option value="exit">
              {fa ? 'سرور مقابل خروجی است (اینجا ورودی)' : 'Remote exit (local entry)'}
            </option>
            <option value="entry">
              {fa ? 'سرور مقابل ورودی است (اینجا خروجی)' : 'Remote entry (local exit)'}
            </option>
          </select>
          {peers.map((id) => (
            <div key={id} className="grid grid-cols-2 gap-2 py-2">
              <label dir="ltr" className="col-span-2 flex items-center gap-2">
                <input name="peer" type="checkbox" value={id} defaultChecked={peers.length === 1} />
                {id}
              </label>
              <label>
                {fa ? 'وزن' : 'Weight'}
                <input
                  className={field}
                  type="number"
                  required
                  name={'weight-' + id}
                  defaultValue={1}
                  min={1}
                  max={1000000}
                />
              </label>
              <label>
                {fa ? 'اولویت (کمتر، زودتر)' : 'Priority (lowest first)'}
                <input
                  className={field}
                  type="number"
                  required
                  name={'priority-' + id}
                  defaultValue={0}
                  min={0}
                  max={1000000}
                />
              </label>
              <label className="col-span-full">
                {fa
                  ? 'IP مبدأ مخصوص این تانل (خالی برای تنظیم همتا)'
                  : 'Tunnel source IPs (empty inherits peer)'}
                <input dir="ltr" name={'sources-' + id} className={field} />
              </label>
            </div>
          ))}
          {invalid && <p role="alert">{fa ? 'یک خروجی انتخاب کنید' : 'Select at least one exit'}</p>}
        </fieldset>
        <div className="grid grid-cols-2 gap-3">
          <label>
            {fa ? 'پروفایل' : 'Profile'}
            <select className={field} name="profile">
              <option value="stable">{fa ? 'پایدار' : 'Stable'}</option>
              <option value="low_latency">{fa ? 'کم‌تأخیر' : 'Low latency'}</option>
              <option value="bulk">{fa ? 'حجیم' : 'Bulk'}</option>
            </select>
          </label>
          <label>
            {fa ? 'انتخاب مسیر' : 'Routing'}
            <select name="routing" className={field}>
              <option value="balanced">{fa ? 'توزیع وزنی' : 'Weighted balance'}</option>
              <option value="standby">{fa ? 'اولویت و پشتیبان' : 'Failover by priority'}</option>
              <option value="low_latency">{fa ? 'کمترین تأخیر' : 'Low latency'}</option>
            </select>
          </label>
          <label>
            {fa ? 'لاین فعال' : 'Active lanes'}
            <input name="active" type="number" required min={1} defaultValue={1} className={field} />
          </label>
          <label>
            {fa ? 'لاین پشتیبان' : 'Standby lanes'}
            <input name="standby" type="number" required min={0} defaultValue={0} className={field} />
          </label>
        </div>
        <label className="flex items-center gap-2 text-xs">
          <input type="checkbox" name="adaptiveLanes" />
          {fa
            ? 'تنظیم خودکار لاین‌های TCP تا سقف هدف (حداقل هدف ۲)'
            : 'Adapt TCP lanes up to the target (set target ≥ 2)'}
        </label>
        {services.map((key, index) => {
          const suffix = key === 0 ? '' : String(key);
          const portService = !types[key] || types[key] === 'port';
          return (
            <fieldset key={key} className="grid grid-cols-2 gap-2 rounded-lg border p-3">
              <legend>
                {fa ? 'سرویس' : 'Service'} {index + 1}
              </legend>
              <label>
                {fa ? 'نوع ورودی' : 'Inbound'}
                <select
                  className={field}
                  name={'kind' + suffix}
                  onChange={(e) => {
                    const kind = e.currentTarget.value;
                    setTypes((old) => ({ ...old, [key]: kind }));
                  }}
                >
                  <option value="port">{fa ? 'نگاشت پورت' : 'Port mapping'}</option>
                  <option value="socks5">SOCKS5</option>
                  <option value="http_connect">HTTP CONNECT</option>
                  <option value="mixed">HTTP CONNECT + SOCKS5</option>
                </select>
              </label>
              {portService && (
                <label>
                  {fa ? 'پروتکل' : 'Protocol'}
                  <select className={field} name={'proto' + suffix}>
                    <option value="tcp">TCP</option>
                    <option value="udp">UDP</option>
                    <option value="both">TCP + UDP</option>
                  </select>
                </label>
              )}
              <label>
                {fa ? 'پورت ورودی' : 'Local port'}
                <input name={'port' + suffix} type="number" required min={1} max={65535} className={field} />
              </label>
              {portService ? (
                <label>
                  {fa ? 'پورت مقصد' : 'Target port'}
                  <input
                    name={'target' + suffix}
                    type="number"
                    required
                    min={1}
                    max={65535}
                    className={field}
                  />
                </label>
              ) : (
                <p>
                  {fa
                    ? 'مقصد را برنامه انتخاب می‌کند. سرور خروجی باید دسترسی خروج را مجاز کند.'
                    : 'The client chooses the destination. The remote node must allow exit traffic.'}
                </p>
              )}

              {key !== 0 && (
                <button
                  className="text-rose-600"
                  type="button"
                  onClick={() => {
                    setServices((old) => old.filter((v) => v !== key));
                    setConflict(false);
                  }}
                >
                  {fa ? 'حذف سرویس' : 'Remove service'}
                </button>
              )}
            </fieldset>
          );
        })}
        <button
          className="text-emerald-700 dark:text-emerald-400"
          type="button"
          onClick={() => {
            const key = nextService.current++;
            setServices((old) => [...old, key]);
          }}
        >
          {fa ? 'افزودن سرویس' : 'Add service'}
        </button>
        {conflict && (
          <p role="alert">
            {fa ? 'ترکیب پورت ورودی و پروتکل تکراری است' : 'Duplicate local port and protocol'}
          </p>
        )}
        <ErrorMessage error={create.error} />
        <div className="flex justify-end gap-3">
          <button type="button" disabled={create.isPending} onClick={close}>
            {fa ? 'انصراف' : 'Cancel'}
          </button>
          <button
            className="rounded-lg bg-emerald-500 px-4 py-2 text-zinc-950"
            type="submit"
            disabled={create.isPending}
          >
            {fa ? 'ساخت تانل' : 'Create tunnel'}
          </button>
        </div>
      </form>
    </dialog>
  );
}
