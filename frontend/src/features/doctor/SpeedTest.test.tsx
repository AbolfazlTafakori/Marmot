import { screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { renderWithProviders, stubFetchRoutes } from '@/test/render';
import { SpeedTest } from './SpeedTest';

afterEach(() => {
  vi.unstubAllGlobals();
});

const result = {
  downBps: 412_000_000,
  upBps: 95_000_000,
  idlePingMs: 81.2,
  loadPingMs: 93.4,
  streams: 4,
  durationSec: 5,
};

describe('SpeedTest', () => {
  it('tests the first peer and shows both directions', async () => {
    stubFetchRoutes({ 'POST /api/v1/node/speedtest': { status: 200, body: result } });
    const user = userEvent.setup();
    renderWithProviders(<SpeedTest peers={['kharej-01', 'kharej-02']} />);
    await user.click(screen.getByRole('button', { name: 'شروع تست' }));
    expect(await screen.findByText(/412|۴۱۲/)).toBeInTheDocument();
    expect(screen.getByText(/95|۹۵/)).toBeInTheDocument();
  });

  it('cannot start without a peer', () => {
    renderWithProviders(<SpeedTest peers={[]} />);
    expect(screen.getByRole('button', { name: 'شروع تست' })).toBeDisabled();
  });
});
