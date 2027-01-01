import { act, fireEvent, screen } from '@testing-library/react';
import { expect, it } from 'vitest';
import { click, renderConsole } from './harness';

const press = async (name) => {
  const button = (await screen.findAllByRole('button', { name }))[0];
  button.focus();
  await act(async () => fireEvent.click(button));
  return button;
};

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

it('gives focus back to the button that opened the dialog', async () => {
  renderConsole('tunnels');
  for (const [name, closer] of [
    ['Limits', 'Cancel'],
    ['Stop', 'Cancel'],
    ['Create tunnel', 'Close'],
  ]) {
    const opener = await press(name);
    expect(document.activeElement).not.toBe(opener);
    await click(closer);
    expect(document.activeElement, name).toBe(opener);
  }
});

it('moves focus to the page title when the opener is gone', async () => {
  renderConsole('tunnels');
  await screen.findByRole('button', { name: 'Limits' });
  await act(async () => fireEvent.keyDown(document.body, { key: 'k', ctrlKey: true }));
  screen.getByLabelText('Command').focus();
  await click('Close');
  expect(document.activeElement).toBe(document.querySelector('.heading h1'));
});

it('gives focus back to the opener when a discarded form closes two dialogs at once', async () => {
  renderConsole('tunnels');
  const opener = await press('Create tunnel');
  const wizard = screen.getByRole('dialog', { name: 'Create tunnel' });
  fireEvent.change(wizard.querySelector('input'), { target: { value: 'edge-02' } });
  const close = screen.getByRole('button', { name: 'Close' });
  close.focus();
  await act(async () => fireEvent.click(close));
  await click('Discard changes');
  expect(screen.queryByRole('dialog')).toBeNull();
  expect(document.activeElement).toBe(opener);
});
