import { Mirror, command } from '@/console/kit';
import { useState } from 'react';
import { useMutation, useQueryClient } from '@tanstack/react-query';
import { api, call, type Schemas } from '@/shared/api/client';
import { Button, ErrorMessage } from '@/shared/ui';

import { validRoutes } from './fleetRoutes';
import { FleetTunnels } from './FleetTunnels';
import { FleetHostPaths } from './FleetHostPaths';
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
  installed,
  disabled,
}: {
  fa: boolean;
  revision: string;
  modes: string[];
  plans: Plan[];
  installed?: Record<string, string>;
  disabled: boolean;
}) {
  const qc = useQueryClient();
  const [draft, set] = useState<Plan | null>(null);
  const [base, setBase] = useState('');
  const [existing, select] = useState(false);
  const [remove, confirm] = useState(false);
  const [review, setReview] = useState(false);
  const deployed = existing && !!draft && !!installed?.[draft.id];
  const save = useMutation({
    mutationFn: async (plan: Plan) => {
      if (!deployed) {
        await call(api.PUT('/fleet/bootstrap', { body: { revision: base, plan, delete: remove } }));
        return;
      }
      const result = await call(
        api.POST('/fleet/bootstrap', { body: { revision: base, id: plan.id, reconfigure: plan } }),
      );
      if (result.stage !== 'ready') {
        const warning = result.unconfirmed?.length
          ? (fa ? 'بازگشت تأیید نشده' : 'Rollback unconfirmed') + ' ' + result.unconfirmed.join(', ')
          : fa
            ? 'تغییر ثبت نشد'
            : 'Changes were not committed';
        throw new Error([warning, result.stage, result.host].filter(Boolean).join(' · '));
      }
    },
    onSettled: async () => {
      setReview(false);
      if (deployed)
        await Promise.all(
          ['bootstrap-plans', 'fleet'].map((key) => qc.invalidateQueries({ queryKey: [key] })),
        );
    },
    onSuccess: async () => {
      set(null);
      await qc.invalidateQueries({ queryKey: ['bootstrap-plans'] });
    },
    retry: false,
  });
  function edit(plan?: Plan) {
    setReview(false);
    save.reset();
    setBase(revision);
    select(!!plan);
    confirm(false);
    set(plan ?? fresh());
  }
  if (!draft)
    return (
      <div className="flex flex-wrap gap-2">
        {save.isSuccess && existing && installed?.[save.variables.id] && (
          <span role="status">{fa ? 'تغییر گروه تأیید شد' : 'Group changes verified'}</span>
        )}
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
  const primary = !draft.mode || draft.mode === 'tcp+udp' ? ['tcp', 'udp'] : [draft.mode];
  const methods = [...primary, ...(draft.extraModes ?? [])];
  const allows = (h: Plan['entries'][number], m: string) => !h.modes || h.modes.includes(m);
  const incompatible =
    methods.some((m) => !draft.entries.some((h) => allows(h, m)) || !draft.exits.some((h) => allows(h, m))) ||
    draft.entries.some((a) => draft.exits.some((b) => !methods.some((m) => allows(a, m) && allows(b, m))));
  const invalidServer =
    incompatible ||
    [...draft.entries, ...draft.exits].some(
      (h) => (h.lanes && !validLanes(h.lanes)) || h.modes?.length === 0 || h.dataIPs?.includes(''),
    );
  const changeMethods = (mode: string, extra: string[]) => {
    const next = mode === 'tcp+udp' ? ['tcp', 'udp'] : [mode];
    const extraModes = extra.filter((m) => !next.includes(m));
    const keep = (h: Plan['entries'][number]) =>
      h.modes ? { ...h, modes: h.modes.filter((m) => next.includes(m) || extraModes.includes(m)) } : h;
    set({
      ...draft,
      mode,
      extraModes: extraModes.length ? extraModes : undefined,
      entries: draft.entries.map(keep),
      exits: draft.exits.map(keep),
    });
  };
  return (
    <fieldset disabled={disabled || save.isPending} className="space-y-3 rounded border p-3">
      <ErrorMessage error={save.error} />
      <Mirror
        text={command(
          '/fleet/bootstrap',
          deployed ? 'POST' : 'PUT',
          deployed
            ? { revision: base, id: draft.id, reconfigure: draft }
            : { revision: base, plan: draft, delete: remove },
        )}
      />
      {deployed && (
        <p>
          {label(
            'هویت، نقش و SSH ثابت است. تغییر مسیرها نیاز به راه‌اندازی مجدد گروه در زمان بی‌کاری دارد.',
            'Identity, role and SSH are pinned. Applying changes restarts idle nodes.',
          )}
        </p>
      )}
      <fieldset disabled={review} className="space-y-3">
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
              changeMethods(e.target.value, draft.extraModes ?? []);
            }}
          >
            {modes.map((m) => (
              <option key={m} value={m}>
                {m === 'tun' ? 'TUN (Direct TLS)' : m}
              </option>
            ))}
          </select>
        </label>
        <details>
          <summary className="cursor-pointer">
            {label('روش‌های هم‌زمان', 'Additional transports')} · {methods.join(' + ')}
          </summary>
          <div dir="ltr" className="mt-2 flex flex-wrap gap-3">
            {modes
              .filter((m) => m !== 'tcp+udp' && !primary.includes(m))
              .map((m) => (
                <label key={m}>
                  <input
                    type="checkbox"
                    checked={methods.includes(m)}
                    onChange={(e) => {
                      const extra = draft.extraModes ?? [];
                      changeMethods(
                        draft.mode ?? 'tcp+udp',
                        e.target.checked ? [...extra, m] : extra.filter((v) => v !== m),
                      );
                    }}
                  />{' '}
                  {m}
                </label>
              ))}
          </div>
        </details>
        <label>
          {label('مسیریابی', 'Routing')}
          <select
            className={style}
            value={draft.routing ?? 'standby'}
            onChange={(e) => {
              set({ ...draft, routing: e.target.value as Plan['routing'] });
            }}
          >
            <option value="standby">{label('اولویت و پشتیبان', 'Failover by priority')}</option>
            <option value="balanced">{label('توزیع متوازن', 'Balanced')}</option>
            <option value="low_latency">{label('کمترین تأخیر', 'Lowest latency')}</option>
          </select>
        </label>
        <FleetLanes
          fa={fa}
          policy={draft.lanes ?? defaultLanes}
          onChange={(lanes) => {
            set({ ...draft, lanes });
          }}
        />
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
                      disabled={deployed}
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
                      disabled={deployed}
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
                      disabled={deployed}
                      value={h.sshPort || ''}
                      onChange={(e) => {
                        update(i, { ...h, sshPort: Number(e.target.value) });
                      }}
                    />
                  </label>
                  <button
                    type="button"
                    hidden={deployed}
                    disabled={deployed || rows.length === 1}
                    onClick={() => {
                      set({ ...draft, [side]: rows.filter((_, j) => i !== j) });
                    }}
                  >
                    {label('حذف سرور', 'Remove host')}
                  </button>
                  {i > 0 && (
                    <button
                      type="button"
                      onClick={() => {
                        const sorted = rows.slice();
                        sorted.splice(i, 1);
                        sorted.splice(i - 1, 0, h);
                        set({ ...draft, [side]: sorted });
                      }}
                    >
                      {label('اولویت بالاتر', 'Move up')}
                    </button>
                  )}
                  <FleetHostPaths
                    fa={fa}
                    host={h}
                    group={draft}
                    methods={methods}
                    onChange={(v) => {
                      update(i, v);
                    }}
                  />
                </div>
              ))}
              <button
                type="button"
                hidden={deployed}
                disabled={deployed || draft.entries.length + draft.exits.length >= 16}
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
        <FleetTunnels fa={fa} plan={draft} onChange={set} />
      </fieldset>
      {review && (
        <p role="alert">
          {label(
            'بعد از بررسی همهٔ مسیرها، راه‌اندازی مجدد گروه را تأیید کنید.',
            'Review all routes before confirming the group restart.',
          )}
        </p>
      )}
      {invalidServer && (
        <p role="alert">
          {label(
            'فهرست IP، روش و لاین هر سرور را بررسی کنید.',
            'Check each server’s data addresses, transports and lanes.',
          )}
        </p>
      )}
      {stale && (
        <p role="alert">
          {label('طرح‌ها تغییر کرده‌اند. ویرایش را دوباره باز کنید.', 'Plans changed. Reopen this editor.')}
        </p>
      )}
      <div className="flex flex-wrap gap-3">
        <Button
          disabled={
            stale ||
            (!remove && (!validRoutes(draft) || invalidServer || !validLanes(draft.lanes ?? defaultLanes))) ||
            (!existing && plans.some((p) => p.id === draft.id))
          }
          onClick={() => {
            if (deployed && !review) setReview(true);
            else save.mutate(draft);
          }}
        >
          {deployed
            ? review
              ? label('اعمال تغییرات گروه', 'Apply group changes')
              : label('بازبینی تغییرات', 'Review changes')
            : remove
              ? label('تأیید حذف طرح', 'Confirm deletion')
              : label('ذخیرهٔ طرح بدون نصب', 'Save without installing')}
        </Button>
        {review && (
          <button
            type="button"
            onClick={() => {
              setReview(false);
            }}
          >
            {label('بازگشت به ویرایش', 'Back to editing')}
          </button>
        )}
        {existing && !deployed && !remove && (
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
