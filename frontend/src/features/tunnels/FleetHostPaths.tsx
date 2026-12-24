import type { Schemas } from '@/shared/api/client';
import { FleetLanes } from './FleetLanes';
import { defaultLanes } from './lanePolicy';

type Host = Schemas['BootstrapHost'];

export function FleetHostPaths({
  fa,
  host,
  group,
  methods,
  onChange,
}: {
  fa: boolean;
  host: Host;
  group: Schemas['BootstrapPlan'];
  methods: string[];
  onChange: (host: Host) => void;
}) {
  const selected = host.modes ?? methods;
  return (
    <details className="space-y-2 sm:col-span-4">
      <summary className="cursor-pointer">
        {fa ? 'مسیرها و لاین‌های این سرور' : 'Server paths and lanes'} · <bdi>{host.id}</bdi>
      </summary>
      <label className="block">
        {fa ? 'آدرس‌های ترافیک جداشده با ویرگول' : 'Data IPs, comma separated'}
        <input
          dir="ltr"
          className="block w-full rounded border border-zinc-400 bg-transparent p-2"
          placeholder="192.0.2.1, 2001:db8::1"
          value={host.dataIPs?.join(',') ?? ''}
          onChange={(e) => {
            const raw = e.target.value.replace(/\s/g, '').replaceAll('،', ',');
            onChange({ ...host, dataIPs: raw ? raw.split(',') : undefined });
          }}
        />
      </label>
      <p className="text-sm">
        {fa
          ? 'در حالت خالی، برای مقصد از IP مدیریت و برای مبدأ از انتخاب سیستم استفاده می‌شود. در روش‌های مستقیم، IPهای ورودی مبدأ محلی و IPهای خروجی مقصد هستند. برای پروفایل‌ها آدرس رابط و جهت اتصال هر روش ملاک است.'
          : 'Leave empty for the management address and OS source selection. Direct paths use local entry addresses and remote exit addresses. Managed links use their own interface and direction.'}
      </p>
      <label className="flex items-center gap-2">
        <input
          type="checkbox"
          checked={!!host.modes}
          onChange={(e) => {
            onChange({ ...host, modes: e.target.checked ? methods : undefined });
          }}
        />
        {fa ? 'انتخاب روش برای این سرور' : 'Restrict server transports'}
      </label>
      {host.modes && (
        <div className="flex flex-wrap gap-3" dir="ltr">
          {methods.map((m) => (
            <label key={m}>
              <input
                type="checkbox"
                checked={selected.includes(m)}
                onChange={(e) => {
                  onChange({
                    ...host,
                    modes: e.target.checked ? [...selected, m] : selected.filter((v) => v !== m),
                  });
                }}
              />{' '}
              {m}
            </label>
          ))}
        </div>
      )}
      <label className="flex items-center gap-2">
        <input
          type="checkbox"
          checked={!!host.lanes}
          onChange={(e) => {
            onChange({ ...host, lanes: e.target.checked ? (group.lanes ?? defaultLanes) : undefined });
          }}
        />
        {fa ? 'تنظیم لاین اختصاصی' : 'Override server lanes'}
      </label>
      {host.lanes && (
        <FleetLanes
          fa={fa}
          policy={host.lanes}
          onChange={(lanes) => {
            onChange({ ...host, lanes });
          }}
        />
      )}
    </details>
  );
}

export function HostSummary({ host, fa }: { host: Host; fa: boolean }) {
  const l = host.lanes;
  return (
    <bdi>
      {host.id} ({host.ip} · SSH {host.sshPort}){host.dataIPs?.length ? ' · ' + host.dataIPs.join(', ') : ''}
      {host.modes?.length ? ' · ' + host.modes.join(' + ') : ''}
      {l &&
        ` · ${l.active} + ${l.warm} ${fa ? 'لاین، حداقل' : 'lanes, min'} ${l.ready} ${l.adaptive ? (fa ? 'خودکار' : 'adaptive') : ''}`}
    </bdi>
  );
}
