import type { Schemas } from '@/shared/api/client';

type Policy = Schemas['FleetLanes'];
import { validLanes } from './lanePolicy';

export function FleetLanes({
  fa,
  policy,
  onChange,
}: {
  fa: boolean;
  policy: Policy;
  onChange: (p: Policy) => void;
}) {
  const names = fa
    ? { active: 'لاین فعال', warm: 'لاین آمادهٔ پشتیبان', ready: 'حداقل لاین سالم' }
    : { active: 'Active lanes', warm: 'Warm standby lanes', ready: 'Minimum healthy lanes' };
  return (
    <div className="space-y-2">
      <div className="grid gap-2 sm:grid-cols-3">
        {(['active', 'warm', 'ready'] as const).map((field) => (
          <label key={field}>
            {names[field]}
            <input
              className="block w-full rounded border border-zinc-400 bg-transparent p-2"
              type="number"
              min={field === 'warm' ? 0 : 1}
              max={64}
              dir="ltr"
              value={policy[field]}
              onChange={(e) => {
                onChange({ ...policy, [field]: Number(e.target.value) });
              }}
            />
          </label>
        ))}
      </div>
      <label className="flex items-center gap-2">
        <input
          type="checkbox"
          checked={policy.adaptive}
          onChange={(e) => {
            onChange({ ...policy, adaptive: e.target.checked });
          }}
        />
        {fa ? 'تنظیم خودکار لاین‌های TCP تا سقف فعال' : 'Adapt TCP lanes up to the active target'}
      </label>
      {!validLanes(policy) && (
        <p role="alert">
          {fa
            ? 'حداقل سالم بین ۱ و تعداد فعال، مجموع فعال و پشتیبان حداکثر ۶۴ و برای تنظیم خودکار حداقل دو لاین فعال لازم است.'
            : 'Minimum healthy must be 1 through active. Total lanes must not exceed 64. Adaptive needs at least two active lanes.'}
        </p>
      )}
    </div>
  );
}
