import type { Schemas } from '@/shared/api/client';

type TunnelView = Schemas['TunnelView'];
export type TunnelPatchPayload = Partial<Schemas['TunnelCreateRequest']>;

export type TunnelProfile = NonNullable<Schemas['TunnelCreateRequest']['profile']>;
export type TunnelRouting = NonNullable<Schemas['TunnelCreateRequest']['routing']>;

export type QuotaReset = NonNullable<Schemas['TunnelCreateRequest']['quotaReset']>;

export interface TunnelEditDraft {
  members: Schemas['TunnelCreateRequest']['members'];
  name: string;
  profile: TunnelProfile;
  routing: TunnelRouting;
  quotaBytes: number;
  quotaReset: QuotaReset;
  rateBps: number;
  adaptiveLanes: boolean;
  targetActiveLanes: number;
  warmStandbyLanes: number;
  minReadyLanes: number;
  maxTotalLanes: number;
  failoverAfterSeconds: number;
  failbackAfterSeconds: number;
  failoverLossPercent: number;
  allowAmbiguousRetry: boolean;
}

export function draftFromTunnel(tun: TunnelView): TunnelEditDraft {
  const profile: TunnelProfile =
    tun.profile === 'low_latency' || tun.profile === 'bulk' ? tun.profile : 'stable';
  const routing: TunnelRouting =
    tun.routing === 'low_latency' || tun.routing === 'balanced' ? tun.routing : 'standby';
  return {
    members: tun.members.map(({ peerId, role, weight, priority, lanePolicy, sourceIPs }) => ({
      peerId,
      role,
      weight,
      priority,
      sourceIPs,
      ...(lanePolicy ? { lanePolicy } : {}),
    })),
    name: tun.name,
    profile,
    routing,
    quotaBytes: tun.quotaBytes,
    quotaReset: tun.quotaReset ?? '',
    rateBps: tun.rateBps ?? 0,
    adaptiveLanes: tun.adaptiveLanes ?? false,
    targetActiveLanes: tun.targetActiveLanes ?? 1,
    warmStandbyLanes: tun.warmStandbyLanes ?? 0,
    minReadyLanes: tun.minReadyLanes ?? 1,
    maxTotalLanes: tun.maxTotalLanes ?? 0,
    failoverAfterSeconds: tun.failoverAfterSeconds ?? 6,
    failbackAfterSeconds: tun.failbackAfterSeconds ?? 10,
    failoverLossPercent: tun.failoverLossPercent ?? 20,
    allowAmbiguousRetry: tun.allowAmbiguousRetry ?? false,
  };
}

export function validateTunnelDraft(draft: TunnelEditDraft): string[] {
  const errs: string[] = [];
  if (draft.quotaBytes < 0) errs.push('quotaBytes must be >= 0');
  if (draft.rateBps < 0) errs.push('rateBps must be >= 0');
  if (draft.targetActiveLanes < 1) errs.push('targetActiveLanes must be >= 1');
  if (draft.warmStandbyLanes < 0) errs.push('warmStandbyLanes must be >= 0');
  if (draft.minReadyLanes < 0) errs.push('minReadyLanes must be >= 0');
  if (draft.maxTotalLanes < 0) errs.push('maxTotalLanes must be >= 0');
  if (draft.failoverAfterSeconds < 1) errs.push('failoverAfterSeconds must be >= 1');
  if (draft.failbackAfterSeconds < 1) errs.push('failbackAfterSeconds must be >= 1');
  if (draft.failoverLossPercent < 1 || draft.failoverLossPercent > 100) {
    errs.push('failoverLossPercent must be 1..100');
  }
  if (draft.minReadyLanes > draft.targetActiveLanes) {
    errs.push('minReadyLanes cannot exceed targetActiveLanes');
  }
  if (draft.maxTotalLanes > 0 && draft.targetActiveLanes + draft.warmStandbyLanes > draft.maxTotalLanes) {
    errs.push('active and standby lanes cannot exceed maxTotalLanes');
  }
  return errs;
}

/**
 * Pure partial-update mapper: returns ONLY fields that changed between initial
 * and draft. Omitted fields remain undefined so the backend preserves existing
 * values, while intentional changes to 0 (e.g. clearing quotaBytes) are sent
 * explicitly as 0.
 */
export function buildTunnelPatch(initial: TunnelEditDraft, draft: TunnelEditDraft): TunnelPatchPayload {
  const patch: TunnelPatchPayload = {};
  if (draft.name !== initial.name) patch.name = draft.name;
  if (draft.profile !== initial.profile) patch.profile = draft.profile;
  if (draft.routing !== initial.routing) patch.routing = draft.routing;
  if (draft.quotaBytes !== initial.quotaBytes) patch.quotaBytes = draft.quotaBytes;
  if (draft.quotaReset !== initial.quotaReset) patch.quotaReset = draft.quotaReset;
  if (draft.rateBps !== initial.rateBps) patch.rateBps = draft.rateBps;
  if (draft.adaptiveLanes !== initial.adaptiveLanes) patch.adaptiveLanes = draft.adaptiveLanes;
  if (draft.targetActiveLanes !== initial.targetActiveLanes) {
    patch.targetActiveLanes = draft.targetActiveLanes;
  }
  if (draft.warmStandbyLanes !== initial.warmStandbyLanes) {
    patch.warmStandbyLanes = draft.warmStandbyLanes;
  }
  if (draft.minReadyLanes !== initial.minReadyLanes) {
    patch.minReadyLanes = draft.minReadyLanes;
  }
  if (draft.maxTotalLanes !== initial.maxTotalLanes) {
    patch.maxTotalLanes = draft.maxTotalLanes;
  }
  for (const key of ['failoverAfterSeconds', 'failbackAfterSeconds', 'failoverLossPercent'] as const) {
    if (draft[key] !== initial[key]) patch[key] = draft[key];
  }
  if (draft.allowAmbiguousRetry !== initial.allowAmbiguousRetry) {
    patch.allowAmbiguousRetry = draft.allowAmbiguousRetry;
  }
  if (
    draft.members.length !== initial.members.length ||
    draft.members.some((m, i) => {
      const prev = initial.members[i];
      return (
        !prev ||
        prev.peerId !== m.peerId ||
        prev.role !== m.role ||
        prev.weight !== m.weight ||
        prev.priority !== m.priority ||
        JSON.stringify(prev.lanePolicy) !== JSON.stringify(m.lanePolicy) ||
        (prev.sourceIPs ?? []).join(',') !== (m.sourceIPs ?? []).join(',')
      );
    })
  )
    patch.members = draft.members;
  return patch;
}
