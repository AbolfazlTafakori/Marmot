import { B, Disclosure, Empty, ErrorBox, Field, Icon, Tabs, Toggle } from './kit';
import { Bookmark, Plus, Trash2 } from 'lucide-react';
import { choices } from './labels';
import { displayLabel } from '@/shared/i18n/display';
import { idHint, validId } from '@/shared/drafts';
import { member, service, serviceRules } from './wizardModel';

/** One step of the tunnel wizard; w is the wizard's state and actions. */
export function EndpointsStep({ w }) {
  const {
    C,
    G,
    H,
    I,
    K,
    L,
    M,
    N,
    O,
    P,
    R,
    Stack,
    T,
    U,
    V,
    accept,
    applyCounterpart,
    base,
    choose,
    fa,
    feedback,
    guard,
    host,
    id,
    ids,
    invalid,
    key,
    loadError,
    members,
    pair,
    paste,
    patchRow,
    remote,
    remoteJSON,
    save,
    selectSlot,
    services,
    setDirection,
    setFamily,
    t,
    templates,
    tie,
    topo,
  } = w;
  return (
    <>
      {!base && (
        <>
          <Tabs
            value={pair ? 'new' : 'known'}
            on={(v) => {
              guard.mark();
              P(v === 'new');
              if (v === 'new')
                V(services.map((s) => ({ ...s, kind: 'port', targetPort: s.targetPort || s.port })));
            }}
            items={[
              ['known', t('Existing peers', 'همتاهای موجود')],
              ['new', t('Pair new node', 'اتصال سرور جدید')],
            ]}
          />
          {!pair && (
            <Disclosure summary={t('Import counterpart settings', 'ورود تنظیمات سمت مقابل')}>
              <div className="stack pad">
                <p>
                  {t(
                    'Import the peer and service IDs, then review the local bind and destination before applying.',
                    'شناسه‌ها را وارد کنید و پیش از اعمال، آدرس و سرویس مقصد را بررسی کنید.',
                  )}
                </p>
                <textarea
                  aria-label="Counterpart JSON"
                  className="editor"
                  dir="ltr"
                  rows={4}
                  value={remoteJSON}
                  onChange={(e) => paste(e.target.value)}
                />
                <ErrorBox e={loadError} />
                <B disabled={!remoteJSON.trim()} onClick={applyCounterpart}>
                  {t('Load counterpart', 'بارگیری تنظیمات')}
                </B>
              </div>
            </Disclosure>
          )}
          {templates.length > 0 && (
            <div className="tools">
              {templates.map((v, i) => (
                <div className="tools" key={v.name}>
                  <B
                    icon={Bookmark}
                    onClick={() => {
                      guard.mark();
                      P(v.pair);
                      O(null);
                      G(null);
                      U('');
                      I(null);
                      setDirection(null);
                      setFamily(null);
                      choose('append');
                      V(v.services.map((s) => (s.kind === 'port' ? { ...s, bind: '' } : s)));
                      L(v.policy);
                      M(v.members);
                      C(v.carrier);
                      T(v.topo);
                      Stack(v.stack);
                      N(v.name + ' copy');
                      K('');
                    }}
                  >
                    {v.name}
                  </B>
                  <Icon
                    i={Trash2}
                    label={t('Delete template', 'حذف الگو')}
                    onClick={() => save(templates.filter((_, k) => k !== i))}
                  />
                </div>
              ))}
            </div>
          )}
        </>
      )}
      <div className="fields" style={key && !validId(id) ? { alignItems: 'flex-start' } : undefined}>
        <Field
          label={pair ? t('Remote peer ID', 'شناسه همتای مقصد') : t('Tunnel ID', 'شناسه تونل')}
          placeholder="edge-01"
          value={key}
          aria-invalid={!!key && !validId(id)}
          disabled={!!base}
          on={K}
          hint={
            <>
              {key && !validId(id) && (
                <small role="alert" className="red">
                  {idHint(fa)}
                </small>
              )}
              {feedback(/name|\bid\b/i)}
            </>
          }
        />
        {!pair && <Field label={t('Display name', 'نام نمایشی')} value={name} on={N} placeholder={id} />}
        <Field label={t('Local node', 'این سرور')} value={status.nodeId} disabled />
      </div>
      {pair ? (
        <div className="fields">
          <Field
            label={t('Topology', 'توپولوژی')}
            value={topo}
            on={T}
            opts={choices(['reverse', 'bidir', 'multihop', 'smartexit'], fa)}
          />
          <Field label={t('Public IP', 'آدرس عمومی')} value={host} on={H} />
          {topo !== 'reverse' && <Field label={t('Remote IP', 'آدرس مقصد')} value={remote} on={R} />}
        </div>
      ) : ids.length ? (
        <>
          <h2>{t('Exit & relay members', 'خروجی و واسطه')}</h2>
          {members.map((m, i) => (
            <div key={i} className="fields">
              <Field
                label={t('Peer', 'همتا')}
                value={m.peerId}
                opts={ids}
                on={(v) => {
                  patchRow(members, M, i, { peerId: v });
                  if (!i) {
                    choose('append');
                    accept(false);
                    selectSlot(0);
                    I(null);
                    setDirection(null);
                    setFamily(null);
                    O(null);
                    C('');
                    G(null);
                    U('');
                  }
                }}
              />
              <Field
                label={t('Role', 'نقش')}
                value={m.role}
                opts={['exit', 'relay', 'entry'].map((k) => [k, displayLabel(k, fa)])}
                on={(v) => patchRow(members, M, i, { role: v })}
              />
              <Field
                type="number"
                label={t('Weight', 'وزن')}
                value={m.weight}
                on={(v) => patchRow(members, M, i, { weight: +v })}
              />
              <Field
                data-priority=""
                label={t('Priority (lower first)', 'اولویت (عدد کمتر، زودتر)')}
                type="number"
                min={0}
                value={m.priority ?? 0}
                on={(v) => patchRow(members, M, i, { priority: v === '' ? -1 : +v })}
              />{' '}
              <Disclosure className="record" summary={t('Member lane policy', 'سیاست مسیر عضو')}>
                <Toggle
                  label={t('Custom lanes', 'مسیرهای اختصاصی')}
                  value={!!m.lanePolicy}
                  on={(on) =>
                    patchRow(
                      members,
                      M,
                      i,
                      on
                        ? {
                            inheritLanes: undefined,
                            lanePolicy: { active: 2, ready: 1, warm: 1, adaptive: false },
                          }
                        : { lanePolicy: undefined, inheritLanes: true },
                    )
                  }
                />
                {m.lanePolicy && (
                  <div className="stack">
                    {[
                      ['active', 'Active', 'فعال'],
                      ['ready', 'Ready', 'آماده'],
                      ['warm', 'Warm standby', 'ذخیره'],
                    ].map(([k, en, fa]) => (
                      <Field
                        key={k}
                        type="number"
                        min={k === 'warm' ? 0 : 1}
                        max={64}
                        value={m.lanePolicy[k]}
                        label={t(en, fa)}
                        on={(v) => patchRow(members, M, i, { lanePolicy: { ...m.lanePolicy, [k]: +v } })}
                      />
                    ))}
                    <Toggle
                      label={t('Adaptive', 'تطبیقی')}
                      value={m.lanePolicy.adaptive}
                      on={(adaptive) =>
                        patchRow(members, M, i, { lanePolicy: { ...m.lanePolicy, adaptive } })
                      }
                    />
                    <small>
                      {t(
                        'Ready ≤ active. Active + standby ≤ 64. Adaptive needs at least 2 active.',
                        'آماده تا سقف فعال، مجموع فعال و ذخیره تا ۶۴. تطبیقی حداقل دو مسیر فعال لازم دارد.',
                      )}
                    </small>
                  </div>
                )}
              </Disclosure>
              <Icon
                i={Trash2}
                label={t('Remove member', 'حذف عضو')}
                disabled={members.length === 1}
                onClick={() => {
                  guard.mark();
                  M(members.filter((_, j) => j !== i));
                  if (!i) {
                    O(null);
                    C('');
                    G(null);
                    I(null);
                    setDirection(null);
                    setFamily(null);
                    U('');
                    choose('append');
                    accept(false);
                  }
                }}
              />
            </div>
          ))}
          <B
            icon={Plus}
            disabled={members.length >= ids.length}
            onClick={() => (
              guard.mark(),
              M([
                ...members,
                member(
                  ids.find((id) => !members.some((m) => m.peerId === id)),
                  members.length,
                ),
              ])
            )}
          >
            {t('Add member', 'افزودن عضو')}
          </B>
        </>
      ) : (
        <Empty
          title={t('No peer identities yet', 'هیچ همتایی ثبت نشده')}
          on={() => P(true)}
          action={t('Pair new node', 'اتصال سرور')}
        />
      )}
      {!pair && tie && (
        <small className="amber">
          {t(
            'Standby exits have equal priority. Set different values to choose a primary.',
            'اولویت خروجی‌ها یکسان است. برای تعیین خروجی اصلی مقادیر متفاوت انتخاب کنید.',
          )}
        </small>
      )}
      {feedback(/member|peer/i)}
      <h2>{t('Forwarded services', 'سرویس‌های هدایت‌شده')}</h2>
      {services.map((r, i) => {
        const u = (o) => patchRow(services, V, i, o);
        return (
          <div key={i} className="fields">
            {!pair && (
              <>
                <Field
                  label={t('Service', 'سرویس')}
                  value={r.kind}
                  opts={choices(['port', 'socks5', 'http_connect', 'mixed', 'split_dns'], fa)}
                  on={(kind) =>
                    u({
                      kind,
                      direction: undefined,
                      bind: kind === 'port' ? '' : '127.0.0.1',
                      protocols: serviceRules[kind] || ['tcp'],
                      targetPort: kind === 'port' ? 443 : undefined,
                    })
                  }
                />
                {r.kind === 'port' ? (
                  <Field
                    data-bind-choice=""
                    label={t('Bind IP', 'آدرس محلی')}
                    value={r.bind}
                    on={(bind) =>
                      u({
                        bind,
                        ...(bind !== '127.0.0.1' && r.direction === 'exit' ? { direction: undefined } : {}),
                      })
                    }
                    opts={[
                      [
                        '',
                        base?.services.some((o) => o.id === r.id && o.kind === 'port' && !o.bind)
                          ? t('All addresses · unchanged', 'همهٔ آدرس‌ها، بدون تغییر')
                          : t('Choose access', 'انتخاب دسترسی'),
                      ],
                      ['127.0.0.1', t('This server only', 'فقط همین سرور')],
                      [
                        '0.0.0.0',
                        t('All addresses · external access', 'همهٔ آدرس‌ها، برای ورود کاربران از بیرون'),
                      ],
                      ...(r.bind && !['127.0.0.1', '0.0.0.0'].includes(r.bind) ? [r.bind] : []),
                    ]}
                  />
                ) : (
                  <>
                    <Field
                      label={t('Bind IP', 'آدرس محلی')}
                      value={r.bind}
                      disabled={['mixed', 'http_connect'].includes(r.kind)}
                      on={(bind) => u({ bind })}
                    />
                    <small dir="ltr">{r.protocols.join(' + ').toUpperCase()}</small>
                  </>
                )}
              </>
            )}
            <Disclosure className="record" summary={t('More options', 'گزینه‌های بیشتر')}>
              {!pair && r.kind === 'port' && members.every((m) => m.role === 'entry') && (
                <Toggle
                  label={t(
                    'Exit only · deliver locally without listening',
                    'فقط خروجی · تحویل محلی بدون شنود',
                  )}
                  value={r.direction === 'exit'}
                  on={(v) => u({ direction: v ? 'exit' : undefined, bind: '127.0.0.1' })}
                />
              )}
              <Toggle
                label="VIP"
                value={r.class === 'vip'}
                on={(v) => u({ class: v ? 'vip' : 'tunneled' })}
              />
            </Disclosure>
            <Field
              label={t('Listen port', 'پورت ورودی')}
              type="number"
              value={r.port}
              on={(v) => u({ port: +v })}
            />
            {r.kind === 'port' && (
              <>
                {' '}
                <Field
                  label={t('Target port', 'پورت هدف')}
                  type="number"
                  value={r.targetPort}
                  on={(v) => u({ targetPort: +v })}
                />
                <Field
                  label={t('Protocol', 'پروتکل')}
                  value={r.protocols?.join('+')}
                  opts={['tcp', 'udp', 'tcp+udp']}
                  on={(v) => u({ protocols: v.split('+') })}
                />
              </>
            )}
            {feedback(new RegExp('services?\\[' + i + '\\]|port|bind|protocol', 'i'))}

            <Icon
              i={Trash2}
              label={t('Remove port', 'حذف پورت')}
              disabled={services.length === 1}
              onClick={() => {
                guard.mark();
                V(services.filter((_, j) => i !== j));
              }}
            />
          </div>
        );
      })}
      <B
        icon={Plus}
        onClick={() => {
          let n = 8443;
          while (services.some((s) => s.port === n || s.id === 'svc-' + n)) n++;
          guard.mark();
          V([...services, service(n)]);
        }}
      >
        {t('Add service', 'افزودن سرویس')}
      </B>
      {invalid && key && (
        <small className="amber">
          {t('Check the ID, unique members and ports.', 'شناسه، اعضا و پورت‌ها را بررسی کنید.')}
        </small>
      )}
    </>
  );
}
