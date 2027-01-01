// Readable Persian for API values the console lists in menus and tables.
import { displayLabel } from '../shared/i18n/display';

const options: Record<string, [string, string]> = {
  standby: ['Standby', 'آماده‌به‌کار'],
  balanced: ['Balanced', 'متوازن'],
  low_latency: ['Low latency', 'تأخیر کم'],
  stable: ['Stable', 'پایدار'],
  bulk: ['Bulk', 'انتقال حجیم'],
  system: ['System', 'مطابق سیستم'],
  dark: ['Dark', 'تیره'],
  light: ['Light', 'روشن'],
  reverse: ['Reverse', 'معکوس'],
  bidir: ['Both directions', 'دوطرفه'],
  multihop: ['Multi-hop', 'چندپرشی'],
  smartexit: ['Smart exit', 'خروج هوشمند'],
  custom: ['Custom', 'دلخواه'],
  allweather: ['All-weather', 'همه‌شرایط'],
  maxspeed: ['Maximum speed', 'بیشترین سرعت'],
  stealth: ['Stealth', 'پنهان‌کار'],
  cdn: ['CDN', 'CDN'],
  any: ['Any', 'هر دو'],
  ipv4: ['IPv4', 'IPv4'],
  ipv6: ['IPv6', 'IPv6'],
  both: ['Both', 'هر دو'],
  daily: ['Daily', 'روزانه'],
  weekly: ['Weekly', 'هفتگی'],
  monthly: ['Monthly', 'ماهانه'],
  port: ['Port', 'پورت'],
  mixed: ['Mixed proxy', 'پروکسی ترکیبی'],
  socks5: ['SOCKS5', 'SOCKS5'],
  http_connect: ['HTTP CONNECT', 'HTTP CONNECT'],
  split_dns: ['Split DNS', 'DNS تفکیکی'],
  adaptive: ['Adaptive', 'تطبیقی'],
  fixed: ['Fixed', 'ثابت'],
  off: ['Off', 'خاموش'],
  none: ['None', 'هیچ‌کدام'],
  dev: ['Development', 'آزمایشی'],
  true: ['On', 'روشن'],
  false: ['Off', 'خاموش'],
};

/** English keeps the API value; Persian gets a word for it where one exists. */
export function optionLabel(value: string, fa: boolean): string {
  if (!fa) return value;
  if (Object.hasOwn(options, value)) return options[value]?.[1] ?? value;
  return displayLabel(value, fa) ?? value;
}

/** Select options whose text is readable and whose value stays the API value. */
export const choices = (values: string[], fa: boolean) =>
  values.map((v): [string, string] => [v, v === '' ? '' : optionLabel(v, fa)]);

