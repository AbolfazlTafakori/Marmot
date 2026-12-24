import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useState, type FormEvent } from 'react';
import { api, call, validationOf, type Schemas } from '@/shared/api/client';
import { usePanelText } from '@/shared/i18n/panelText';
import { useI18n } from '@/shared/i18n/useI18n';
import { Alert, Button, Card, ErrorMessage, Field, Input, Loading } from '@/shared/ui';
import { ValidationIssues } from '@/shared/ui/ValidationIssues';

type Alerts = Schemas['Alerts'];

/** Telegram and webhook notices about links that go down. */
export function AlertsCard() {
  const { locale } = useI18n();
  const t = usePanelText(locale).alerts;
  const q = useQuery({ queryKey: ['alerts'], queryFn: () => call(api.GET('/alerts')) });
  return (
    <Card title={t.title}>
      <ErrorMessage error={q.error} />
      {q.data ? <AlertsForm saved={q.data} /> : q.error ? null : <Loading />}
    </Card>
  );
}

function AlertsForm({ saved }: { saved: Alerts }) {
  const { locale, m } = useI18n();
  const t = usePanelText(locale).alerts;
  const qc = useQueryClient();
  const [token, setToken] = useState('');
  const [chat, setChat] = useState(saved.telegramChatId ? String(saved.telegramChatId) : '');
  const [commands, setCommands] = useState(saved.telegramCommands);
  const [apiUrl, setApiUrl] = useState(saved.telegramApi ?? '');
  const [webhook, setWebhook] = useState(saved.webhookUrl ?? '');
  const [proxy, setProxy] = useState(saved.proxy ?? '');
  const [after, setAfter] = useState(String(saved.afterSeconds || 30));
  const [dirty, setDirty] = useState(false);

  const test = useMutation({ mutationFn: () => call(api.POST('/alerts/test')) });
  const save = useMutation({
    mutationFn: () =>
      call(
        api.PUT('/alerts', {
          body: {
            telegramToken: token.trim() || undefined,
            telegramTokenSet: saved.telegramTokenSet,
            telegramChatId: Number(chat) || 0,
            telegramCommands: commands,
            telegramApi: apiUrl.trim() || undefined,
            webhookUrl: webhook.trim() || undefined,
            proxy: proxy.trim() || undefined,
            afterSeconds: Number(after),
          },
        }),
      ),
    onSuccess: (data) => {
      setToken('');
      setDirty(false);
      test.reset();
      qc.setQueryData(['alerts'], data);
    },
  });

  const text = (
    label: string,
    value: string,
    set: (v: string) => void,
    placeholder: string,
    hint?: string,
  ) => (
    <Field label={label} hint={hint}>
      <Input
        ltr
        value={value}
        placeholder={placeholder}
        onChange={(e) => {
          setDirty(true);
          set(e.target.value);
        }}
      />
    </Field>
  );
  const enabled = saved.telegramTokenSet || Boolean(saved.webhookUrl);

  return (
    <form
      onSubmit={(e: FormEvent) => {
        e.preventDefault();
        save.mutate();
      }}
      className="space-y-3"
    >
      <p className="text-xs text-zinc-500 dark:text-zinc-400">{t.note}</p>
      {save.isSuccess && !dirty && <Alert tone="success">{m.common.saved}</Alert>}
      {test.isSuccess && <Alert tone="success">{t.sent}</Alert>}
      <ValidationIssues result={validationOf(save.error)} />
      {!validationOf(save.error) && <ErrorMessage error={save.error} />}
      <ErrorMessage error={test.error} />
      <Field label={t.token} hint={saved.telegramTokenSet ? t.tokenSaved : t.tokenHint}>
        <Input
          ltr
          type="password"
          autoComplete="off"
          required={chat !== '' && !saved.telegramTokenSet}
          placeholder={saved.telegramTokenSet ? '••••••••' : '123456:ABC…'}
          value={token}
          onChange={(e) => {
            setDirty(true);
            setToken(e.target.value);
          }}
        />
      </Field>
      <Field label={t.chat} hint={t.chatHint}>
        <Input
          ltr
          inputMode="numeric"
          pattern="-?[0-9]+"
          required={token !== ''}
          value={chat}
          onChange={(e) => {
            setDirty(true);
            setChat(e.target.value.trim());
          }}
        />
      </Field>
      <label className="flex items-center gap-2 text-sm">
        <input
          type="checkbox"
          checked={commands}
          onChange={(e) => {
            setDirty(true);
            setCommands(e.target.checked);
          }}
        />
        {t.commands}
      </label>
      <Field label={t.after}>
        <Input
          ltr
          type="number"
          min={1}
          max={86400}
          required
          value={after}
          onChange={(e) => {
            setDirty(true);
            setAfter(e.target.value);
          }}
        />
      </Field>
      {text(t.proxy, proxy, setProxy, 'socks5://127.0.0.1:1080', t.proxyHint)}
      {text(t.webhook, webhook, setWebhook, 'https://example.com/hook')}
      {text(t.api, apiUrl, setApiUrl, 'https://api.telegram.org', t.apiHint)}
      <div className="flex gap-2">
        <Button type="submit" busy={save.isPending}>
          {t.save}
        </Button>
        <Button
          type="button"
          variant="secondary"
          disabled={!enabled || dirty}
          busy={test.isPending}
          onClick={() => {
            test.mutate();
          }}
        >
          {t.test}
        </Button>
      </div>
    </form>
  );
}
