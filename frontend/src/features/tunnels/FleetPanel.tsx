import { panelDate } from '@/shared/i18n/display';
import { BootstrapPanel } from './BootstrapPanel';
import { fleetAlert } from './fleetAlert';
import { useState } from 'react';
import { useQuery, useMutation, useQueryClient } from '@tanstack/react-query';
import { api, call, type Schemas } from '@/shared/api/client';
import { Button, ErrorMessage, Input, Loading } from '@/shared/ui';

type Identity = Schemas['FleetIdentity'];
export function FleetPanel({ fa, owner }: { fa: boolean; owner: boolean }) {
  const [onlyAlerts, setOnlyAlerts] = useState(false);
  const [onDemand, setOnDemand] = useState<string[]>([]);
  const [open, setOpen] = useState(false);
  const [id, setId] = useState('');
  const [publicKey, setKey] = useState('');
  const [pending, setPending] = useState<Identity | null>(null);
  const qc = useQueryClient();
  const fleet = useQuery({
    queryKey: ['fleet'],
    enabled: open,
    refetchInterval: open ? 15000 : false,
    queryFn: () => call(api.GET('/fleet')),
  });
  const save = useMutation({
    mutationFn: async (change: { kind: 'remove' | 'add'; node: Identity }) => {
      if (change.kind === 'add') await call(api.POST('/fleet', { body: change.node }));
      else
        await call(
          api.DELETE('/fleet/{nodeId}', {
            params: { path: { nodeId: change.node.id }, header: { 'If-Match': change.node.publicKey } },
          }),
        );
    },
    onSuccess: (_, change) => {
      if (change.kind === 'add') {
        setId('');
        setKey('');
      }
      setPending(null);
      void qc.invalidateQueries({ queryKey: ['fleet'] });
    },
    onError: () => {
      setPending(null);
      void qc.invalidateQueries({ queryKey: ['fleet'] });
    },
  });
  const data = fleet.data;
  const recent = data?.nodes.filter((n) => n.state === 'fresh' && n.report) ?? [];
  const alerts = (data?.nodes ?? []).filter((n) => fleetAlert(n, onDemand.includes(n.publicKey)));
  const date = (seconds: number) => panelDate(seconds * 1000, fa);
  return (
    <section className="rounded-xl border border-zinc-300 p-4 text-sm dark:border-zinc-700">
      <button
        type="button"
        className="w-full cursor-pointer text-start font-semibold"
        aria-expanded={open}
        onClick={() => {
          setOpen(!open);
          setPending(null);
        }}
      >
        {open ? '− ' : '+ '}
        {fa ? 'پایش سرورهای راه دور' : 'Remote server monitoring'}
      </button>
      {open &&
        (fleet.isError ? (
          <ErrorMessage error={fleet.error} />
        ) : !data ? (
          <Loading />
        ) : (
          <div className="mt-4 space-y-3">
            <p>
              {fa ? 'هویت این گره' : 'Local identity'} · <bdi>{data.local.id}</bdi>
            </p>
            <code className="block select-all break-all text-xs" dir="ltr">
              {data.local.publicKey}
            </code>
            <p>
              {data.reporting
                ? data.lastSent
                  ? (fa ? 'آخرین ارسال موفق ' : 'Last successful report ') + date(data.lastSent)
                  : fa
                    ? 'هنوز ارسال موفقی ثبت نشده'
                    : 'No successful delivery yet'
                : fa
                  ? 'ارسال گزارش از این گره خاموش است.'
                  : 'Reporting from this node is off.'}
            </p>
            {owner && <BootstrapPanel fa={fa} />}
            {owner && (
              <details>
                <summary className="cursor-pointer">
                  {fa ? 'ثبت سرور برای پایش' : 'Enroll reporting server'}
                </summary>
                <p className="my-2">
                  {fa
                    ? 'شناسه و کلید عمومی را از پنل سرور دیگر بگیرید. روی همان سرور، MARMOT_FLEET_URL را به نشانی HTTPS این پنل تنظیم و سرویس را راه‌اندازی مجدد کنید.'
                    : 'Use the identity from the remote panel. Set MARMOT_FLEET_URL on that server to this panel’s HTTPS base URL and restart the remote service.'}
                </p>
                <form
                  className="grid gap-2 sm:grid-cols-[1fr_2fr_auto]"
                  onSubmit={(e) => {
                    e.preventDefault();
                    save.mutate({ kind: 'add', node: { id: id.trim(), publicKey: publicKey.trim() } });
                  }}
                >
                  <Input
                    required
                    ltr
                    aria-label={fa ? 'شناسه سرور' : 'Node ID'}
                    placeholder="node-id"
                    maxLength={63}
                    value={id}
                    onChange={(e) => {
                      setId(e.target.value);
                    }}
                  />
                  <Input
                    required
                    ltr
                    aria-label={fa ? 'کلید عمومی' : 'Public key'}
                    placeholder="ed25519:…"
                    value={publicKey}
                    onChange={(e) => {
                      setKey(e.target.value);
                    }}
                  />
                  <Button type="submit" disabled={save.isPending}>
                    {fa ? 'ثبت' : 'Enroll'}
                  </Button>
                </form>
              </details>
            )}
            {save.isError && <ErrorMessage error={save.error} />}
            {data.nodes.length === 0 && (
              <p>{fa ? 'هیچ سروری برای پایش ثبت نشده.' : 'No enrolled servers.'}</p>
            )}
            {data.nodes.length > 0 && (
              <div className="space-y-2 border-t pt-3">
                <p>
                  {fa ? 'گزارش تازه' : 'Fresh reports'}{' '}
                  <bdi>
                    {recent.length}/{data.nodes.length}
                  </bdi>{' '}
                  · {recent.reduce((s, n) => s + (n.report?.sessions ?? 0), 0)}{' '}
                  {fa ? 'نشست گزارش‌شده' : 'reported sessions'} ·{' '}
                  {recent.reduce((s, n) => s + (n.report?.streams ?? 0), 0)}{' '}
                  {fa ? 'جریان گزارش‌شده' : 'reported streams'}
                </p>
                <label>
                  <input
                    type="checkbox"
                    checked={onlyAlerts}
                    onChange={(e) => {
                      setOnlyAlerts(e.target.checked);
                    }}
                  />{' '}
                  {fa ? 'فقط هشدارها' : 'Alerts only'} ({alerts.length})
                </label>
                <p className="text-xs">
                  {fa
                    ? 'حالت اتصال موردی فقط هشدار نبود نشست را تا خروج از این صفحه پنهان می‌کند.'
                    : 'On-demand mode hides only the no-session warning until you leave this page.'}
                </p>
              </div>
            )}
            {(onlyAlerts ? alerts : data.nodes).map((n) => (
              <article key={n.id} className="space-y-2 border-t border-zinc-200 pt-3 dark:border-zinc-700">
                <FleetStatus node={n} fa={fa} />
                <FleetWarning node={n} fa={fa} intermittent={onDemand.includes(n.publicKey)} />
                <label className="block">
                  <input
                    type="checkbox"
                    checked={onDemand.includes(n.publicKey)}
                    onChange={(e) => {
                      setOnDemand(
                        e.target.checked
                          ? [...onDemand, n.publicKey]
                          : onDemand.filter((key) => key !== n.publicKey),
                      );
                    }}
                  />{' '}
                  {fa ? 'اتصال موردی' : 'On demand'} · {n.id}
                </label>
                {n.lastSeen && (
                  <p>
                    {fa ? 'زمان دریافت' : 'Received'} · {date(n.lastSeen)}
                  </p>
                )}
                {owner &&
                  (pending?.id === n.id && pending.publicKey === n.publicKey ? (
                    <div>
                      <p>
                        {fa
                          ? 'پایش این سرور متوقف شود؟ تانل‌ها تغییری نمی‌کنند.'
                          : 'Stop monitoring this server? Tunnels remain unchanged.'}
                      </p>
                      <Button
                        disabled={save.isPending}
                        onClick={() => {
                          save.mutate({ kind: 'remove', node: pending });
                        }}
                      >
                        {fa ? 'تأیید حذف' : 'Confirm removal'}
                      </Button>
                      <Button
                        variant="ghost"
                        onClick={() => {
                          setPending(null);
                        }}
                      >
                        {fa ? 'انصراف' : 'Cancel'}
                      </Button>
                    </div>
                  ) : (
                    <Button
                      variant="ghost"
                      disabled={save.isPending}
                      onClick={() => {
                        setPending(n);
                      }}
                    >
                      {fa ? 'حذف از پایش' : 'Remove from monitoring'}
                    </Button>
                  ))}
              </article>
            ))}
          </div>
        ))}
    </section>
  );
}

