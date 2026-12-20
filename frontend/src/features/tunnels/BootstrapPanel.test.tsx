import { fireEvent, screen, waitFor } from '@testing-library/react';
import { afterEach, expect, it, vi } from 'vitest';
import { renderWithProviders } from '@/test/render';
import { api } from '@/shared/api/client';
import { BootstrapPanel } from './BootstrapPanel';

afterEach(() => {
  vi.restoreAllMocks();
});
const plan = {
  id: 'link1',
  entries: [{ id: 'one', ip: '192.0.2.1', sshPort: 22 }],
  exits: [{ id: 'two', ip: '198.51.100.1', sshPort: 22 }],
  listenPort: 9000,
  targetPort: 8443,
  transportPort: 19000,
};
it('reviews pinned hosts and submits only the revision and plan after confirmation', async () => {
  vi.spyOn(api, 'GET').mockResolvedValue({
    data: { revision: 'reviewed', plans: [plan] },
    response: new Response(),
  });
  const post = vi
    .spyOn(api, 'POST')
    .mockResolvedValue({ data: { stage: 'ready' }, response: new Response() });
  renderWithProviders(<BootstrapPanel fa={false} />);
  fireEvent.click(screen.getByRole('button', { name: /Install on fresh servers/ }));
  expect(await screen.findByText(/192.0.2.1/)).toBeVisible();
  fireEvent.click(screen.getByText('Review installation'));
  fireEvent.click(screen.getByText('Cancel'));
  expect(post).not.toHaveBeenCalled();
  fireEvent.click(screen.getByText('Review installation'));
  fireEvent.click(screen.getByText('Confirm and install group'));
  await waitFor(() => {
    expect(post).toHaveBeenCalledWith('/fleet/bootstrap', { body: { id: 'link1', revision: 'reviewed' } });
  });
  expect(await screen.findByText(/Group installed/)).toBeVisible();
});
it('shows rollback uncertainty instead of success', async () => {
  vi.spyOn(api, 'GET').mockResolvedValue({
    data: { revision: 'r', plans: [plan] },
    response: new Response(),
  });
  vi.spyOn(api, 'POST').mockResolvedValue({
    data: { stage: 'start', host: 'one', unconfirmed: ['two'] },
    response: new Response(),
  });
  renderWithProviders(<BootstrapPanel fa={true} />);
  fireEvent.click(screen.getByText(/نصب گروهی/));
  fireEvent.click(await screen.findByText('بازبینی نصب'));
  fireEvent.click(screen.getByText('تأیید و نصب گروه'));
  expect(await screen.findByRole('alert')).toHaveTextContent('تأیید نشد');
  expect(screen.getByRole('alert')).toHaveTextContent('two');
});
