import { useState } from 'react';
import { useMutation, useQueryClient } from '@tanstack/react-query';
import { api, call, type Schemas } from '@/shared/api/client';
import { Button, ErrorMessage } from '@/shared/ui';

import { FleetLanes } from './FleetLanes';
import { defaultLanes, validLanes } from './lanePolicy';

type Plan = Schemas['BootstrapPlan'];
const host = () => ({ id: '', ip: '', sshPort: 22 });
const fresh = (): Plan => ({
  id: '',
  entries: [host()],
  exits: [host()],
  listenPort: 9000,
  targetPort: 8443,
  transportPort: 19000,
});
export function DeploymentEditor({
  fa,
  revision,
  modes,
  plans,
  disabled,
}: {
  fa: boolean;
  revision: string;
  modes: string[];
  plans: Plan[];
  disabled: boolean;
}) {
  const qc = useQueryClient();
  const [draft, set] = useState<Plan | null>(null);
  const [base, setBase] = useState('');
  const [existing, select] = useState(false);
  const [remove, confirm] = useState(false);
  const save = useMutation({
    mutationFn: (plan: Plan) =>
      call(api.PUT('/fleet/bootstrap', { body: { revision: base, plan, delete: remove } })),
    onSuccess: async () => {
      set(null);
      await qc.invalidateQueries({ queryKey: ['bootstrap-plans'] });
    },
    retry: false,
  });
  function edit(plan?: Plan) {
    save.reset();
    setBase(revision);
    select(!!plan);
    confirm(false);
    set(plan ?? fresh());
  }
  if (!draft)
    return (
      <div className="flex flex-wrap gap-2">
        <Button
          disabled={disabled || save.isPending}
          onClick={() => {
            edit();
          }}
        >
          {fa ? 'تعریف گروه جدید' : 'New group'}
        </Button>
        {plans.map((p) => (
          <button
            type="button"
            disabled={disabled || save.isPending}
            key={p.id}
            onClick={() => {
              edit(p);
            }}
          >
            {fa ? 'ویرایش' : 'Edit'} <bdi>{p.id}</bdi>
          </button>
        ))}
      </div>
    );
  const label = (a: string, b: string) => (fa ? a : b);
  const style = 'block min-w-0 w-full rounded border border-zinc-400 bg-transparent p-2';
  const stale = revision !== base;
  return (
    <fieldset disabled={disabled || save.isPending} className="space-y-3 rounded border p-3">
      <ErrorMessage error={save.error} />
      <label>
        {label('شناسهٔ گروه', 'Group ID')}
        <input
          className={style}
          dir="ltr"
          disabled={existing}
          value={draft.id}
          onChange={(e) => {
            set({ ...draft, id: e.target.value });
          }}
        />
      </label>
      <label>
        {label('روش انتقال', 'Transport method')}
        <select
          className={style}
          dir="ltr"
          value={draft.mode ?? 'tcp+udp'}
          onChange={(e) => {
            set({ ...draft, mode: e.target.value });
          }}
        >
          {modes.map((m) => (
            <option key={m} value={m}>
              {m === 'tun' ? 'TUN (Direct TLS)' : m}
            </option>
          ))}
        </select>
      </label>
      <label>
        {label('مسیریابی', 'Routing')}
        <select className={style} value={draft.routing ?? 'standby'}
          onChange={(e) => { set({ ...draft, routing: e.target.value as Plan['routing'] }); }}>
          <option value="standby">{label('اولویت و پشتیبان', 'Failover by priority')}</option>
          <option value="balanced">{label('توزیع متوازن', 'Balanced')}</option>
          <option value="low_latency">{label('کمترین تأخیر', 'Lowest latency')}</option>
        </select>
      </label>
      <FleetLanes fa={fa} policy={draft.lanes ?? defaultLanes} onChange={(lanes) => { set({ ...draft, lanes }); }} />
      {(['entries', 'exits'] as const).map((side) => {
        const rows = draft[side];
        const update = (i: number, row: (typeof rows)[number]) => {
          set({ ...draft, [side]: rows.map((h, j) => (i === j ? row : h)) });
        };
        return (
          <div key={side} className="space-y-2">
            <strong>
              {side === 'entries'
                ? label('ورودی‌ها', 'Entries')
                : label('خروجی‌ها به ترتیب اولویت', 'Exits in priority order')}
            </strong>
            {rows.map((h, i) => (
              <div key={i} className="grid gap-2 sm:grid-cols-4">
                <label>
                  {label('شناسهٔ سرور', 'Node ID')} {i + 1}
                  <input
                    dir="ltr"
                    className={style}
                    value={h.id}
                    onChange={(e) => {
                      update(i, { ...h, id: e.target.value });
                    }}
                  />
                </label>
                <label>
                  IP {i + 1}
                  <input
                    dir="ltr"
                    className={style}
                    value={h.ip}
                    onChange={(e) => {
                      update(i, { ...h, ip: e.target.value.trim() });
                    }}
                  />
                </label>
                <label>
                  SSH {i + 1}
                  <input
                    type="number"
                    min={1}
                    max={65535}
                    className={style}
                    value={h.sshPort || ''}
                    onChange={(e) => {
                      update(i, { ...h, sshPort: Number(e.target.value) });
                    }}
                  />
                </label>
                <button
                  type="button"
                  disabled={rows.length === 1}
                  onClick={() => {
                    set({ ...draft, [side]: rows.filter((_, j) => i !== j) });
                  }}
                >
                  {label('حذف سرور', 'Remove host')}
                </button>
              </div>
            ))}
            <button
              type="button"
              disabled={draft.entries.length + draft.exits.length >= 16}
              onClick={() => {
                set({ ...draft, [side]: [...rows, host()] });
              }}
            >
              {side === 'entries'
                ? label('افزودن ورودی', 'Add entry')
                : label('افزودن پشتیبان', 'Add backup')}
            </button>
          </div>
        );
      })}
      <div className="grid gap-2 sm:grid-cols-3">
        {(['transportPort', 'listenPort', 'targetPort'] as const).map((field, i) => (
          <label key={field}>
            {
              (fa
                ? ['پورت پایهٔ انتقال', 'پورت ورودی', 'پورت مقصد']
                : ['Transport base port', 'Listen port', 'Target port'])[i]
            }
            <input
              type="number"
              min={1024}
              max={65535}
              className={style}
              value={draft[field] || ''}
              onChange={(e) => {
                set({ ...draft, [field]: Number(e.target.value) });
              }}
            />
          </label>
        ))}
      </div>
      {stale && (
        <p role="alert">
          {label('طرح‌ها تغییر کرده‌اند. ویرایش را دوباره باز کنید.', 'Plans changed. Reopen this editor.')}
        </p>
      )}
      <div className="flex flex-wrap gap-3">
        <Button
          disabled={stale || (!remove && !validLanes(draft.lanes ?? defaultLanes)) || (!existing && plans.some((p) => p.id === draft.id))}
          onClick={() => {
            save.mutate(draft);
          }}
        >
          {remove
            ? label('تأیید حذف طرح', 'Confirm deletion')
            : label('ذخیرهٔ طرح بدون نصب', 'Save without installing')}
        </Button>
        {existing && !remove && (
          <button
            type="button"
            onClick={() => {
              confirm(true);
            }}
          >
            {label('حذف طرح', 'Delete plan')}
          </button>
        )}
        <button
          type="button"
          onClick={() => {
            set(null);
          }}
        >
          {label('انصراف', 'Discard')}
        </button>
      </div>
    </fieldset>
  );
}
