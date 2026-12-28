import type { Schemas } from '@/shared/api/client';
import { fleetText } from '@/shared/i18n/text/fleet';
import { FleetLanes } from './FleetLanes';
import { validRoutes } from './fleetRoutes';
import { defaultLanes } from './lanePolicy';

type Plan = Schemas['BootstrapPlan'];
type Service = Schemas['FleetService'];
type Tunnel = Schemas['FleetTunnel'];
const field = 'block w-full min-w-0 rounded border border-zinc-400 bg-transparent p-2';
const service = (): Service => ({ id: '', listenPort: 0, targetPort: 0, protocol: 'tcp+udp' });

export function FleetTunnels({
  fa,
  plan,
  onChange,
}: {
  fa: boolean;
  plan: Plan;
  onChange: (p: Plan) => void;
}) {
  const t2 = fleetText(fa);
  const tunnels = plan.tunnels ?? [];
  const replace = (next: Tunnel[]) => {
    onChange({ ...plan, tunnels: next.length ? next : undefined });
  };
  function services(rows: Service[], change: (rows: Service[]) => void, primary = false) {
    return (
      <>
        {rows.map((row, i) => {
          const update = (patch: Partial<Service>) => {
            change(rows.map((s, j) => (i === j ? { ...s, ...patch } : s)));
          };
          return (
            <div key={i} className="grid gap-2 sm:grid-cols-5">
              <label>
                {t2.serviceId}
                <input
                  dir="ltr"
                  className={field}
                  value={row.id}
                  onChange={(e) => {
                    update({ id: e.target.value.trim() });
                  }}
                />
              </label>
              <label>
                {t2.protocol}
                <select
                  className={field}
                  value={row.protocol ?? 'tcp+udp'}
                  onChange={(e) => {
                    update({ protocol: e.target.value as Service['protocol'] });
                  }}
                >
                  {['tcp+udp', 'tcp', 'udp'].map((m) => (
                    <option key={m}>{m}</option>
                  ))}
                </select>
              </label>
              {(['listenPort', 'targetPort'] as const).map((k) => (
                <label key={k}>
                  {k === 'listenPort' ? t2.serviceListen : t2.serviceTarget}
                  <input
                    className={field}
                    type="number"
                    min={1024}
                    max={65535}
                    value={row[k] || ''}
                    onChange={(e) => {
                      update({ [k]: Number(e.target.value) });
                    }}
                  />
                </label>
              ))}
              <button
                type="button"
                disabled={!primary && rows.length === 1}
                onClick={() => {
                  change(rows.filter((_, j) => j !== i));
                }}
              >
                {t2.removeService}
              </button>
            </div>
          );
        })}
        <button
          type="button"
          onClick={() => {
            change([...rows, service()]);
          }}
        >
          {t2.addService}
        </button>
      </>
    );
  }
  return (
    <div className="space-y-3">
      <strong>{t2.extraServices}</strong>
      {services(
        plan.services ?? [],
        (rows) => {
          onChange({ ...plan, services: rows.length ? rows : undefined });
        },
        true,
      )}
      {tunnels.map((t, i) => {
        const update = (patch: Partial<Tunnel>) => {
          replace(tunnels.map((item, j) => (i === j ? { ...t, ...patch } : item)));
        };
        return (
          <fieldset key={i} className="space-y-2 rounded border p-3">
            <legend>
              {t2.tunnel} {i + 2}
            </legend>
            <label>
              {t2.tunnelId}
              <input
                className={field}
                dir="ltr"
                value={t.id}
                onChange={(e) => {
                  update({ id: e.target.value.trim() });
                }}
              />
            </label>
            <label>
              {t2.tunnelRouting}
              <select
                className={field}
                value={t.routing ?? ''}
                onChange={(e) => {
                  update({ routing: (e.target.value || undefined) as Tunnel['routing'] });
                }}
              >
                <option value="">{t2.inherit}</option>
                {['standby', 'balanced', 'low_latency'].map((m) => (
                  <option key={m}>{m}</option>
                ))}
              </select>
            </label>
            <label>
              <input
                type="checkbox"
                checked={!!t.lanes}
                onChange={(e) => {
                  update({ lanes: e.target.checked ? (plan.lanes ?? defaultLanes) : undefined });
                }}
              />
              {t2.customLanes}
            </label>
            {t.lanes && (
              <FleetLanes
                fa={fa}
                policy={t.lanes}
                onChange={(lanes) => {
                  update({ lanes });
                }}
              />
            )}
            {services(t.services, (rows) => {
              update({ services: rows });
            })}
            <button
              type="button"
              onClick={() => {
                replace(tunnels.filter((_, j) => i !== j));
              }}
            >
              {t2.removeTunnel}
            </button>
          </fieldset>
        );
      })}
      <button
        type="button"
        disabled={tunnels.length >= 31}
        onClick={() => {
          replace([...tunnels, { id: '', services: [service()] }]);
        }}
      >
        {t2.addTunnel}
      </button>
      {!validRoutes(plan) && <p role="alert">{t2.checkRoutes}</p>}
    </div>
  );
}
