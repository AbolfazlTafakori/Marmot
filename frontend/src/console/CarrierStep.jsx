import { B, ErrorBox, Field } from './kit';
import { CarrierTrials } from './CarrierTrials';
import { Catalog } from './Carriers';
import { ListenerForm } from './Listeners';
import { choices } from './labels';
import { fromEndpoint } from '@/shared/catalog';

/** One step of the tunnel wizard; w is the wizard's state and actions. */
export function CarrierStep({ w }) {
  const {
    C,
    G,
    I,
    O,
    Stack,
    U,
    accept,
    addListener,
    adding,
    caps,
    carrier,
    choose,
    fa,
    guard,
    listeners,
    mode,
    pair,
    peer,
    prior,
    replace,
    selectSlot,
    setDirection,
    setFamily,
    slot,
    stack,
    t,
    version,
  } = w;
  return (
    <>
      {pair && (
        <Field
          label={t('Carrier preset', 'پیش‌تنظیم حامل')}
          opts={choices(['custom', 'allweather', 'maxspeed', 'stealth', 'cdn'], fa)}
          value={stack}
          on={Stack}
        />
      )}
      <p>
        {pair
          ? t(
              'Managed transports require a registered unit.',
              'حامل‌های مدیریت‌شده نیاز به سرویس ثبت‌شده دارند.',
            )
          : t(
              'New paths keep existing endpoints in order.',
              'با افزودن مسیر جدید، ترتیب مسیرهای قبلی حفظ می‌شود.',
            )}
      </p>
      {!pair && prior.length > 0 && (
        <div className="fields">
          <Field
            data-path-mode=""
            label={t('Endpoint change', 'تغییر مسیر')}
            opts={[
              ['append', t('Add as a new path', 'افزودن به‌عنوان مسیر جدید')],
              ['replace', t('Replace current path', 'جایگزینی مسیر فعلی')],
            ]}
            value={mode}
            on={(v) => {
              choose(v);
              accept(false);
            }}
          />
          {replace && (
            <Field
              label={t('Existing endpoint', 'مسیر موجود')}
              value={slot}
              opts={prior.map((e, i) => [
                i,
                i + 1 + ' · ' + fromEndpoint(e) + ' · ' + (e.portRange || e.ports?.join(',')),
              ])}
              on={(v) => {
                selectSlot(+v);
                accept(false);
                C('');
                O(null);
                G(null);
                I(null);
                setDirection(null);
                setFamily(null);
                U('');
              }}
            />
          )}
        </div>
      )}
      {!pair && peer?.id && (
        <CarrierTrials
          peer={peer.id}
          pick={(name, direction) => {
            guard.mark();
            Stack('custom');
            C(name);
            O(null);
            G(null);
            U('');
            I(null);
            accept(false);
            setFamily(null);
            setDirection(direction === 'reverse' ? 'inbound' : 'outbound');
            if (direction === 'reverse') addListener(name);
          }}
        />
      )}
      {pair && stack === 'custom' && (
        <div className="bar wrap">
          {['https', 'http2', 'masque']
            .filter((id) => !listeners.includes(id))
            .map((id) => (
              <B key={id} onClick={() => addListener(id)}>
                {t('Create listener', 'ساخت شنونده')} · {id}
              </B>
            ))}
        </div>
      )}
      {adding && (
        <ListenerForm
          key={adding}
          carrier={adding}
          close={() => addListener(null)}
          done={async (res, name) => {
            addListener(null);
            version(res.version);
            await caps.refetch();
            C(name);
            O(null);
            guard.mark();
          }}
        />
      )}
      {pair && caps.error && <ErrorBox e={caps.error} retry={caps.refetch} />}
      {(!pair || stack === 'custom') && (
        <Catalog
          active={carrier}
          pair={pair}
          listeners={listeners}
          pick={(v) => {
            guard.mark();
            C(v);
            O(null);
            G(null);
            U('');
            accept(false);
            I(null);
            setDirection(null);
            setFamily(null);
          }}
        />
      )}
    </>
  );
}
