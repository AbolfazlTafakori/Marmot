import { fireEvent, screen, waitFor } from '@testing-library/react';
import { it, expect, vi, afterEach } from 'vitest';
import { api, type Schemas } from '@/shared/api/client';
import { renderWithProviders } from '@/test/render';
import { QuickPorts } from './QuickPorts';
import { portBatch } from './portBatch';

afterEach(() => {
  vi.restoreAllMocks();
});
it('rejects overlaps, partial addresses and invalid ports', () => {
  for (const bad of [
    '0',
    '65536',
    '80=',
    '80=0',
    '80=example.org:443',
    '80=127.0.0.2:443',
    '9000,09000',
    Array.from({ length: 129 }, (_, i) => String(1000 + i)).join(','),
  ]) {
    expect(portBatch(bad, 'tcp', []).error).toBeTruthy();
  }
  const old: Schemas['TunnelServiceView'][] = [
    { id: 'one', port: 9000, protocols: ['tcp'], kind: 'port', class: 'vip' },
  ];
  expect(portBatch('9000', 'both', old).error).toBe('duplicate');
  expect(portBatch('9000', 'udp', old).items).toHaveLength(1);
});
it('submits only the reviewed additions with the pinned revision', async () => {
  const post = vi
    .spyOn(api, 'POST')
    .mockResolvedValue({ data: { version: 'v2', warnings: [] }, response: new Response() } as never);
  const tunnel = { id: 'a', services: [] } as unknown as Schemas['TunnelView'];
  renderWithProviders(<QuickPorts tunnel={tunnel} revision="v1" fa={false} busy={false} />);
  fireEvent.click(screen.getByText('Add ports'));
  fireEvent.change(screen.getByLabelText('Port mappings'), { target: { value: '8443، 9000=127.0.0.1:80' } });
  fireEvent.click(screen.getByText('Review ports'));
  expect(post).not.toHaveBeenCalled();
  fireEvent.click(screen.getByText('Confirm addition'));
  await waitFor(() => {
    expect(post).toHaveBeenCalledWith('/tunnels/{tunnelId}/ports', {
      params: { path: { tunnelId: 'a' }, header: { 'If-Match': 'v1' } },
      body: {
        ports: [
          { port: 8443, targetPort: 8443, protocol: 'tcp' },
          { port: 9000, targetPort: 80, protocol: 'tcp' },
        ],
      },
    });
  });
});
it('leaves protected ports to the server, which knows the configured ones', () => {
  expect(portBatch('22', 'tcp', []).items).toEqual([{ port: 22, targetPort: 22, protocol: 'tcp' }]);
});

it('expands ranges with Persian digits and preserves offsets', () => {
  expect(
    portBatch('۹۰۰۰-۹۰۰۲=127.0.0.1:65533-65535، ١٢٣٤', 'both', []).items?.map((x) => [x.port, x.targetPort]),
  ).toEqual([
    [9000, 65533],
    [9001, 65534],
    [9002, 65535],
    [1234, 1234],
  ]);
  expect(portBatch('1000-1127', 'udp', []).items).toHaveLength(128);
  expect(portBatch('1000-1127,2000', 'tcp', []).error).toBe('limit');
});
it.each(['1-3=80', '9001-9000', '65535-65536', '80-81=90-89', '8000-8004,8002', '80,,81', '80,', '1-2=0-1'])(
  'rejects invalid batch %s',
  (text) => {
    expect(portBatch(text, 'tcp', []).items).toBeUndefined();
  },
);
