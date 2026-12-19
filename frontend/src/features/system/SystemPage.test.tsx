import { screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { PortsPage } from '@/features/ports/PortsPage';
import { renderWithProviders, stubFetchRoutes } from '@/test/render';
import { SystemPage } from './SystemPage';

afterEach(() => {
  vi.unstubAllGlobals();
});

describe('PortsPage & SystemPage', () => {
  it('renders tunneled, VIP, and safety-locked buckets and saves port rules', async () => {
    let savedBody: unknown = null;
    stubFetchRoutes({
      'GET /api/v1/steering': {
        status: 200,
        body: {
          ports: [
            { port: 443, class: 'tunneled', protocols: ['tcp', 'udp'], targetPort: 443 },
            { port: 2053, class: 'vip', protocols: ['tcp'], targetPort: 2053 },
          ],
          bypassNote: 'Implicit bypass',
        },
      },
      'PUT /api/v1/steering': (req) => {
        void req.json().then((b) => {
          savedBody = b;
        });
        return {
          status: 200,
          body: {
            ports: [
              { port: 443, class: 'tunneled', protocols: ['tcp', 'udp'], targetPort: 443 },
              { port: 2053, class: 'vip', protocols: ['tcp'], targetPort: 2053 },
            ],
          },
        };
      },
    });

    const user = userEvent.setup();
    renderWithProviders(<PortsPage />);

    expect(await screen.findByText(':443 → :443 (TCP/UDP)')).toBeInTheDocument();
    expect(screen.getByText(':2053 → :2053 (2x Zero-Drop)')).toBeInTheDocument();
    expect(screen.getByText(/:22\/TCP — OpenSSH Daemon/)).toBeInTheDocument();

    // Summary rows can render before the editable form is initialized.
    await user.click(await screen.findByRole('button', { name: 'ذخیره و اعمال' }));
    await waitFor(() => {
      expect(savedBody).not.toBeNull();
    });
  });

  it('renders kernel sysctl optimizer, config revision history, and triggers 1-click rollback', async () => {
    let rolledBackTo = '';
    stubFetchRoutes({
      'GET /api/v1/system/units': { status: 200, body: [] },
      'GET /api/v1/system/sysctl': {
        status: 200,
        body: {
          items: [
            {
              key: 'net.ipv4.tcp_congestion_control',
              before: 'cubic',
              after: 'bbr',
              status: 'needs_tuning',
            },
          ],
        },
      },
      'POST /api/v1/system/sysctl': {
        status: 200,
        body: {
          items: [
            {
              key: 'net.ipv4.tcp_congestion_control',
              before: 'cubic',
              after: 'bbr',
              status: 'applied',
            },
          ],
        },
      },
      'GET /api/v1/config/history': {
        status: 200,
        body: [
          { version: 'aaaa1111bbbb2222', at: '2026-10-20T12:00:00Z', active: true, size: 512 },
          { version: '0000999988887777', at: '2026-10-20T11:00:00Z', active: false, size: 490 },
        ],
      },
      'POST /api/v1/config/rollback': (req) => {
        void req.json().then((b: { version: string }) => {
          rolledBackTo = b.version;
        });
        return { status: 200, body: { toml: '[node]\nid="n1"\n', version: '0000999988887777' } };
      },
      'GET /api/v1/config': {
        status: 200,
        body: { toml: '[node]\nid = "iran-01"\n', version: 'aaaa1111bbbb2222' },
      },
      'GET /api/v1/node/identity': {
        status: 200,
        body: { nodeId: 'iran-01', publicKey: 'ed25519:pk', joinToken: 'mt1.tok.sig' },
      },
    });

    const user = userEvent.setup();
    renderWithProviders(<SystemPage />);

    expect(await screen.findByText('net.ipv4.tcp_congestion_control')).toBeInTheDocument();
    await user.click(screen.getByRole('button', { name: 'اعمال بهینه‌سازی کرنل' }));
    expect(await screen.findByText('applied')).toBeInTheDocument();

    const rollbackBtn = await screen.findByRole('button', { name: 'بازگشت' });
    await user.click(rollbackBtn);
    await waitFor(() => {
      expect(rolledBackTo).toBe('0000999988887777');
    });
  });
});
