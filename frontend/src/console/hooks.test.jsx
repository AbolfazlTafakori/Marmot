import { act, fireEvent, screen, waitFor } from '@testing-library/react';
import { afterEach, expect, it, vi } from 'vitest';
import { click, peer, renderConsole, type } from './harness';

afterEach(() => vi.useRealTimers());
const sent = (calls, method, path) =>
  calls.filter((c) => c.method === method && new URL(c.url).pathname === '/api/v1' + path);

it('announces a quota crossing once, from data that arrives after the first render', async () => {
  let over = false;
  const { qc } = renderConsole('peers', {
    '/peers': () => ({ status: 200, body: [{ ...peer, health: { ...peer.health, quotaExceeded: over } }] }),
  });
  await screen.findByText('exit-01', { selector: 'bdi' });
  over = true;
  await act(async () => qc.refetchQueries({ queryKey: ['peers'] }));
  expect(await screen.findByRole('status')).toHaveTextContent(/^\S?Quota exceeded/);
  await act(async () => qc.refetchQueries({ queryKey: ['peers'] }));
  await click('Notifications');
  expect(screen.getByRole('dialog').textContent.match(/Quota exceeded/g)).toHaveLength(1);
});

it('opens a new tunnel with the t key and leaves typing alone', async () => {
  renderConsole('tunnels');
  const filter = await screen.findByPlaceholderText('Filter…');
  fireEvent.keyDown(filter, { key: 't' });
  expect(screen.queryByRole('dialog')).toBeNull();
  await act(async () => fireEvent.keyDown(document.body, { key: 't' }));
  expect(screen.getByRole('dialog', { name: 'Create tunnel' })).toBeInTheDocument();
});

it('starts diagnostics once for a run link', async () => {
  const { calls, qc } = renderConsole('doctor?run=1', { 'POST /node/doctor': { results: [] } });
  await waitFor(() => expect(sent(calls, 'POST', '/node/doctor')).toHaveLength(1));
  await act(async () => qc.refetchQueries({ queryKey: ['peers'] }));
  expect(sent(calls, 'POST', '/node/doctor')).toHaveLength(1);
});

it('keeps asking the fleet until the enrolled node reports', async () => {
  const { calls } = renderConsole('nodes', { 'POST /fleet': {} });
  await click('Add node');
  await click('Fleet identity');
  type('Remote ID', 'edge-9');
  type('Public key', 'key');
  vi.useFakeTimers({ shouldAdvanceTime: true });
  await click('Enroll');
  await screen.findByText('Waiting for signed report');
  const before = sent(calls, 'GET', '/fleet').length;
  await act(async () => vi.advanceTimersByTimeAsync(9500));
  expect(sent(calls, 'GET', '/fleet').length).toBeGreaterThanOrEqual(before + 3);
});
