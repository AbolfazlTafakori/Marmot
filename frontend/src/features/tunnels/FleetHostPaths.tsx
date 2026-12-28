import type { Schemas } from '@/shared/api/client';
import { fleetText } from '@/shared/i18n/text/fleet';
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
  const t = fleetText(fa);
  const selected = host.modes ?? methods;
  return (
    <details className="space-y-2 sm:col-span-4">
      <summary className="cursor-pointer">
        {t.serverPaths} · <bdi>{host.id}</bdi>
      </summary>
      <label className="block">
        {t.dataIps}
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
      <p className="text-sm">{t.dataIpsNote}</p>
      <label className="flex items-center gap-2">
        <input
          type="checkbox"
          checked={!!host.modes}
          onChange={(e) => {
            onChange({ ...host, modes: e.target.checked ? methods : undefined });
          }}
        />
        {t.restrict}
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
        {t.overrideLanes}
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
  const t = fleetText(fa);
  const l = host.lanes;
  return (
    <bdi>
      {host.id} ({host.ip} · SSH {host.sshPort}){host.dataIPs?.length ? ' · ' + host.dataIPs.join(', ') : ''}
      {host.modes?.length ? ' · ' + host.modes.join(' + ') : ''}
      {l && ` · ${l.active} + ${l.warm} ${t.lanesMin} ${l.ready} ${l.adaptive ? t.adaptive : ''}`}
    </bdi>
  );
}
