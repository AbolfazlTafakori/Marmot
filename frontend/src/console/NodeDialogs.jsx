import { displayLabel } from '@/shared/i18n/display';
import { validId, idHint } from '@/shared/drafts';
import { useState, useEffect } from 'react';
import { Stethoscope } from 'lucide-react';
import {
  usePanel,
  B,
  Mirror,
  Dot,
  Modal,
  Field,
  ErrorBox,
  Load,
  Tabs,
  useGet,
  useTask,
  get,
  command,
  esc,
  quote,
  Disclosure,
} from './kit';
import { cities } from './Phoenix';
import { BootstrapPanel } from '@/features/tunnels/BootstrapPanel';
import { Doctor } from './Doctor';
import { Resources } from './Inventory';
import { Pair } from './PairDialogs';

export function NodeEditor({ id }) {
  const { nodes, peers, meta, setMeta, go, t, fa, close, open, write, owner } = usePanel(),
    r = nodes.find((x) => x.id === id) || { id },
    peer = peers.find((x) => x.id === id);
  const [a, set] = useState({
      region: r.region || '',
      role: r.role || 'exit',
      endpoint: r.endpoint || peer?.ipv4Pool?.[0] || '',
    }),
    f = (k) => ({ value: a[k], on: (v) => set({ ...a, [k]: v }) });
  return (
    <Modal title={id} close={close}>
      <Resources r={r} />
      <Mirror text={command(r.local ? '/node/status' : '/fleet')} />
      <p>
        {t(
          'Map labels are saved in this browser. Change the actual server role in its node configuration.',
          'برچسب نقشه در مرورگر ذخیره می‌شود. نقش واقعی را در پیکربندی سرور تغییر دهید.',
        )}
      </p>
      <div className="fields">
        <Field
          label={t('Map role', 'نقش روی نقشه')}
          opts={['entry', 'relay', 'exit', 'hybrid'].map((k) => [k, displayLabel(k, fa)])}
          {...f('role')}
        />
        <Field label={t('Region', 'ناحیه')} opts={['', ...Object.keys(cities)]} {...f('region')} />
        <Field label={t('Endpoint label', 'برچسب آدرس')} {...f('endpoint')} />
      </div>
      <div className="tools">
        {write && (
          <B icon={Stethoscope} onClick={() => go('doctor?peer=' + esc(id))}>
            {t('Doctor & speed test', 'عیب‌یابی و سرعت')}
          </B>
        )}
        {peer && write && <B onClick={() => open('peer', id)}>{t('Edit peer endpoint', 'ویرایش همتا')}</B>}
        {r.local && <B onClick={() => go('config')}>{t('Raw config', 'پیکربندی')}</B>}
        {owner && <B onClick={() => go('updates')}>{t('Update', 'به‌روزرسانی')}</B>}
      </div>
      <div className="actions">
        <B onClick={close}>{t('Cancel', 'انصراف')}</B>
        <B
          kind="primary"
          onClick={() => {
            setMeta({ ...meta, [id]: a });
            close();
          }}
        >
          {t('Save map labels', 'ذخیره برچسب‌ها')}
        </B>
      </div>
    </Modal>
  );
}
export function Enroll() {
  const { fa, t, open, close, go, refresh, fq, nodes } = usePanel(),
    [mode, set] = useState('ssh'),
    [id, s] = useState(''),
    [key, k] = useState(''),
    [result, r] = useState(null),
    job = useTask();
  const [url, installer] = useState('');
  const body = mode === 'identity' ? { id: id, publicKey: key.trim() } : { joinToken: key.trim() },
    path = mode === 'identity' ? '/fleet' : '/peers';
  const ready = nodes.some((n) => n.id === result && !n.off),
    info = useGet('/node/identity', mode === 'token', 'identity');
  const { refetch } = fq;
  useEffect(() => {
    if (!result || ready) return;
    const h = setInterval(() => refetch(), 3000);
    return () => clearInterval(h);
  }, [result, ready, refetch]);
  return (
    <Modal title={t('Add node', 'افزودن سرور')} close={close} wide>
      <Tabs
        value={mode}
        on={(m) => {
          set(m);
          k('');
          r(null);
          job.error(null);
        }}
        items={[
          ['ssh', t('SSH install', 'نصب SSH')],
          ['install', t('One-line install', 'نصب تک‌خطی')],
          ['link', t('Pair by link', 'لینک اتصال')],
          ['token', t('Node token', 'توکن سرور')],
          ['identity', t('Fleet identity', 'هویت سرور')],
        ]}
      />
      {mode === 'install' ? (
        <>
          <p>
            {t(
              'Run on each Linux host from a reviewed Marmot checkout. Alternatively, supply your own trusted HTTPS URL for the Bash installer.',
              'در هر سرور لینوکسی از کد بررسی‌شده مارموت استفاده کنید یا آدرس HTTPS نصاب مورد اعتماد خود را بدهید.',
            )}
          </p>
          <Field
            label={t('Trusted install.sh URL (optional)', 'نشانی نصاب مورد اعتماد (اختیاری)')}
            value={url}
            on={installer}
            placeholder="https://…/deploy/install.sh"
          />
          {!url ? (
            <Mirror text="sudo bash deploy/install.sh install" />
          ) : /^https:\/\/[^\s']+$/.test(url) ? (
            <Mirror text={'curl -fsSL ' + quote(url) + ' | sudo bash -s -- install'} />
          ) : (
            <p className="amber">HTTPS required</p>
          )}
          <p>
            {t(
              'If the installer requests setup, initialize the node before creating its owner.',
              'در صورت نیاز ابتدا سرور را راه‌اندازی کنید و سپس مالک بسازید.',
            )}
          </p>
          <Mirror text="sudo -u marmot marmot setup -config /etc/marmot/marmot.toml -key /etc/marmot/identity.key -data /var/lib/marmot -web /usr/share/marmot/web" />
          <Mirror text="sudo marmot admin create -config /etc/marmot/marmot.toml -username admin -role owner -must-change" />
          <Mirror text="sudo systemctl enable --now marmot" />
          <div className="actions">
            <B onClick={close}>{t('Cancel', 'انصراف')}</B>
            <B kind="primary" onClick={() => set('link')}>
              {t('Pair by link', 'لینک اتصال')}
            </B>
          </div>
        </>
      ) : mode === 'ssh' ? (
        <>
          <p>
            {t(
              'Deploy entry and exit hosts from an HTTPS controller. SSH credentials stay on the controller. Only a verified ready result confirms installation.',
              'نصب ورودی و خروجی از کنترل‌کنندهٔ HTTPS انجام می‌شود. اطلاعات SSH روی کنترل‌کننده می‌ماند.',
            )}
          </p>
          <Mirror text={command('/fleet/bootstrap')} />
          <div className="legacy">
            <BootstrapPanel fa={fa} initiallyOpen />
          </div>
        </>
      ) : mode === 'link' ? (
        <>
          <p>
            {t(
              'Create a signed link here, then apply it on the other server. Import its reply to finish pairing.',
              'لینک امضاشده را اینجا بسازید، در سرور دیگر وارد کنید و پاسخ را برگردانید.',
            )}
          </p>
          <Mirror text="marmot link create" />
          <div className="actions">
            <B onClick={close}>{t('Cancel', 'انصراف')}</B>
            <B onClick={() => open('pair')}>{t('Paste signed link', 'ورود لینک')}</B>
            <B kind="primary" onClick={() => open('wizard', null, { pair: true })}>
              {t('Generate link', 'ساخت لینک')}
            </B>
          </div>
        </>
      ) : (
        <>
          {mode === 'token' ? (
            <>
              <p>
                {t(
                  'An mt1 token adds a peer. Exchange tokens on both nodes. Reporting identities are enrolled separately.',
                  'توکن mt1 همتا را اضافه می‌کند. توکن‌ها را در هر دو سمت وارد کنید.',
                )}
              </p>
              <Disclosure summary={t('This node’s token', 'توکن این سرور')}>
                <Load q={info}>{(v) => <Mirror text={v.joinToken} />}</Load>
              </Disclosure>
            </>
          ) : (
            <>
              <p>
                {t(
                  'Use the remote reporting ID and public key. The remote agent requests the challenge and signs its own report.',
                  'شناسه و کلید عمومی سرور را وارد کنید. عامل سرور گزارش را امضا می‌کند.',
                )}
              </p>
              <Field label={t('Remote ID', 'شناسه سرور')} value={id} on={s} />
              {id && !validId(id) && (
                <small role="alert" className="red">
                  {idHint(fa)}
                </small>
              )}
            </>
          )}
          <Field label={mode === 'token' ? 'mt1…' : t('Public key', 'کلید عمومی')} value={key} on={k} />
          <Mirror text={command(path, 'POST', body)} />
          <ErrorBox e={job.err} />
          {result ? (
            <>
              <div className="line">
                <Dot>{t('Enrolled', 'ثبت شد')}</Dot>
                <Dot tone={ready ? 'green' : 'amber'}>{t('Challenge & verification', 'چالش و تأیید')}</Dot>
                <Dot tone={ready ? 'green' : 'muted'}>
                  {ready ? t('Online', 'آنلاین') : t('Waiting for signed report', 'انتظار گزارش امضاشده')}
                </Dot>
              </div>
              <div className="actions">
                <B onClick={close}>{t('Close', 'بستن')}</B>
                <B kind="primary" onClick={() => open('node', result)}>
                  {t('Set map role and region', 'تعیین نقش و ناحیه')}
                </B>
              </div>
            </>
          ) : (
            <div className="actions">
              <B onClick={close}>{t('Cancel', 'انصراف')}</B>
              <B
                kind="primary"
                disabled={job.busy || !key.trim() || (mode === 'identity' && !validId(id))}
                onClick={() =>
                  job.run(async () => {
                    await get(path, 'POST', body);
                    await refresh();
                    if (mode === 'identity') r(id);
                    else go('peers');
                  })
                }
              >
                {t('Enroll', 'ثبت')}
              </B>
            </div>
          )}
        </>
      )}
    </Modal>
  );
}
