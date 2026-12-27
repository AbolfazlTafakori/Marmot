import { displayLabel } from '@/shared/i18n/display';
import { useState, type FormEvent } from 'react';
import type { Schemas } from '@/shared/api/client';
import { ErrorMessage } from '@/shared/ui';
import { XIcon } from '@/shared/ui/icons';
import {
  buildTunnelPatch,
  draftFromTunnel,
  validateTunnelDraft,
  type TunnelEditDraft,
  type TunnelPatchPayload,
  type TunnelProfile,
  type QuotaReset,
  type TunnelRouting,
} from './tunnelFormMapper';

type TunnelView = Schemas['TunnelView'];

interface Props {
  tunnel: TunnelView;
  locale: 'fa' | 'en';
  pending: boolean;
  error: unknown;
  onClose: () => void;
  onSave: (tunnelId: string, patch: TunnelPatchPayload) => void;
}

export function TunnelEditDrawer({ tunnel, locale, pending, error, onClose, onSave }: Props) {
  const [initial] = useState<TunnelEditDraft>(() => draftFromTunnel(tunnel));
  const [draft, setDraft] = useState<TunnelEditDraft>(initial);
  const [localErrors, setLocalErrors] = useState<string[]>([]);

  const handleSubmit = (e: FormEvent) => {
    e.preventDefault();
    const errs = validateTunnelDraft(draft);
    if (errs.length > 0) {
      setLocalErrors(errs);
      return;
    }
    setLocalErrors([]);
    const patch = buildTunnelPatch(initial, draft);
    if (Object.keys(patch).length === 0) {
      onClose();
      return;
    }
    onSave(tunnel.id, patch);
  };

  return (
    <div
      role="dialog"
      aria-modal="true"
      aria-label={locale === 'fa' ? `ویرایش تانل ${tunnel.id}` : `Edit Tunnel ${tunnel.id}`}
      className="fixed inset-0 z-50 flex items-center justify-end bg-black/60 backdrop-blur-xs"
    >
      <form
        onSubmit={handleSubmit}
        className="flex h-full w-full max-w-md flex-col border-s border-zinc-200 bg-white p-5 shadow-2xl dark:border-zinc-800 dark:bg-[#111114]"
      >
        <div className="flex items-center justify-between border-b border-zinc-200 pb-3 dark:border-zinc-800">
          <div>
            <h2 className="text-sm font-bold">
              {locale === 'fa' ? 'ویرایش تانل مستقل' : 'Edit Independent Tunnel'}
            </h2>
            <p dir="ltr" className="font-mono text-[11px] text-zinc-500">
              {tunnel.id}
            </p>
          </div>
          <button
            type="button"
            onClick={onClose}
            aria-label={locale === 'fa' ? 'بستن' : 'Close'}
            className="cursor-pointer rounded-lg p-1.5 text-zinc-500 hover:bg-zinc-100 dark:hover:bg-zinc-800"
          >
            <XIcon className="h-4 w-4" />
          </button>
        </div>

        <div className="mt-4 flex-1 space-y-3 overflow-y-auto pe-1">
          <ErrorMessage error={error} />
          {localErrors.length > 0 && (
            <div className="rounded-lg border border-rose-500/40 bg-rose-500/10 p-2.5 text-xs text-rose-400">
              {localErrors.join(' · ')}
            </div>
          )}

          <label className="block space-y-1 text-xs">
            <span className="font-medium text-zinc-600 dark:text-zinc-300">
              {locale === 'fa' ? 'نام نمایشی تانل' : 'Display Name'}
            </span>
            <input
              type="text"
              value={draft.name}
              onChange={(e) => {
                setDraft((d) => ({ ...d, name: e.target.value }));
              }}
              className="w-full rounded-lg border border-zinc-200 bg-zinc-50 px-3 py-2 text-xs dark:border-zinc-800 dark:bg-zinc-950"
            />
          </label>

          <div className="grid grid-cols-2 gap-3">
            <label className="block space-y-1 text-xs">
              <span className="font-medium text-zinc-600 dark:text-zinc-300">
                {locale === 'fa' ? 'پروفایل' : 'Profile'}
              </span>
              <select
                value={draft.profile}
                onChange={(e) => {
                  setDraft((d) => ({ ...d, profile: e.target.value as TunnelProfile }));
                }}
                className="w-full rounded-lg border border-zinc-200 bg-zinc-50 px-2.5 py-2 text-xs dark:border-zinc-800 dark:bg-zinc-950"
              >
                <option value="stable">stable</option>
                <option value="low_latency">low_latency</option>
                <option value="bulk">bulk</option>
              </select>
            </label>
            <label className="block space-y-1 text-xs">
              <span className="font-medium text-zinc-600 dark:text-zinc-300">
                {locale === 'fa' ? 'سیاست مسیریابی' : 'Routing'}
              </span>
              <select
                value={draft.routing}
                onChange={(e) => {
                  setDraft((d) => ({ ...d, routing: e.target.value as TunnelRouting }));
                }}
                className="w-full rounded-lg border border-zinc-200 bg-zinc-50 px-2.5 py-2 text-xs dark:border-zinc-800 dark:bg-zinc-950"
              >
                <option value="standby">standby</option>
                <option value="balanced">balanced</option>
                <option value="low_latency">low_latency</option>
              </select>
            </label>
          </div>

          <div className="grid grid-cols-2 gap-3">
            <label className="block space-y-1 text-xs">
              <span className="font-medium text-zinc-600 dark:text-zinc-300">
                {locale === 'fa' ? 'سهمیه (بایت، ۰=نامحدود)' : 'Quota Bytes (0=unlimited)'}
              </span>
              <input
                type="number"
                dir="ltr"
                min={0}
                value={draft.quotaBytes}
                onChange={(e) => {
                  setDraft((d) => ({ ...d, quotaBytes: Number(e.target.value) }));
                }}
                className="w-full rounded-lg border border-zinc-200 bg-zinc-50 px-3 py-2 font-mono text-xs dark:border-zinc-800 dark:bg-zinc-950"
              />
            </label>
            <label className="block space-y-1 text-xs">
              <span className="font-medium text-zinc-600 dark:text-zinc-300">
                {locale === 'fa' ? 'شروع دوبارهٔ مصرف' : 'Usage restarts'}
              </span>
              <select
                value={draft.quotaReset}
                onChange={(e) => {
                  setDraft((d) => ({ ...d, quotaReset: e.target.value as QuotaReset }));
                }}
                className="w-full rounded-lg border border-zinc-200 bg-zinc-50 px-2.5 py-2 text-xs dark:border-zinc-800 dark:bg-zinc-950"
              >
                <option value="">{locale === 'fa' ? 'هیچ‌وقت' : 'Never'}</option>
                <option value="daily">{locale === 'fa' ? 'هر روز' : 'Daily'}</option>
                <option value="weekly">{locale === 'fa' ? 'هر هفته (شنبه)' : 'Weekly (Saturday)'}</option>
                <option value="monthly">
                  {locale === 'fa' ? 'هر ماه میلادی (روز اول)' : 'Monthly (the 1st)'}
                </option>
              </select>
            </label>
            <label className="block space-y-1 text-xs">
              <span className="font-medium text-zinc-600 dark:text-zinc-300">
                {locale === 'fa' ? 'محدودیت سرعت (B/s)' : 'Rate Limit (B/s)'}
              </span>
              <input
                type="number"
                dir="ltr"
                min={0}
                value={draft.rateBps}
                onChange={(e) => {
                  setDraft((d) => ({ ...d, rateBps: Number(e.target.value) }));
                }}
                className="w-full rounded-lg border border-zinc-200 bg-zinc-50 px-3 py-2 font-mono text-xs dark:border-zinc-800 dark:bg-zinc-950"
              />
            </label>
          </div>

          <label className="flex items-center gap-2 text-xs">
            <input
              type="checkbox"
              checked={draft.adaptiveLanes}
              onChange={(e) => {
                const adaptiveLanes = e.target.checked;
                setDraft((d) => ({ ...d, adaptiveLanes }));
              }}
            />
            {locale === 'fa'
              ? 'تنظیم خودکار لاین‌های TCP تا سقف هدف (حداقل هدف ۲)'
              : 'Adapt TCP lanes up to the target (set target ≥ 2)'}
          </label>
          <div className="grid grid-cols-2 gap-3">
            <label className="block space-y-1 text-xs">
              <span className="font-medium text-zinc-600 dark:text-zinc-300">
                {locale === 'fa' ? 'لاین فعال هدف' : 'Target Active Lanes'}
              </span>
              <input
                type="number"
                dir="ltr"
                min={1}
                value={draft.targetActiveLanes}
                onChange={(e) => {
                  setDraft((d) => ({ ...d, targetActiveLanes: Number(e.target.value) }));
                }}
                className="w-full rounded-lg border border-zinc-200 bg-zinc-50 px-3 py-2 font-mono text-xs dark:border-zinc-800 dark:bg-zinc-950"
              />
            </label>
            <label className="block space-y-1 text-xs">
              <span className="font-medium text-zinc-600 dark:text-zinc-300">
                {locale === 'fa' ? 'لاین پشتیبان گرم' : 'Warm Standby Lanes'}
              </span>
              <input
                type="number"
                dir="ltr"
                min={0}
                value={draft.warmStandbyLanes}
                onChange={(e) => {
                  setDraft((d) => ({ ...d, warmStandbyLanes: Number(e.target.value) }));
                }}
                className="w-full rounded-lg border border-zinc-200 bg-zinc-50 px-3 py-2 font-mono text-xs dark:border-zinc-800 dark:bg-zinc-950"
              />
            </label>
          </div>
          <div className="grid grid-cols-2 gap-3">
            {(['minReadyLanes', 'maxTotalLanes'] as const).map((key) => (
              <label key={key} className="text-xs">
                {key === 'minReadyLanes'
                  ? locale === 'fa'
                    ? 'حداقل لاین آماده'
                    : 'Minimum ready lanes'
                  : locale === 'fa'
                    ? 'سقف کل لاین‌ها'
                    : 'Maximum total lanes'}
                <input
                  type="number"
                  dir="ltr"
                  min={1}
                  value={draft[key]}
                  onChange={(e) => {
                    const value = Number(e.target.value);
                    setDraft((d) => ({ ...d, [key]: value }));
                  }}
                  className="mt-1 w-full rounded-lg border p-2 dark:bg-zinc-950"
                />
              </label>
            ))}
          </div>
          {draft.members.filter((member) => member.role === 'exit').length > 1 && (
            <div className="grid grid-cols-3 gap-3">
              {(
                [
                  ['failoverAfterSeconds', 'رفتن به پشتیبان (ثانیه)', 'Move to backup after (s)', 3600],
                  ['failbackAfterSeconds', 'بازگشت به اصلی (ثانیه)', 'Move back after (s)', 3600],
                  ['failoverLossPercent', 'اتلاف بسته برای جابه‌جایی (٪)', 'Packet loss to move (%)', 100],
                ] as const
              ).map(([key, fa, en, max]) => (
                <label key={key} className="text-xs">
                  {locale === 'fa' ? fa : en}
                  <input
                    type="number"
                    dir="ltr"
                    min={1}
                    max={max}
                    value={draft[key]}
                    onChange={(e) => {
                      const value = Number(e.target.value);
                      setDraft((d) => ({ ...d, [key]: value }));
                    }}
                    className="mt-1 w-full rounded-lg border p-2 dark:bg-zinc-950"
                  />
                </label>
              ))}
            </div>
          )}

          {draft.members.map((member, index) => (
            <fieldset key={member.peerId} className="grid grid-cols-2 gap-2">
              <legend dir="ltr">
                {member.peerId} · {displayLabel(member.role, locale === 'fa')}
              </legend>
              <label className="col-span-full">
                {locale === 'fa'
                  ? 'IP مبدأ مخصوص این تانل (خالی برای تنظیم همتا)'
                  : 'Tunnel source IPs (empty inherits peer)'}
                <input
                  dir="ltr"
                  className="block w-full rounded border p-2 dark:bg-zinc-950"
                  name={'sources-' + member.peerId}
                  defaultValue={member.sourceIPs?.join(', ') ?? ''}
                  onChange={(e) => {
                    const sourceIPs = e.target.value.split(/[,،\s]+/).filter(Boolean);
                    setDraft((old) => ({
                      ...old,
                      members: old.members.map((m, i) => (i === index ? { ...m, sourceIPs } : m)),
                    }));
                  }}
                />
              </label>
              {(['weight', 'priority'] as const).map((key) => (
                <label key={key}>
                  {key === 'weight'
                    ? locale === 'fa'
                      ? 'وزن'
                      : 'Weight'
                    : locale === 'fa'
                      ? 'اولویت'
                      : 'Priority'}
                  <input
                    name={key + '-' + member.peerId}
                    className="block w-full rounded border p-2 dark:bg-zinc-950"
                    type="number"
                    min={0}
                    required
                    value={member[key] ?? 0}
                    onChange={(e) => {
                      const n = Number(e.target.value);
                      setDraft((old) => ({
                        ...old,
                        members: old.members.map((m, i) => (i === index ? { ...m, [key]: n } : m)),
                      }));
                    }}
                  />
                </label>
              ))}
            </fieldset>
          ))}
        </div>
        <div className="mt-4 flex items-center justify-end gap-2 border-t border-zinc-200 pt-3 dark:border-zinc-800">
          <button
            type="button"
            onClick={onClose}
            className="cursor-pointer rounded-lg border border-zinc-300 px-3 py-1.5 text-xs font-medium dark:border-zinc-700"
          >
            {locale === 'fa' ? 'انصراف' : 'Cancel'}
          </button>
          <button
            type="submit"
            disabled={pending}
            className="cursor-pointer rounded-lg bg-emerald-500 px-4 py-1.5 text-xs font-semibold text-zinc-950 hover:bg-emerald-400 disabled:opacity-50"
          >
            {pending
              ? locale === 'fa'
                ? 'در حال اعمال...'
                : 'Applying...'
              : locale === 'fa'
                ? 'ذخیره تغییرات'
                : 'Save Changes'}
          </button>
        </div>
      </form>
    </div>
  );
}
