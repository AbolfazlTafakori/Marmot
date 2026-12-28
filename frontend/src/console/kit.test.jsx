import { fireEvent, render, screen } from '@testing-library/react';
import { afterEach, expect, it, vi } from 'vitest';
import { I18nProvider } from '@/shared/i18n/I18nProvider';
import { Disclosure, Empty, Mirror, Toggle, When } from './kit';

const show = (ui, locale = 'en') => {
  localStorage.setItem('marmot.locale', locale);
  return render(<I18nProvider>{ui}</I18nProvider>);
};
afterEach(() => localStorage.clear());

it('toggles from anywhere on its row and marks the disabled row', () => {
  const on = vi.fn();
  show(
    <>
      <Toggle label="Adaptive" value={false} on={on} />
      <Toggle label="Locked" value disabled on={on} />
    </>,
  );
  fireEvent.click(screen.getByText('Adaptive'));
  expect(on).toHaveBeenCalledWith(true);
  fireEvent.click(screen.getByText('Locked'));
  expect(on).toHaveBeenCalledTimes(1);
  expect(screen.getByText('Locked').closest('label')).toHaveClass('toggle', 'off');
});

it('opens a disclosure from its summary and draws its own chevron', () => {
  show(<Disclosure summary="More">inside</Disclosure>);
  const summary = screen.getByText('More').closest('summary');
  expect(summary.querySelector('.chevron')).not.toBeNull();
  fireEvent.click(summary);
  expect(summary.parentElement.open).toBe(true);
});

it('keeps a request body closed until asked and copies all of it, masked on screen', async () => {
  const writeText = vi.fn().mockResolvedValue();
  vi.stubGlobal('navigator', { ...navigator, clipboard: { writeText } });
  const text = 'PUT /api/v1/peers/a\n{\n  "mask": "secret-value"\n}';
  const { container } = show(<Mirror text={text} />);
  expect(container.querySelector('code').textContent).toBe('PUT /api/v1/peers/a');
  fireEvent.click(screen.getByRole('button', { name: 'Show request' }));
  expect(container.querySelector('code').textContent).toContain('"mask": "••••"');
  expect(container.textContent).not.toContain('secret-value');
  fireEvent.click(screen.getByRole('button', { name: 'Copy command' }));
  expect(writeText).toHaveBeenCalledWith(text);
  fireEvent.click(screen.getByRole('button', { name: 'Hide request' }));
  expect(container.querySelector('code').textContent).toBe('PUT /api/v1/peers/a');
  vi.unstubAllGlobals();
});

it('offers no control for a one-line command', () => {
  show(<Mirror text="marmot doctor" />);
  expect(screen.queryByRole('button', { name: 'Show request' })).toBeNull();
});

it('shows a button on an empty state only when there is something to do', () => {
  show(<Empty title="Nothing" hint="It appears here." />);
  expect(screen.getByText('It appears here.')).toBeInTheDocument();
  expect(screen.queryByRole('button')).toBeNull();
});

it('isolates a date with the direction of its calendar', () => {
  const { container } = show(<When at="2026-12-28T10:00:00Z" />, 'fa');
  const date = container.querySelector('bdi');
  expect(date.dir).toBe('rtl');
  expect(date.textContent).toContain('۱۴۰۵');
});