export function FleetStatus({ node, fa }: { node: Schemas['FleetNode']; fa: boolean }) {
  const r = node.report;
  const states = fa
    ? { pending: 'در انتظار اولین گزارش', fresh: 'گزارش تازه', stale: 'گزارش قدیمی' }
    : { pending: 'Awaiting first report', fresh: 'Fresh report', stale: 'Stale report' };
  return (
    <>
      <strong>
        <bdi>{node.id}</bdi>
      </strong>{' '}
      · <span className={node.state === 'stale' ? 'text-amber-600' : ''}>{states[node.state]}</span>
      {r && (
        <p>
          {fa ? 'آخرین وضعیت گزارش‌شده' : 'Last reported state'} ·{' '}
          {r.running ? (fa ? 'فعال' : 'Running') : fa ? 'متوقف' : 'Stopped'} · <bdi>{r.version}</bdi> ·{' '}
          {fa ? 'تانل آماده' : 'Ready tunnels'}{' '}
          <bdi>
            {r.ready}/{r.tunnels}
          </bdi>{' '}
          · {r.sessions} {fa ? 'نشست' : 'sessions'} · {r.streams} {fa ? 'جریان' : 'streams'}
        </p>
      )}
    </>
  );
}

function FleetWarning({
  node,
  fa,
  intermittent,
}: {
  node: Schemas['FleetNode'];
  fa: boolean;
  intermittent: boolean;
}) {
  const alert = fleetAlert(node, intermittent);
  if (!alert) return null;
  const messages = fa
    ? {
        stale: 'بیش از ۹۰ ثانیه از گزارش گذشته است.',
        stopped: 'توقف هسته گزارش شده است.',
        idle: 'این سرور تانل دارد ولی نشست فعالی گزارش نکرده است.',
      }
    : {
        stale: 'No report for 90 seconds.',
        stopped: 'Core reported stopped.',
        idle: 'Tunnels configured but no session reported.',
      };
  return (
    <p role="status" className="text-amber-600">
      {messages[alert]}
    </p>
  );
}
