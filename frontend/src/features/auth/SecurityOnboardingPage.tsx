import { useMutation, useQueryClient } from '@tanstack/react-query';
import QRCode from 'qrcode';
import { useEffect, useState, type FormEvent } from 'react';
import { api, call } from '@/shared/api/client';
import { meKey, useAuth } from '@/shared/auth/context';
import { usePanelText } from '@/shared/i18n/panelText';
import { useI18n } from '@/shared/i18n/useI18n';
import { ErrorMessage } from '@/shared/ui';
import { LockIcon } from '@/shared/ui/icons';

export function SecurityOnboardingPage() {
  const { locale, m } = useI18n();
  const t = usePanelText(locale);
  const { me } = useAuth();
  const qc = useQueryClient();

  const [currentPassword, setCurrentPassword] = useState('');
  const [newPassword, setNewPassword] = useState('');
  const [totpUri, setTotpUri] = useState<string | null>(null);
  const [qr, setQr] = useState<string | null>(null);
  const [otpCode, setOtpCode] = useState('');

  useEffect(() => {
    if (!totpUri) {
      setQr(null);
      return;
    }
    void QRCode.toDataURL(totpUri, { margin: 1, width: 180 }).then(setQr);
  }, [totpUri]);

  const changePass = useMutation({
    mutationFn: () => call(api.PUT('/auth/password', { body: { currentPassword, newPassword } })),
    onSuccess: (updated) => {
      setCurrentPassword('');
      setNewPassword('');
      qc.setQueryData(meKey, updated);
    },
  });

  const startTotp = useMutation({
    mutationFn: () => call(api.POST('/auth/totp')),
    onSuccess: (r) => {
      setTotpUri(r.uri);
    },
  });

  const confirmTotp = useMutation({
    mutationFn: () => call(api.PUT('/auth/totp', { body: { code: otpCode } })),
    onSuccess: () => {
      setTotpUri(null);
      setOtpCode('');
      void qc.invalidateQueries({ queryKey: meKey });
    },
  });

  const logout = useMutation({
    mutationFn: () => call(api.POST('/auth/logout')),
    onSettled: () => {
      qc.clear();
      qc.setQueryData(meKey, null);
    },
  });

  if (!me) return null;

  const onPassSubmit = (e: FormEvent) => {
    e.preventDefault();
    changePass.mutate();
  };

  const onTotpSubmit = (e: FormEvent) => {
    e.preventDefault();
    confirmTotp.mutate();
  };

  return (
    <div className="grid min-h-dvh place-items-center bg-zinc-50 p-4 text-zinc-900 dark:bg-[#09090B] dark:text-zinc-100">
      <div className="w-full max-w-md space-y-5 rounded-2xl border border-zinc-200 bg-white p-6 shadow-xl dark:border-zinc-800 dark:bg-[#111114]">
        <div className="flex items-center justify-between">
          <div className="flex items-center gap-2.5">
            <div className="flex h-9 w-9 items-center justify-center rounded-xl bg-amber-500/15 text-amber-500">
              <LockIcon className="h-5 w-5" />
            </div>
            <div>
              <h1 className="text-base font-bold">{t.common.secOnboardingTitle}</h1>
              <p className="font-mono text-xs text-zinc-500">{me.username}</p>
            </div>
          </div>
          <button
            type="button"
            onClick={() => {
              logout.mutate();
            }}
            className="cursor-pointer rounded-lg border border-zinc-200 px-2.5 py-1 text-xs text-zinc-500 hover:text-zinc-900 dark:border-zinc-800 dark:hover:text-zinc-200"
          >
            {m.nav.logout}
          </button>
        </div>

        {me.mustChangePassword ? (
          <form onSubmit={onPassSubmit} className="space-y-4">
            <div className="rounded-xl border border-amber-500/30 bg-amber-500/10 p-3 text-xs text-amber-700 dark:text-amber-300">
              <div className="font-semibold">{t.common.mustChangePassTitle}</div>
              <p className="mt-1 opacity-90">{t.common.mustChangePassDesc}</p>
            </div>
            <ErrorMessage error={changePass.error} />
            <div>
              <label className="mb-1 block text-xs font-medium">{t.common.currentPass}</label>
              <input
                dir="ltr"
                type="password"
                required
                autoComplete="current-password"
                value={currentPassword}
                onChange={(e) => {
                  setCurrentPassword(e.target.value);
                }}
                className="w-full rounded-lg border border-zinc-200 bg-zinc-50 px-3 py-2 font-mono text-xs outline-none focus:border-emerald-500 dark:border-zinc-800 dark:bg-[#18181B]"
              />
            </div>
            <div>
              <label className="mb-1 block text-xs font-medium">{t.common.newPass}</label>
              <input
                dir="ltr"
                type="password"
                required
                minLength={12}
                autoComplete="new-password"
                value={newPassword}
                onChange={(e) => {
                  setNewPassword(e.target.value);
                }}
                className="w-full rounded-lg border border-zinc-200 bg-zinc-50 px-3 py-2 font-mono text-xs outline-none focus:border-emerald-500 dark:border-zinc-800 dark:bg-[#18181B]"
              />
            </div>
            <button
              type="submit"
              disabled={changePass.isPending || newPassword.length < 12}
              className="w-full cursor-pointer rounded-lg bg-emerald-500 py-2.5 text-xs font-semibold text-zinc-950 hover:bg-emerald-400 disabled:opacity-50"
            >
              {t.common.savePass}
            </button>
          </form>
        ) : me.totpSetupRequired ? (
          <div className="space-y-4">
            <div className="rounded-xl border border-amber-500/30 bg-amber-500/10 p-3 text-xs text-amber-700 dark:text-amber-300">
              <div className="font-semibold">{t.common.totpReqTitle}</div>
              <p className="mt-1 opacity-90">{t.common.totpReqDesc}</p>
            </div>
            <ErrorMessage error={startTotp.error ?? confirmTotp.error} />
            {!totpUri ? (
              <button
                type="button"
                disabled={startTotp.isPending}
                onClick={() => {
                  startTotp.mutate();
                }}
                className="w-full cursor-pointer rounded-lg bg-emerald-500 py-2.5 text-xs font-semibold text-zinc-950 hover:bg-emerald-400 disabled:opacity-50"
              >
                {m.settings.enable}
              </button>
            ) : (
              <form onSubmit={onTotpSubmit} className="space-y-3">
                <p className="text-xs text-zinc-500 dark:text-zinc-400">{m.settings.scan}</p>
                {qr && (
                  <div className="flex justify-center">
                    <img src={qr} alt={m.settings.qrAlt} className="h-40 w-40 rounded-xl bg-white p-2" />
                  </div>
                )}
                <div>
                  <label className="mb-1 block text-xs font-medium">{m.settings.code}</label>
                  <input
                    dir="ltr"
                    inputMode="numeric"
                    maxLength={6}
                    required
                    value={otpCode}
                    onChange={(e) => {
                      setOtpCode(e.target.value.replace(/\D/g, ''));
                    }}
                    className="w-full rounded-lg border border-zinc-200 bg-zinc-50 px-3 py-2 text-center font-mono text-sm tracking-widest outline-none focus:border-emerald-500 dark:border-zinc-800 dark:bg-[#18181B]"
                  />
                </div>
                <button
                  type="submit"
                  disabled={confirmTotp.isPending || otpCode.length !== 6}
                  className="w-full cursor-pointer rounded-lg bg-emerald-500 py-2.5 text-xs font-semibold text-zinc-950 hover:bg-emerald-400 disabled:opacity-50"
                >
                  {m.settings.confirm}
                </button>
              </form>
            )}
          </div>
        ) : null}
      </div>
    </div>
  );
}
