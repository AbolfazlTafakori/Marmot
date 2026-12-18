import { screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { renderWithProviders, stubFetchRoutes } from '@/test/render';
import { UnitEditor } from './UnitEditor';
afterEach(() => {
  vi.unstubAllGlobals();
});
it('edits a TUN profile with its loaded revision and no restart', async () => {
  const name = 'marmot-tun@link';
  const profile = {
    mode: 'tun',
    role: 'client',
    addr: '127.0.0.1:8000',
    local: 'fd44::1',
    peer: 'fd44::2',
    device: 'mt0',
    mtu: 1400,
  };
  let sent: unknown = null;
  const path = '/api/v1/system/units/marmot-tun%40link/profile';
  stubFetchRoutes({
    ['GET ' + path]: { status: 200, body: { revision: 'original', profile } },
    ['PUT ' + path]: (req) => {
      void req.json().then((v) => {
        sent = v;
      });
      return { status: 200, body: { revision: 'saved', profile: { ...profile, mtu: 1350 } } };
    },
  });
  const user = userEvent.setup();
  renderWithProviders(<UnitEditor name={name} fa={false} />);
  await user.click(screen.getByText('Profile'));
  const mtu = await screen.findByLabelText('MTU');
  await user.clear(mtu);
  await user.type(mtu, '1350');
  await user.click(screen.getByText('Save profile'));
  await waitFor(() => {
    expect(sent).toEqual({ revision: 'original', profile: { ...profile, mtu: 1350 } });
  });
  expect(await screen.findByRole('status')).toHaveTextContent('Saved');
});