const actions: Record<string, [string, string]> = {
  'login.ok': ['Signed in', 'ورود به پنل'],
  'login.fail': ['Sign-in failed', 'ورود ناموفق'],
  logout: ['Signed out', 'خروج از پنل'],
  'admin.create': ['Administrator added', 'افزودن مدیر'],
  'admin.delete': ['Administrator removed', 'حذف مدیر'],
  'admin.passwd': ['Password changed', 'تغییر گذرواژه'],
  'totp.enable': ['Two-factor turned on', 'روشن کردن ورود دومرحله‌ای'],
  'totp.disable': ['Two-factor turned off', 'خاموش کردن ورود دومرحله‌ای'],
  'session.revoke': ['Session ended', 'پایان دادن به نشست'],
  'config.update': ['Configuration saved', 'ذخیرهٔ پیکربندی'],
  'config.rollback': ['Configuration restored', 'بازگردانی پیکربندی'],
  'config.section': ['Settings changed', 'تغییر تنظیمات'],
  'config.access.confirmed': ['Panel access confirmed', 'تأیید دسترسی پنل'],
  'config.access.reverted': ['Panel access restored', 'بازگشت دسترسی پنل'],
  'node.reload': ['Node reloaded', 'بازخوانی سرور'],
  'node.restart': ['Service restarted', 'راه‌اندازی دوبارهٔ سرویس'],
  'node.speedtest': ['Speed test', 'آزمایش سرعت'],
  'peer.add': ['Peer added', 'افزودن همتا'],
  'peer.update': ['Peer changed', 'تغییر همتا'],
  'peer.delete': ['Peer removed', 'حذف همتا'],
  'peer.memberships.enable': ['Server enabled in tunnels', 'فعال‌سازی سرور در تونل‌ها'],
  'peer.memberships.disable': ['Server disabled in tunnels', 'غیرفعال‌سازی سرور در تونل‌ها'],
  'fleet.enroll': ['Node enrolled', 'ثبت سرور'],
  'fleet.forget': ['Node removed', 'حذف سرور'],
  'fleet.plan.save': ['Install plan saved', 'ذخیرهٔ طرح نصب'],
  'fleet.plan.delete': ['Install plan removed', 'حذف طرح نصب'],
  'fleet.recovered': ['Deployment recovered', 'بازیابی نصب'],
  'tunnel.wizard': ['Pairing link created', 'ساخت لینک اتصال'],
  'tunnel.join': ['Pairing link applied', 'اعمال لینک اتصال'],
  'tunnel.create': ['Tunnel created', 'ساخت تونل'],
  'tunnel.update': ['Tunnel changed', 'تغییر تونل'],
  'tunnel.delete': ['Tunnel removed', 'حذف تونل'],
  'tunnel.start': ['Tunnel started', 'شروع تونل'],
  'tunnel.stop': ['Tunnel stopped', 'توقف تونل'],
  'tunnel.restart': ['Tunnel restarted', 'راه‌اندازی دوبارهٔ تونل'],
  'tunnel.schedule': ['Restart schedule changed', 'تغییر زمان‌بندی راه‌اندازی'],
  'tunnel.clone': ['Tunnel cloned', 'کپی تونل'],
  'tunnel.ports.append': ['Ports added', 'افزودن پورت'],
  'alerts.update': ['Alert destinations changed', 'تغییر مقصد هشدارها'],
  'alerts.test': ['Test alert sent', 'ارسال هشدار آزمایشی'],
  'alerts.rules': ['Alert rules changed', 'تغییر قواعد هشدار'],
  'system.sysctl': ['Kernel tuning applied', 'اعمال تنظیمات کرنل'],
  'steering.update': ['Port rules changed', 'تغییر قوانین پورت'],
  'entry_failover.update': ['Backup entries changed', 'تغییر ورودی‌های پشتیبان'],
  'carrier.permission': ['Carrier test permission changed', 'تغییر اجازهٔ آزمایش حامل'],
  'carrier.trial': ['Carrier test', 'آزمایش حامل'],
  'carrier.cancel': ['Carrier test stopped', 'توقف آزمایش حامل'],
  'unit.client_config': ['Client profile downloaded', 'دریافت پروفایل کاربر'],
  'unit.profile.saved': ['Service profile saved', 'ذخیرهٔ پروفایل سرویس'],
  'recovery.acknowledge': ['Recovery warning dismissed', 'بستن هشدار بازیابی'],
};
type Words = Record<string, [string, string]>;

// What a step came to: the codes of shared.go and the stages of a deployment.
const outcomes: Words = {
  allowed: ['allowed', 'مجاز'],
  limited: ['too many requests', 'درخواست بیش از حد'],
  denied: ['not allowed', 'اجازه داده نشد'],
  invalid: ['invalid request', 'درخواست نامعتبر'],
  committed: ['completed', 'نهایی شد'],
  busy: ['another change pending', 'تغییر دیگری در انتظار است'],
  reverted: ['put back', 'برگردانده شد'],
  conflict: ['conflict', 'تعارض'],
  storage: ['could not be saved', 'ذخیره نشد'],
  scope: ['outside the permission', 'خارج از محدودهٔ مجوز'],
  prepared: ['prepared', 'آماده‌سازی شد'],
  stale: ['out of date', 'کهنه شده'],
  failed: ['failed', 'ناموفق'],
  waiting: ['waiting for the connection', 'در انتظار اتصال'],
  ready: ['ready', 'آماده'],
  unchanged: ['nothing changed', 'بدون تغییر'],
  identity: ['identity not accepted', 'هویت پذیرفته نشد'],
  offline: ['peer offline', 'همتا در دسترس نیست'],
  unsupported: ['not supported by the peer', 'همتا پشتیبانی نمی‌کند'],
  unknown: ['no answer confirmed', 'پاسخی تأیید نشد'],
  preview: ['shown for review', 'برای بازبینی نشان داده شد'],
};
const stages: Words = {
  probe: ['question from peer', 'پرسش همتا'],
  preview: ['preview from peer', 'پیش‌نمایش همتا'],
  prepare: ['preparation from peer', 'آماده‌سازی همتا'],
  check: ['check from peer', 'بررسی همتا'],
  commit: ['confirmation from peer', 'تأیید همتا'],
  abort: ['cancellation from peer', 'لغو از همتا'],
  invalid: ['unreadable message from peer', 'پیام ناخوانا از همتا'],
};
const panel: Words = {
  GET: ['status read', 'خواندن وضعیت'],
  PUT: ['permission changed', 'تغییر مجوز'],
  POST: ['request refused', 'درخواست رد شد'],
};
const grants: Words = {
  create: ['issued', 'ساخته شد'],
  rotate: ['key replaced', 'کلید عوض شد'],
  enable: ['turned on', 'فعال شد'],
  disable: ['turned off', 'غیرفعال شد'],
  revoke: ['revoked', 'لغو شد'],
};
const certificates: Words = {
  stage: ['staging test', 'آزمایش در محیط آزمایشی'],
  issue: ['issue', 'صدور'],
  disable: ['renewal turned off', 'خاموش کردن تمدید'],
};
const updates: Words = {
  check: ['check', 'بررسی'],
  backup: ['backup', 'پشتیبان‌گیری'],
  install: ['install', 'نصب'],
  rollback: ['roll back', 'بازگشت به نسخهٔ قبل'],
};
const unitVerbs: Words = {
  start: ['start', 'شروع'],
  stop: ['stop', 'توقف'],
  restart: ['restart', 'راه‌اندازی دوباره'],
};
const unitOutcomes: Words = {
  requested: ['requested', 'درخواست شد'],
  confirmed: ['confirmed', 'تأیید شد'],
  unconfirmed: ['not confirmed', 'تأیید نشد'],
};
const deployments: Words = {
  install: ['Server install', 'نصب سرور'],
  upgrade: ['Server upgrade', 'ارتقای سرور'],
  reconfigure: ['Server reconfiguration', 'پیکربندی دوبارهٔ سرور'],
  certificate: ['Certificate renewal', 'تمدید گواهی'],
};
const deployStages: Words = {
  requested: ['requested', 'درخواست شد'],
  binary: ['stopped at program copy', 'توقف در انتقال برنامه'],
  config: ['stopped at configuration', 'توقف در پیکربندی'],
  preflight: ['stopped at preflight', 'توقف در بررسی اولیه'],
  drain: ['stopped at draining', 'توقف در تخلیهٔ اتصال‌ها'],
  identity: ['stopped at identity', 'توقف در هویت'],
  enroll: ['stopped at enrolment', 'توقف در ثبت'],
  start: ['stopped at start', 'توقف در شروع'],
  upgrade: ['stopped at upgrade', 'توقف در ارتقا'],
  verify: ['stopped at verification', 'توقف در تأیید'],
  ready: ['ready', 'آماده'],
  rollback_unconfirmed: ['roll back not confirmed', 'بازگشت تأیید نشد'],
};
const profiles: Words = {
  applied: ['applied', 'اعمال شد'],
  failed: ['failed', 'ناموفق'],
};

