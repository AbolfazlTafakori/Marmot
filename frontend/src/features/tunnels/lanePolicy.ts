import type { Schemas } from '@/shared/api/client';

type Policy = Schemas['FleetLanes'];
export const defaultLanes: Policy = { active: 2, warm: 0, ready: 1, adaptive: false };

export function validLanes(p: Policy) {
  return (
    [p.active, p.warm, p.ready].every(Number.isInteger) &&
    p.ready >= 1 &&
    p.ready <= p.active &&
    p.warm >= 0 &&
    p.active + p.warm <= 64 &&
    (!p.adaptive || p.active >= 2)
  );
}
