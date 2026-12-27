import { ProfileGroups } from './ProfileGroups';
import { UnitEditor } from './UnitEditor';
import { useState } from 'react';
import { useMutation, useQuery } from '@tanstack/react-query';
import { api, call } from '@/shared/api/client';
import { ErrorMessage } from '@/shared/ui';

type Change = { name: string; action: 'start' | 'stop' | 'restart'; expected: string };
export function ManagedUnits({ fa }: { fa: boolean }) {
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
  const labels = {
    start: fa ? 'شروع' : 'Start',
    stop: fa ? 'توقف' : 'Stop',
    restart: fa ? 'راه‌اندازی مجدد' : 'Restart',
  };
  const states: Record<string, string> = {
    active: 'فعال',
    inactive: 'متوقف',
    failed: 'خطا',
    activating: 'در حال شروع',
    deactivating: 'در حال توقف',
    unknown: 'نامشخص',
    reloading: 'در حال بارگذاری',
  };
  return (
    <section className="space-y-3 rounded-xl border border-zinc-200 p-4 dark:border-zinc-800">
      <h2 className="font-semibold">
        {fa ? 'سرویس‌های محلی Helper، TUN و VPN' : 'Local helpers, TUN and VPN'}
      </h2>
      <p className="text-xs">
        {fa
          ? 'وضعیت سرویس لینوکس را می‌بینید. سلامت اتصال را در صفحهٔ تونل‌ها بررسی کنید.'
          : 'Linux service state. Check link health on the tunnels page.'}
      </p>
      {units.data?.length === 0 && (
        <p>
          {fa
            ? 'سرویسی در MARMOT_MANAGED_UNITS ثبت نشده است.'
            : 'No services registered in MARMOT_MANAGED_UNITS.'}
        </p>
      )}
      {units.data?.map(({ name, state, editable }) => (
        <div key={name} className="flex flex-wrap items-center gap-3">
          <code dir="ltr" className="break-all">
            {name}
          </code>
          <span>{fa ? (states[state] ?? state) : state}</span>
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
                {labels[action]}
              </button>
            ))}
          {editable && <UnitEditor name={name} fa={fa} />}
        </div>
      ))}
      {pending && (
        <div className="space-x-3 rounded border border-amber-500 p-3">
          <p>
            {labels[pending.action]} <bdi>{pending.name}</bdi> —{' '}
            {fa ? 'ممکن است اتصال قطع شود.' : 'Connections may be interrupted.'}
          </p>
          <button
            type="button"
            className="btn"
            disabled={change.isPending}
            onClick={() => {
              change.mutate(pending);
            }}
          >
            {fa ? 'تأیید' : 'Confirm'}
          </button>
          <button
            type="button"
            className="btn"
            disabled={change.isPending}
            onClick={() => {
              setPending(undefined);
            }}
          >
            {fa ? 'انصراف' : 'Cancel'}
          </button>
        </div>
      )}
      {change.isSuccess && <p role="status">{fa ? 'وضعیت سرویس تأیید شد.' : 'Service state confirmed.'}</p>}
      <ErrorMessage error={units.error ?? change.error} />
      <ProfileGroups fa={fa} />
    </section>
  );
}
