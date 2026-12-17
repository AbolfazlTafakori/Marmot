import { screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { meKey, type Me } from '@/shared/auth/context';
import { renderWithProviders, stubFetchRoutes } from '@/test/render';
import { SecurityOnboardingPage } from './SecurityOnboardingPage';

vi.mock('qrcode', () => ({
  default: { toDataURL: vi.fn().mockResolvedValue('data:image/png;base64,QQ==') },
}));

afterEach(() => {
  vi.unstubAllGlobals();
});

describe('SecurityOnboardingPage', () => {
  it('enforces first-login password change and mandatory TOTP enrollment in sequence', async () => {
    const initialMe: Me = {
      id: '1',
      username: 'firstadmin',
      role: 'owner',
      totpEnabled: false,
      totpSetupRequired: true,
      mustChangePassword: true,
      csrfToken: 'csrf',
      locale: 'fa',
    };

    stubFetchRoutes({
      'PUT /api/v1/auth/password': {
        status: 200,
        body: { ...initialMe, mustChangePassword: false },
      },
      'POST /api/v1/auth/totp': {
        status: 200,
        body: { uri: 'otpauth://totp/Marmot:firstadmin?secret=JBSWY3DPEHPK3PXP' },
      },
      'PUT /api/v1/auth/totp': { status: 204 },
    });

    const user = userEvent.setup();
    const { qc, unmount } = renderWithProviders(<SecurityOnboardingPage />, { me: initialMe });

    expect(screen.getByText('تغییر اجباری رمز عبور اولیه')).toBeInTheDocument();
    const passInputs = Array.from(document.querySelectorAll('input[type="password"]'));
    expect(passInputs).toHaveLength(2);
    const [curInput, nextInput] = passInputs;
    if (!curInput || !nextInput) throw new Error('missing password inputs');
    await user.type(curInput, 'old-temp-password');
    await user.type(nextInput, 'new-strong-password-999');
    await user.click(screen.getByRole('button', { name: 'ثبت رمز عبور جدید' }));

    await waitFor(() => {
      const updated = qc.getQueryData<Me>(meKey);
      expect(updated?.mustChangePassword).toBe(false);
    });
    unmount();

    // Render with updated me requiring TOTP enrollment.
    renderWithProviders(<SecurityOnboardingPage />, {
      me: { ...initialMe, mustChangePassword: false },
    });
    expect(screen.getByText(/فعال‌سازی اجباری ورود دومرحله‌ای/)).toBeInTheDocument();
  });
});
