import { fireEvent, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { ConsoleFrame } from '@/test/ConsoleFrame';
import { renderWithProviders, stubFetchRoutes } from '@/test/render';
import { AdminsPage } from './AdminsPage';

const at = '2026-12-20T12:00:00Z';
// The signed-in administrator of renderWithProviders has id "1".
const admins = [
  { id: '1', username: 'admin', role: 'owner', totpEnabled: true, createdAt: at, lastLoginAt: at },
  { id: '2', username: 'second', role: 'operator', totpEnabled: false, createdAt: at },
];

afterEach(() => {
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
});

function show(remove: { status: number; body?: unknown } = { status: 204 }) {
  const calls = stubFetchRoutes({
    'GET /api/v1/admins': { status: 200, body: admins },
    'DELETE /api/v1/admins/2': remove,
  });
  renderWithProviders(
    <ConsoleFrame>
      <AdminsPage />
    </ConsoleFrame>,
  );
  return calls;
}
const deleted = (calls: Request[]) => calls.filter((c) => c.method === 'DELETE').map((c) => c.url);

describe('AdminsPage', () => {
  it('puts "add administrator" in the page header and adds no second title', async () => {
    show();
    await screen.findByText('second');
    const header = screen.getByTestId('page-actions');
    expect(within(header).getByRole('button', { name: 'افزودن مدیر' })).toHaveClass('primary');
    expect(screen.getAllByRole('heading', { level: 1 })).toHaveLength(1);
  });

  it('labels every value so that narrow screens can stack the rows', async () => {
    show();
    const row = (await screen.findByText('second')).closest('tr');
    expect([...(row?.cells ?? [])].map((c) => c.dataset.label)).toEqual([
      'نام کاربری',
      'نقش',
      'ورود دومرحله‌ای',
      'آخرین ورود',
      undefined,
    ]);
    expect(row?.closest('table')).toHaveClass('cards');
  });

  it('asks in a dialog that names the administrator before deleting', async () => {
    const confirm = vi.spyOn(window, 'confirm').mockReturnValue(true);
    const calls = show();
    const user = userEvent.setup();
    await user.click(await screen.findByRole('button', { name: 'حذف' }));
    expect(confirm).not.toHaveBeenCalled();
    const dialog = screen.getByRole('dialog');
    expect(dialog).toHaveTextContent('مدیر second حذف شود؟');
    expect(within(dialog).getByRole('button', { name: 'انصراف' })).toHaveFocus();
    expect(deleted(calls)).toEqual([]);
    await user.click(within(dialog).getByRole('button', { name: 'حذف' }));
    await waitFor(() => {
      expect(screen.queryByRole('dialog')).toBeNull();
    });
    expect(deleted(calls)).toHaveLength(1);
  });

  it('cancels without deleting', async () => {
    const calls = show();
    const user = userEvent.setup();
    await user.click(await screen.findByRole('button', { name: 'حذف' }));
    await user.click(within(screen.getByRole('dialog')).getByRole('button', { name: 'انصراف' }));
    expect(screen.queryByRole('dialog')).toBeNull();
    expect(deleted(calls)).toEqual([]);
  });

  it('keeps the dialog open and explains a refused last owner', async () => {
    show({ status: 403, body: { code: 'last_owner', message: 'the last owner cannot be deleted' } });
    const user = userEvent.setup();
    await user.click(await screen.findByRole('button', { name: 'حذف' }));
    const dialog = screen.getByRole('dialog');
    await user.click(within(dialog).getByRole('button', { name: 'حذف' }));
    expect(await within(dialog).findByRole('alert')).toHaveTextContent('آخرین مالک را نمی‌شود حذف کرد.');
    expect(screen.getByRole('dialog')).toBeInTheDocument();
  });

  it('offers no way to delete the signed-in account', async () => {
    show();
    const own = (await screen.findByText('admin')).closest('tr');
    expect(within(own as HTMLElement).queryByRole('button')).toBeNull();
  });

  // Chrome closes a modal dialog itself when Escape is pressed again and again,
  // so the key press is stopped and the page closes the dialog through its state.
  it('takes over the Escape key and closes through its own state', async () => {
    show();
    const user = userEvent.setup();
    await user.click(await screen.findByRole('button', { name: 'حذف' }));
    expect(fireEvent.keyDown(document.body, { key: 'Escape' })).toBe(false);
    expect(screen.queryByRole('dialog')).toBeNull();
  });

  it('ignores Escape while the deletion is running', async () => {
    let finish: (r: Response) => void = () => undefined;
    vi.stubGlobal(
      'fetch',
      vi.fn((req: Request) =>
        req.method === 'DELETE'
          ? new Promise<Response>((resolve) => {
              finish = resolve;
            })
          : Promise.resolve(
              new Response(JSON.stringify(admins), { headers: { 'Content-Type': 'application/json' } }),
            ),
      ),
    );
    renderWithProviders(<AdminsPage />);
    const user = userEvent.setup();
    await user.click(await screen.findByRole('button', { name: 'حذف' }));
    const dialog = screen.getByRole('dialog');
    await user.click(within(dialog).getByRole('button', { name: 'حذف' }));
    for (let i = 0; i < 3; i++) expect(fireEvent.keyDown(document.body, { key: 'Escape' })).toBe(false);
    expect(screen.getByRole('dialog')).toBeInTheDocument();
    finish(
      new Response(JSON.stringify({ code: 'last_owner', message: 'x' }), {
        status: 403,
        headers: { 'Content-Type': 'application/json' },
      }),
    );
    expect(await within(dialog).findByRole('alert')).toHaveTextContent('آخرین مالک را نمی‌شود حذف کرد.');
  });

  it('gives the focus back to the button that opened the dialog', async () => {
    show();
    const user = userEvent.setup();
    const opener = await screen.findByRole('button', { name: 'حذف' });
    await user.click(opener);
    await user.click(within(screen.getByRole('dialog')).getByRole('button', { name: 'انصراف' }));
    expect(opener).toHaveFocus();
  });

  it('returns the focus to Cancel after a refusal', async () => {
    show({ status: 403, body: { code: 'last_owner', message: 'x' } });
    const user = userEvent.setup();
    await user.click(await screen.findByRole('button', { name: 'حذف' }));
    const dialog = screen.getByRole('dialog');
    await user.click(within(dialog).getByRole('button', { name: 'حذف' }));
    await within(dialog).findByRole('alert');
    expect(within(dialog).getByRole('button', { name: 'انصراف' })).toHaveFocus();
  });

  it('moves the focus to the page title when the deleted row took the button with it', async () => {
    let rows = admins;
    stubFetchRoutes({
      'GET /api/v1/admins': () => ({ status: 200, body: rows }),
      'DELETE /api/v1/admins/2': () => {
        rows = admins.slice(0, 1);
        return { status: 204 };
      },
    });
    renderWithProviders(
      <ConsoleFrame>
        <AdminsPage />
      </ConsoleFrame>,
    );
    const user = userEvent.setup();
    await user.click(await screen.findByRole('button', { name: 'حذف' }));
    await user.click(within(screen.getByRole('dialog')).getByRole('button', { name: 'حذف' }));
    await waitFor(() => {
      expect(screen.queryByRole('dialog')).toBeNull();
    });
    expect(screen.queryByText('second')).toBeNull();
    expect(screen.getByRole('heading', { level: 1 })).toHaveFocus();
  });

  it('offers Cancel first and the deletion after it, as the console dialogs do', async () => {
    show();
    const user = userEvent.setup();
    await user.click(await screen.findByRole('button', { name: 'حذف' }));
    const buttons = within(screen.getByRole('dialog')).getAllByRole('button');
    expect(buttons.map((b) => b.textContent)).toEqual(['انصراف', 'حذف']);
  });

  it('draws Delete as a destructive button, in the row and in the dialog', async () => {
    show();
    const user = userEvent.setup();
    const row = await screen.findByRole('button', { name: 'حذف' });
    expect(row).toHaveClass('btn', 'danger');
    await user.click(row);
    expect(within(screen.getByRole('dialog')).getByRole('button', { name: 'حذف' })).toHaveClass(
      'btn',
      'danger',
    );
  });

  // The pending state reaches the page a moment after the click; a key press
  // that is already queued must not close the dialog in between.
  it('ignores Escape from the instant Delete is pressed', async () => {
    show();
    const user = userEvent.setup();
    await user.click(await screen.findByRole('button', { name: 'حذف' }));
    fireEvent.click(within(screen.getByRole('dialog')).getByRole('button', { name: 'حذف' }));
    fireEvent.keyDown(document.body, { key: 'Escape' });
    expect(screen.queryByRole('dialog')).not.toBeNull();
    await waitFor(() => {
      expect(screen.queryByRole('dialog')).toBeNull();
    });
  });
});
