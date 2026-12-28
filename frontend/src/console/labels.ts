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
// Actions the server composes from a verb and an outcome.
const families: [RegExp, string, string][] = [
  [/^shared\./, 'Shared tunnel change', 'تغییر مشترک تونل'],
  [/^grant\./, 'API token change', 'تغییر توکن API'],
  [/^certificate\./, 'Certificate change', 'تغییر گواهی'],
  [/^fleet\.certificate\./, 'Certificate renewal', 'تمدید گواهی'],
  [/^fleet\.(install|upgrade|reconfigure)\./, 'Server deployment', 'نصب روی سرور'],
  [/^unit\./, 'Service control', 'کنترل سرویس'],
  [/^profiles\./, 'Service profiles', 'پروفایل‌های سرویس'],
  [/^update\./, 'Software update', 'به‌روزرسانی نرم‌افزار'],
];

/** A sentence for an audit action code, or null when the code is not known. */
export function auditLabel(action: string, fa: boolean): string | null {
  const known = Object.hasOwn(actions, action) ? actions[action] : undefined;
  if (known) return known[fa ? 1 : 0];
  const family = families.find(([pattern]) => pattern.test(action));
  return family ? family[fa ? 2 : 1] : null;
}
