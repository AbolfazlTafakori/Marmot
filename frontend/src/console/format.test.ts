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

// Every composed code the server writes: shared.go, console_access.go, units.go,
// deployments.go, renew.go, certificate_panel.go, panel_update.go, profile_groups.go.
const outcomes = [
  'allowed',
  'limited',
  'denied',
  'invalid',
  'committed',
  'busy',
  'reverted',
  'conflict',
  'storage',
  'scope',
  'prepared',
  'stale',
  'failed',
  'waiting',
  'ready',
  'unchanged',
  'identity',
  'offline',
  'unsupported',
  'unknown',
  'preview',
];
const stages = ['probe', 'preview', 'prepare', 'check', 'commit', 'abort', 'invalid'];
const deploy = [
  'requested',
  'binary',
  'config',
  'preflight',
  'drain',
  'identity',
  'enroll',
  'start',
  'upgrade',
  'verify',
  'ready',
  'rollback_unconfirmed',
];
const codes = [
  ...stages.flatMap((s) => outcomes.map((o) => `shared.${s}.${o}`)),
  ...outcomes.map((o) => `shared.apply.committed.${o}`),
  ...outcomes.map((o) => `shared.apply.${o}.unchanged`).filter((c) => !c.includes('.committed.')),
  'shared.preview.preview.preview',
  'shared.GET',
  'shared.PUT',
  'shared.POST',
  'shared.reverted',
  'shared.conflict',
  ...['create', 'rotate', 'enable', 'disable', 'revoke'].map((op) => 'grant.' + op),
  ...['stage', 'issue', 'disable'].map((a) => 'certificate.' + a),
  ...['check', 'backup', 'install', 'rollback'].map((a) => 'update.' + a),
  ...['start', 'stop', 'restart'].flatMap((a) =>
    ['requested', 'confirmed', 'unconfirmed'].map((o) => `unit.${a}.${o}`),
  ),
  ...['install', 'upgrade', 'reconfigure'].flatMap((a) => deploy.map((o) => `fleet.${a}.${o}`)),
  ...deploy.map((o) => 'fleet.certificate.' + o),
  'profiles.applied',
  'profiles.failed',
];

it('gives every audit code its own sentence with verb and outcome, in both languages', () => {
  for (const fa of [false, true]) {
    const seen = new Map<string, string>();
    for (const code of codes) {
      const label = auditLabel(code, fa);
      expect(label, code).toBeTruthy();
      expect(seen.get(label ?? ''), code + ' reads like another code').toBeUndefined();
      seen.set(label ?? '', code);
      if (fa) expect(label?.replace('API', ''), code).not.toMatch(/[a-z]{3}/i);
    }
  }
});

it('reads as sentences, and admits codes it does not know', () => {
  expect(auditLabel('login.ok', true)).toBe('ورود به پنل');
  expect(auditLabel('shared.preview.denied', false)).toBe('Shared tunnel, preview from peer: not allowed');
  expect(auditLabel('shared.reverted', false)).toBe('Shared tunnel, time limit passed: put back');
  expect(auditLabel('grant.revoke', true)).toBe('توکن API: لغو شد');
  expect(auditLabel('something.new', true)).toBeNull();
});
