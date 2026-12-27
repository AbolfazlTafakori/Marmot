import { it, expect } from 'vitest';
import { diagnosticFields, diagnosticStatus } from './diagnostics';
it('converts loss only for measured rows and limits packet size to datagrams', () => {
  expect(diagnosticFields({ ok: false, max_datagram_size: 42 }).loss_pct).toBeUndefined();
  expect(diagnosticFields({ ok: true }).loss_pct).toBe(0);
  expect(diagnosticFields({ ok: true, loss: 0.06 }).loss_pct).toBe(6);
  expect(diagnosticFields({ max_datagram_size: 42 })).not.toHaveProperty('max_datagram_size');
  expect(diagnosticFields({ datagram: true, max_datagram_size: 42 }).max_datagram_size).toBe(42);
});
it('distinguishes all diagnostic states in both languages', () => {
  const statuses = [
    'ok',
    'dial_timeout',
    'dial_refused',
    'dial_error',
    'noise_unknown_peer',
    'noise_rejected',
    'noise_replay',
    'noise_timeout',
    'handshake_error',
    'unavailable',
  ];
  for (const lang of [0, 1]) {
    const labels = statuses.map((status) => diagnosticStatus({ status }, (...pair) => pair[lang]));
    expect(new Set(labels).size).toBe(10);
    expect(labels.some((x) => /blocked|مسدود/i.test(x))).toBe(false);
  }
});
