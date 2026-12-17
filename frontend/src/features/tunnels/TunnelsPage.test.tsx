import { screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { renderWithProviders, stubFetchRoutes } from '@/test/render';
import { CreateTunnelWizard } from './CreateTunnelWizard';
import { TunnelsPage } from './TunnelsPage';

vi.mock('qrcode', () => ({
  default: { toDataURL: vi.fn().mockResolvedValue('data:image/png;base64,QQ==') },
}));

afterEach(() => {
  vi.unstubAllGlobals();
});

describe('TunnelsPage & CreateTunnelWizard', () => {
  it('displays active and pending-key tunnels and shows return pairing link on Join', async () => {
    stubFetchRoutes({
      'GET /api/v1/peers': {
        status: 200,
        body: [
          {
            id: 'kharej-pending',
            publicKey: 'pending',
            endpoints: [],
            health: { id: 'kharej-pending', state: 'down', activePaths: 0, rttMs: 0, lossPct: 0 },
          },
          {
            id: 'kharej-live',
            publicKey: 'ed25519:abc',
            ipv4Pool: ['198.51.100.7'],
            endpoints: [{ transport: 'udp', direction: 'both', ports: [41000], options: { mask: 'm' } }],
            health: { id: 'kharej-live', state: 'up', activePaths: 2, rttMs: 3.4, lossPct: 0 },
          },
        ],
      },
      'GET /api/v1/steering': {
        status: 200,
        body: { ports: [{ port: 443, class: 'tunneled', protocols: ['tcp', 'udp'], targetPort: 443 }] },
      },
      'POST /api/v1/tunnels/join': {
        status: 200,
        body: {
          peerId: 'iran-01',
          uri: 'marmot://pair.reply.sig',
          command: "sudo marmot link apply 'marmot://pair.reply.sig'",
        },
      },
    });

    const user = userEvent.setup();
    renderWithProviders(<TunnelsPage />, { withRouter: true });

    expect(await screen.findByText(/در انتظار لینک برگشت/)).toBeInTheDocument();
    expect(screen.getByText('UDP+Mask+FEC')).toBeInTheDocument();

    await user.click(screen.getByRole('button', { name: 'اتصال با لینک' }));
    await user.type(screen.getByPlaceholderText(/لینک marmot:\/\/pair/), 'marmot://pair.initiator.sig');
    await user.click(screen.getByRole('button', { name: 'اتصال آنی' }));

    expect(await screen.findByText(/لینک برگشت جفت‌سازی/)).toBeInTheDocument();
    expect(screen.getByText(/sudo marmot link apply 'marmot:\/\/pair\.reply\.sig'/)).toBeInTheDocument();
  });

  it('walks through the 4-step wizard and completes symmetric return-link pinning', async () => {
    let joined = false;
    const calls = stubFetchRoutes({
      'POST /api/v1/tunnels/wizard': {
        status: 201,
        body: {
          peerId: 'de-slot',
          uri: 'marmot://pair.leg1.sig',
          command: "sudo marmot link apply 'marmot://pair.leg1.sig'",
        },
      },
      'POST /api/v1/tunnels/join': () => {
        joined = true;
        return {
          status: 200,
          body: { peerId: 'de-fra-01', uri: 'marmot://pair.ack.sig', command: '' },
        };
      },
      'GET /api/v1/node/status': () => ({
        status: 200,
        body: {
          nodeId: 'iran-01',
          role: 'hybrid',
          version: '1.0',
          uptimeSec: 10,
          sessions: joined ? 1 : 0,
          streams: 0,
          bytesIn: 0,
          bytesOut: 0,
          peers: joined
            ? [{ id: 'de-fra-01', state: 'up', activePaths: 2, rttMs: 5.1, lossPct: 0 }]
            : [{ id: 'de-slot', state: 'down', activePaths: 0, rttMs: 0, lossPct: 0 }],
        },
      }),
    });

    const user = userEvent.setup();
    renderWithProviders(<CreateTunnelWizard onClose={() => undefined} onCreated={() => undefined} />);

    const nameInput = screen.getByPlaceholderText('de-fra-exit');
    await user.clear(nameInput);
    await user.type(nameInput, 'de-slot');
    await user.click(screen.getByRole('button', { name: 'ادامه' })); // -> step 2
    await user.click(screen.getByRole('button', { name: 'ادامه' })); // -> step 3
    await user.click(screen.getByRole('button', { name: 'ادامه' })); // -> POST /tunnels/wizard -> step 4

    expect(await screen.findByText(/گام ۱ از ۲/)).toBeInTheDocument();
    expect(screen.getByText(/هشدار امنیتی/)).toBeInTheDocument();

    await user.type(
      screen.getByPlaceholderText(/لینک marmot:\/\/pair\.\.\. صادرشده/),
      'marmot://pair.leg2.sig',
    );
    await user.click(screen.getByRole('button', { name: 'تکمیل جفت‌سازی' }));

    await waitFor(() => {
      expect(screen.getByText(/کلید عمومی سرور مقابل ثبت شد/)).toBeInTheDocument();
    });
    expect(calls.some((c) => c.url.endsWith('/api/v1/tunnels/wizard'))).toBe(true);
    expect(calls.some((c) => c.url.endsWith('/api/v1/tunnels/join'))).toBe(true);
  });
});
