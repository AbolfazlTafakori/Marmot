import { screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { renderWithProviders, stubFetchRoutes } from '@/test/render';
import { PortsPage } from './PortsPage';

afterEach(() => {
  vi.unstubAllGlobals();
});

const panel = {
  'GET /api/v1/steering': {
    status: 200,
    body: { ports: [{ port: 443, class: 'tunneled', protocols: ['tcp'] }], protectedPorts: [2222, 7443] },
  },
  'GET /api/v1/config/sections/security': {
    status: 200,
    body: { version: 'v', values: { listen: '127.0.0.1:7443' } },
  },
};
const viewer = { id: '3', username: 'v', role: 'viewer', totpEnabled: true, csrfToken: 'c' } as const;

describe('PortsPage', () => {
  // steering.protected_ports may leave SSH's port out or name another one.
  it('lists the protected ports the server names and no others', async () => {
    stubFetchRoutes(panel);
    renderWithProviders(<PortsPage />);
    await screen.findByText(':7443/TCP');
    expect(screen.getByText(':2222/TCP').closest('div')).not.toHaveTextContent('پنل');
    expect(screen.queryByText(/:22\/TCP|OpenSSH/)).toBeNull();
  });

  // In a right-to-left page each part keeps its own direction, so that the
  // colon, the arrow and the brackets stay where they belong.
  it('isolates addresses, names and mappings from the page direction', async () => {
    stubFetchRoutes({
      ...panel,
      'GET /api/v1/steering': {
        status: 200,
        body: {
          ports: [{ port: 443, class: 'tunneled', protocols: ['tcp'], targetPort: 8443 }],
          protectedPorts: [7443],
        },
      },
    });
    renderWithProviders(<PortsPage />);
    const address = await screen.findByText(':7443/TCP');
    expect(address.closest('bdi')).toHaveAttribute('dir', 'ltr');
    const name = screen.getByText('پنل وب مارموت');
    expect(name.tagName).toBe('BDI');
    expect(address.compareDocumentPosition(name)).toBe(Node.DOCUMENT_POSITION_FOLLOWING);
    expect(screen.getByText(':443 → :8443 (TCP)').closest('bdi')).toHaveAttribute('dir', 'ltr');
  });

  it('has no title of its own inside the console', async () => {
    stubFetchRoutes(panel);
    renderWithProviders(<PortsPage />);
    await screen.findByText(/7443/);
    expect(screen.queryByRole('heading', { level: 1 })).toBeNull();
  });

  it('shows an owner the port the server listens on, not the one in the address bar', async () => {
    stubFetchRoutes(panel);
    renderWithProviders(<PortsPage />);
    const address = await screen.findByText(':7443/TCP');
    expect(address.closest('div')).toHaveTextContent('پنل وب مارموت');
  });

  it('does not guess which protected port is the panel for other roles', async () => {
    const calls = stubFetchRoutes(panel);
    renderWithProviders(<PortsPage />, { me: viewer });
    expect(await screen.findByText(':2222/TCP')).toBeInTheDocument();
    expect(screen.queryByText('پنل وب مارموت')).toBeNull();
    expect(calls.map((c) => new URL(c.url).pathname)).toEqual(['/api/v1/steering']);
  });

  it('puts save before add and labels every cell and control of a rule', async () => {
    stubFetchRoutes(panel);
    renderWithProviders(<PortsPage />);
    const save = await screen.findByRole('button', { name: 'ذخیره و اعمال' });
    const add = screen.getByRole('button', { name: 'افزودن پورت' });
    expect(save.compareDocumentPosition(add)).toBe(Node.DOCUMENT_POSITION_FOLLOWING);
    const row = screen.getByRole('button', { name: 'حذف' }).closest('tr');
    expect([...(row?.cells ?? [])].filter((c) => c.dataset.label)).toHaveLength(6);
    expect(row?.closest('table')).toHaveClass('cards');
  });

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

    // Summary rows can render before the editable form is initialized.
    await user.click(await screen.findByRole('button', { name: 'ذخیره و اعمال' }));
    await waitFor(() => {
      expect(savedBody).not.toBeNull();
    });
  });
});
