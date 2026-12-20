import { DeploymentEditor } from './DeploymentEditor';
import { useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { api, call, type Schemas } from '@/shared/api/client';
import { Button, ErrorMessage, Loading } from '@/shared/ui';

const steps: Record<Schemas['BootstrapResult']['stage'], [string, string]> = {
  binary: ['بررسی فایل هسته', 'Binary verification'],
  preflight: ['بررسی میزبان‌ها', 'Host checks'],
  identity: ['ساخت هویت', 'Identity creation'],
  config: ['اعتبارسنجی تنظیمات', 'Configuration'],
  enroll: ['ثبت موقت سرورها', 'Enrollment'],
  start: ['راه‌اندازی سرویس', 'Service startup'],
  verify: ['تأیید گزارش امضاشده و مسیرها', 'Signed status and route verification'],
  ready: ['گروه نصب و اتصال ورودی‌ها تأیید شد', 'Group installed and entry tunnels verified'],
};

export function BootstrapPanel({ fa }: { fa: boolean }) {
  const qc = useQueryClient();
  const [open, setOpen] = useState(false);
  const [review, setReview] = useState<{ id: string; revision: string } | null>(null);
  const plans = useQuery({
    queryKey: ['bootstrap-plans'],
    enabled: open,
    queryFn: () => call(api.GET('/fleet/bootstrap')),
  });
  const deploy = useMutation({
    mutationFn: (body: { id: string; revision: string }) => call(api.POST('/fleet/bootstrap', { body })),
    retry: false,
    onSettled: () => {
      setReview(null);
      void qc.invalidateQueries({ queryKey: ['fleet'] });
      void qc.invalidateQueries({ queryKey: ['bootstrap-plans'] });
    },
  });
  const data = plans.data;
  const result = deploy.data;
  return (
    <div className="rounded-lg border border-zinc-300 p-3 dark:border-zinc-700">
      <button
        type="button"
        className="w-full cursor-pointer text-start font-semibold"
        aria-expanded={open}
        onClick={() => {
          setOpen(!open);
          setReview(null);
        }}
      >
        {open ? '− ' : '+ '}
        {fa ? 'نصب گروهی روی سرورهای خالی' : 'Install on fresh servers'}
      </button>
      {open && (
        <div className="mt-3 space-y-3">
          <ErrorMessage error={plans.error ?? deploy.error} />
          {plans.isLoading && <Loading />}
          {data?.revision && (
            <DeploymentEditor
              fa={fa}
              revision={data.revision}
              modes={data.modes ?? ['tcp+udp']}
              plans={data.plans.filter((p) => data.editable?.includes(p.id))}
              disabled={deploy.isPending || !!review}
            />
          )}
          {data?.revision === '' && (
            <p>
              {fa
                ? 'فهرست نصب MARMOT_BOOTSTRAP را روی کنترلر HTTPS تنظیم کنید.'
                : 'Configure MARMOT_BOOTSTRAP on the HTTPS controller.'}
            </p>
          )}
          {data?.plans.map((p) => {
            const selected = review?.id === p.id && review.revision === data.revision;
            return (
              <div key={p.id} className="space-y-2 border-t border-zinc-300 pt-3 dark:border-zinc-700">
                <bdi className="font-semibold">{p.id}</bdi>
                <p>
                  {fa ? 'ورودی‌ها' : 'Entries'} ·{' '}
                  {p.entries.map((h) => (
                    <bdi key={h.id}>
                      {h.id} ({h.ip} · SSH {h.sshPort}){' '}
                    </bdi>
                  ))}
                </p>
                <p>
                  {fa ? 'خروجی‌ها به ترتیب اولویت' : 'Exits in priority order'} ·{' '}
                  {p.exits.map((h, i) => (
                    <bdi key={h.id}>
                      {i + 1}. {h.id} ({h.ip} · SSH {h.sshPort}){' '}
                    </bdi>
                  ))}
                </p>
                <p dir="ltr">
                  {!p.mode || p.mode === 'tcp+udp' ? (
                    <>
                      TCP {p.transportPort} + UDP {p.transportPort + 1}
                    </>
                  ) : (
                    <>
                      {p.mode === 'tun' ? 'TUN (Direct TLS)' : p.mode} · {p.transportPort}
                      {data.managed?.includes(p.mode)
                        ? '–' + String(p.transportPort + 2 * p.entries.length * p.exits.length - 1)
                        : ''}
                    </>
                  )}{' '}
                  · 2 {fa ? 'لاین' : 'lanes'} · {p.listenPort} → {p.targetPort}
                </p>
                {p.mode && data.devices?.includes(p.mode) && (
                  <p>
                    {fa
                      ? 'نیازمند مجوز مدیریت رابط شبکه روی مقصدها'
                      : 'Requires network administration on destination hosts'}
                  </p>
                )}
                {!selected ? (
                  <Button
                    disabled={deploy.isPending}
                    onClick={() => {
                      deploy.reset();
                      setReview({ id: p.id, revision: data.revision });
                    }}
                  >
                    {fa ? 'بازبینی نصب' : 'Review installation'}
                  </Button>
                ) : (
                  <div className="space-y-2">
                    <p>
                      {fa
                        ? 'روی همهٔ میزبان‌های بالا با SSH سرویس جدید نصب و فعال می‌شود. پورت ورودی روی همهٔ آدرس‌های IPv4 در دسترس خواهد بود. تا پایان تأیید، صفحه را باز نگه دارید.'
                        : 'SSH will install and enable a new service on all listed hosts. The entry port listens on all IPv4 interfaces. Keep this page open until verified.'}
                    </p>
                    <Button
                      disabled={deploy.isPending || plans.isFetching}
                      onClick={() => {
                        deploy.mutate({ id: p.id, revision: data.revision });
                      }}
                    >
                      {fa ? 'تأیید و نصب گروه' : 'Confirm and install group'}
                    </Button>
                    <button
                      type="button"
                      disabled={deploy.isPending}
                      className="mx-3"
                      onClick={() => {
                        setReview(null);
                      }}
                    >
                      {fa ? 'لغو' : 'Cancel'}
                    </button>
                  </div>
                )}
              </div>
            );
          })}
          {deploy.isPending && (
            <p role="status">
              {fa ? 'در حال نصب و بررسی گزارش‌های زنده…' : 'Installing and verifying live reports…'}
            </p>
          )}
          {result && (
            <div role={result.stage === 'ready' ? 'status' : 'alert'}>
              <bdi>{deploy.variables.id}</bdi> ·{' '}
              {result.stage !== 'ready' && (fa ? 'نصب تکمیل نشد · ' : 'Installation incomplete · ')}
              {steps[result.stage][fa ? 0 : 1]} <bdi>{result.host}</bdi>
              {!!result.unconfirmed?.length && (
                <p>
                  {fa ? 'بازگشت تأیید نشد' : 'Rollback unconfirmed'} · {result.unconfirmed.join(', ')}
                </p>
              )}
            </div>
          )}
        </div>
      )}
    </div>
  );
}
