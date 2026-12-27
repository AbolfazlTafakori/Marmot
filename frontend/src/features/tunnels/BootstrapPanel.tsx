import { Mirror, command } from '@/console/kit';
import { HostSummary } from './FleetHostPaths';
import { extraServices } from './fleetRoutes';
import { DeploymentEditor } from './DeploymentEditor';
import { useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { api, call, type Schemas } from '@/shared/api/client';
import { Button, ErrorMessage, Loading } from '@/shared/ui';

const steps: Record<Schemas['BootstrapResult']['stage'], [string, string]> = {
  stage: ['آماده‌سازی تنظیمات', 'Stage configuration'],
  activate: ['فعال‌سازی تنظیمات', 'Activate configuration'],
  binary: ['بررسی فایل هسته', 'Binary verification'],
  preflight: ['بررسی میزبان‌ها', 'Host checks'],
  identity: ['ساخت هویت', 'Identity creation'],
  config: ['اعتبارسنجی تنظیمات', 'Configuration'],
  enroll: ['ثبت موقت سرورها', 'Enrollment'],
  start: ['راه‌اندازی سرویس', 'Service startup'],
  legacy: ['هستهٔ فعلی از توقف امن پشتیبانی نمی‌کند', 'The running core lacks maintenance support'],
  drain: [
    'توقف امن تأیید نشد. نشست‌های فعال را بررسی کنید.',
    'Could not reserve an idle node. Check active connections.',
  ],
  upgrade: ['ارتقای سرویس', 'Service upgrade'],
  verify: ['تأیید گزارش امضاشده و مسیرها', 'Signed status and route verification'],
  ready: ['گروه نصب و اتصال ورودی‌ها تأیید شد', 'Group installed and entry tunnels verified'],
};

export function BootstrapPanel({ fa, initiallyOpen = false }: { fa: boolean; initiallyOpen?: boolean }) {
  const qc = useQueryClient();
  const [open, setOpen] = useState(initiallyOpen);
  const [review, setReview] = useState<{ id: string; revision: string } | null>(null);
  const plans = useQuery({
    queryKey: ['bootstrap-plans'],
    enabled: open,
    refetchInterval: (query) => (query.state.data?.pending ? 5000 : false),
    queryFn: () => call(api.GET('/fleet/bootstrap')),
  });
  const deploy = useMutation({
    mutationFn: (body: { id: string; revision: string; upgrade?: boolean }) =>
      call(api.POST('/fleet/bootstrap', { body })),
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
        {fa ? 'نصب گروهی روی سرورهای خالی و ارتقای گروه‌ها' : 'Install on fresh servers or upgrade groups'}
      </button>
      {open && (
        <div className="mt-3 space-y-3">
          <ErrorMessage error={plans.error ?? deploy.error} />
          {plans.isLoading && <Loading />}
          {data?.pending && (
            <p role="status">
              {fa ? 'عملیات گروهی در حال اجرا یا بازیابی است.' : 'A deployment or recovery is pending.'}
            </p>
          )}
          {data?.revision && !data.pending && (
            <DeploymentEditor
              fa={fa}
              revision={data.revision}
              modes={data.modes ?? ['tcp+udp']}
              installed={data.installed}
              plans={data.plans.filter((p) => data.editable?.includes(p.id) || data.installed?.[p.id])}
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
            const width =
              data.widths?.[p.id] ??
              (!p.mode || p.mode === 'tcp+udp'
                ? 2
                : data.managed?.includes(p.mode)
                  ? 2 * p.entries.length * p.exits.length
                  : 1);
            const reserved = [
              7443,
              p.listenPort,
              p.targetPort,
              ...extraServices(p).flatMap((s) => [s.listenPort, s.targetPort]),
              ...p.entries.map((h) => h.sshPort),
              ...p.exits.map((h) => h.sshPort),
            ];
            const capacity = Math.floor((65536 - p.transportPort) / width);
            const ranges = Array.from({ length: Math.min(5, Math.max(0, capacity - 1)) }, (_, i) => {
              const slot = i + 1;
              const start = p.transportPort + slot * width;
              const end = start + width - 1;
              const conflict = end > 65535 || reserved.some((port) => port >= start && port <= end);
              return { slot, conflict, label: width === 1 ? String(start) : `${start}–${end}` };
            });
            const installed = data.installed?.[p.id];
            const current = installed && installed === data.candidate;
            const selected = review?.id === p.id && review.revision === data.revision;
            return (
              <div key={p.id} className="space-y-2 border-t border-zinc-300 pt-3 dark:border-zinc-700">
                <bdi className="font-semibold">{p.id}</bdi>
                <p>
                  {fa ? 'ورودی‌ها' : 'Entries'} ·{' '}
                  {p.entries.map((h) => (
                    <bdi key={h.id}>
                      <HostSummary host={h} fa={fa} />{' '}
                    </bdi>
                  ))}
                </p>
                <p>
                  {fa ? 'خروجی‌ها به ترتیب اولویت' : 'Exits in priority order'} ·{' '}
                  {p.exits.map((h, i) => (
                    <bdi key={h.id}>
                      {i + 1}. <HostSummary host={h} fa={fa} />{' '}
                    </bdi>
                  ))}
                </p>
                <p dir="ltr">
                  {p.extraModes?.length || width > 2 ? (
                    <>
                      {[p.mode ?? 'tcp+udp', ...(p.extraModes ?? [])].join(' + ')} · {p.transportPort}–
                      {p.transportPort + width - 1}
                    </>
                  ) : !p.mode || p.mode === 'tcp+udp' ? (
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
                  · {p.routing ?? 'standby'} · {p.lanes?.active ?? 2} {fa ? 'لاین فعال' : 'active lanes'} +{' '}
                  {p.lanes?.warm ?? 0} {fa ? 'پشتیبان' : 'warm'} · {fa ? 'حداقل سالم' : 'minimum healthy'}{' '}
                  {p.lanes?.ready ?? 1} {p.lanes?.adaptive && (fa ? ' · خودکار' : ' · adaptive')} ·{' '}
                  {p.listenPort} → {p.targetPort}
                </p>
                {[
                  { id: p.id, services: p.services ?? [], routing: p.routing, lanes: p.lanes },
                  ...(p.tunnels ?? []),
                ].map((t) =>
                  t.services.map((s) => (
                    <p key={t.id + '/' + s.id} dir="ltr">
                      {t.id} / {s.id} · {s.protocol ?? 'tcp+udp'} · {s.listenPort} → {s.targetPort} ·{' '}
                      {t.routing ?? p.routing ?? 'standby'} · {(t.lanes ?? p.lanes)?.active ?? 2} +{' '}
                      {(t.lanes ?? p.lanes)?.warm ?? 0}
                    </p>
                  )),
                )}
                <p>
                  {fa ? 'بازه‌های رزرو برای ارتقاهای پیاپی' : 'Reserve ranges for successive upgrades'}
                  {capacity < 2 && (
                    <strong>{fa ? ' بدون ظرفیت ارتقای زنده' : ' No live upgrade capacity'}</strong>
                  )}
                  {ranges.map(({ slot, conflict, label }) => (
                    <span key={slot}>
                      {' · '}
                      {conflict ? (
                        <strong>{fa ? `بازهٔ ${slot + 1} نامعتبر` : `Range ${slot + 1} unavailable`}</strong>
                      ) : (
                        <bdi>{label}</bdi>
                      )}
                    </span>
                  ))}
                  {capacity > 6 && (
                    <small>
                      {fa
                        ? ` · ادامه با گام ${width} پورت تا ${p.transportPort + capacity * width - 1}، با رد کردن بازه‌های دارای تداخل`
                        : ` · Further ranges in steps of ${width} through ${p.transportPort + capacity * width - 1}, skipping conflicts`}
                    </small>
                  )}
                </p>
                {[p.mode ?? 'tcp+udp', ...(p.extraModes ?? [])].some((m) => data.devices?.includes(m)) && (
                  <p>
                    {fa
                      ? 'نیازمند مجوز مدیریت رابط شبکه روی مقصدها'
                      : 'Requires network administration on destination hosts'}
                  </p>
                )}
                {installed && (
                  <p dir="ltr" className="break-all text-xs">
                    SHA256 {installed}
                    {!current && <> → {data.candidate}</>}
                  </p>
                )}
                {current ? (
                  <p>{fa ? 'نسخهٔ تأییدشده نصب است' : 'Approved build installed'}</p>
                ) : !selected ? (
                  <Button
                    disabled={deploy.isPending || !!data.pending}
                    onClick={() => {
                      deploy.reset();
                      setReview({ id: p.id, revision: data.revision });
                    }}
                  >
                    {installed
                      ? fa
                        ? 'بازبینی ارتقا'
                        : 'Review upgrade'
                      : fa
                        ? 'بازبینی نصب'
                        : 'Review installation'}
                  </Button>
                ) : (
                  <div className="space-y-2">
                    <Mirror
                      text={command('/fleet/bootstrap', 'POST', {
                        id: p.id,
                        revision: data.revision,
                        ...(installed ? { upgrade: true } : {}),
                      })}
                    />
                    <p>
                      {installed
                        ? fa
                          ? 'در نصب‌های چندنسلی، اتصال جدید پس از تأیید مسیرها به نسل بعد می‌رود. برای نشست‌های دائمی، بازه‌های رزرو را بین سرورها آماده کنید. نصب‌های قدیمی تا ۶۰ ثانیه برای پایان جریان‌ها منتظر می‌مانند. صفحه را باز نگه دارید.'
                          : 'Prepare reserve ranges for long-running flows. New flows switch after path checks. Older nodes wait up to 60 seconds for active streams to finish. Keep this page open.'
                        : fa
                          ? 'روی همهٔ میزبان‌های بالا با SSH سرویس جدید نصب و فعال می‌شود. پورت ورودی روی همهٔ آدرس‌های IPv4 در دسترس خواهد بود. تا پایان تأیید، صفحه را باز نگه دارید.'
                          : 'SSH will install and enable a new service on all listed hosts. The entry port listens on all IPv4 interfaces. Keep this page open until verified.'}
                    </p>
                    <Button
                      disabled={deploy.isPending || plans.isFetching || !!data.pending}
                      onClick={() => {
                        deploy.mutate({
                          id: p.id,
                          revision: data.revision,
                          ...(installed ? { upgrade: true } : {}),
                        });
                      }}
                    >
                      {installed
                        ? fa
                          ? 'تأیید ارتقای گروه'
                          : 'Confirm group upgrade'
                        : fa
                          ? 'تأیید و نصب گروه'
                          : 'Confirm and install group'}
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
              {deploy.variables.upgrade
                ? fa
                  ? 'در حال ارتقای مرحله‌ای و بررسی اتصال هر سرور…'
                  : 'Upgrading one host at a time and checking connectivity…'
                : fa
                  ? 'در حال نصب و بررسی گزارش‌های زنده…'
                  : 'Installing and verifying live reports…'}
            </p>
          )}
          {result && (
            <div role={result.stage === 'ready' ? 'status' : 'alert'}>
              <bdi>{deploy.variables.id}</bdi> ·{' '}
              {result.stage !== 'ready' &&
                (deploy.variables.upgrade
                  ? fa
                    ? 'ارتقا تکمیل نشد · '
                    : 'Upgrade incomplete · '
                  : fa
                    ? 'نصب تکمیل نشد · '
                    : 'Installation incomplete · ')}
              {result.stage === 'ready' && deploy.variables.upgrade
                ? fa
                  ? 'ارتقا تأیید شد'
                  : 'Upgrade verified'
                : steps[result.stage][fa ? 0 : 1]}{' '}
              <bdi>{result.host}</bdi>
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
