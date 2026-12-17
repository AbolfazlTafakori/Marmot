import { screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { LiveContext } from '@/app/live';
import { renderWithProviders, stubFetchRoutes } from '@/test/render';
import { DashboardPage } from './DashboardPage';

afterEach(() => {
  vi.unstubAllGlobals();
});

describe('DashboardPage & TopologyGraph', () => {
  it('renders live hero KPIs, multi-layer topology lanes, and switches lane inspector on click', async () => {
    stubFetchRoutes({
      'GET /api/v1/node/status': {
        status: 200,
        body: {
          nodeId: 'iran-edge-01',
          role: 'hybrid',
          version: '1.0.0',
          uptimeSec: 3600,
          sessions: 2,
          streams: 14,
          bytesIn: 1024 * 1024,
          bytesOut: 2048 * 1024,
          cpuPct: 18.5,
          memPct: 42.1,
          kernelBbr: true,
          bestRttMs: 4.2,
          bestJitterMs: 0.8,
          lossPct: 0.1,
          fecRecovered: 7,
          peers: [{ id: 'kharej-01', state: 'up', activePaths: 2, rttMs: 4.2, lossPct: 0.1 }],
        },
      },
      'GET /api/v1/peers': {
        status: 200,
        body: [
          {
            id: 'kharej-01',
            publicKey: 'ed25519:test',
            ipv4Pool: ['198.51.100.10'],
            endpoints: [{ transport: 'udp', direction: 'both', ports: [41000] }],
          },
        ],
      },
      'GET /api/v1/peers/kharej-01/paths': {
        status: 200,
        body: [
          {
            id: 'path-udp',
            local: '127.0.0.1:50000',
            remote: '198.51.100.10:41000',
            transport: 'udp',
            role: 'active',
            rttMs: 4.2,
            jitterMs: 0.8,
            lossPct: 0,
            throughputBps: 12_500_000,
            score: 0.94,
          },
          {
            id: 'path-tls',
            local: '127.0.0.1:50001',
            remote: '198.51.100.10:9443',
            transport: 'tls',
            role: 'standby',
            rttMs: 9.6,
            jitterMs: 1.4,
            lossPct: 0.2,
            throughputBps: 0,
            score: 0.85,
          },
        ],
      },
      'GET /api/v1/stats/traffic': {
        status: 200,
        body: { stepSec: 60, points: [{ t: '2026-10-20T10:00:00Z', bytesIn: 2048, bytesOut: 4096 }] },
      },
    });

    const user = userEvent.setup();
    const { container } = renderWithProviders(
      <LiveContext.Provider
        value={{
          events: [],
          connected: true,
          rxMbps: 85.4,
          txMbps: 14.6,
          rxHistory: [10, 85.4],
          rttHistory: [4.5, 4.2],
          openWizard: () => undefined,
        }}
      >
        <DashboardPage />
      </LiveContext.Provider>,
      { withRouter: true },
    );

    expect(await screen.findByText('100')).toBeInTheDocument(); // 85.4 + 14.6 Mbps
    expect(screen.getByText('7 pkts')).toBeInTheDocument();
    expect(await screen.findByText('UDP+FEC')).toBeInTheDocument();

    // Click the second SVG carrier lane group to switch the telemetry inspector to TLS 1.3+uTLS.
    const laneGroups = Array.from(container.querySelectorAll('svg g.cursor-pointer'));
    expect(laneGroups).toHaveLength(2);
    const secondLane = laneGroups[1];
    if (!secondLane) throw new Error('missing second SVG lane');
    await user.click(secondLane);

    await waitFor(() => {
      expect(screen.getByText('TLS 1.3+uTLS')).toBeInTheDocument();
      expect(screen.getByText('9.6 ms')).toBeInTheDocument();
    });
  });

  it('renders degraded alert banner with direct link to Path Lab when a peer is down', async () => {
    stubFetchRoutes({
      'GET /api/v1/node/status': {
        status: 200,
        body: {
          nodeId: 'iran-edge-01',
          role: 'relay',
          version: '1.0.0',
          uptimeSec: 120,
          sessions: 0,
          streams: 0,
          bytesIn: 0,
          bytesOut: 0,
          peers: [{ id: 'kharej-down', state: 'down', activePaths: 0, rttMs: 0, lossPct: 100 }],
        },
      },
      'GET /api/v1/peers': { status: 200, body: [] },
      'GET /api/v1/peers/kharej-down/paths': { status: 200, body: [] },
      'GET /api/v1/stats/traffic': { status: 200, body: { stepSec: 60, points: [] } },
    });

    renderWithProviders(<DashboardPage />, { withRouter: true });
    expect(await screen.findByRole('link', { name: /آزمایشگاه مسیر/ })).toHaveAttribute('href', '/lab');
  });
});
