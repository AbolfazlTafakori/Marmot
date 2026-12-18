import { screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { renderWithProviders, stubFetchRoutes } from '@/test/render';
import { ManagedUnits } from './ManagedUnits';
afterEach(() => {
  vi.unstubAllGlobals();
});
it('requires confirmation and sends observed state', async () => {
  const name = 'marmot-tun@link';
  let sent: unknown = null;
  stubFetchRoutes({
    'GET /api/v1/system/units': { status: 200, body: [{ name, state: 'active' }] },
    'POST /api/v1/system/units': (req) => {
      void req.json().then((v) => {
        sent = v;
      });
      return { status: 200, body: { name, state: 'inactive' } };
    },
  });
  const user = userEvent.setup();
  renderWithProviders(<ManagedUnits fa={false} />);
  await user.click(await screen.findByText('Stop'));
  await user.click(screen.getByText('Cancel'));
  expect(sent).toBeNull();
  await user.click(screen.getByText('Stop'));
  await user.click(screen.getByText('Confirm'));
  await waitFor(() => {
    expect(sent).toEqual({ name, action: 'stop', expected: 'active' });
  });
});
