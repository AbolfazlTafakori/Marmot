import { useMutation } from '@tanstack/react-query';
import { useState, type FormEvent } from 'react';
import { api, call } from '@/shared/api/client';
import { usePanelText } from '@/shared/i18n/panelText';
import { useI18n } from '@/shared/i18n/useI18n';
import { Button, Card, ErrorMessage, Field, Input, Select } from '@/shared/ui';
import { LtrMetric } from '@/shared/ui/Sparkline';

/** Measures the link to one peer through the tunnel itself. */
export function SpeedTest({ peers }: { peers: string[] }) {
  const { locale, f } = useI18n();
  const t = usePanelText(locale).speed;
  const [chosen, setChosen] = useState('');
  const [seconds, setSeconds] = useState('5');
  const [streams, setStreams] = useState('4');
  const peer = chosen || (peers[0] ?? '');

  const test = useMutation({
    mutationFn: () =>
      call(
        api.POST('/node/speedtest', {
          body: { peer, seconds: Number(seconds), streams: Number(streams) },
        }),
      ),
  });
  const r = test.data;

  return (
    <Card title={t.title}>
      <form
        onSubmit={(e: FormEvent) => {
          e.preventDefault();
          test.mutate();
        }}
        className="space-y-4"
      >
        <p className="text-xs text-zinc-500 dark:text-zinc-400">{t.note}</p>
        <div className="grid items-end gap-3 sm:grid-cols-4">
          <Field label={t.peer}>
            <Select
              value={peer}
              onChange={(e) => {
                setChosen(e.target.value);
              }}
            >
              {peers.map((id) => (
                <option key={id} value={id}>
                  {id}
                </option>
              ))}
            </Select>
          </Field>
          <Field label={t.seconds}>
            <Input
              ltr
              type="number"
              min={1}
              max={15}
              required
              value={seconds}
              onChange={(e) => {
                setSeconds(e.target.value);
              }}
            />
          </Field>
          <Field label={t.streams}>
            <Input
              ltr
              type="number"
              min={1}
              max={16}
              required
              value={streams}
              onChange={(e) => {
                setStreams(e.target.value);
              }}
            />
          </Field>
          <Button type="submit" busy={test.isPending} disabled={!peer}>
            {test.isPending ? t.running : t.run}
          </Button>
        </div>
        <ErrorMessage error={test.error} />
        {r && (
          <dl className="grid gap-3 text-sm sm:grid-cols-4" aria-live="polite">
            {(
              [
                [t.down, f.bits(r.downBps)],
                [t.up, f.bits(r.upBps)],
                [t.idlePing, f.ms(r.idlePingMs)],
                [t.loadPing, f.ms(r.loadPingMs)],
              ] as const
            ).map(([label, value]) => (
              <div key={label}>
                <dt className="text-xs text-zinc-500 dark:text-zinc-400">{label}</dt>
                <dd className="mt-1 font-semibold">
                  <LtrMetric>{value}</LtrMetric>
                </dd>
              </div>
            ))}
          </dl>
        )}
      </form>
    </Card>
  );
}
