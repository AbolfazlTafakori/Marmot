import { screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { renderWithProviders, stubFetchRoutes } from '@/test/render';
import { AlertsCard } from './AlertsCard';

afterEach(() => {
  vi.unstubAllGlobals();
});

const saved = {
  telegramTokenSet: true,
  telegramChatId: 42,
  telegramCommands: false,
  afterSeconds: 30,
};

describe('AlertsCard', () => {
  it('saves without asking for a stored token again, and tests only saved settings', async () => {
    stubFetchRoutes({
      'GET /api/v1/alerts': { status: 200, body: saved },
      'PUT /api/v1/alerts': { status: 200, body: { ...saved, telegramChatId: 43 } },
      'POST /api/v1/alerts/test': { status: 204 },
    });
    const user = userEvent.setup();
    renderWithProviders(<AlertsCard />);
    const chat = await screen.findByLabelText('شناسه‌ی چت تلگرام');
    const test = screen.getByRole('button', { name: 'ارسال پیام آزمایشی' });
    expect(test).toBeEnabled();
    await user.clear(chat);
    await user.type(chat, '43');
    expect(test).toBeDisabled();
    await user.click(screen.getByRole('button', { name: 'ذخیره‌ی هشدارها' }));
    expect(await screen.findByText('ذخیره و اعمال شد.')).toBeInTheDocument();
    await user.click(test);
    expect(await screen.findByText('پیام آزمایشی ارسال شد.')).toBeInTheDocument();
  });
});
