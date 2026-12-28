import { act, fireEvent, screen } from '@testing-library/react';
import { expect, it } from 'vitest';
import { click, renderConsole } from './harness';

// Chrome closes a dialog by itself when Escape repeats without a click between,
// unless the keydown is cancelled. jsdom has no such rule, so the cancellation
// is what is checked.
it('cancels every Escape and leaves closing to the panel', async () => {
  renderConsole('tunnels');
  await click('Create tunnel');
  const wizard = screen.getByRole('dialog', { name: 'Create tunnel' });
  fireEvent.change(wizard.querySelector('input'), { target: { value: 'edge-02' } });
  for (let i = 0; i < 5; i++) {
    const top = [...document.querySelectorAll('dialog')].at(-1);
    let passed;
    await act(async () => {
      passed = fireEvent.keyDown(top.querySelector('button'), { key: 'Escape' });
    });
    expect(passed).toBe(false);
  }
  // Odd presses ask, even presses answer "keep editing".
  expect(screen.getAllByRole('dialog')).toHaveLength(2);
  expect(wizard).toBeInTheDocument();
});
