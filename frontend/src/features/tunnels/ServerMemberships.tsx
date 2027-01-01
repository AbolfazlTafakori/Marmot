import { displayLabel } from '@/shared/i18n/display';
import { useState } from 'react';
import { useMutation, useQueryClient } from '@tanstack/react-query';
import { api, call, type Schemas } from '@/shared/api/client';
import { Button, ErrorMessage, Select } from '@/shared/ui';
import { tunnelsText } from '@/shared/i18n/text/tunnels';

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
  const t2 = tunnelsText(fa);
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
  const action = enabled ? t2.enable : t2.disable;
  return (
    <details className="rounded-xl border border-zinc-300 p-4 text-sm dark:border-zinc-700">
      <summary className="cursor-pointer font-semibold">
        {t2.memberships} ({peers.length})
      </summary>
      <div className="mt-3 space-y-3">
        <Select
          aria-label={t2.server}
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
            aria-label={t2.action}
            disabled={save.isPending || review}
            value={enabled ? 'enable' : 'disable'}
            onChange={(e) => {
              reset();
              setEnabled(e.target.value === 'enable');
            }}
          >
            <option value="disable">{t2.disable}</option>
            <option value="enable">{t2.enable}</option>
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
          const state = !m.enabled ? t2.disabled : m.ready ? t2.ready : t2.notReady;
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
                {displayLabel(m.role, fa)} · {state} · {m.lanes} {t2.lanes}
              </span>
              {!safe && m.enabled && writable && <span className="text-amber-600">{t2.noReplacement}</span>}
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
              <p>{t2.reloadSelected}</p>
              <Button
                disabled={save.isPending}
                onClick={() => {
                  save.mutate();
                }}
              >
                {t2.confirmApply}
              </Button>
              <Button
                variant="secondary"
                disabled={save.isPending}
                onClick={() => {
                  setReview(false);
                }}
              >
                {t2.cancel}
              </Button>
            </div>
          ) : (
            <Button
              disabled={ids.length > 256}
              onClick={() => {
                setReview(true);
              }}
            >
              {t2.review} ({ids.length})
            </Button>
          ))}
      </div>
    </details>
  );
}
