import type { Schemas } from '@/shared/api/client';
import { validLanes } from './lanePolicy';
type Plan = Schemas['BootstrapPlan'];
export function extraServices(p: Plan) {
  return [...(p.services ?? []), ...(p.tunnels ?? []).flatMap((t) => t.services)];
}

export function validRoutes(p: Plan) {
  const tunnels = p.tunnels ?? [];
  const ids = new Set([p.id]);
  const all = extraServices(p);
  const ports = new Set([
    7443,
    p.transportPort,
    ...p.entries.map((h) => h.sshPort),
    ...p.exits.map((h) => h.sshPort),
    p.targetPort,
    ...all.map((s) => s.targetPort),
  ]);
  if (all.length >= 128 || tunnels.length >= 32 || ports.has(p.listenPort)) return false;
  ports.add(p.listenPort);
  for (const t of tunnels) {
    if (!t.id.trim() || ids.has(t.id) || !t.services.length || (t.lanes && !validLanes(t.lanes)))
      return false;
    ids.add(t.id);
  }
  for (const group of [[{ id: 'app' }, ...(p.services ?? [])], ...tunnels.map((t) => t.services)]) {
    if (new Set(group.map((s) => s.id)).size !== group.length) return false;
  }
  return all.every((s) => {
    if (
      !s.id.trim() ||
      ports.has(s.listenPort) ||
      ![s.listenPort, s.targetPort].every((v) => Number.isInteger(v) && v >= 1024 && v <= 65535)
    )
      return false;
    ports.add(s.listenPort);
    return true;
  });
}
