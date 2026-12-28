import type { Schemas } from '@/shared/api/client';

import { fleetText } from '@/shared/i18n/text/fleet';
import { validLanes } from './lanePolicy';

type Policy = Schemas['FleetLanes'];

export function FleetLanes({
  fa,
  policy,
  onChange,
}: {
  fa: boolean;
  policy: Policy;
  onChange: (p: Policy) => void;
}) {
  const t = fleetText(fa);
  return (
    <div className="space-y-2">
      <div className="grid gap-2 sm:grid-cols-3">
        {(['active', 'warm', 'ready'] as const).map((field) => (
          <label key={field}>
            {t.lanes[field]}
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
        {t.adapt}
      </label>
      {!validLanes(policy) && <p role="alert">{t.laneRules}</p>}
    </div>
  );
}
