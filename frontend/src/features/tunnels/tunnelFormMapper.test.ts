import { describe, expect, it } from 'vitest';
import {
  buildTunnelPatch,
  draftFromTunnel,
  validateTunnelDraft,
  type TunnelEditDraft,
} from './tunnelFormMapper';
import type { Schemas } from '@/shared/api/client';

type TunnelView = Schemas['TunnelView'];

const sampleTunnel: TunnelView = {
  id: 'tun-alpha',
  name: 'تانل اول',
  enabled: true,
  state: 'ready',
  mode: 'relay',
  profile: 'stable',
  routing: 'balanced',
  generation: 3,
  readyMembers: 1,
  totalMembers: 1,
  activeLanes: 2,
  standbyLanes: 1,
  bytesUsed: 4096,
  quotaBytes: 10485760,
  quotaExceeded: false,
  updatedAt: '2026-12-17T12:00:00Z',
  members: [],
  services: [],
};

describe('tunnelFormMapper (R10)', () => {
  it('preserves the manual default and toggles adaptation without changing lane counts', () => {
    const manual = draftFromTunnel({ ...sampleTunnel, targetActiveLanes: 3 });
    const adaptive = draftFromTunnel({ ...sampleTunnel, targetActiveLanes: 3, adaptiveLanes: true });
    expect(manual.adaptiveLanes).toBe(false);
    expect(buildTunnelPatch(manual, adaptive)).toEqual({ adaptiveLanes: true });
    expect(buildTunnelPatch(adaptive, manual)).toEqual({ adaptiveLanes: false });
    expect(buildTunnelPatch(adaptive, adaptive)).toEqual({});
  });
  it('clears an explicit member source list with an empty array', () => {
    const initial = draftFromTunnel(sampleTunnel);
    const member = { peerId: 'p1', role: 'exit' as const, sourceIPs: ['127.0.0.2'] };
    const members = [{ ...member, sourceIPs: [] }];
    expect(buildTunnelPatch({ ...initial, members: [member] }, { ...initial, members })).toEqual({ members });
  });
  it('uses configured targets even when every lane is offline', () => {
    const policy = {
      rateBps: 5500,
      minReadyLanes: 2,
      targetActiveLanes: 3,
      warmStandbyLanes: 1,
      maxTotalLanes: 5,
      allowAmbiguousRetry: true,
    };
    const draft = draftFromTunnel({ ...sampleTunnel, ...policy, activeLanes: 0, standbyLanes: 0 });
    expect(draft).toMatchObject(policy);
    expect(buildTunnelPatch(draft, { ...draft, rateBps: 0 })).toEqual({ rateBps: 0 });
    expect(validateTunnelDraft({ ...draft, maxTotalLanes: 3 })).not.toHaveLength(0);
  });
  it('sends only the changed failover setting and rejects impossible ones', () => {
    const initial = draftFromTunnel({ ...sampleTunnel, failoverAfterSeconds: 4 });
    expect(initial).toMatchObject({ failoverAfterSeconds: 4, failbackAfterSeconds: 10 });
    expect(buildTunnelPatch(initial, { ...initial, failoverAfterSeconds: 3 })).toEqual({
      failoverAfterSeconds: 3,
    });
    expect(validateTunnelDraft({ ...initial, failoverLossPercent: 0 })).not.toHaveLength(0);
  });
  it('sends a changed quota period, also when it is turned off', () => {
    const initial = draftFromTunnel({ ...sampleTunnel, quotaReset: 'monthly' });
    expect(initial.quotaReset).toBe('monthly');
    expect(buildTunnelPatch(initial, { ...initial, quotaReset: '' })).toEqual({ quotaReset: '' });
  });
  it('rename-only change emits ONLY name and omits quotaBytes/rateBps/lanes', () => {
    const initial = draftFromTunnel(sampleTunnel);
    const draft: TunnelEditDraft = { ...initial, name: 'تانل ویرایش‌شده' };
    const patch = buildTunnelPatch(initial, draft);
    expect(patch).toEqual({ name: 'تانل ویرایش‌شده' });
    expect('quotaBytes' in patch).toBe(false);
    expect('rateBps' in patch).toBe(false);
    expect('warmStandbyLanes' in patch).toBe(false);
  });

  it('explicitly clearing quotaBytes to 0 emits quotaBytes: 0', () => {
    const initial = draftFromTunnel(sampleTunnel);
    const draft: TunnelEditDraft = { ...initial, quotaBytes: 0 };
    const patch = buildTunnelPatch(initial, draft);
    expect(patch).toEqual({ quotaBytes: 0 });
  });

  it('rejects negative quota/rate/lane counts before API submission', () => {
    const initial = draftFromTunnel(sampleTunnel);
    const errs = validateTunnelDraft({
      ...initial,
      quotaBytes: -1,
      rateBps: -5,
      targetActiveLanes: 0,
    });
    expect(errs.length).toBeGreaterThanOrEqual(3);
  });
});

it('keeps roles and siblings intact when editing weight', () => {
  const initial = draftFromTunnel({
    ...sampleTunnel,
    members: [
      {
        peerId: 'p1',
        role: 'entry',
        weight: 2,
        priority: 1,
        enabled: true,
        ready: true,
        bytesUsed: 0,
        lanes: 1,
      },
      {
        peerId: 'p2',
        role: 'exit',
        weight: 3,
        priority: 4,
        enabled: false,
        ready: false,
        bytesUsed: 0,
        lanes: 0,
      },
    ],
  });
  const members = initial.members.map((m) => (m.peerId === 'p2' ? { ...m, weight: 8 } : m));
  expect(buildTunnelPatch(initial, { ...initial, members })).toEqual({
    members: [
      { peerId: 'p1', role: 'entry', weight: 2, priority: 1 },
      { peerId: 'p2', role: 'exit', weight: 8, priority: 4 },
    ],
  });
});
