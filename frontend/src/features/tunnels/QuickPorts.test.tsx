import { fireEvent, screen, waitFor } from '@testing-library/react';
import { it, expect, vi, afterEach } from 'vitest';
import { api, type Schemas } from '@/shared/api/client';
import { renderWithProviders } from '@/test/render';
import { QuickPorts } from './QuickPorts';
import { portBatch } from './portBatch';
import { fleetAlert } from './fleetAlert';

afterEach(() => {
  vi.restoreAllMocks();
});
it('rejects overlaps, partial addresses and invalid ports', () => {
  for (const bad of [
    '22',
    '0',
    '65536',
    '80=',
    '80=0',
    '80=example.org:443',
    '80=127.0.0.2:443',
    '9000,09000',
    Array.from({ length: 129 }, (_, i) => String(1000 + i)).join(','),
  ]) {
    expect(portBatch(bad, 'tcp', []).error).toBeTruthy();
  }
  const old: Schemas['TunnelServiceView'][] = [
    { id: 'one', port: 9000, protocols: ['tcp'], kind: 'port', class: 'vip' },
  ];
  expect(portBatch('9000', 'both', old).error).toBe('duplicate');
  expect(portBatch('9000', 'udp', old).items).toHaveLength(1);
});
it('submits only the reviewed additions with the pinned revision', async () => {
  const post = vi
    .spyOn(api, 'POST')
    .mockResolvedValue({ data: { version: 'v2', warnings: [] }, response: new Response() });
  const tunnel = { id: 'a', services: [] } as unknown as Schemas['TunnelView'];
  renderWithProviders(<QuickPorts tunnel={tunnel} revision="v1" fa={false} busy={false} />);
  fireEvent.click(screen.getByText('Add ports'));
  fireEvent.change(screen.getByLabelText('Port mappings'), { target: { value: '8443، 9000=127.0.0.1:80' } });
  fireEvent.click(screen.getByText('Review ports'));
  expect(post).not.toHaveBeenCalled();
  fireEvent.click(screen.getByText('Confirm addition'));
  await waitFor(() => {
    expect(post).toHaveBeenCalledWith('/tunnels/{tunnelId}/ports', {
      params: { path: { tunnelId: 'a' }, header: { 'If-Match': 'v1' } },
      body: {
        ports: [
          { port: 8443, targetPort: 8443, protocol: 'tcp' },
          { port: 9000, targetPort: 80, protocol: 'tcp' },
        ],
      },
    });
  });
});
it('only suppresses no-session warnings for intermittent nodes', () => {
  const node: Schemas['FleetNode'] = {
    id: 'a',
    publicKey: 'key',
    state: 'fresh',
    report: {
      id: 'a',
      at: 10,
      version: 'v',
      challenge: '',
      running: true,
      tunnels: 1,
      ready: 0,
      sessions: 0,
      streams: 0,
    },
  };
  expect(fleetAlert(node, false)).toBe('idle');
  expect(fleetAlert(node, true)).toBeNull();
  expect(fleetAlert({ ...node, state: 'stale' }, true)).toBe('stale');
  expect(fleetAlert({ ...node, state: 'pending' }, false)).toBeNull();
  if (node.report) node.report.running = false;
  expect(fleetAlert(node, true)).toBe('stopped');
});
