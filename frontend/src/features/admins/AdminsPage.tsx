import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useState, type FormEvent } from 'react';
import { api, call, type Schemas } from '@/shared/api/client';
import { useAuth } from '@/shared/auth/context';
import { usePanelText } from '@/shared/i18n/panelText';
import { fill, useI18n } from '@/shared/i18n/useI18n';
import {
  Badge,
  Button,
  Card,
  ErrorMessage,
  Field,
  Input,
  Loading,
  Ltr,
  Select,
  Td,
  Table,
} from '@/shared/ui';
import { ConfirmDialog } from '@/shared/ui/ConfirmDialog';
import { PageAction } from '@/shared/ui/PageAction';

type Role = Schemas['Role'];
const adminsKey = ['admins'] as const;

export function AdminsPage() {
  const { m, f, locale } = useI18n();
  const pt = usePanelText(locale);
  const { me } = useAuth();
  const qc = useQueryClient();
  const q = useQuery({ queryKey: adminsKey, queryFn: () => call(api.GET('/admins')) });
  const [adding, setAdding] = useState(false);
  const [username, setUsername] = useState('');
  const [password, setPassword] = useState('');
  const [role, setRole] = useState<Role>('operator');
  const [mustChangePassword, setMustChangePassword] = useState(true);
  const [deleting, setDeleting] = useState<Schemas['Admin'] | null>(null);

  const create = useMutation({
    mutationFn: () => call(api.POST('/admins', { body: { username, password, role, mustChangePassword } })),
    onSuccess: () => {
      setAdding(false);
      setUsername('');
      setPassword('');
      void qc.invalidateQueries({ queryKey: adminsKey });
    },
  });
  const remove = useMutation({
    mutationFn: (id: string) => call(api.DELETE('/admins/{adminId}', { params: { path: { adminId: id } } })),
    onSuccess: async () => {
      // The list first, so that the dialog knows whether the row is still there.
      await qc.invalidateQueries({ queryKey: adminsKey });
      setDeleting(null);
    },
  });

  const submit = (e: FormEvent) => {
    e.preventDefault();
    create.mutate();
  };

  return (
    <>
      {!adding && (
        <PageAction>
          <button
            type="button"
            className="btn primary"
            onClick={() => {
              setAdding(true);
            }}
          >
            {m.admins.add}
          </button>
        </PageAction>
      )}
      <div className="space-y-4">
        {adding && (
          <Card title={m.admins.add}>
            <form onSubmit={submit} className="grid gap-3 sm:grid-cols-3 sm:items-end">
              <Field label={m.admins.username}>
                <Input
                  ltr
                  required
                  minLength={3}
                  maxLength={32}
                  autoComplete="off"
                  value={username}
                  onChange={(e) => {
                    setUsername(e.target.value);
                  }}
                />
              </Field>
              <Field label={m.admins.password} hint={m.admins.passwordHint}>
                <Input
                  ltr
                  type="password"
                  required
                  minLength={12}
                  autoComplete="new-password"
                  value={password}
                  onChange={(e) => {
                    setPassword(e.target.value);
                  }}
                />
              </Field>
              <Field label={m.admins.role}>
                <Select
                  value={role}
                  onChange={(e) => {
                    setRole(e.target.value as Role);
                  }}
                >
                  {(['owner', 'operator', 'viewer'] as const).map((r) => (
                    <option key={r} value={r}>
                      {m.admins.roles[r]}
                    </option>
                  ))}
                </Select>
              </Field>
              <label className="flex items-center gap-2 text-xs sm:col-span-3">
                <input
                  type="checkbox"
                  checked={mustChangePassword}
                  onChange={(e) => {
                    setMustChangePassword(e.target.checked);
                  }}
                />
                <span>{pt.common.mustChangePassTitle}</span>
              </label>
              <div className="flex gap-2 sm:col-span-3">
                <Button type="submit" busy={create.isPending}>
                  {m.common.add}
                </Button>
                <Button
                  variant="secondary"
                  onClick={() => {
                    setAdding(false);
                  }}
                >
                  {m.common.cancel}
                </Button>
              </div>
              <div className="sm:col-span-3">
                <ErrorMessage error={create.error} />
              </div>
            </form>
          </Card>
        )}
        <Card>
          <ErrorMessage error={q.error} />
          {!q.data ? (
            <Loading />
          ) : (
            <Table cards head={[m.admins.username, m.admins.role, m.admins.totp, m.admins.lastLogin, '']}>
              {q.data.map((a) => (
                <tr key={a.id}>
                  <Td label={m.admins.username}>
                    <Ltr>{a.username}</Ltr>
                  </Td>
                  <Td label={m.admins.role}>{m.admins.roles[a.role]}</Td>
                  <Td label={m.admins.totp}>
                    <Badge tone={a.totpEnabled ? 'good' : 'neutral'}>
                      {a.totpEnabled ? m.common.yes : m.common.no}
                    </Badge>
                  </Td>
                  <Td label={m.admins.lastLogin}>
                    {a.lastLoginAt ? f.dateTime(a.lastLoginAt) : m.common.never}
                  </Td>
                  <Td className="text-end">
                    {a.id !== me?.id && (
                      <Button
                        variant="ghost"
                        className="text-red-700 dark:text-red-400"
                        onClick={() => {
                          setDeleting(a);
                        }}
                      >
                        {m.common.delete}
                      </Button>
                    )}
                  </Td>
                </tr>
              ))}
            </Table>
          )}
        </Card>
      </div>
      {deleting && (
        <ConfirmDialog
          title={m.admins.deleteTitle}
          confirmLabel={m.common.delete}
          busy={remove.isPending}
          error={remove.error}
          onConfirm={() => {
            remove.mutate(deleting.id);
          }}
          onCancel={() => {
            remove.reset();
            setDeleting(null);
          }}
        >
          {fill(m.admins.confirmDelete, { name: deleting.username })}
        </ConfirmDialog>
      )}
    </>
  );
}
