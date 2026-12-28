import { screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { renderWithProviders, stubFetchRoutes } from '@/test/render';
import { PortsPage } from './PortsPage';

afterEach(() => {
  vi.unstubAllGlobals();
});

describe('PortsPage', () => {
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
});
