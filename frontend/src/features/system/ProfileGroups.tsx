import { useDraft } from '@/shared/drafts';
import { useState } from 'react';
import { useMutation, useQuery } from '@tanstack/react-query';
import { api, call, type Schemas } from '@/shared/api/client';
import { ErrorMessage } from '@/shared/ui';
import { Editor } from './UnitEditor';
type Item = Schemas['GroupProfile'];
type Action = 'load' | 'preview' | 'apply';
const path = '/system/profile-groups';
export function ProfileGroups({ fa }: { fa: boolean }) {
  const guard = useDraft();
  const [open, setOpen] = useState(false);
  const [groups, setGroups] = useState<string[]>([]);
  const [items, setItems] = useState<Item[]>([]);
  const [original, setOriginal] = useState<Item[]>([]);
  const list = useQuery({
    queryKey: ['profile-groups'],
    queryFn: () => call(api.GET(path)),
    enabled: open,
    retry: false,
  });
  const batch = useMutation({
    mutationFn: (action: Action) =>
      call(api.POST(path, { body: { action, groups, ...(action === 'load' ? {} : { items }) } })),
    onSuccess: (rows, action) => {
      if (action === 'apply') guard.clear();
      setItems(rows);
      if (action !== 'preview') setOriginal(rows);
    },
  });
  const preview = batch.isSuccess && batch.variables === 'preview';
  const changes = items.flatMap((item, i) => {
    const previous = original[i]?.value.profile;
    const next = item.value.profile;
    if (!previous) return [];
    const keys = Object.keys({ ...previous, ...next }) as (keyof typeof next)[];
    return keys
      .filter((k) => (previous[k] ?? '') !== (next[k] ?? ''))
      .map((k) => ({ item, k, from: previous[k], to: next[k] }));
  });
  return (
    <div className="space-y-3 border-t pt-3">
      <button
        className="rounded border px-3 py-2"
        type="button"
        aria-expanded={open}
        onClick={() => {
          if (open && !guard.leave()) return;
          if (open) {
            setItems([]);
            setOriginal([]);
          }
          setOpen(!open);
        }}
      >
        {fa ? 'مدیریت گروهی سرورها' : 'Manage server groups'}
      </button>
      {open && (
        <>
          <p>
            {fa
              ? 'هر گروه شامل سرور و کلاینت یک لینک است. ذخیره، سرویس را راه‌اندازی مجدد نمی‌کند.'
              : 'Each group contains both ends of a link. Saving does not restart services.'}
          </p>
          <ErrorMessage error={list.error} />
          {list.data?.length === 0 && (
            <p>
              {fa
                ? 'گروهی در MARMOT_PROFILE_GROUPS ثبت نشده است.'
                : 'No groups configured in MARMOT_PROFILE_GROUPS.'}
            </p>
          )}
          <fieldset disabled={batch.isPending} className="space-y-3">
            <div className="flex flex-wrap gap-3">
              {list.data?.map((name) => (
                <label key={name}>
                  <input
                    type="checkbox"
                    checked={groups.includes(name)}
                    disabled={items.length > 0 || (!groups.includes(name) && groups.length >= 16)}
                    onChange={(e) => {
                      batch.reset();
                      setGroups(e.target.checked ? [...groups, name] : groups.filter((g) => g !== name));
                    }}
                  />{' '}
                  {name}
                </label>
              ))}
            </div>
            {items.length === 0 ? (
              <button
                type="button"
                className="rounded border px-3 py-2"
                disabled={!groups.length}
                onClick={() => {
                  batch.mutate('load');
                }}
              >
                {fa ? 'خواندن پروفایل‌ها' : 'Load profiles'}
              </button>
            ) : (
              <>
                <button
                  type="button"
                  className="rounded border px-3 py-2"
                  onClick={() => {
                    if (!guard.leave()) return;
                    batch.reset();
                    setItems([]);
                    setOriginal([]);
                  }}
                >
                  {fa ? 'بستن و کنار گذاشتن پیش‌نویس' : 'Close and discard drafts'}
                </button>
                <div className="grid gap-3 xl:grid-cols-2">
                  {items.map((it, i) => (
                    <div key={it.group + '/' + String(it.side) + '/' + it.value.revision}>
                      <h3 className="font-semibold" dir="ltr">
                        {it.group} · {it.side === 0 ? 'Server' : 'Client'} · {it.unit}
                      </h3>
                      <Editor
                        name={it.unit}
                        fa={fa}
                        initial={it.value}
                        stage={(value) => {
                          guard.mark();
                          batch.reset();
                          setItems((rows) => rows.map((r, j) => (i === j ? { ...r, value } : r)));
                        }}
                      />
                    </div>
                  ))}
                </div>
                {preview && (
                  <ul dir="ltr">
                    {changes.map(({ item, k, from, to }) => (
                      <li key={item.group + String(item.side) + k}>
                        {item.group}/{item.side} · {k} · {String(from ?? '—')} → {String(to ?? '—')}
                      </li>
                    ))}
                  </ul>
                )}
                <button
                  type="button"
                  className="rounded bg-emerald-700 px-3 py-2 text-white"
                  disabled={!changes.length}
                  onClick={() => {
                    batch.mutate(preview ? 'apply' : 'preview');
                  }}
                >
                  {preview
                    ? fa
                      ? 'تأیید و ذخیرهٔ گروهی'
                      : 'Confirm group save'
                    : fa
                      ? 'بررسی تغییرات'
                      : 'Preview changes'}
                </button>
              </>
            )}
          </fieldset>
          {batch.isPending && <p role="status">{fa ? 'در حال بررسی سرورها…' : 'Checking servers…'}</p>}
          {batch.isSuccess && batch.variables === 'apply' && (
            <p role="status">{fa ? 'ذخیره و بازخوانی تأیید شد.' : 'Saved and verified.'}</p>
          )}
          <ErrorMessage error={batch.error} />
        </>
      )}
    </div>
  );
}
