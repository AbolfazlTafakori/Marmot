import { act, fireEvent, screen } from '@testing-library/react';
import { expect, it, vi } from 'vitest';
import { setLeavePrompt, useDraft } from '@/shared/drafts';
import { renderWithProviders } from '@/test/render';
import { readdirSync, readFileSync } from 'node:fs';

function Form({ closed }: { closed: () => void }) {
  const guard = useDraft();
  return (
    <>
      <button type="button" onClick={guard.mark}>
        edit
      </button>
      <button
        type="button"
        onClick={() => {
          guard.leave(closed);
        }}
      >
        close
      </button>
    </>
  );
}

it('closes an untouched form at once and a changed one only after the answer', () => {
  const ask = vi.fn<(proceed: () => void) => void>();
  const release = setLeavePrompt(ask);
  const closed = vi.fn();
  renderWithProviders(<Form closed={closed} />);
  fireEvent.click(screen.getByText('close'));
  expect(closed).toHaveBeenCalledTimes(1);
  fireEvent.click(screen.getByText('edit'));
  fireEvent.click(screen.getByText('close'));
  expect(closed).toHaveBeenCalledTimes(1);
  act(() => {
    ask.mock.calls[0]?.[0]();
  });
  expect(closed).toHaveBeenCalledTimes(2);
  release();
});

it('never uses the browser’s own dialogs', () => {
  for (const file of readdirSync('src', { recursive: true, encoding: 'utf8' }))
    if (/\.[jt]sx?$/.test(file) && !file.includes('.test.'))
      expect(readFileSync('src/' + file, 'utf8'), file).not.toMatch(/window\.(confirm|alert|prompt)\(/);
});
