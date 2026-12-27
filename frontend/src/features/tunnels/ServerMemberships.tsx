import { displayLabel } from '@/shared/i18n/display';
import { useState } from 'react';
import { useMutation, useQueryClient } from '@tanstack/react-query';
import { api, call, type Schemas } from '@/shared/api/client';
import { Button, ErrorMessage, Select } from '@/shared/ui';

type Tunnel = Schemas['TunnelView'];
export function ServerMemberships({
  tunnels,
  revision,
  fa,
  writable,
  onSaved,
}: {
  tunnels: Tunnel[];
  revision: string;
  fa: boolean;
  writable: boolean;
  onSaved: (warnings: string[]) => void;
}) {
  const qc = useQueryClient();
  const [chosen, setChosen] = useState('');
  const [ids, setIds] = useState<string[]>([]);
  const [enabled, setEnabled] = useState(false);
  const [review, setReview] = useState(false);
  const peers = [...new Set(tunnels.flatMap((t) => t.members.map((m) => m.peerId)))].sort();
  const peer = chosen || peers[0] || '';
  const rows = tunnels.flatMap((t) => t.members.filter((m) => m.peerId === peer).map((m) => ({ t, m })));
  const save = useMutation({
    mutationFn: () =>
      call(
        api.PUT('/peers/{peerId}/memberships', {
          params: { path: { peerId: peer }, header: { 'If-Match': revision } },
          body: { enabled, tunnelIds: ids },
        }),
      ),
    onSuccess: (result) => {
      onSaved(result.warnings);
      setIds([]);
      setReview(false);
      void qc.invalidateQueries({ queryKey: ['tunnels'] });
      void qc.invalidateQueries({ queryKey: ['peers'] });
    },
    onError: () => {
      setReview(false);
      void qc.invalidateQueries({ queryKey: ['tunnels'] });
    },
  });
  if (!peer) return null;
  const reset = () => {
    setReview(false);
    setIds([]);
    save.reset();
  };
  const action = enabled ? (fa ? 'فعال‌سازی' : 'Enable') : fa ? 'غیرفعال‌سازی' : 'Disable';
  return (
    <details className="rounded-xl border border-zinc-300 p-4 text-sm dark:border-zinc-700">
      <summary className="cursor-pointer font-semibold">
        {fa ? 'مدیریت سرورها در تانل‌های این گره' : 'Server memberships on this node'} ({peers.length})
      </summary>
      <div className="mt-3 space-y-3">
        <Select
          aria-label={fa ? 'سرور' : 'Server'}
          disabled={save.isPending || review}
          value={peer}
          onChange={(e) => {
            reset();
            setChosen(e.target.value);
          }}
        >
          {peers.map((id) => (
            <option key={id} value={id}>
              {id}
            </option>
          ))}
        </Select>
        {writable && (
          <Select
            aria-label={fa ? 'عملیات' : 'Action'}
            disabled={save.isPending || review}
            value={enabled ? 'enable' : 'disable'}
            onChange={(e) => {
              reset();
              setEnabled(e.target.value === 'enable');
            }}
          >
            <option value="disable">{fa ? 'غیرفعال‌سازی' : 'Disable'}</option>
            <option value="enable">{fa ? 'فعال‌سازی' : 'Enable'}</option>
          </Select>
        )}
        {rows.map(({ t, m }) => {
          const safe =
            enabled ||
            !t.enabled ||
            (!t.quotaExceeded &&
              t.members.some(
                (other) =>
                  other.peerId !== peer &&
                  other.enabled &&
                  other.ready &&
                  other.lanes >= Math.max(1, t.minReadyLanes ?? 1) &&
                  other.role === m.role,
              ));
          const state = !m.enabled
            ? fa
              ? 'غیرفعال'
              : 'Disabled'
            : m.ready
              ? fa
                ? 'آماده'
                : 'Ready'
              : fa
                ? 'آماده نیست'
                : 'Not ready';
          return (
            <label key={t.id} className="flex flex-wrap items-center gap-3">
              {writable && (
                <input
                  type="checkbox"
                  checked={ids.includes(t.id)}
                  disabled={review || save.isPending || m.enabled === enabled || !safe}
                  onChange={(e) => {
                    save.reset();
                    setIds(e.target.checked ? [...ids, t.id] : ids.filter((id) => id !== t.id));
                  }}
                />
              )}
              <bdi>
                {t.name} ({t.id})
              </bdi>
              <span>
                {displayLabel(m.role, fa)} · {state} · {m.lanes} {fa ? 'لاین' : 'lanes'}
              </span>
              {!safe && m.enabled && writable && (
                <span className="text-amber-600">
                  {fa ? 'بدون جایگزین آماده با نقش یکسان' : 'No ready replacement in this role'}
                </span>
              )}
            </label>
          );
        })}
        {save.isError && <ErrorMessage error={save.error} />}
        {writable &&
          ids.length > 0 &&
          (review ? (
            <div className="space-y-2">
              <p>
                {action} · <bdi>{peer}</bdi> · <bdi>{ids.join(', ')}</bdi>
              </p>
              <p>
                {fa
                  ? 'بازنشانی تانل‌های انتخابی ممکن است اتصال‌های جاری را قطع کند.'
                  : 'Reloading selected tunnels may interrupt current connections.'}
              </p>
              <Button
                disabled={save.isPending}
                onClick={() => {
                  save.mutate();
                }}
              >
                {fa ? 'تأیید و اعمال' : 'Confirm and apply'}
              </Button>
              <Button
                variant="ghost"
                disabled={save.isPending}
                onClick={() => {
                  setReview(false);
                }}
              >
                {fa ? 'انصراف' : 'Cancel'}
              </Button>
            </div>
          ) : (
            <Button
              disabled={ids.length > 256}
              onClick={() => {
                setReview(true);
              }}
            >
              {fa ? 'بازبینی' : 'Review'} ({ids.length})
            </Button>
          ))}
      </div>
    </details>
  );
}
