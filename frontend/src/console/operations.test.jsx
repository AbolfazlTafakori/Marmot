import { act, fireEvent, screen, waitFor, within } from '@testing-library/react';
import { expect, it } from 'vitest';
import { click, renderConsole, tunnel, type } from './harness';

const ok = (body) => () => ({ status: 200, body });
const find = (calls, method, path) =>
  calls.filter((c) => c.method === method && new URL(c.url).pathname === '/api/v1' + path);
const sent = async (calls, method, path) => {
  await waitFor(() => expect(find(calls, method, path)).toHaveLength(1));
  return find(calls, method, path)[0];
};
const body = async (request) => JSON.parse(await request.clone().text());
const inDialog = async (name) => {
  const button = within(screen.getByRole('dialog')).getByRole('button', { name });
  await act(async () => fireEvent.click(button));
};

const node = {
  id: 'edge-9',
  publicKey: 'node-public-key',
  state: 'fresh',
  report: {
    running: true,
    at: 1,
    role: 'exit',
    resources: { cpuPct: 7, memPct: 8, diskPct: 9, bytesIn: 1, bytesOut: 2 },
  },
};

it('removes a node with its public key as the version', async () => {
  const { calls } = renderConsole('nodes', {
    '/fleet': { nodes: [node] },
    'DELETE /fleet/edge-9': {},
  });
  await click('Remove');
  await inDialog('Confirm');
  const request = await sent(calls, 'DELETE', '/fleet/edge-9');
  expect(request.headers.get('If-Match')).toBe('node-public-key');
});

it('marks a stale report and a node that never reported', async () => {
  renderConsole('nodes', {
    '/fleet': {
      nodes: [
        { ...node, id: 'old-1', state: 'stale', lastSeen: 1_700_000_000 },
        { id: 'new-1', publicKey: 'k', state: 'pending' },
      ],
    },
  });
  const card = async (id) => (await screen.findByText(id, { selector: 'bdi' })).closest('.record');
  const stale = await card('old-1');
  expect(stale).toHaveTextContent('stale');
  expect(stale).toHaveTextContent('Last report');
  // No rate for a report that is not current.
  expect(stale.querySelector('.rates')).toHaveTextContent('——');
  const missing = await card('new-1');
  expect(missing).toHaveTextContent('pending');
  expect(missing.querySelectorAll('.resources .meter')).toHaveLength(0);
  expect(missing).toHaveTextContent('CPU —');
  expect(missing).toHaveTextContent('— sessions');
});

it('rolls the configuration back against the version it read', async () => {
  const old = { version: 'old-version-1234', at: '2026-01-01T00:00:00Z', size: 10 };
  const { calls } = renderConsole('config', {
    '/config': { toml: 'a = 1', version: 'v7' },
    '/config/history': [old],
    'POST /config/rollback': {},
  });
  await click('History');
  await click('Rollback');
  await screen.findByRole('dialog');
  await inDialog('Confirm');
  await waitFor(() => expect(find(calls, 'POST', '/config/rollback')).toHaveLength(2));
  const [preview, apply] = find(calls, 'POST', '/config/rollback');
  expect(new URL(preview.url).search).toBe('?preview=true');
  expect(new URL(apply.url).search).toBe('');
  for (const request of [preview, apply]) {
    expect(request.headers.get('If-Match')).toBe('v7');
    expect(await body(request)).toEqual({ version: old.version });
  }
});

it('runs the doctor for the chosen peer and shows each path', async () => {
  const { calls } = renderConsole('doctor', {
    'POST /node/doctor': {
      results: [{ peer: 'exit-01', transport: 'tcp', ok: true, status: 'ok', rtt_ms: 4.25 }],
      skipped_transports: ['ssh'],
    },
  });
  await screen.findByRole('button', { name: 'Run doctor' });
  type('Peer', 'exit-01');
  await click('Run doctor');
  expect(await body(await sent(calls, 'POST', '/node/doctor'))).toEqual({
    peer: 'exit-01',
    transport: '',
  });
  expect(await screen.findByText(/Highest ranked/)).toHaveTextContent('exit-01 · tcp · 4.3 ms');
  expect(screen.getByText('ssh')).toBeInTheDocument();
});

