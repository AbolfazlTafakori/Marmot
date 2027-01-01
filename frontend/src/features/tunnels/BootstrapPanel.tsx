import { Mirror, command } from '@/console/kit';
import { HostSummary } from './FleetHostPaths';
import { extraServices } from './fleetRoutes';
import { DeploymentEditor } from './DeploymentEditor';
import { useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { api, call } from '@/shared/api/client';
import { Button, ErrorMessage, Loading } from '@/shared/ui';
import { fleetText } from '@/shared/i18n/text/fleet';

export function BootstrapPanel({ fa, initiallyOpen = false }: { fa: boolean; initiallyOpen?: boolean }) {
  const text = fleetText(fa);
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
        {text.title}
      </button>
      {open && (
        <div className="mt-3 space-y-3">
          <ErrorMessage error={plans.error ?? deploy.error} />
          {plans.isLoading && <Loading />}
          {data?.pending && <p role="status">{text.pending}</p>}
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
          {data?.revision === '' && <p>{text.configure}</p>}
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
                  {text.entries} ·{' '}
                  {p.entries.map((h) => (
                    <bdi key={h.id}>
                      <HostSummary host={h} fa={fa} />{' '}
                    </bdi>
                  ))}
                </p>
                <p>
                  {text.exits} ·{' '}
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
                  · {p.routing ?? 'standby'} · {p.lanes?.active ?? 2} {text.activeLanes} +{' '}
                  {p.lanes?.warm ?? 0} {text.warm} · {text.minimumHealthy} {p.lanes?.ready ?? 1}{' '}
                  {p.lanes?.adaptive && text.adaptiveSuffix} · {p.listenPort} → {p.targetPort}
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
                  {text.reserveRanges}
                  {capacity < 2 && <strong>{text.noCapacity}</strong>}
                  {ranges.map(({ slot, conflict, label }) => (
                    <span key={slot}>
                      {' · '}
                      {conflict ? <strong>{text.rangeUnavailable(slot + 1)}</strong> : <bdi>{label}</bdi>}
                    </span>
                  ))}
                  {capacity > 6 && (
                    <small>{text.furtherRanges(width, p.transportPort + capacity * width - 1)}</small>
                  )}
                </p>
                {[p.mode ?? 'tcp+udp', ...(p.extraModes ?? [])].some((m) => data.devices?.includes(m)) && (
                  <p>{text.networkAdmin}</p>
                )}
                {installed && (
                  <p dir="ltr" className="break-all text-xs">
                    SHA256 {installed}
                    {!current && <> → {data.candidate}</>}
                  </p>
                )}
                {current ? (
                  <p>{text.approved}</p>
                ) : !selected ? (
                  <Button
                    disabled={deploy.isPending || !!data.pending}
                    onClick={() => {
                      deploy.reset();
                      setReview({ id: p.id, revision: data.revision });
                    }}
                  >
                    {installed ? text.reviewUpgrade : text.reviewInstall}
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
                    <p>{installed ? text.upgradeNote : text.installNote}</p>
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
                      {installed ? text.confirmUpgrade : text.confirmInstall}
                    </Button>
                    <button
                      type="button"
                      disabled={deploy.isPending}
                      className="mx-3"
                      onClick={() => {
                        setReview(null);
                      }}
                    >
                      {text.cancel}
                    </button>
                  </div>
                )}
              </div>
            );
          })}
          {deploy.isPending && (
            <p role="status">{deploy.variables.upgrade ? text.upgrading : text.installing}</p>
          )}
          {result && (
            <div role={result.stage === 'ready' ? 'status' : 'alert'}>
              <bdi>{deploy.variables.id}</bdi> ·{' '}
              {result.stage !== 'ready' &&
                (deploy.variables.upgrade ? text.upgradeIncomplete : text.installIncomplete)}
              {result.stage === 'ready' && deploy.variables.upgrade
                ? text.upgradeVerified
                : text.steps[result.stage]}{' '}
              <bdi>{result.host}</bdi>
              {!!result.unconfirmed?.length && (
                <p>
                  {text.rollbackUnconfirmed} · {result.unconfirmed.join(', ')}
                </p>
              )}
            </div>
          )}
        </div>
      )}
    </div>
  );
}
