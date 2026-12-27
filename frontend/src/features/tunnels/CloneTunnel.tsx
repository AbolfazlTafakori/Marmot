import { validId, idHint, requestKey } from '@/shared/drafts';
import { useState } from 'react';
import { useEffect, useRef, type FormEvent } from 'react';
import { useMutation, useQueryClient } from '@tanstack/react-query';
import { api, call, type Schemas } from '@/shared/api/client';
import { ErrorMessage } from '@/shared/ui';

export function CloneTunnel({
  tunnel,
  fa,
  close,
}: {
  tunnel: Schemas['TunnelView'];
  fa: boolean;
  close: () => void;
}) {
  const ref = useRef<HTMLDialogElement>(null);
  const qc = useQueryClient();
  const [keyFor] = useState(() => requestKey());
  const [value, setValue] = useState(tunnel.id + '-copy');
  const clone = useMutation({
    mutationFn: (body: { newId: string; newPorts: number[]; newName: string }) =>
      call(
        api.POST('/tunnels/{tunnelId}/clone', {
          params: { path: { tunnelId: tunnel.id } },
          headers: { 'X-Idempotency-Key': keyFor(body) },
          body,
        }),
      ),
    onSuccess: () => {
      void qc.invalidateQueries({ queryKey: ['tunnels'] });
      close();
    },
  });
  useEffect(() => {
    const el = ref.current;
    el?.showModal();
    return () => {
      el?.close();
    };
  }, []);
  function submit(e: FormEvent<HTMLFormElement>) {
    e.preventDefault();
    if (clone.isPending) return;
    const data = new FormData(e.currentTarget);
    const id = data.get('id');
    if (typeof id !== 'string' || !validId(id)) return;
    clone.mutate({
      newId: id,
      newName: (tunnel.name || tunnel.id) + (fa ? ' (کپی)' : ' (Copy)'),
      newPorts: data.getAll('port').map(Number),
    });
  }
  const field =
    'block mt-1 p-2 w-full rounded-md border border-zinc-300 dark:bg-zinc-900 dark:border-zinc-700';
  return (
    <dialog
      ref={ref}
      aria-labelledby="clone-title"
      className="w-full max-w-sm rounded-xl p-5 dark:bg-zinc-950 dark:text-zinc-100 backdrop:bg-black/50"
      onCancel={(e) => {
        if (clone.isPending) e.preventDefault();
        else close();
      }}
    >
      <form onSubmit={submit} className="space-y-4">
        <h2 id="clone-title" className="font-bold">
          {fa ? 'تکثیر تانل' : 'Clone tunnel'} {tunnel.id}
        </h2>
        <label className="block">
          {fa ? 'شناسه جدید' : 'New ID'}
          <input
            className={field}
            name="id"
            required
            dir="ltr"
            value={value}
            onChange={(e) => {
              setValue(e.target.value);
            }}
          />
          {!validId(value) && (
            <small className="red" role="alert">
              {idHint(fa)}
            </small>
          )}
        </label>
        {tunnel.services.map((s, i) => (
          <label className="block" key={i}>
            {fa ? 'پورت جدید برای' : 'New port for'} {s.id} ({s.port})
            <input className={field} required type="number" dir="ltr" name="port" min={1} max={65535} />
          </label>
        ))}
        <ErrorMessage error={clone.error} />
        <div className="flex gap-3">
          <button
            className="rounded bg-emerald-700 px-3 py-2 text-white"
            disabled={clone.isPending || !validId(value)}
            type="submit"
          >
            {fa ? 'تکثیر' : 'Clone'}
          </button>
          <button type="button" disabled={clone.isPending} onClick={close}>
            {fa ? 'انصراف' : 'Cancel'}
          </button>
        </div>
      </form>
    </dialog>
  );
}
