import { it, expect } from 'vitest';
import { describe, quotaChanges, ruleFor, appendEvent, initialFeed, discardedIncidents } from './events';
const fa = (_, v) => v,
  en = (v) => v;
it('keeps three failover shapes separate in both locales', () => {
  for (const [data, phrase, moved] of [
    [{ state: 'suspect' }, 'پاسخ نمی‌دهد', false],
    [{ state: 'down' }, 'قطع شد', false],
    [{ tunnel: 'main', to: 'exit-2' }, 'منتقل شد', true],
  ]) {
    const event = { type: 'failover', data: { peer: 'exit-1', reason: 'unreachable', ...data } };
    expect(describe(event, fa)).toMatchObject({
      tone: 'amber',
      transfer: moved,
      message: expect.stringContaining(phrase),
      reason: 'unreachable',
    });
    expect(describe(event, en).message).toContain('exit-1');
    expect(ruleFor(event)).toBe('failover');
  }
});
it('uses payload levels, filters log attributes and handles unknown types', () => {
  for (const [type, data, tone] of [
    ['peer.state', { state: 'up' }, 'green'],
    ['peer.state', { state: 'down' }, 'red'],
    ['path.state', { state: 'down' }, 'amber'],
    ['rotation', {}, 'cyan'],
    ['config.applied', { ok: true }, 'green'],
    ['config.applied', { ok: false, error: 'failed' }, 'red'],
    ['log', { level: 'WARN' }, 'amber'],
    ['new.type', {}, 'cyan'],
  ]) {
    const row = describe(
      {
        type,
        data: { ...data, attrs: { mask: 'marker', other: 'marker', peer: 'exit-1' }, token: 'marker' },
      },
      fa,
    );
    expect(row.tone).toBe(tone);
    expect(JSON.stringify(row)).not.toContain('marker');
  }
  expect(
    describe({ type: 'log', data: { message: 'mask=marker', attrs: { peer: 'exit-1' } } }, en),
  ).toMatchObject({ message: 'mask=…', detail: 'peer=exit-1' });
});
it('observes each quota crossing once and skips initial load', () => {
  const state = {};
  for (const [over, count] of [
    [true, 0],
    [false, 0],
    [true, 3],
    [true, 0],
    [false, 0],
    [true, 3],
  ]) {
    expect(
      quotaChanges(state, {
        peer: [{ id: 'p', health: { quotaExceeded: over } }],
        tunnel: [{ id: 't', quotaExceeded: over }],
        port: [{ port: 80, quotaExceeded: over }],
      }),
    ).toHaveLength(count);
  }
});

it('localizes details and preserves raw fields for exports', () => {
  const row = describe(
    {
      type: 'path.state',
      at: '2026-01-02T03:04:05Z',
      data: { state: 'down', direction: 'inbound', peer: 'exit-1', reason: 'timeout' },
    },
    fa,
  );
  expect(row).toMatchObject({
    at: '2026-01-02T03:04:05Z',
    state: 'down',
    peer: 'exit-1',
    reason: 'timeout',
    detail: 'timeout · ورودی · قطع',
  });
});

it('keeps bounded rows and independent incident counts after 6000 frames', () => {
  let f = initialFeed();
  const at = new Date().toISOString();
  for (let i = 0; i < 6000; i++)
    f = appendEvent(f, {
      at,
      ...(i === 0
        ? { type: 'peer.state', data: { state: 'down' } }
        : i === 1
          ? { type: 'failover', data: { peer: 'p', tunnel: 't', to: 'x' } }
          : { type: 'log', data: { message: String(i) } }),
    });
  expect(f.events).toHaveLength(1000);
  expect(f.discarded).toBe(5000);
  expect(discardedIncidents(f.counts, Date.now() - 3600000)).toEqual([1, 1]);
});
it('retains diagnostic text and masks individual credential values', () => {
  for (const error of [
    'peers[0].public_key: invalid key length',
    'noise: identity key mismatch',
    'identity key file missing',
  ]) {
    const r = describe(
      {
        type: 'log',
        data: {
          message: error,
          attrs: { err: error, error: 'mask = "badMarker" Bearer badMarker marmot://badMarker mm_badMarker' },
        },
      },
      en,
    );
    expect(r.message).toBe(error);
    expect(r.detail).toContain(error);
    expect(r.detail).not.toContain('badMarker');
  }
});

it('keeps file diagnostics while hiding credentials', () => {
  const message = (message) => describe({ type: 'log', data: { message } }, en).message;
  for (const x of [
    'load key: open /etc/marmot/node.key: permission denied',
    'api.tls_key: open /etc/x.pem: permission denied',
  ])
    expect(message(x)).toBe(x);
  for (const x of [
    'private_key=AAAA',
    'password: hunter2',
    'ech_key: opaque',
    'token abc123',
    'Bearer abc123',
    'marmot://abc123',
    'mm_abc123',
  ])
    expect(message(x)).not.toMatch(/AAAA|hunter2|opaque|abc123/);
});