it('tests the speed of one chosen peer only', async () => {
  const { calls } = renderConsole('doctor', {
    'POST /node/speedtest': { downBps: 2_500_000, upBps: 1_000_000, idlePingMs: 3, loadPingMs: 9 },
  });
  const test = await screen.findByRole('button', { name: 'Test speed' });
  expect(test).toBeDisabled();
  type('Peer', 'exit-01');
  type('Seconds per direction', '7');
  await click('Test speed');
  expect(await body(await sent(calls, 'POST', '/node/speedtest'))).toEqual({
    peer: 'exit-01',
    seconds: 7,
    streams: 4,
  });
  expect(await screen.findByText('↓ 2.50 Mbps')).toBeInTheDocument();
  expect(screen.getByText('3 / 9 ms')).toBeInTheDocument();
});

it('stops, starts and deletes a tunnel, writing against the list version', async () => {
  for (const [button, enabled, method, sentBody] of [
    ['Stop', true, 'PUT', { enabled: false }],
    ['Start', false, 'PUT', { enabled: true }],
    ['Remove', true, 'DELETE', null],
  ]) {
    const view = renderConsole('tunnels', {
      '/tunnels': { tunnels: [{ ...tunnel, enabled }], version: 'v1' },
      'PUT /tunnels/edge-01': { version: 'v2' },
      'DELETE /tunnels/edge-01': {},
    });
    await click(button);
    await inDialog('Confirm');
    const request = await sent(view.calls, method, '/tunnels/edge-01');
    if (sentBody) {
      expect(request.headers.get('If-Match'), button).toBe('v1');
      expect(await body(request)).toEqual(sentBody);
    }
    view.unmount();
  }
});

it('applies a remote link and shows the link to send back', async () => {
  const { calls } = renderConsole('tunnels', {
    'POST /tunnels/join': { uri: 'marmot://reply', warnings: ['check the port'] },
  });
  await click('Join tunnel');
  type('Remote link or reply', '  marmot://offer  ');
  await click('Apply link');
  expect(await body(await sent(calls, 'POST', '/tunnels/join'))).toEqual({ uri: 'marmot://offer' });
  expect(await screen.findByText("marmot link apply 'marmot://reply'")).toBeInTheDocument();
  expect(screen.getByText('marmot://reply')).toBeInTheDocument();
  expect(screen.getByText('check the port')).toBeInTheDocument();
  expect(screen.getByLabelText('Remote link or reply')).toHaveValue('');
});

it('sends local services without a destination and with their own protocols', async () => {
  for (const [kind, protocols] of [
    ['mixed', ['tcp', 'udp']],
    ['http_connect', ['tcp']],
    ['socks5', ['tcp', 'udp']],
  ]) {
    const view = renderConsole('tunnels', {
      '/tunnels': { tunnels: [], version: 'v1' },
      'POST /tunnels/preview': { valid: true, issues: [] },
    });
    await click('Create tunnel');
    type('Tunnel ID', 'edge-02');
    type('Service', kind);
    if (kind === 'socks5') type('Bind IP', '');
    for (let i = 0; i < 4; i++) await click('Continue');
    await click('Validate');
    const request = await sent(view.calls, 'POST', '/tunnels/preview');
    const [service] = (await body(request)).create.services;
    expect(service, kind).toMatchObject({ kind, protocols, bind: '127.0.0.1' });
    expect(service, kind).not.toHaveProperty('targetPort');
    view.unmount();
  }
});

it('normalizes a stored service: no destination, fixed protocols, loopback where required', async () => {
  const stored = (id, kind, bind) => ({ id, kind, port: 1080, targetPort: 443, protocols: ['udp'], bind });
  const services = [
    stored('a', 'mixed', '0.0.0.0'),
    { ...stored('b', 'http_connect', '10.0.0.1'), port: 1081 },
    { ...stored('c', 'socks5', ''), port: 1082 },
    { ...stored('d', 'socks5', '10.0.0.2'), port: 1083 },
  ];
  const { calls } = renderConsole('tunnels', {
    '/tunnels': { tunnels: [{ ...tunnel, mode: 'exit', services }], version: 'v1' },
    'POST /tunnels/preview': { valid: true, issues: [] },
  });
  await click('Edit');
  for (let i = 0; i < 4; i++) await click('Continue');
  await click('Validate');
  const sentServices = (await body(await sent(calls, 'POST', '/tunnels/preview'))).update.services;
  expect(sentServices.map((s) => [s.protocols.join('+'), s.bind, 'targetPort' in s])).toEqual([
    ['tcp+udp', '127.0.0.1', false],
    ['tcp', '127.0.0.1', false],
    ['tcp+udp', '127.0.0.1', false],
    ['tcp+udp', '10.0.0.2', false],
  ]);
});
