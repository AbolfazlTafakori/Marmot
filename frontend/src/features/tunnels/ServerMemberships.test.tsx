import { cleanup, fireEvent, screen } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import type { Schemas } from '@/shared/api/client';
import { renderWithProviders } from '@/test/render';
import { ServerMemberships } from './ServerMemberships';

type TunnelView = Schemas['TunnelView'];

const tunA: TunnelView = {
  id: 'tun-a',
  name: 'تانل فارسی A',
  enabled: true,
  state: 'ready',
  mode: 'relay',
  profile: 'stable',
  routing: 'balanced',
  generation: 2,
  readyMembers: 1,
  totalMembers: 1,
  activeLanes: 2,
  standbyLanes: 1,
  bytesUsed: 1024,
  quotaBytes: 1048576,
  quotaExceeded: false,
  updatedAt: '2026-12-17T12:00:00Z',
  members: [],
  services: [],
};

afterEach(cleanup);

describe('Server memberships', () => {
  const primary = {
    peerId: 'a',
    role: 'exit',
    weight: 1,
    priority: 1,
    enabled: true,
    ready: true,
    lanes: 1,
    bytesUsed: 0,
  } as const;
  const secondary = { ...primary, peerId: 'b' };
  const pair = { ...tunA, members: [primary, secondary] };
  function show(tunnel: TunnelView, writable = true) {
    renderWithProviders(
      <ServerMemberships fa={false} tunnels={[tunnel]} revision="r1" writable={writable} onSaved={vi.fn()} />,
    );
    fireEvent.click(screen.getByText(/Server memberships/));
  }
  it('does not expose mutations to viewers', () => {
    show(pair, false);
    expect(screen.queryByRole('checkbox')).toBeNull();
  });
  it('requires a ready replacement with enough lanes', () => {
    show({ ...pair, minReadyLanes: 2 });
    expect(screen.getByRole('checkbox')).toBeDisabled();
  });
  it('reviews explicit selections and resets on server change', () => {
    show(pair);
    fireEvent.click(screen.getByRole('checkbox'));
    fireEvent.click(screen.getByText(/Review/));
    expect(screen.getByRole('button', { name: 'Confirm and apply' })).toBeEnabled();
    fireEvent.click(screen.getByText('Cancel'));
    fireEvent.change(screen.getByRole('combobox', { name: 'Server' }), { target: { value: 'b' } });
    expect(screen.getByRole('checkbox')).not.toBeChecked();
  });
});
