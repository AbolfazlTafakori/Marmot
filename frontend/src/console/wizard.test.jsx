import { act, fireEvent, screen, waitFor } from '@testing-library/react';
import { afterEach, expect, it, vi } from 'vitest';
import { click, renderConsole, type } from './harness';

afterEach(() => vi.restoreAllMocks());

const shared = {
  '/peers/exit-01/shared': { remote: { code: 'allowed' } },
  'POST /peers/exit-01/shared': async () => {},
};

async function toReview() {
  await click('Create tunnel');
  type('Tunnel ID', 'edge-02');
  fireEvent.input(screen.getByLabelText('Tunnel ID'), { target: { value: 'edge-02' } });
  type('Bind IP', '127.0.0.1');
  for (let i = 0; i < 4; i++) await click('Continue');
}

it('asks nothing after a shared wizard has finished', async () => {
  const native = vi.spyOn(window, 'confirm').mockReturnValue(true);
  const outcome = (code) => ({ local: { code, after: { id: 'edge-02', op: 'create' } }, remote: { code } });
  let posts = 0;
  renderConsole('tunnels', {
    ...shared,
    '/tunnels': { tunnels: [], version: 'v1' },
    'POST /peers/exit-01/shared': () => ({
      status: 200,
      body: posts++ ? outcome('committed') : { ...outcome('preview'), token: 't' },
    }),
  });
  await toReview();
  const summary = await screen.findByText('Configure both servers');
  await act(async () => {
    fireEvent.click(summary);
  });
  await click('Preview both servers');
  await click('Confirm both changes');
  await waitFor(() => expect(screen.queryByRole('dialog', { name: 'Create tunnel' })).toBeNull());
  await screen.findByText('Both servers confirmed');
  expect(native).not.toHaveBeenCalled();
  expect(screen.queryByRole('dialog')).toBeNull();
});
