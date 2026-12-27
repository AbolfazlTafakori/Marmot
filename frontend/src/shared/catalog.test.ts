import { it, expect } from 'vitest';
import { fields, listenerOptions } from './catalog';
it('limits endpoint options to carriers with a matching dial implementation', () => {
  for (const id of ['tls', 'wss', 'grpc', 'cover', 'tide'])
    expect(fields[id]).toEqual(expect.arrayContaining(['fingerprint', 'frag_delay']));
  for (const id of ['https', 'http2', 'masque']) expect(fields[id]).toContain('ca_pem');
  expect(fields.masque).not.toContain('host');
  expect(fields.ssh).toEqual(['user', 'version']);
  expect(fields.quic).toContain('datagrams');
  expect(fields.https).not.toContain('fingerprint');
  expect(fields.h2c).not.toContain('ca_pem');
});

it('keeps dial-only fields out of listener forms', () => {
  expect(listenerOptions.quic).not.toContain('datagrams');
  expect(listenerOptions.tcp).not.toContain('socks');
  expect(listenerOptions.dns).not.toContain('domain');
  expect(listenerOptions.tide).not.toContain('path');
  expect(listenerOptions.faketcp).not.toContain('desync');
  expect(fields.tide).not.toContain('path');
  expect(fields.cover).toContain('tls');
});
