import { expect, it } from 'vitest';
import { count, currentFirst, requestView, uptime } from './format';
import { auditLabel, choices, optionLabel } from './labels';

it('writes counts with the digits of the language and keeps unknown apart from zero', () => {
  expect(count(1204, false)).toBe('1204');
  expect(count(1204, true)).toBe('۱۲۰۴');
  expect(count(0, true)).toBe('۰');
  expect(count(undefined, true)).toBe('—');
});

it('never mixes digits inside an uptime', () => {
  expect(uptime(93784, false)).toBe('1d 2h 3m');
  expect(uptime(93784, true)).toBe('۱ روز و ۲ ساعت و ۳ دقیقه');
});

it('hides only the body of an API request', () => {
  const two = 'PUT /api/v1/peers/a\nIf-Match: v\n{\n  "a": 1\n}\n\nPOST /api/v1/tunnels\n{}';
  expect(requestView(two)).toEqual({ body: true, short: 'PUT /api/v1/peers/a\nPOST /api/v1/tunnels' });
  for (const text of ['GET /api/v1/fleet', 'DELETE /a\nDELETE /b', 'POST /a\nIf-Match: v', '{\n "id": 1\n}'])
    expect(requestView(text)).toEqual({ body: false, short: text });
});

it('puts the current session first and keeps the others newest first', () => {
  const rows = [{ created: 3 }, { created: 1, current: true }, { created: 2 }];
  expect(currentFirst(rows).map((r) => r.created)).toEqual([1, 3, 2]);
});

it('gives API values a Persian word and keeps the value of each option', () => {
  expect(optionLabel('standby', true)).toBe('آماده‌به‌کار');
  expect(optionLabel('standby', false)).toBe('standby');
  expect(optionLabel('quic', true)).toBe('quic');
  expect(choices(['dark', ''], true)).toEqual([
    ['dark', 'تیره'],
    ['', ''],
  ]);
});

it('names audit actions, including the composed ones, and admits unknown codes', () => {
  expect(auditLabel('login.ok', true)).toBe('ورود به پنل');
  expect(auditLabel('shared.apply.committed.committed', true)).toBe('تغییر مشترک تونل');
  expect(auditLabel('fleet.certificate.renewed', false)).toBe('Certificate renewal');
  expect(auditLabel('unit.restart.confirmed', false)).toBe('Service control');
  expect(auditLabel('something.new', true)).toBeNull();
});
