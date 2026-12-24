import { useMutation, useQueryClient } from '@tanstack/react-query';
import QRCode from 'qrcode';
import { useEffect, useState, type FormEvent } from 'react';
import { api, call } from '@/shared/api/client';
import { meKey, useAuth } from '@/shared/auth/context';
import { usePanelText } from '@/shared/i18n/panelText';
import { useI18n } from '@/shared/i18n/useI18n';
import { useTheme, type ThemeChoice } from '@/shared/theme';
import { Alert, Button, Card, ErrorMessage, Field, Input, PageHeader, Select } from '@/shared/ui';
import { AlertsCard } from './AlertsCard';
import { EntryFailoverCard } from './EntryFailoverCard';

export function SettingsPage() {
  const { m, locale, setLocale } = useI18n();
  const pt = usePanelText(locale);
  const [theme, setTheme] = useTheme();
  const { me, can } = useAuth();
  const qc = useQueryClient();
  const logout = useMutation({
    mutationFn: () => call(api.POST('/auth/logout')),
    onSettled: () => {
      qc.clear();
      qc.setQueryData(meKey, null);
    },
  });

  const [curPass, setCurPass] = useState('');
  const [nextPass, setNextPass] = useState('');
  const [passSaved, setPassSaved] = useState(false);
  const changePass = useMutation({
    mutationFn: () =>
      call(api.PUT('/auth/password', { body: { currentPassword: curPass, newPassword: nextPass } })),
    onSuccess: (updated) => {
      setCurPass('');
      setNextPass('');
      setPassSaved(true);
      qc.setQueryData(meKey, updated);
    },
  });

  return (
    <>
      <PageHeader title={m.settings.title} />
      <div className="grid gap-4 lg:grid-cols-2">
        <Card title={m.settings.language}>
          <div className="space-y-3">
            <Field label={m.settings.language}>
              <Select
                value={locale}
                onChange={(e) => {
                  setLocale(e.target.value === 'en' ? 'en' : 'fa');
                }}
              >
                <option value="fa">فارسی</option>
                <option value="en">English</option>
              </Select>
            </Field>
            <Field label={m.settings.theme}>
              <Select
                value={theme}
                onChange={(e) => {
                  setTheme(e.target.value as ThemeChoice);
                }}
              >
                {(['system', 'light', 'dark'] as const).map((t) => (
                  <option key={t} value={t}>
                    {m.settings.themes[t]}
                  </option>
                ))}
              </Select>
            </Field>
            <Button
              variant="secondary"
              busy={logout.isPending}
              onClick={() => {
                logout.mutate();
              }}
            >
              {m.nav.logout}
            </Button>
          </div>
        </Card>
        {can('owner') && <AlertsCard />}
        {can('owner') && <EntryFailoverCard />}
        {me && <TwoFactor enabled={me.totpEnabled} />}
        {me && (
          <Card title={pt.common.savePass}>
            <form
              onSubmit={(e) => {
                e.preventDefault();
                setPassSaved(false);
                changePass.mutate();
              }}
              className="space-y-3"
            >
              {passSaved && <Alert tone="success">{m.common.saved}</Alert>}
              <ErrorMessage error={changePass.error} />
              <Field label={pt.common.currentPass}>
                <Input
                  ltr
                  type="password"
                  required
                  autoComplete="current-password"
                  value={curPass}
                  onChange={(e) => {
                    setCurPass(e.target.value);
                  }}
                />
              </Field>
              <Field label={pt.common.newPass} hint={m.admins.passwordHint}>
                <Input
                  ltr
                  type="password"
                  required
                  minLength={12}
                  autoComplete="new-password"
                  value={nextPass}
                  onChange={(e) => {
                    setNextPass(e.target.value);
                  }}
                />
              </Field>
              <Button type="submit" busy={changePass.isPending}>
                {pt.common.savePass}
              </Button>
            </form>
          </Card>
        )}
      </div>
    </>
  );
}

/** TOTP enrolment: start (QR code), confirm with a code; or turn off. */
function TwoFactor({ enabled }: { enabled: boolean }) {
  const { m } = useI18n();
  const qc = useQueryClient();
  const [uri, setUri] = useState<string | null>(null);
  const [qr, setQr] = useState<string | null>(null);
  const [code, setCode] = useState('');

  useEffect(() => {
    if (!uri) {
      setQr(null);
      return;
    }
    void QRCode.toDataURL(uri, { margin: 1, width: 200 }).then(setQr);
  }, [uri]);

  const refreshMe = () => qc.invalidateQueries({ queryKey: meKey });
  const start = useMutation({
    mutationFn: () => call(api.POST('/auth/totp')),
    onSuccess: (r) => {
      setUri(r.uri);
    },
  });
  const confirm = useMutation({
    mutationFn: () => call(api.PUT('/auth/totp', { body: { code } })),
    onSuccess: () => {
      setUri(null);
      setCode('');
      void refreshMe();
    },
  });
  const disable = useMutation({
    mutationFn: () => call(api.DELETE('/auth/totp', { params: { query: { code } } })),
    onSuccess: () => {
      setCode('');
      void refreshMe();
    },
  });

  const codeInput = (
    <Field label={m.settings.code}>
      <Input
        ltr
        inputMode="numeric"
        autoComplete="one-time-code"
        pattern="[0-9]{6}"
        maxLength={6}
        required
        className="max-w-32"
        value={code}
        onChange={(e) => {
          setCode(e.target.value.replace(/\D/g, ''));
        }}
      />
    </Field>
  );
  const submit = (fn: () => void) => (e: FormEvent) => {
    e.preventDefault();
    fn();
  };

  return (
    <Card title={m.settings.twoFactor}>
      <div className="space-y-3 text-sm">
        <Alert tone={enabled ? 'success' : 'warning'}>
          {enabled ? m.settings.twoFactorOn : m.settings.twoFactorOff}
        </Alert>
        <ErrorMessage error={start.error ?? confirm.error ?? disable.error} />
        {enabled ? (
          <form
            onSubmit={submit(() => {
              disable.mutate();
            })}
            className="space-y-3"
          >
            {codeInput}
            <Button type="submit" variant="danger" busy={disable.isPending}>
              {m.settings.disable}
            </Button>
          </form>
        ) : uri ? (
          <form
            onSubmit={submit(() => {
              confirm.mutate();
            })}
            className="space-y-3"
          >
            <p>{m.settings.scan}</p>
            {qr && <img src={qr} alt="" width={200} height={200} className="rounded bg-white p-1" />}
            {codeInput}
            <Button type="submit" busy={confirm.isPending}>
              {m.settings.confirm}
            </Button>
          </form>
        ) : (
          <Button
            busy={start.isPending}
            onClick={() => {
              start.mutate();
            }}
          >
            {m.settings.enable}
          </Button>
        )}
      </div>
    </Card>
  );
}
