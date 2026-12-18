import type { Schemas } from '@/shared/api/client';
export function fleetAlert(node: Schemas['FleetNode'], intermittent: boolean) {
  if (node.state === 'stale') return 'stale';
  if (node.state !== 'fresh' || !node.report) return null;
  if (!node.report.running) return 'stopped';
  if (!intermittent && node.report.tunnels > 0 && node.report.sessions === 0) return 'idle';
  return null;
}
