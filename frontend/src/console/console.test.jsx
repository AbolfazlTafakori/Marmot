import { act, fireEvent, screen, waitFor, within } from '@testing-library/react';
import { readdirSync, readFileSync } from 'node:fs';
import { afterEach, expect, it, vi } from 'vitest';
import { click, renderConsole, tunnel, type } from './harness';

afterEach(() => vi.restoreAllMocks());
const main = () => document.querySelector('main');

it('asks in its own dialog before dropping a draft, never with the browser prompt', async () => {
  const native = vi.spyOn(window, 'confirm');
  renderConsole('tunnels');
  await click('Create tunnel');
  type('Tunnel ID', 'edge-02');
  fireEvent.change(screen.getByRole('dialog').querySelector('input'), { target: { value: 'edge-03' } });
  await click('Cancel');
  const ask = screen.getByRole('dialog', { name: 'Discard unsaved changes?' });
  await act(async () => fireEvent.click(within(ask).getByRole('button', { name: 'Cancel' })));
  expect(screen.getByLabelText('Tunnel ID')).toHaveValue('edge-03');
  await click('Cancel');
  await click('Discard changes');
  expect(screen.queryByRole('dialog')).toBeNull();
  expect(native).not.toHaveBeenCalled();
});

it('closes an untouched form without asking', async () => {
  renderConsole('tunnels');
  await click('Create tunnel');
  await click('Cancel');
  expect(screen.queryByRole('dialog')).toBeNull();
});

// Chrome hands popstate to window listeners in the order they were added, so the
// guard has to be there before anything that mounts, the router included. The
// stand-in below is added before the console mounts, as the router is.
const leaveEvents = async (step) => {
  await act(async () => {
    step();
    await new Promise((done) => setTimeout(done, 80));
  });
};

it('holds browser Back before the router hears it, and keeps page, text and address', async () => {
  const router = vi.fn();
  window.addEventListener('popstate', router, true);
  try {
    renderConsole(
      '',
      { '/config': { toml: 'a = 1', version: 'v' }, '/config/history': [] },
      { browser: true },
    );
    await click('Config');
    fireEvent.change(await screen.findByLabelText('marmot.toml'), { target: { value: 'a = 2' } });
    await leaveEvents(() => window.history.back());
    await screen.findByRole('button', { name: 'Discard changes' }); // asked once the page is back
    expect(router).not.toHaveBeenCalled();
    expect(location.pathname).toBe('/config');
    await click('Cancel');
    expect(screen.getByLabelText('marmot.toml')).toHaveValue('a = 2');
    await leaveEvents(() => window.history.back());
    expect(router).not.toHaveBeenCalled();
    const discard = await screen.findByRole('button', { name: 'Discard changes' });
    await leaveEvents(() => fireEvent.click(discard));
    await waitFor(() => expect(location.pathname).toBe('/'));
    expect(document.querySelector('.heading h1')).toHaveTextContent('Dashboard');
  } finally {
    window.removeEventListener('popstate', router, true);
  }
});

