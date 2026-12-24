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

it.each(['awg', 'openvpn'])('creates a %s profile without carrier credentials', async (family) => {
  const name = 'marmot-' + family + '@branch';
  const path = '/api/v1/system/units/' + encodeURIComponent(name) + '/profile';
  let sent: unknown = null;
  const profile = {
    mode: family === 'awg' ? 'awg' : 'openvpn-tcp',
    role: 'client',
    addr: '192.0.2.1:1194',
    device: 'mt0',
    local: '10.77.0.1',
    peer: '10.77.0.2',
  };
  stubFetchRoutes({
    ['GET ' + path]: { status: 200, body: { revision: '', profile: {} } },
    ['PUT ' + path]: (req) => {
      void req.json().then((v) => {
        sent = v;
      });
      return { status: 200, body: { revision: 'saved', profile } };
    },
  });
  const user = userEvent.setup();
  renderWithProviders(<UnitEditor name={name} fa={false} />);
  await user.click(screen.getByText('Profile'));
  await user.type(await screen.findByLabelText('Server address'), profile.addr);
  await user.type(screen.getByLabelText('Interface'), profile.device);
  await user.type(screen.getByLabelText('Local IP'), profile.local);
  await user.type(screen.getByLabelText('Peer IP'), profile.peer);
  if (family === 'openvpn') await user.selectOptions(screen.getByLabelText('Mode'), profile.mode);
  expect(screen.queryByLabelText('UUID')).toBeNull();
  await user.click(screen.getByText('Save profile'));
  await waitFor(() => {
    expect(sent).toMatchObject({ revision: '', profile });
    expect(sent).not.toHaveProperty('profile.mtu'); // empty: measured when the link starts
  });
});

it('switches local TUN to direct MASQUE with a bounded MTU', async () => {
  const name = 'marmot-tun@link';
  stubFetchRoutes({
    'GET /api/v1/system/units/marmot-tun%40link/profile': {
      status: 200,
      body: { revision: '', profile: {} },
    },
  });
  const user = userEvent.setup();
  renderWithProviders(<UnitEditor name={name} fa={false} />);
  await user.click(screen.getByText('Profile'));
  await user.type(await screen.findByLabelText('Local TCP mapping'), '127.0.0.1:8080');
  await user.selectOptions(screen.getByLabelText('Mode'), 'direct-masque');
  expect(screen.getByLabelText('Server address')).toHaveValue('');
  expect(screen.getByLabelText('MTU')).toHaveValue(1150);
  await user.type(screen.getByLabelText('Local IP'), 'fd77::1');
  expect(screen.getByLabelText('MTU')).toHaveValue(1280);
});

it('limits kernel options to the selected method', async () => {
  stubFetchRoutes({
    'GET /api/v1/system/units/marmot-kernel%40lab/profile': {
      status: 200,
      body: { revision: '', profile: {} },
    },
  });
  const user = userEvent.setup();
  renderWithProviders(<UnitEditor name="marmot-kernel@lab" fa={false} />);
  await user.click(screen.getByText('Profile'));
  const mode = await screen.findByLabelText('Mode');
  await user.selectOptions(mode, 'fou-gre');
  expect(screen.getByLabelText('UDP port')).toBeRequired();
  await user.type(screen.getByLabelText('GRE key'), '123');
  await user.selectOptions(mode, 'sit');
  expect(screen.queryByLabelText('UDP port')).toBeNull();
  expect(screen.queryByLabelText('GRE key')).toBeNull();
  await user.selectOptions(mode, 'xgre');
  expect(screen.getByLabelText('GRE key')).toBeRequired();
  expect(screen.getByLabelText('GRE key')).toHaveValue(null);
});

it('keeps Shabdiz UDP endpoints distinct from the transport selection', async () => {
  stubFetchRoutes({
    'GET /api/v1/system/units/marmot-shabdiz%40lab/profile': {
      status: 200,
      body: { revision: '', profile: {} },
    },
  });
  const user = userEvent.setup();
  renderWithProviders(<UnitEditor name="marmot-shabdiz@lab" fa={false} />);
  await user.click(screen.getByText('Profile'));
  const mode = await screen.findByLabelText('Mode');
  expect(mode).toHaveValue('shabdiz-udp');
  await user.selectOptions(mode, 'shabdiz-tcp');
  expect(screen.getByLabelText('Local UDP target')).toBeRequired();
  await user.selectOptions(screen.getByLabelText('Role'), 'server');
  expect(screen.getByLabelText('Local UDP listener')).toBeRequired();
  expect(screen.queryByLabelText('UUID')).toBeNull();
});
