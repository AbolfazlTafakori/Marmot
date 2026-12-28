import { screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { ConsoleFrame } from '@/test/ConsoleFrame';
import { renderWithProviders, stubFetchRoutes } from '@/test/render';
import { EntryFailoverCard } from './EntryFailoverCard';

afterEach(() => {
  vi.unstubAllGlobals();
});

const record = {
  name: 'in.example.com',
  cloudflareZone: 'z1',
  cloudflareTokenSet: true,
  afterSeconds: 15,
  backSeconds: 120,
  entries: [
    { peerId: 'ir1', address: '192.0.2.1', checkPort: 443 },
    { peerId: 'ir2', address: '192.0.2.2', checkPort: 0 },
  ],
};

describe('EntryFailoverCard', () => {
  it('edits a saved record without asking for the token again', async () => {
    stubFetchRoutes({
      'GET /api/v1/entry-failover': { status: 200, body: { records: [record] } },
      'GET /api/v1/peers': { status: 200, body: [{ id: 'ir1' }, { id: 'ir2' }] },
      'PUT /api/v1/entry-failover': { status: 200, body: { records: [{ ...record, afterSeconds: 20 }] } },
    });
    const user = userEvent.setup();
    renderWithProviders(<EntryFailoverCard />);
    const after = await screen.findByLabelText('جابه‌جایی بعد از قطعی (ثانیه)');
    const save = screen.getByRole('button', { name: 'ذخیره‌ی سرورهای پشتیبان' });
    expect(save).toBeDisabled();
    await user.clear(after);
    await user.type(after, '20');
    await user.click(save);
    expect(await screen.findByText('ذخیره و اعمال شد.')).toBeInTheDocument();
  });

  it('starts a new record with a main and a backup server', async () => {
    stubFetchRoutes({
      'GET /api/v1/entry-failover': { status: 200, body: { records: [] } },
      'GET /api/v1/peers': { status: 200, body: [{ id: 'ir1' }] },
    });
    const user = userEvent.setup();
    renderWithProviders(<EntryFailoverCard />);
    await user.click(await screen.findByRole('button', { name: 'افزودن دامنه' }));
    expect(screen.getByLabelText('سرور اصلی')).toBeInTheDocument();
    expect(screen.getByLabelText('پشتیبان 1')).toBeInTheDocument();
  });

  it('offers "add domain" in the page header and no dead save button before it', async () => {
    stubFetchRoutes({
      'GET /api/v1/entry-failover': { status: 200, body: { records: [] } },
      'GET /api/v1/peers': { status: 200, body: [{ id: 'ir1' }] },
    });
    const user = userEvent.setup();
    renderWithProviders(
      <ConsoleFrame>
        <EntryFailoverCard />
      </ConsoleFrame>,
    );
    const header = screen.getByTestId('page-actions');
    const add = await within(header).findByRole('button', { name: 'افزودن دامنه' });
    expect(screen.queryByRole('button', { name: 'ذخیره‌ی سرورهای پشتیبان' })).toBeNull();
    await user.click(add);
    expect(screen.getByRole('button', { name: 'ذخیره‌ی سرورهای پشتیبان' })).toBeEnabled();
  });
});
