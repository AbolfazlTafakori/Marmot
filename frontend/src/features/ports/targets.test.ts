import { expect, test } from 'vitest';
import { formatTargets, parseTargets } from './targets';

test('targets survive a round trip', () => {
  const t = { '443': ['10.0.0.2:443', '[fd00::1]:443'], '80': ['web.local:8080'] };
  expect(parseTargets(formatTargets(t))).toEqual(t);
  expect(parseTargets('  \n')).toEqual({});
});

test.each(['443', '443 =', 'x = a:1', '443 = host', '443 = a:1\n443 = b:1'])('refuses %j', (bad) => {
  expect(parseTargets(bad)).toBeNull();
});
