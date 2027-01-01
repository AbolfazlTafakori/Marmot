import { Updates } from './Updates';
import { useRef, useState } from 'react';
import { Download, Lock } from 'lucide-react';
import { usePanel, Box, B, Mirror, Field, ErrorBox, Diff, useTask, get, command, quote, save } from './kit';

export function AdminTools() {
  const { page, t, confirm, write } = usePanel(),
    [file, F] = useState('/var/backups/marmot.backup'),
    [when, W] = useState('02:00');
  const password = useRef(null),
    job = useTask(),
    [restore, D] = useState(null);
  async function crypt(encrypt, data) {
    const pw = password.current.value;
    if (pw.length < 12) throw Error(t('Use at least 12 characters', 'حداقل ۱۲ نویسه وارد کنید'));
    const enc = new TextEncoder(),
      salt = encrypt ? crypto.getRandomValues(new Uint8Array(16)) : data.slice(4, 20),
      iv = encrypt ? crypto.getRandomValues(new Uint8Array(12)) : data.slice(20, 32);
    const material = await crypto.subtle.importKey('raw', enc.encode(pw), 'PBKDF2', false, ['deriveKey']);
    const key = await crypto.subtle.deriveKey(
      { name: 'PBKDF2', hash: 'SHA-256', salt, iterations: 600000 },
      material,
      { name: 'AES-GCM', length: 256 },
      false,
      [encrypt ? 'encrypt' : 'decrypt'],
    );
    if (encrypt) {
      const out = await crypto.subtle.encrypt({ name: 'AES-GCM', iv }, key, enc.encode(data));
      save(new Blob(['MMT1', salt, iv, out]), 'marmot-config.mmt', 'application/octet-stream');
    } else {
      if (new TextDecoder().decode(data.slice(0, 4)) !== 'MMT1') throw Error('Expected .mmt');
      return new TextDecoder().decode(
        await crypto.subtle.decrypt({ name: 'AES-GCM', iv }, key, data.slice(32)),
      );
    }
  }
  if (page === 'updates') return <Updates />;
  const [hour, min] = when.split(':');
  return (
    <div className="stack">
      <Box title={t('Encrypted config snapshot', 'پشتیبان رمزگذاری‌شدهٔ تنظیمات')} icon={Lock}>
        <div className="pad stack">
          <p>
            {t(
              'Only the TOML document is included. This browser format is separate from full CLI archives. Keep the password safe.',
              'فقط فایل TOML در قالب مرورگر ذخیره می‌شود. گذرواژه را نگه دارید.',
            )}
          </p>
          <Field label={t('Password (12+ characters)', 'گذرواژه (۱۲ نویسه یا بیشتر)')}>
            <input ref={password} type="password" autoComplete="new-password" />
          </Field>
          <div className="formactions">
            <B
              kind="primary"
              disabled={!write || job.busy}
              icon={Download}
              onClick={() =>
                job.run(async () => {
                  const doc = await get('/config');
                  if (doc.redacted) throw Error(t('Read-only', 'فقط خواندنی'));
                  await crypt(true, doc.toml);
                })
              }
            >
              {t('Encrypt & download', 'رمزگذاری و دانلود')}
            </B>
            <label className="btn">
              {t('Restore .mmt', 'بازیابی .mmt')}
              <input
                type="file"
                accept=".mmt"
                hidden
                onChange={(e) => {
                  const f = e.target.files?.[0];
                  e.target.value = '';
                  if (f)
                    job.run(async () => {
                      D(null);
                      const toml = await crypt(false, new Uint8Array(await f.arrayBuffer())),
                        old = await get('/config'),
                        body = { version: old.version, toml },
                        r = await get('/config/validate', 'POST', body);
                      if (!r.valid) throw Error('Invalid config');
                      D({ old, body });
                    });
                }}
              />
            </label>
          </div>
          <ErrorBox e={job.err} />
          {restore && (
            <>
              <Diff before={restore.old.toml} after={restore.body.toml} />
              <B
                onClick={() =>
                  confirm(
                    t('Restore config', 'بازیابی تنظیمات'),
                    command('/config', 'PUT', restore.body),
                    async () => {
                      await get('/config', 'PUT', restore.body);
                      D(null);
                    },
                  )
                }
              >
                {t('Review restore', 'بررسی بازیابی')}
              </B>
            </>
          )}
        </div>
      </Box>
      <Box title={t('Full server archive', 'نسخهٔ کامل سرور')}>
        <div className="pad stack">
          <p>
            {t(
              'Run on the server. For unattended backups provide MARMOT_BACKUP_PASSWORD in a protected job environment. The schedule below is a crontab entry to install on that host.',
              'روی سرور اجرا کنید. رمز MARMOT_BACKUP_PASSWORD باید در محیط محافظت‌شدهٔ کار زمان‌بندی‌شده موجود باشد. خط زمان‌بندی را در crontab سرور قرار دهید.',
            )}
          </p>
          <div className="fields">
            <Field label={t('Archive', 'آرشیو')} value={file} on={F} />
            <Field type="time" label={t('Daily at', 'هر روز در')} value={when} on={W} />
          </div>
          <Mirror text={'marmot backup -out ' + quote(file)} />
          <Mirror text={'marmot restore -list -in ' + quote(file)} />
          <Mirror text={'marmot restore -in ' + quote(file)} />
          {when && (
            <Mirror
              text={
                min +
                ' ' +
                hour +
                ' * * * umask 077 && marmot backup -out ' +
                quote(file.replaceAll('%', '\\%') + '-') +
                '$(date +\\%F)'
              }
            />
          )}
        </div>
      </Box>
    </div>
  );
}
