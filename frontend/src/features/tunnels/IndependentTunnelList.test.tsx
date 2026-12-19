import { cleanup, fireEvent, render, screen } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { I18nProvider } from '@/shared/i18n/I18nProvider';
import type { Schemas } from '@/shared/api/client';
import { renderWithProviders } from '@/test/render';
import { ServerMemberships } from './ServerMemberships';
import { IndependentTunnelList } from './IndependentTunnelList';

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

describe('IndependentTunnelList (R10)', () => {
  it('displays real error and Retry button on GET /tunnels failure instead of empty list', () => {
    const onRetry = vi.fn();
    render(
      <I18nProvider>
        <IndependentTunnelList
          tunnels={undefined}
          isError={true}
          error={new Error('backend unreachable 503')}
          locale="fa"
          canOperate={true}
          busy={false}
          onRetry={onRetry}
          onEdit={vi.fn()}
          onStart={vi.fn()}
          onStop={vi.fn()}
          onClone={vi.fn()}
          onDelete={vi.fn()}
        />
      </I18nProvider>,
    );
    expect(screen.getByTestId('v2-tunnels-error')).toBeTruthy();
    fireEvent.click(screen.getByRole('button', { name: 'تلاش مجدد' }));
    expect(onRetry).toHaveBeenCalledTimes(1);
  });

  it('renders independent tunnels and wires Edit, Stop, Clone, Delete actions', () => {
    const onEdit = vi.fn();
    const onStop = vi.fn();
    const onClone = vi.fn();
    const onDelete = vi.fn();
    render(
      <I18nProvider>
        <IndependentTunnelList
          tunnels={[tunA]}
          isError={false}
          error={null}
          locale="en"
          canOperate={true}
          busy={false}
          onRetry={vi.fn()}
          onEdit={onEdit}
          onStart={vi.fn()}
          onStop={onStop}
          onClone={onClone}
          onDelete={onDelete}
        />
      </I18nProvider>,
    );
    expect(screen.getByTestId('tunnel-card-tun-a')).toBeTruthy();
    fireEvent.click(screen.getByRole('button', { name: 'Edit' }));
    fireEvent.click(screen.getByRole('button', { name: 'Stop' }));
    fireEvent.click(screen.getByRole('button', { name: 'Clone' }));
    fireEvent.click(screen.getByRole('button', { name: 'Delete tun-a' }));
    expect(onEdit).toHaveBeenCalledWith(tunA);
    expect(onStop).toHaveBeenCalledWith('tun-a');
    expect(onClone).toHaveBeenCalledWith(tunA);
    expect(onDelete).toHaveBeenCalledWith('tun-a');
  });
});

it('groups ACK shares by session, preserves exact 64-bit IDs and omits unknown shares', () => {
  const paths: NonNullable<Schemas['TunnelMemberView']['paths']> = [
    {
      session: 'a',
      id: 1,
      idText: '18014398509481985',
      state: 'active',
      transport: 'tcp',
      ackedBytes: 25,
      profile: 'marmot-awg@west',
      sentBytesText: '18014398509481987',
      receivedBytesText: '0',
    },
    { session: 'a', id: 2, state: 'active', transport: 'tcp', ackedBytes: 75 },
    { session: 'b', id: 3, state: 'active', transport: 'udp', ackedBytes: 1 },
    { session: 'c', id: 4, state: 'standby', transport: 'udp' },
  ];
  const members: TunnelView['members'] = [
    {
      peerId: 'edge',
      role: 'exit',
      weight: 2,
      priority: 1,
      enabled: true,
      ready: true,
      bytesUsed: 0,
      lanes: 4,
      paths,
    },
  ];
  const view = render(
    <I18nProvider>
      <IndependentTunnelList
        tunnels={[{ ...tunA, members }]}
        isError={false}
        error={null}
        locale="en"
        canOperate={false}
        busy={false}
        onRetry={vi.fn()}
        onEdit={vi.fn()}
        onStart={vi.fn()}
        onStop={vi.fn()}
        onClone={vi.fn()}
        onDelete={vi.fn()}
      />
    </I18nProvider>,
  );
  const text = view.container.querySelector('details')?.textContent;
  for (const value of [
    '#18014398509481985',
    '25.0%',
    '75.0%',
    '100.0%',
    'ACK — · —',
    'marmot-awg@west',
    'TX 18014398509481987 B',
    'RX 0 B',
  ])
    expect(text).toContain(value);
});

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
