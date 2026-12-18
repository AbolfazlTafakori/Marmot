import { screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import type { Schemas } from '@/shared/api/client';
import { renderWithProviders } from '@/test/render';
import { PeerForm } from './PeerForm';

type Peer = Schemas['Peer'];

const peer: Peer = {
  id: 'kharej-01',
  publicKey: 'ed25519:AAAA',
  weight: 2,
  ipv4Pool: ['198.51.100.7'],
  endpoints: [
    {
      transport: 'quic',
      direction: 'outbound',
      family: 'any',
      portRange: '40000-40099',
      options: { alpn: 'doq', datagrams: false },
    },
    {
      transport: 'tls',
      direction: 'outbound',
      family: 'any',
      ports: [9443, 2083],
      options: { sni: 'cdn.example.com' },
    },
  ],
};

describe('PeerForm', () => {
  it('saves MASQUE certificate and drops prior QUIC options', async () => {
    const user = userEvent.setup();
    const onSubmit = vi.fn();
    renderWithProviders(<PeerForm initial={peer} busy={false} onSubmit={onSubmit} onCancel={() => {}} />);
    const first = screen.getAllByRole('combobox')[0];
    if (!first) throw Error('missing transport');
    await user.selectOptions(first, 'masque');
    await user.type(screen.getByLabelText('CA (PEM)'), 'test-ca');
    await user.click(screen.getByRole('button', { name: 'ذخیره و اعمال' }));
    const saved = onSubmit.mock.calls[0]?.[0] as Peer;
    expect(saved.endpoints[0]).toMatchObject({ transport: 'masque', portRange: '40000-40099' });
    expect(saved.endpoints[0]?.options).toEqual({ ca_pem: 'test-ca' });
  });

  it.each([
    ['ws-plain', 'ws', { tls: false }],
    ['ws', 'ws', { tls: true }],
    ['kcp-fec', 'kcp', { kcp_fec: true }],
    ['kcp', 'kcp', { kcp_fec: false }],
  ] as const)('saves %s after removal', async (mode, transport, options) => {
    const user = userEvent.setup();
    const onSubmit = vi.fn();
    renderWithProviders(<PeerForm initial={peer} busy={false} onSubmit={onSubmit} onCancel={() => {}} />);
    const remove = screen.getAllByRole('button', { name: 'حذف' })[0];
    if (!remove) throw Error('remove');
    await user.click(remove);
    const select = screen.getAllByRole('combobox')[0];
    if (!select) throw Error('select');
    await user.selectOptions(select, mode);
    await user.click(screen.getByRole('button', { name: 'ذخیره و اعمال' }));
    const saved = onSubmit.mock.calls[0]?.[0] as Peer;
    expect(saved.endpoints[0]).toMatchObject({ transport, ports: [9443, 2083], options });
  });
  it('edits source addresses without changing the remote pool and clears explicitly', async () => {
    const user = userEvent.setup();
    const onSubmit = vi.fn();
    renderWithProviders(
      <PeerForm
        initial={{ ...peer, sourceIPs: ['192.0.2.1'] }}
        busy={false}
        onSubmit={onSubmit}
        onCancel={() => {}}
      />,
    );
    const input = screen.getByDisplayValue('192.0.2.1');
    const save = screen.getByRole('button', { name: 'ذخیره و اعمال' });
    await user.type(input, '، 2001:db8::1');
    await user.click(save);
    expect(onSubmit).toHaveBeenLastCalledWith(
      expect.objectContaining({ sourceIPs: ['192.0.2.1', '2001:db8::1'], ipv4Pool: peer.ipv4Pool }),
    );
    await user.clear(input);
    await user.click(save);
    expect(onSubmit).toHaveBeenLastCalledWith(expect.objectContaining({ sourceIPs: [] }));
  });
  it.each(['quic', 'quicv2'])('keeps a %s port range and its options through an edit', async (transport) => {
    const initial = {
      ...peer,
      endpoints: peer.endpoints.map((ep, i) => (i === 0 ? { ...ep, transport } : ep)),
    };
    const user = userEvent.setup();
    const onSubmit = vi.fn();
    renderWithProviders(<PeerForm initial={initial} busy={false} onSubmit={onSubmit} onCancel={() => {}} />);
    expect(screen.getByDisplayValue('40000-40099')).toBeInTheDocument();
    expect(screen.getByDisplayValue('doq')).toBeInTheDocument();
    await user.click(screen.getByRole('button', { name: 'ذخیره و اعمال' }));
    const saved = onSubmit.mock.calls[0]?.[0] as Peer;
    expect(saved.endpoints[0]).toEqual({
      transport,
      direction: 'outbound',
      family: 'any',
      portRange: '40000-40099',
      options: { alpn: 'doq', datagrams: false },
    });
    expect(saved.endpoints[1]?.ports).toEqual([9443, 2083]);
    expect(saved.endpoints[1]?.portRange).toBeUndefined();
  });

  it('drops the alpn when the transport changes', async () => {
    const user = userEvent.setup();
    const onSubmit = vi.fn();
    renderWithProviders(<PeerForm initial={peer} busy={false} onSubmit={onSubmit} onCancel={() => {}} />);
    const transport = screen.getAllByRole('combobox')[0];
    if (!transport) throw new Error('no transport select');
    await user.selectOptions(transport, 'tls');
    await user.click(screen.getByRole('button', { name: 'ذخیره و اعمال' }));
    const saved = onSubmit.mock.calls[0]?.[0] as Peer;
    expect(saved.endpoints[0]?.options).toBeUndefined();
  });

  it('keeps the direction and hop interval of a reverse udp endpoint', async () => {
    const user = userEvent.setup();
    const onSubmit = vi.fn();
    const reverse: Peer = {
      ...peer,
      endpoints: [
        {
          transport: 'udp',
          direction: 'inbound',
          family: 'any',
          portRange: '41000-41009',
          hopInterval: '30s',
        },
      ],
    };
    renderWithProviders(<PeerForm initial={reverse} busy={false} onSubmit={onSubmit} onCancel={() => {}} />);
    await user.click(screen.getByRole('button', { name: 'ذخیره و اعمال' }));
    const saved = onSubmit.mock.calls[0]?.[0] as Peer;
    expect(saved.endpoints[0]).toEqual({
      transport: 'udp',
      direction: 'inbound',
      family: 'any',
      portRange: '41000-41009',
      hopInterval: '30s',
    });
  });
});