/** An unknown part is shown as its code: two different codes never read the same. */
const word = (table: Words, key: string, i: number) =>
  (Object.hasOwn(table, key) ? table[key]?.[i] : undefined) ?? key;

function sharedLabel([first = '', second, third]: string[], i: number) {
  const name = ['Shared tunnel', 'تونل مشترک'][i] ?? '';
  if (third !== undefined) {
    const verb = (first === 'apply' ? ['change', 'اعمال تغییر'] : ['preview', 'پیش‌نمایش'])[i] ?? '';
    const here = ['this server', 'این سرور'][i] ?? '';
    const there = ['peer', 'همتا'][i] ?? '';
    const comma = i ? '،' : ',';
    return (
      `${name}, ${verb}: ${here} ${word(outcomes, second ?? '', i)}` +
      `${comma} ${there} ${word(outcomes, third, i)}`
    );
  }
  if (second !== undefined)
    return `${name}${i ? '،' : ','} ${word(stages, first, i)}: ${word(outcomes, second, i)}`;
  if (Object.hasOwn(panel, first)) return `${name}: ${word(panel, first, i)}`;
  const timer = ['time limit passed', 'مهلت تمام شد'][i] ?? '';
  return `${name}${i ? '،' : ','} ${timer}: ${word(outcomes, first, i)}`;
}

function composed(action: string, i: number): string | null {
  const [family = '', ...rest] = action.split('.');
  const [first = '', second = ''] = rest;
  const pick = (en: string, fa: string) => (i ? fa : en);
  if (!first) return null;
  switch (family) {
    case 'shared':
      return sharedLabel(rest, i);
    case 'grant':
      return `${pick('API token', 'توکن API')}: ${word(grants, first, i)}`;
    case 'certificate':
      return `${pick('Certificate', 'گواهی')}: ${word(certificates, first, i)}`;
    case 'update':
      return `${pick('Software update', 'به‌روزرسانی نرم‌افزار')}: ${word(updates, first, i)}`;
    case 'unit':
      return `${pick('Service', 'سرویس')}, ${word(unitVerbs, first, i)}: ${word(unitOutcomes, second, i)}`;
    case 'fleet':
      return Object.hasOwn(deployments, first) && second
        ? `${word(deployments, first, i)}: ${word(deployStages, second, i)}`
        : null;
    case 'profiles':
      return `${pick('Service profiles', 'پروفایل‌های سرویس')}: ${word(profiles, first, i)}`;
    default:
      return null;
  }
}

/** A sentence for an audit action code, or null when the code is not known. */
export function auditLabel(action: string, fa: boolean): string | null {
  const i = fa ? 1 : 0;
  const known = Object.hasOwn(actions, action) ? actions[action] : undefined;
  return known ? known[i] : composed(action, i);
}
