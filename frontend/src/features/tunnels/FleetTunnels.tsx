import type { Schemas } from '@/shared/api/client';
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
  const label = (a: string, b: string) => (fa ? a : b);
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
                {label('شناسهٔ سرویس', 'Service ID')}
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
                {label('پروتکل', 'Protocol')}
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
                  {k === 'listenPort'
                    ? label('ورودی سرویس', 'Service listener')
                    : label('مقصد سرویس', 'Service target')}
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
                {label('حذف سرویس', 'Remove service')}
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
          {label('افزودن سرویس', 'Add service')}
        </button>
      </>
    );
  }
  return (
    <div className="space-y-3">
      <strong>{label('سرویس‌های دیگر تانل اصلی', 'Additional primary services')}</strong>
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
              {label('تانل', 'Tunnel')} {i + 2}
            </legend>
            <label>
              {label('شناسهٔ تانل', 'Tunnel ID')}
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
              {label('مسیریابی تانل', 'Tunnel routing')}
              <select
                className={field}
                value={t.routing ?? ''}
                onChange={(e) => {
                  update({ routing: (e.target.value || undefined) as Tunnel['routing'] });
                }}
              >
                <option value="">{label('از گروه', 'Inherit group routing')}</option>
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
              {label('لاین اختصاصی تانل', 'Custom tunnel lanes')}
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
              {label('حذف تانل', 'Remove tunnel')}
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
        {label('افزودن تانل', 'Add tunnel')}
      </button>
      {!validRoutes(plan) && (
        <p role="alert">
          {label(
            'شناسه‌ها، لاین‌ها و تداخل پورت‌ها را بررسی کنید.',
            'Check IDs, lane settings and port conflicts.',
          )}
        </p>
      )}
    </div>
  );
}
