import { expect, it } from 'vitest';
import { bytes } from './kit';
import { used } from './Inventory';

it('does not report missing traffic counters as zero', () => {
  expect(used({ id: 'a' })).toBeNull();
  expect(bytes(used({ id: 'a' }))).toBe('—');
});

it('keeps a measured zero and sums the known counters', () => {
  expect(used({ health: { bytesSent: 0, bytesRecv: 0 } })).toBe(0);
  expect(used({ health: { bytesSent: 2, bytesRecv: 3 } })).toBe(5);
  expect(used({ bytesUsed: 7, health: { bytesSent: 2 } })).toBe(7);
});
