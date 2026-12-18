import { fireEvent, screen, waitFor } from '@testing-library/react';
import { afterEach, expect, it, vi } from 'vitest';
import { renderWithProviders } from '@/test/render';
import { api } from '@/shared/api/client';
import { FleetPanel } from './FleetPanel';

afterEach(() => {
  vi.restoreAllMocks();
});
function show(owner: boolean) {
  const data = {
    local: { id: 'local', publicKey: 'my-key' },
    reporting: false,
    lastSent: 0,
    nodes: [
      { id: 'one', publicKey: 'key1', state: 'pending' },
      {
        id: 'two',
        publicKey: 'key2',
        state: 'stale',
        lastSeen: 100,
        report: {
          id: 'two',
          challenge: '',
          version: 'release',
          running: true,
          tunnels: 4,
          ready: 3,
          streams: 7,
          sessions: 2,
          at: 99,
        },
      },
    ],
  };
  const get = vi.spyOn(api, 'GET').mockResolvedValue({ data, response: new Response() });
  renderWithProviders(<FleetPanel fa={false} owner={owner} />);
  expect(get).not.toHaveBeenCalled();
  fireEvent.click(screen.getByText(/Remote server monitoring/));
}
it('distinguishes stale data and missing reports for a viewer', async () => {
  show(false);
  expect(await screen.findByText('Awaiting first report')).toBeVisible();
  expect(screen.getByText('Stale report')).toBeVisible();
  expect(screen.getByText('3/4')).toBeVisible();
  expect(screen.queryByText('Remove from monitoring')).toBeNull();
  expect(screen.queryByText('Enroll reporting server')).toBeNull();
});
it('pins revocation to the reviewed identity', async () => {
  const remove = vi
    .spyOn(api, 'DELETE')
    .mockResolvedValue({ data: undefined, response: new Response(null, { status: 204 }) });
  show(true);
  const first = (await screen.findAllByText('Remove from monitoring'))[0];
  if (!first) throw Error('missing action');
  fireEvent.click(first);
  expect(remove).not.toHaveBeenCalled();
  fireEvent.click(screen.getByText('Confirm removal'));
  await waitFor(() => {
    expect(remove).toHaveBeenCalledWith('/fleet/{nodeId}', {
      params: { path: { nodeId: 'one' }, header: { 'If-Match': 'key1' } },
    });
  });
});
