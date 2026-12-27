import { portBatch } from './portBatch';
import { useState } from 'react';
import { useMutation, useQueryClient } from '@tanstack/react-query';
import { api, call, validationOf, type Schemas } from '@/shared/api/client';
import { Button, ErrorMessage, Input, Select, ApplyWarnings } from '@/shared/ui';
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
  const messages = fa
    ? {
        width: 'تعداد پورت‌های دو بازه باید برابر باشد.',
        format: 'پورت یا نگاشت نامعتبر است.',
        duplicate: 'پورت و پروتکل تکراری است.',
        limit: 'حداکثر ۱۲۸ نگاشت مجاز است.',
        protected: 'پورت SSH محافظت شده است.',
      }
    : {
        width: 'Both ranges must have the same number of ports.',
        format: 'Invalid port or mapping.',
        duplicate: 'Port and protocol already used.',
        limit: 'Maximum 128 mappings.',
        protected: 'SSH port is protected.',
      };
  return (
    <div className="space-y-2 text-xs">
      <Button
        variant="ghost"
        disabled={busy || save.isPending}
        onClick={() => {
          setOpen(!open);
          setReview(null);
          save.reset();
          setWarnings([]);
        }}
      >
        {open ? (fa ? 'بستن' : 'Close') : fa ? 'افزودن پورت' : 'Add ports'}
      </Button>
      {save.isSuccess && <span role="status">{fa ? 'پورت‌ها اضافه شدند.' : 'Ports added.'}</span>}
      <ApplyWarnings warnings={warnings} />
      {open && (
        <div className="space-y-2">
          <p>
            {fa
              ? 'ورودی فقط روی 127.0.0.1 است. پورت مقصد باید در خروجی مجاز باشد.'
              : 'Listens on 127.0.0.1 only. Allow the destination port on the exit.'}{' '}
            {onEdit && (
              <button type="button" className="btn" onClick={onEdit}>
                {fa ? 'ویرایش کامل' : 'Full edit'}
              </button>
            )}
          </p>
          <Input
            ltr
            aria-label={fa ? 'نگاشت پورت‌ها' : 'Port mappings'}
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
            aria-label={fa ? 'پروتکل' : 'Protocol'}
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
          {!review && value && batch.error && <p role="alert">{messages[batch.error]}</p>}
          {save.isError &&
            (issues ? (
              <ValidationIssues result={validationOf(save.error)} />
            ) : (
              <ErrorMessage error={save.error} />
            ))}
          {review ? (
            <>
              <p>
                {review.ports.length} {fa ? 'نگاشت' : 'mappings'} · {proto.toUpperCase()}
              </p>
              <p dir="ltr" className="max-h-40 overflow-auto break-words">
                {review.ports.map((m) => String(m.port) + ' → ' + String(m.targetPort)).join(', ')}
              </p>
              {review.version !== revision ? (
                <p role="alert">
                  {fa ? 'تنظیمات تغییر کرد. دوباره بازبینی کنید.' : 'Configuration changed. Review again.'}
                </p>
              ) : (
                <>
                  <p>
                    {fa
                      ? 'بارگذاری مجدد این تانل ممکن است اتصال‌ها را قطع کند.'
                      : 'Reloading this tunnel may interrupt connections.'}
                  </p>
                  <Button
                    disabled={busy || save.isPending}
                    onClick={() => {
                      save.mutate(review);
                    }}
                  >
                    {fa ? 'تأیید افزودن' : 'Confirm addition'}
                  </Button>
                </>
              )}
              <Button
                variant="ghost"
                disabled={save.isPending}
                onClick={() => {
                  setReview(null);
                }}
              >
                {fa ? 'بازگشت' : 'Back'}
              </Button>
            </>
          ) : (
            <Button
              disabled={!batch.items || busy}
              onClick={() => {
                if (batch.items) setReview({ version: revision, ports: batch.items });
              }}
            >
              {fa ? 'بازبینی پورت‌ها' : 'Review ports'}
            </Button>
          )}
        </div>
      )}
    </div>
  );
}
