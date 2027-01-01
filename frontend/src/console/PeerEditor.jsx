import { useDraft } from '@/shared/drafts';
import { useState } from 'react';
import {
  usePanel,
  B,
  Mirror,
  Modal,
  Field,
  ErrorBox,
  Tabs,
  Diff,
  useTask,
  get,
  command,
  esc,
  Disclosure,
} from './kit';
import { count } from './format';
import { PeerForm } from '@/features/peers/PeerForm';
import { PathsTable } from '@/features/peers/PathsTable';
import { peerBody } from './peerBody';

export function PeerEditor({ id }) {
  const guard = useDraft();
  const cancel = () => {
    if (!job.busy) guard.leave(close);
  };
  const [batch, report] = useState(null);
  const { t, fa, peers, close, done, refresh } = usePanel(),
    p = peers.find((r) => r.id === id),
    [mode, set] = useState(id ? 'manual' : 'token'),
    [raw, input] = useState(''),
    [review, show] = useState(null),
    job = useTask();
  const path = '/peers' + (id ? '/' + esc(id) : ''),
    method = id ? 'PUT' : 'POST',
    list = raw
      .split('\n')
      .map((s) => s.trim())
      .filter(Boolean)
      .map((joinToken) => ({ joinToken }));
  return (
    <Modal wide title={id || t('Add peer', 'افزودن همتا')} mark={guard.mark} close={cancel}>
      {!id && (
        <Tabs
          value={mode}
          on={(a) => {
            set(a);
            show(null);
          }}
          items={[
            ['token', t('Token / bulk', 'توکن / گروهی')],
            ['manual', t('Manual', 'دستی')],
          ]}
        />
      )}
      {mode === 'token' ? (
        <>
          <Field label={t('One signed peer token per line', 'هر توکن در یک خط')}>
            <textarea
              rows={5}
              dir="ltr"
              placeholder="mt1.…"
              value={raw}
              onChange={(e) => input(e.target.value)}
            />
          </Field>
          {batch && (
            <>
              <small className="green">
                {t('Succeeded', 'موفق')} · {batch.ok || '—'}
              </small>
              <small className="red">
                {t('Failed', 'ناموفق')} · {batch.failed || '—'}
              </small>
            </>
          )}
          <Mirror text={list.map((r) => command(path, 'POST', r)).join('\n') || command(path, 'POST')} />
          <div className="actions">
            <B onClick={cancel}>{t('Cancel', 'انصراف')}</B>
            <B
              kind="primary"
              disabled={job.busy || !list.length}
              onClick={() =>
                job.run(async () => {
                  const failed = [],
                    passed = [];
                  for (const [i, item] of list.entries()) {
                    try {
                      const r = await get(path, 'POST', item);
                      passed.push(r?.id || count(i + 1, fa));
                    } catch (e) {
                      failed.push({ item, index: i + 1, message: e.message });
                    }
                  }
                  input(failed.map((x) => x.item.joinToken).join('\n'));
                  void refresh();
                  report({
                    ok: passed.join(', '),
                    failed: failed.map((x) => count(x.index, fa) + ' · ' + x.message).join(', '),
                  });
                  if (!failed.length) {
                    guard.clear();
                    if (list.length === 1) done();
                  }
                })
              }
            >
              {t('Import peers', 'ورود همتاها')} ({count(list.length, fa)})
            </B>
          </div>
        </>
      ) : (
        <>
          {p && (
            <Disclosure summary={t('Live paths', 'مسیرهای زنده')}>
              <PathsTable peerId={id} />
            </Disclosure>
          )}
          <div hidden={!!review} className="legacy">
            <PeerForm
              initial={p}
              busy={job.busy}
              onCancel={cancel}
              mark={guard.mark}
              onSubmit={(v) => show(peerBody(v))}
            />
          </div>
          {review && <Diff before={peerBody(p || {})} after={review} />}
          <Mirror text={command(path, method, review || undefined)} />
          {review && (
            <div className="actions">
              <B onClick={() => show(null)}>{t('Back', 'بازگشت')}</B>
              <B
                kind="primary"
                disabled={job.busy}
                onClick={() =>
                  job.run(async () => {
                    await get(path, method, review);
                    guard.clear();
                    done();
                  })
                }
              >
                {t('Apply', 'اعمال')}
              </B>
            </div>
          )}
        </>
      )}
      <ErrorBox e={job.err} />
    </Modal>
  );
}
