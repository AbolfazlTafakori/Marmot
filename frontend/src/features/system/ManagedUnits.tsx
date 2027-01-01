import { ProfileGroups } from './ProfileGroups';
import { UnitEditor } from './UnitEditor';
import { useState } from 'react';
import { useMutation, useQuery } from '@tanstack/react-query';
import { api, call } from '@/shared/api/client';
import { ErrorMessage } from '@/shared/ui';
import { unitsText } from '@/shared/i18n/text/units';

type Change = { name: string; action: 'start' | 'stop' | 'restart'; expected: string };
export function ManagedUnits({ fa }: { fa: boolean }) {
  const t = unitsText(fa);
  const [pending, setPending] = useState<Change>();
  const units = useQuery({
    queryKey: ['managed-units'],
    queryFn: () => call(api.GET('/system/units')),
    refetchInterval: 10000,
  });
  const change = useMutation({
    mutationFn: (body: Change) => call(api.POST('/system/units', { body })),
    onSettled: () => {
      setPending(undefined);
      void units.refetch();
    },
  });
  return (
    <section className="space-y-3 rounded-xl border border-zinc-200 p-4 dark:border-zinc-800">
      <h2 className="font-semibold">{t.title}</h2>
      <p className="text-xs">{t.note}</p>
      {units.data?.length === 0 && <p>{t.none}</p>}
      {units.data?.map(({ name, state, editable }) => (
        <div key={name} className="flex flex-wrap items-center gap-3">
          <code dir="ltr" className="break-all">
            {name}
          </code>
          <span>{t.states[state] ?? state}</span>
          {(['start', 'stop', 'restart'] as const)
            .filter((a) => (a === 'start' ? ['inactive', 'failed'].includes(state) : state === 'active'))
            .map((action) => (
              <button
                type="button"
                className="btn rounded border px-3 py-1"
                key={action}
                disabled={!!pending || change.isPending}
                onClick={() => {
                  setPending({ name, action, expected: state });
                }}
              >
                {t.actions[action]}
              </button>
            ))}
          {editable && <UnitEditor name={name} fa={fa} />}
        </div>
      ))}
      {pending && (
        <div className="space-x-3 rounded border border-amber-500 p-3">
          <p>
            {t.actions[pending.action]} <bdi>{pending.name}</bdi> — {t.interrupts}
          </p>
          <button
            type="button"
            className="btn"
            disabled={change.isPending}
            onClick={() => {
              change.mutate(pending);
            }}
          >
            {t.confirm}
          </button>
          <button
            type="button"
            className="btn"
            disabled={change.isPending}
            onClick={() => {
              setPending(undefined);
            }}
          >
            {t.cancel}
          </button>
        </div>
      )}
      {change.isSuccess && <p role="status">{t.confirmed}</p>}
      <ErrorMessage error={units.error ?? change.error} />
      <ProfileGroups fa={fa} />
    </section>
  );
}
