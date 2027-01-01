import { accessURL, movePanel } from './Security';
import { useDraft } from '@/shared/drafts';
import { useState } from 'react';
import { Download, History } from 'lucide-react';
import {
  usePanel,
  Box,
  B,
  Mirror,
  Dot,
  ErrorBox,
  Empty,
  Load,
  Tabs,
  Diff,
  useTask,
  useGet,
  get,
  command,
  bytes,
  save,
  csv,
  When,
} from './kit';

export function Config() {
  const { t, write: canWrite, confirm, done } = usePanel(),
    q = useGet('/config', true, 'config'),
    history = useGet('/config/history'),
    [draft, D] = useState(null),
    job = useTask(),
    [result, V] = useState(null),
    [review, R] = useState(false),
    [tab, T] = useState('toml');
  const guard = useDraft(!!draft && draft.toml !== q.data?.toml);
  const write = canWrite && !q.data?.redacted;
  const doc = draft || q.data,
    change = (toml) => {
      D({ ...doc, toml });
      V(null);
      R(false);
    };
  const validate = async () => {
    const v = await get('/config/validate', 'POST', { toml: doc.toml, version: doc.version });
    V(v);
  };
  return (
    <div className="stack">
      <Box
        title="marmot.toml"
        tools={
          <Tabs
            items={[
              ['toml', t('Editor', 'ویرایشگر')],
              ['history', t('History', 'تاریخچه')],
            ]}
            value={tab}
            on={T}
          />
        }
      >
        {tab === 'history' ? (
          <div className="pad stack">
            <Mirror text={command('/config/history')} />
            <ErrorBox e={job.err} />
            <Load q={history}>
              {(rows) =>
                (rows || []).length ? (
                  <>
                    {rows.map((r) => (
                      <div className="line wrap" key={r.version}>
                        <strong>
                          <When at={r.at} />
                        </strong>
                        <code>{r.version.slice(0, 12)}</code>
                        <small>{bytes(r.size)}</small>
                        {r.active ? (
                          <Dot>{t('Active', 'فعال')}</Dot>
                        ) : (
                          <B
                            disabled={!write || !!draft}
                            icon={History}
                            onClick={() =>
                              job.run(async () => {
                                const rev = q.data?.version;
                                const preview = await get(
                                  '/config/rollback?preview=true',
                                  'POST',
                                  { version: r.version },
                                  rev,
                                );
                                confirm(
                                  t('Restore revision', 'بازگردانی نسخه') + ' ' + r.version.slice(0, 10),
                                  command('/config/rollback', 'POST', { version: r.version }, rev) +
                                    (preview.accessPath
                                      ? '\n' + accessURL(preview.accessPath) + ' · 60s'
                                      : ''),
                                  async () => {
                                    movePanel(
                                      await get('/config/rollback', 'POST', { version: r.version }, rev),
                                    );
                                    V(null);
                                    R(false);
                                    T('toml');
                                  },
                                );
                              })
                            }
                          >
                            {t('Rollback', 'بازگردانی')}
                          </B>
                        )}
                      </div>
                    ))}
                    <B onClick={() => csv(rows, 'versions')}>CSV</B>
                  </>
                ) : (
                  <Empty
                    title={t('No earlier revisions', 'نسخهٔ قبلی وجود ندارد')}
                    hint={t(
                      'Every saved change is kept here and can be restored.',
                      'هر تغییر ذخیره‌شده اینجا می‌ماند و می‌توان آن را بازگرداند.',
                    )}
                  />
                )
              }
            </Load>
          </div>
        ) : (
          <Load q={q}>
            {(data) => (
              <div className="pad stack">
                <div className="formactions">
                  {doc.redacted ? (
                    <small className="amber">
                      {t('Read-only · secrets hidden', 'فقط خواندنی · اطلاعات حساس پوشیده است')}
                    </small>
                  ) : (
                    <B icon={Download} onClick={() => save(doc.toml, 'marmot.toml')}>
                      {t('Download TOML', 'دانلود TOML')}
                    </B>
                  )}
                  {write && (
                    <label className="btn">
                      {t('Import', 'ورود فایل')}
                      <input
                        hidden
                        type="file"
                        accept=".toml"
                        onChange={async (e) => {
                          const file = e.target.files?.[0];
                          if (file) change(await file.text());
                        }}
                      />
                    </label>
                  )}
                  <B
                    kind="danger"
                    disabled={!draft}
                    onClick={() =>
                      guard.leave(() => {
                        D(null);
                        R(false);
                        V(null);
                      })
                    }
                  >
                    {t('Discard edits', 'حذف تغییرات')}
                  </B>
                </div>
                {draft && draft.version !== data.version && (
                  <p className="warn amber">
                    {t(
                      'The server revision changed. Download your draft before reloading.',
                      'نسخهٔ سرور تغییر کرده است. پیش‌نویس خود را دانلود کنید.',
                    )}
                  </p>
                )}
                {review ? (
                  <Diff before={data.toml} after={doc.toml} />
                ) : (
                  <textarea
                    spellCheck={false}
                    aria-label="marmot.toml"
                    className="editor"
                    dir="ltr"
                    readOnly={!write}
                    rows={18}
                    value={doc.toml}
                    onChange={(e) => change(e.target.value)}
                  />
                )}
                <Mirror
                  text={command(
                    review ? '/config' : '/config/validate',
                    review ? 'PUT' : 'POST',
                    {
                      version: doc.version,
                      toml: doc.toml,
                    },
                    doc.version,
                  )}
                />
                <ErrorBox e={job.err} />
                {result?.accessPath && (
                  <div className="warn amber">
                    {t('Confirm access within 60 seconds', 'دسترسی را در ۶۰ ثانیه تأیید کنید')}{' '}
                    <bdi>{accessURL(result.accessPath)}</bdi>
                  </div>
                )}
                {result?.valid && <Dot>{t('Valid configuration', 'پیکربندی معتبر')}</Dot>}
                {result?.issues?.map((e, i) => (
                  <small key={i} className="amber">
                    {e.path} {e.message}
                  </small>
                ))}
                <div className="formactions">
                  {write && (
                    <B
                      disabled={!draft || job.busy || !result?.valid || draft.version !== data.version}
                      kind="primary"
                      onClick={() =>
                        review
                          ? job.run(async () => {
                              const res = await get(
                                '/config',
                                'PUT',
                                {
                                  version: doc.version,
                                  toml: doc.toml,
                                },
                                doc.version,
                              );
                              guard.clear();
                              movePanel(res);
                              D(null);
                              V(null);
                              R(false);
                              done(res.warnings?.join(' · ') || t('Applied', 'انجام شد'));
                            })
                          : R(true)
                      }
                    >
                      {review ? t('Apply & reload', 'اعمال و بازخوانی') : t('Review diff', 'مقایسه تغییرات')}
                    </B>
                  )}
                  <B disabled={job.busy} onClick={() => job.run(validate)}>
                    {t('Validate', 'اعتبارسنجی')}
                  </B>
                  {review && <B onClick={() => R(false)}>{t('Edit', 'ویرایش')}</B>}
                </div>
              </div>
            )}
          </Load>
        )}
      </Box>
    </div>
  );
}
