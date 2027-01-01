// Every action is drawn with the console's button classes: "btn" gives it a
// border in both themes and "primary" the theme's colour. Utility colours and
// borders on a <button> lose to the console's unlayered button rules.
import { screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { renderWithProviders, stubFetchRoutes } from '@/test/render';
import type { Schemas } from '@/shared/api/client';
import { SecurityOnboardingPage } from './auth/SecurityOnboardingPage';
import { PortsPage } from './ports/PortsPage';
import { SettingsPage } from './settings/SettingsPage';
import { ProfileGroups } from './system/ProfileGroups';
import { Editor } from './system/UnitEditor';
import { CloneTunnel } from './tunnels/CloneTunnel';
import { QuickPorts } from './tunnels/QuickPorts';

vi.mock('qrcode', () => ({
  default: { toDataURL: vi.fn().mockResolvedValue('data:image/png;base64,QQ==') },
}));
afterEach(() => {
  vi.unstubAllGlobals();
});

const button = (name: string) => screen.getByRole('button', { name });
const me = { id: '1', username: 'root', role: 'owner', totpEnabled: false, csrfToken: 'c' } as const;

it('onboarding: the steps are primary buttons and log out is a button', async () => {
  const first = renderWithProviders(<SecurityOnboardingPage />, {
    me: { ...me, mustChangePassword: true },
  });
  expect(button('ثبت رمز عبور جدید')).toHaveClass('btn', 'primary');
  expect(button('خروج')).toHaveClass('btn');
  first.unmount();

  stubFetchRoutes({ 'POST /api/v1/auth/totp': { status: 200, body: { uri: 'otpauth://totp/x' } } });
  renderWithProviders(<SecurityOnboardingPage />, { me: { ...me, totpSetupRequired: true } });
  const user = userEvent.setup();
  expect(button('روشن کردن')).toHaveClass('btn', 'primary');
  await user.click(button('روشن کردن'));
  expect(await screen.findByRole('button', { name: 'تأیید' })).toHaveClass('btn', 'primary');
});

it('account: log out is a button', () => {
  renderWithProviders(<SettingsPage />);
  expect(button('خروج')).toHaveClass('btn');
});

it('port rules: add, save and delete are buttons', async () => {
  stubFetchRoutes({
    'GET /api/v1/steering': {
      status: 200,
      body: { ports: [{ port: 443, class: 'tunneled', protocols: ['tcp'] }] },
    },
  });
  renderWithProviders(<PortsPage />);
  expect(await screen.findByRole('button', { name: 'ذخیره و اعمال' })).toHaveClass('btn', 'primary');
  expect(button('افزودن پورت')).toHaveClass('btn');
  expect(button('حذف')).toHaveClass('btn', 'danger');
});

it('quick ports: the button that opens them carries "btn"', () => {
  const tunnel = { id: 'a', services: [] } as unknown as Schemas['TunnelView'];
  renderWithProviders(<QuickPorts tunnel={tunnel} revision="v1" fa={false} busy={false} />);
  expect(button('Add ports')).toHaveClass('btn');
});

it('clone dialog: clone is primary and cancel is a button', () => {
  const tunnel = { id: 'a', services: [] } as unknown as Schemas['TunnelView'];
  renderWithProviders(<CloneTunnel fa={false} tunnel={tunnel} close={vi.fn()} />);
  expect(button('Clone')).toHaveClass('btn', 'primary');
  expect(button('Cancel')).toHaveClass('btn');
});

it('profile editor: save is a primary button', () => {
  renderWithProviders(
    <Editor
      name="marmot-tun@a"
      fa={false}
      initial={{ revision: 'r', profile: { mode: 'tun', role: 'client', addr: '' } }}
    />,
  );
  expect(button('Save profile')).toHaveClass('btn', 'primary');
});

it('server groups: the preview step is a primary button', async () => {
  const path = '/api/v1/system/profile-groups';
  stubFetchRoutes({
    ['GET ' + path]: { status: 200, body: ['edge'] },
    ['POST ' + path]: {
      status: 200,
      body: [
        {
          group: 'edge',
          side: 0,
          unit: 'marmot-awg@edge',
          value: { revision: 'r', profile: { mode: 'awg', role: 'server', addr: '' } },
        },
      ],
    },
  });
  renderWithProviders(<ProfileGroups fa={false} />);
  const user = userEvent.setup();
  await user.click(button('Manage server groups'));
  await user.click(await screen.findByText('edge'));
  await user.click(button('Load profiles'));
  expect(await screen.findByRole('button', { name: 'Preview changes' })).toHaveClass('btn', 'primary');
});
