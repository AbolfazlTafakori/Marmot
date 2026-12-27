import { it, expect } from 'vitest';
import { panelDate, displayLabel } from './display';
import { catalog } from '../catalog';
it('keeps API values and uses a Persian calendar independent of the host', () => {
  const time = '2026-03-26T12:00:00Z';
  expect(panelDate(time, true)).toContain('۱۴۰۵');
  expect(panelDate(time, false)).toContain('2026');
  expect(displayLabel('exit-01', true)).toBe('exit-01');
  expect(displayLabel('stale', false)).toBe('stale');
  expect(displayLabel('stale', true)).toBe('گزارش قدیمی');
});
it('covers every carrier family in Persian', () => {
  for (const item of catalog) expect(item.faLine).toMatch(/[آ-ی]/);
});
