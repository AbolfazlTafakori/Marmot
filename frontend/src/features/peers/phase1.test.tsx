import { screen, fireEvent } from '@testing-library/react';
import { renderWithProviders } from '@/test/render';
import { PeerForm } from './PeerForm';
import { fields, catalog, pairAllowed, fromEndpoint, looks } from '@/shared/catalog';
import { requestKey, validId } from '@/shared/drafts';
import type { Schemas } from '@/shared/api/client';

describe('Phase 1 contract', () => {
  it('changes retry key only after a payload changes', () => {
    const key = requestKey();
    const first = key({ id: 'edge-01' });
    expect(key({ id: 'edge-01' })).toBe(first);
    expect(key({ id: 'edge-02' })).not.toBe(first);
  });
  it('accepts exact backend IDs without rewriting', () => {
    for (const id of ['', 'Iran_01', 'A', '-x', 'a.b', 'iran-01 ', 'x'.repeat(64)])
      expect(validId(id)).toBe(false);
    for (const id of ['0', 'iran-01', 'z'.repeat(63)]) expect(validId(id)).toBe(true);
  });
  it('shares option and prerequisite rules', () => {
    for (const { id } of catalog) {
      if (id.startsWith('raw-') || ['icmp', 'dns', 'udp'].includes(id))
        expect(fields[id]).toEqual(expect.arrayContaining(['mask', 'pad_max']));
      if (['http2', 'https', 'masque'].includes(id)) {
        expect(pairAllowed(id, [])).toBe(false);
        expect(pairAllowed(id, [id])).toBe(true);
      }
    }
    expect(looks).toContain('dnscrypt');
  });
  it.each(catalog.filter((x) => !x.managed).map((x) => x.id))(
    'round trips %s through the peer editor',
    (id) => {
      const transport = id === 'wss' ? 'ws' : id === 'h2c' ? 'http2' : id;
      const endpoint: Schemas['Endpoint'] = {
        direction: 'outbound',
        family: 'any',
        transport,
        ports: [8443, 8080],
        options: {
          custom_option: 'opaque',
          ...(id === 'ws' || id === 'h2c' ? { tls: false } : {}),
          ...(id === 'udp' ? { look: 'dnscrypt', mask: 'synthetic' } : {}),
        },
      };
      expect(fromEndpoint(endpoint)).toBe(id);
      const original: Schemas['Peer'] = {
        id: 'peer-01',
        publicKey: 'ed25519:AAAA',
        weight: 1,
        ipv4Pool: ['192.0.2.1'],
        quotaBytes: 151123,
        rateBps: 114223,
        endpoints: [endpoint],
      };
      const save = vi.fn();
      renderWithProviders(<PeerForm initial={original} busy={false} onSubmit={save} onCancel={() => {}} />);
      const button = screen.getByRole('button', { name: 'ذخیره و اعمال' });
      fireEvent.click(button);
      expect(save).toHaveBeenLastCalledWith(original);
      const address = document.querySelector('input[name=peer-address]');
      if (!address) throw Error('missing address');
      fireEvent.change(address, { target: { value: '192.0.2.2' } });
      fireEvent.click(button);
      expect(save).toHaveBeenLastCalledWith(
        expect.objectContaining({ ...original, ipv4Pool: ['192.0.2.2'] }),
      );
    },
  );
});
