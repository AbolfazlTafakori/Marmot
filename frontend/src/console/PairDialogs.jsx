import { useState, useEffect } from 'react';
import { Server } from 'lucide-react';
import QRCode from 'qrcode';
import {
  usePanel,
  B,
  Mirror,
  Modal,
  Field,
  ErrorBox,
  Load,
  useGet,
  useTask,
  get,
  command,
  esc,
  quote,
} from './kit';

export function QR({ value }) {
  const [url, set] = useState('');
  useEffect(() => {
    let on = true;
    QRCode.toDataURL(value, { width: 224, margin: 4, errorCorrectionLevel: 'M' })
      .then((v) => on && set(v))
      .catch(() => on && set('error'));
    return () => {
      on = false;
    };
  }, [value]);
  return url === 'error' ? (
    <small>Payload too large for QR</small>
  ) : url ? (
    <a download="marmot-qr.png" href={url}>
      <img className="qr" src={url} alt="QR code" />
    </a>
  ) : null;
}
export function Pair({ id, result }) {
  const { close, t, refresh, go, write } = usePanel(),
    [value, set] = useState(''),
    [out, show] = useState(result),
    q = useGet('/tunnels/' + esc(id) + '/link', !!id && !result),
    job = useTask(),
    link = out || q.data;
  return (
    <Modal title={t('Pair nodes', 'اتصال سرورها')} close={close}>
      <ErrorBox e={q.error || job.err} />
      {link && (
        <>
          <p>
            {t(
              'Apply this signed link on the other node. Keep the link private.',
              'این لینک خصوصی را در سرور دیگر وارد کنید.',
            )}
          </p>
          <QR value={link.uri} />
          <Mirror text={link.command || 'marmot link apply ' + quote(link.uri)} />
          <Mirror text={link.uri} />
          {link.warnings?.map((w) => (
            <p className="amber" key={w}>
              {w}
            </p>
          ))}
        </>
      )}
      {write && (
        <>
          <Field label={t('Remote link or reply', 'لینک یا پاسخ سرور')}>
            <textarea
              dir="ltr"
              value={value}
              onChange={(e) => set(e.target.value)}
              placeholder="marmot://…"
            />
          </Field>
          <Mirror text={command('/tunnels/join', 'POST', { uri: value })} />
          <div className="actions">
            <B onClick={close}>{t('Cancel', 'انصراف')}</B>
            <B onClick={() => go('peers')}>{t('Check peers', 'بررسی همتاها')}</B>
            <B
              kind="primary"
              disabled={!value.trim().startsWith('marmot://') || job.busy}
              onClick={() =>
                job.run(async () => {
                  show(await get('/tunnels/join', 'POST', { uri: value.trim() }));
                  set('');
                  refresh();
                })
              }
            >
              {t('Apply link', 'اعمال لینک')}
            </B>
          </div>
        </>
      )}
    </Modal>
  );
}
export function Access({ ids = [] }) {
  const { t, close } = usePanel();
  return (
    <Modal wide title={t('Server pairing link', 'لینک اتصال سرور')} close={close}>
      {ids.length > 0 && (
        <>
          <p>{t('Marmot peer links', 'لینک همتای مارموت')}</p>
          <div className="qrgrid">
            {ids.map((id) => (
              <PeerQR id={id} key={id} />
            ))}
          </div>
        </>
      )}
    </Modal>
  );
}
function PeerQR({ id }) {
  const q = useGet('/tunnels/' + esc(id) + '/link');
  return (
    <div className="stack">
      <b>{id}</b>
      <Load q={q}>
        {(r) => (
          <>
            <QR value={r.uri} />
            <Mirror text={r.uri} />
          </>
        )}
      </Load>
    </div>
  );
}
