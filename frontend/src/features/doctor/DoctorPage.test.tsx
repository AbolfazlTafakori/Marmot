import { screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { renderWithProviders, stubFetchRoutes } from '@/test/render';
import { DoctorPage } from './DoctorPage';

afterEach(() => {
  vi.unstubAllGlobals();
});

describe('DoctorPage (Path Lab)', () => {
  it('runs a real doctor probe and highlights the winning carrier stack', async () => {
    stubFetchRoutes({
      'GET /api/v1/peers': {
        status: 200,
        body: [{ id: 'kharej-01', publicKey: 'ed25519:abc', endpoints: [] }],
      },
      'POST /api/v1/node/doctor': {
        status: 200,
        body: {
          results: [
            {
              peer: 'kharej-01',
              transport: 'udp',
              remote: '198.51.100.10:41000',
              ok: true,
              status: 'ok',
              dial_ms: 1.2,
              noise_ms: 3.1,
              rtt_ms: 18.4,
              jitter_ms: 0.9,
              loss: 0,
              session_version: 2,
              datagram: true,
              max_datagram_size: 1155,
              score: 21.5,
            },
            {
              peer: 'kharej-01',
              transport: 'ws',
              remote: '198.51.100.10:2083',
              ok: false,
              status: 'dial_timeout',
              hint: 'Check firewall or CDN proxy port',
            },
          ],
        },
      },
    });

    const user = userEvent.setup();
    renderWithProviders(<DoctorPage />, { withRouter: true });

    await user.click(screen.getByRole('button', { name: 'شروع بنچمارک واقعی' }));

    expect(await screen.findByText('بهترین مسیر واقعی شناسایی شد')).toBeInTheDocument();
    expect(screen.getByText('1155 B')).toBeInTheDocument();
    expect(screen.getByText(/Check firewall or CDN proxy port/)).toBeInTheDocument();
  });
});
