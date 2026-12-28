import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useState, type FormEvent } from 'react';
import { api, call, validationOf, type Schemas } from '@/shared/api/client';
import { useAuth } from '@/shared/auth/context';
import { usePanelText } from '@/shared/i18n/panelText';
import { useI18n } from '@/shared/i18n/useI18n';
import { Alert, Button, Card, ErrorMessage, Field, Input, Loading, Select } from '@/shared/ui';
import { PageAction } from '@/shared/ui/PageAction';
import { ValidationIssues } from '@/shared/ui/ValidationIssues';

type Rec = Schemas['EntryFailover']['records'][number];
type Entry = Rec['entries'][number];

const emptyEntry: Entry = { peerId: '', address: '', checkPort: 0 };
const emptyRecord: Rec = {
  name: '',
  cloudflareTokenSet: false,
  afterSeconds: 15,
  backSeconds: 120,
  entries: [emptyEntry, emptyEntry],
};

/** DNS names that move to a backup entry server when the current one fails. */
export function EntryFailoverCard() {
  const { locale } = useI18n();
  const t = usePanelText(locale).entryFailover;
  const q = useQuery({ queryKey: ['entry-failover'], queryFn: () => call(api.GET('/entry-failover')) });
  const peers = useQuery({ queryKey: ['peers'], queryFn: () => call(api.GET('/peers')) });
  const error = q.error ?? peers.error;
  return (
    <Card title={t.title}>
      <ErrorMessage error={error} />
      {q.data && peers.data ? (
        <EntryFailoverForm saved={q.data.records} peers={peers.data.map((p) => p.id)} />
      ) : error ? null : (
        <Loading />
      )}
    </Card>
  );
}

function EntryFailoverForm({ saved, peers }: { saved: Rec[]; peers: string[] }) {
  const { locale, m } = useI18n();
  const t = usePanelText(locale).entryFailover;
  const qc = useQueryClient();
  const { can } = useAuth();
  const [records, setRecords] = useState(saved);
  const [dirty, setDirty] = useState(false);
  const save = useMutation({
    mutationFn: () => call(api.PUT('/entry-failover', { body: { records } })),
    onSuccess: (data) => {
      setRecords(data.records);
      setDirty(false);
      qc.setQueryData(['entry-failover'], data);
    },
  });
  const change = (next: Rec[]) => {
    setDirty(true);
    setRecords(next);
  };
  const patch = (i: number, p: Partial<Rec>) => {
    change(records.map((r, k) => (k === i ? { ...r, ...p } : r)));
  };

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
      <ValidationIssues result={validationOf(save.error)} />
      {!validationOf(save.error) && <ErrorMessage error={save.error} />}
      {records.map((r, i) => (
        <RecordFields
          key={i}
          rec={r}
          peers={peers}
          onChange={(p) => {
            patch(i, p);
          }}
          onRemove={() => {
            change(records.filter((_, k) => k !== i));
          }}
        />
      ))}
      {/* With no record and no change there is nothing to save. */}
      {(records.length > 0 || dirty) && (
        <Button type="submit" busy={save.isPending} disabled={!dirty || save.isPending}>
          {t.save}
        </Button>
      )}
      {/* The header is outside the console's disabled fieldset, hence the check. */}
      <PageAction>
        <button
          type="button"
          className="btn primary"
          disabled={!can('owner')}
          onClick={() => {
            change([...records, emptyRecord]);
          }}
        >
          {t.add}
        </button>
      </PageAction>
    </form>
  );
}

function RecordFields({
  rec,
  peers,
  onChange,
  onRemove,
}: {
  rec: Rec;
  peers: string[];
  onChange: (p: Partial<Rec>) => void;
  onRemove: () => void;
}) {
  const { locale } = useI18n();
  const t = usePanelText(locale).entryFailover;
  const setEntry = (i: number, p: Partial<Entry>) => {
    onChange({ entries: rec.entries.map((e, k) => (k === i ? { ...e, ...p } : e)) });
  };
  return (
    <fieldset className="space-y-3 rounded-md border border-zinc-200 p-3 dark:border-zinc-800">
      <Field label={t.name} hint={t.nameHint}>
        <Input
          ltr
          required
          placeholder="in.example.com"
          value={rec.name}
          onChange={(e) => {
            onChange({ name: e.target.value.trim() });
          }}
        />
      </Field>
      {rec.entries.map((entry, i) => (
        <div key={i} className="grid grid-cols-[1fr_1fr_6rem_auto] items-end gap-2">
          <Field label={i === 0 ? t.main : `${t.backup} ${String(i)}`}>
            <Select
              required
              value={entry.peerId}
              onChange={(e) => {
                setEntry(i, { peerId: e.target.value });
              }}
            >
              <option value="">—</option>
              {peers.map((id) => (
                <option key={id} value={id}>
                  {id}
                </option>
              ))}
            </Select>
          </Field>
          <Field label={t.address}>
            <Input
              ltr
              required
              placeholder="203.0.113.10"
              value={entry.address}
              onChange={(e) => {
                setEntry(i, { address: e.target.value.trim() });
              }}
            />
          </Field>
          <Field label={t.port}>
            <Input
              ltr
              type="number"
              min={0}
              max={65535}
              required
              value={entry.checkPort}
              onChange={(e) => {
                setEntry(i, { checkPort: Number(e.target.value) });
              }}
            />
          </Field>
          <Button
            variant="secondary"
            disabled={rec.entries.length <= 2}
            aria-label={`${t.removeEntry} ${String(i + 1)}`}
            onClick={() => {
              onChange({ entries: rec.entries.filter((_, k) => k !== i) });
            }}
          >
            ×
          </Button>
        </div>
      ))}
      <p className="text-xs text-zinc-500 dark:text-zinc-400">{t.portHint}</p>
      <Button
        variant="secondary"
        onClick={() => {
          onChange({ entries: [...rec.entries, emptyEntry] });
        }}
      >
        {t.addEntry}
      </Button>
      <Field label={t.zone} hint={t.zoneHint}>
        <Input
          ltr
          value={rec.cloudflareZone ?? ''}
          onChange={(e) => {
            onChange({ cloudflareZone: e.target.value.trim() || undefined });
          }}
        />
      </Field>
      <Field label={t.token} hint={rec.cloudflareTokenSet ? t.tokenSaved : t.tokenHint}>
        <Input
          ltr
          type="password"
          autoComplete="off"
          required={Boolean(rec.cloudflareZone) && !rec.cloudflareTokenSet}
          placeholder={rec.cloudflareTokenSet ? '••••••••' : ''}
          value={rec.cloudflareToken ?? ''}
          onChange={(e) => {
            onChange({ cloudflareToken: e.target.value.trim() || undefined });
          }}
        />
      </Field>
      <Field label={t.webhook}>
        <Input
          ltr
          placeholder="https://example.com/hook"
          value={rec.webhookUrl ?? ''}
          onChange={(e) => {
            onChange({ webhookUrl: e.target.value.trim() || undefined });
          }}
        />
      </Field>
      <div className="grid grid-cols-2 gap-3">
        {(['afterSeconds', 'backSeconds'] as const).map((key) => (
          <Field key={key} label={t[key]}>
            <Input
              ltr
              type="number"
              min={1}
              max={86400}
              required
              value={rec[key]}
              onChange={(e) => {
                onChange({ [key]: Number(e.target.value) });
              }}
            />
          </Field>
        ))}
      </div>
      <Button variant="secondary" onClick={onRemove}>
        {t.remove}
      </Button>
    </fieldset>
  );
}
