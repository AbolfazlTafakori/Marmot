import { portBatch } from './portBatch';
import { useState } from 'react';
import { useMutation, useQueryClient } from '@tanstack/react-query';
import { api, call, validationOf, type Schemas } from '@/shared/api/client';
import { Button, ErrorMessage, Input, Select, ApplyWarnings } from '@/shared/ui';
import { tunnelsText } from '@/shared/i18n/text/tunnels';
import { ValidationIssues } from '@/shared/ui/ValidationIssues';

type Item = Schemas['PortAddition'];
type Tunnel = Schemas['TunnelView'];

export function QuickPorts({
  tunnel,
  revision,
  fa,
  busy,
  onEdit,
}: {
  tunnel: Tunnel;
  revision: string;
  fa: boolean;
  busy: boolean;
  onEdit?: () => void;
}) {
  const t = tunnelsText(fa);
  const qc = useQueryClient();
  const [open, setOpen] = useState(false);
  const [value, setValue] = useState('');
  const [proto, setProto] = useState<Item['protocol']>('tcp');
  const [warnings, setWarnings] = useState<string[]>([]);
  const [review, setReview] = useState<{ version: string; ports: Item[] } | null>(null);
  const batch = portBatch(value, proto, tunnel.services);
  const save = useMutation({
    mutationFn: (change: NonNullable<typeof review>) =>
      call(
        api.POST('/tunnels/{tunnelId}/ports', {
          params: { path: { tunnelId: tunnel.id }, header: { 'If-Match': change.version } },
          body: { ports: change.ports },
        }),
      ),
    onSuccess: (result) => {
      setWarnings(result.warnings);
      setValue('');
      setReview(null);
      setOpen(false);
      void qc.invalidateQueries({ queryKey: ['tunnels'] });
    },
    onError: () => {
      setReview(null);
      void qc.invalidateQueries({ queryKey: ['tunnels'] });
    },
  });
  const issues = validationOf(save.error)?.issues;
  return (
    <div className="space-y-2 text-xs">
      <Button
        variant="secondary"
        disabled={busy || save.isPending}
        onClick={() => {
          setOpen(!open);
          setReview(null);
          save.reset();
          setWarnings([]);
        }}
      >
        {open ? t.close : t.addPorts}
      </Button>
      {save.isSuccess && <span role="status">{t.portsAdded}</span>}
      <ApplyWarnings warnings={warnings} />
      {open && (
        <div className="space-y-2">
          <p>
            {t.loopbackNote}{' '}
            {onEdit && (
              <button type="button" className="btn" onClick={onEdit}>
                {t.fullEdit}
              </button>
            )}
          </p>
          <Input
            ltr
            aria-label={t.portMappings}
            disabled={!!review}
            maxLength={3000}
            placeholder="8443, 9000-9003=8000-8003"
            value={value}
            onChange={(e) => {
              setValue(e.target.value);
              save.reset();
            }}
          />
          <Select
            disabled={!!review}
            aria-label={t.protocol}
            value={proto}
            onChange={(e) => {
              setProto(e.target.value as Item['protocol']);
              save.reset();
            }}
          >
            <option value="tcp">TCP</option>
            <option value="udp">UDP</option>
            <option value="both">TCP + UDP</option>
          </Select>
          {!review && value && batch.error && <p role="alert">{t.portErrors[batch.error]}</p>}
          {save.isError &&
            (issues ? (
              <ValidationIssues result={validationOf(save.error)} />
            ) : (
              <ErrorMessage error={save.error} />
            ))}
          {review ? (
            <>
              <p>
                {review.ports.length} {t.mappings} · {proto.toUpperCase()}
              </p>
              <p dir="ltr" className="max-h-40 overflow-auto break-words">
                {review.ports.map((m) => String(m.port) + ' → ' + String(m.targetPort)).join(', ')}
              </p>
              {review.version !== revision ? (
                <p role="alert">{t.configChanged}</p>
              ) : (
                <>
                  <p>{t.reloadInterrupts}</p>
                  <Button
                    disabled={busy || save.isPending}
                    onClick={() => {
                      save.mutate(review);
                    }}
                  >
                    {t.confirmAddition}
                  </Button>
                </>
              )}
              <Button
                variant="secondary"
                disabled={save.isPending}
                onClick={() => {
                  setReview(null);
                }}
              >
                {t.back}
              </Button>
            </>
          ) : (
            <Button
              disabled={!batch.items || busy}
              onClick={() => {
                if (batch.items) setReview({ version: revision, ports: batch.items });
              }}
            >
              {t.reviewPorts}
            </Button>
          )}
        </div>
      )}
    </div>
  );
}