it('uses the panel dialog only, in every console source file', () => {
  for (const file of readdirSync('src/console').filter((f) => /\.(jsx?|tsx?)$/.test(f) && !/test/.test(f))) {
    const source = readFileSync('src/console/' + file, 'utf8');
    expect(source, file).not.toMatch(/window\.(confirm|alert|prompt)|(^|[^.\w])(alert|prompt)\(/m);
    expect(source, file).not.toContain('تانل');
    expect(source, file).not.toContain('<details className="record"');
  }
});

it('puts the schedule inside the card and add ports in its action row', async () => {
  renderConsole('tunnels');
  const add = await screen.findByRole('button', { name: 'Add ports' });
  expect(add.closest('.recordfoot')).not.toBeNull();
  expect(screen.getByText('Restart schedule').closest('details')).toHaveClass('disclosure', 'inCard');
});

it('writes card counts and routing in Persian, ports and units in Latin', async () => {
  renderConsole('tunnels', {}, { locale: 'fa' });
  await screen.findByText('آماده‌به‌کار');
  const card = main().querySelector('.record').textContent;
  expect(card).toContain('۱ مسیر فعال');
  expect(card).toContain('۱/۱ آماده');
  expect(card).toContain('443');
  expect(card).not.toContain('standby');
});

it('ends a dialog with Cancel and then the primary action', async () => {
  renderConsole('tunnels');
  await click('Limits');
  const footer = screen.getByRole('dialog').querySelector('.actions');
  expect([...footer.querySelectorAll('button')].map((b) => b.textContent)).toEqual([
    'Cancel',
    'Apply limits',
  ]);
});

it('offers to reset the event log only while something is filtered', async () => {
  renderConsole('logs');
  await screen.findByText('No events yet');
  expect(screen.queryByRole('button', { name: 'Reset filters' })).toBeNull();
  type('Severity', 'red');
  await click('Reset filters');
  expect(screen.getByText('No events yet')).toBeInTheDocument();
});

it('explains an empty audit log and clears only a real filter', async () => {
  renderConsole('audit', { '/audit?limit=100': { items: [] }, '/audit': { items: [] } });
  await screen.findByText('No changes recorded');
  expect(screen.queryByRole('button', { name: 'Clear filter' })).toBeNull();
  fireEvent.change(screen.getByPlaceholderText('Filter…'), { target: { value: 'x' } });
  await click('Clear filter');
  expect(screen.getByText('No changes recorded')).toBeInTheDocument();
});

it('shows a readable audit action with the raw code beside it', async () => {
  const at = '2026-12-28T10:00:00Z';
  renderConsole(
    'audit',
    { '/audit': { items: [{ at, admin: 'a', action: 'login.ok', target: 'a', sourceIp: '127.0.0.1' }] } },
    { locale: 'fa' },
  );
  expect(await screen.findByText('ورود به پنل')).toBeInTheDocument();
  expect(screen.getByText('login.ok')).toHaveClass('code');
});

it('lists the current session first with address and dates', async () => {
  const day = Date.parse('2026-12-28T10:00:00Z');
  renderConsole('account', {
    '/console/sessions': [
      { id: '1', source: '10.0.0.1', created: day, expires: day + 1, current: false },
      { id: '2', source: '10.0.0.2', created: day - 1000, expires: day + 1, current: true },
    ],
  });
  await screen.findByText('This session');
  const rows = [...main().querySelectorAll('.session')];
  expect(rows[0]).toHaveClass('current');
  expect(rows[0]).toHaveTextContent('10.0.0.2');
  expect(rows[0]).toHaveTextContent('Signed in');
  expect(rows[1]).toHaveTextContent('Expires');
});

it('keeps language in Account and notices in Settings, linked from the other page', async () => {
  renderConsole('settings', { '/system/sysctl': { items: [] } });
  await screen.findByText('In-panel notifications');
  expect(screen.queryByLabelText('Language')).toBeNull();
  expect(screen.queryByLabelText('Theme')).toBeNull();
  await click('Language and theme');
  await waitFor(() => expect(document.querySelector('.heading h1')).toHaveTextContent('Account'));
});

it('links the alerts page to the in-panel notices instead of repeating them', async () => {
  renderConsole('alerts');
  await click('Set in Settings');
  await waitFor(() => expect(document.querySelector('.heading h1')).toHaveTextContent('Settings'));
});

it('names the pages Settings links to', async () => {
  renderConsole('settings', {
    '/system/sysctl': { items: [] },
    '/tunnels': { tunnels: [tunnel], version: 'v1' },
  });
  await screen.findByText('Linux services Marmot may start and stop.');
  expect(screen.getByText('Who changed what, and when.')).toBeInTheDocument();
});

it('numbers the wizard steps in Persian', async () => {
  renderConsole('tunnels', {}, { locale: 'fa' });
  await click('ساخت تونل');
  const steps = [...screen.getByRole('dialog').querySelectorAll('.steps b')];
  expect(steps.map((b) => b.textContent)).toEqual(['۱', '۲', '۳', '۴', '۵']);
});

it('leaves no English button name or token scope on a Persian screen', async () => {
  renderConsole(
    'tokens',
    {
      '/console/grants': [
        { id: 'g', name: 'mon', scope: 'status', expires: Date.now() + 864e5, enabled: true },
      ],
    },
    { locale: 'fa' },
  );
  await screen.findByText('mon');
  for (const name of ['غیرفعال کردن', 'تعویض کلید', 'لغو توکن', 'اعلان‌ها'])
    expect(screen.getByRole('button', { name })).toBeInTheDocument();
  expect(main().textContent).not.toMatch(/Node status|Rotate|Revoke/);
  await click('لغو توکن');
  expect(screen.getByRole('dialog', { name: 'لغو توکن · mon' })).toBeInTheDocument();
});

it('names the card icons in Persian', async () => {
  renderConsole('nodes', {}, { locale: 'fa' });
  expect(await screen.findByRole('button', { name: 'عیب‌یابی سرور' })).toBeInTheDocument();
  expect(screen.getByRole('button', { name: 'بازخوانی تنظیمات' })).toBeInTheDocument();
});

it('carries no rules for markup the shared pages no longer have', () => {
  const css = readFileSync('src/console/style.css', 'utf8');
  expect(css).not.toContain('h1.text-xl');
  expect(css).not.toContain('.quickports > div > button');
});

it('counts map links in Persian digits', async () => {
  renderConsole('', {}, { locale: 'fa' });
  expect(await screen.findByText(/پیوند$/, { selector: '.legend .muted' })).toHaveTextContent('۰ پیوند');
});
