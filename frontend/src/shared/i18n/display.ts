const labels: Record<string, string> = {
  up: 'وصل',
  down: 'قطع',
  relayed: 'از طریق واسطه',
  inactive: 'غیرفعال',
  active: 'فعال',
  starting: 'در حال شروع',
  ready: 'آماده',
  degraded: 'افت کیفیت',
  draining: 'در حال تخلیه',
  stopped: 'متوقف',
  error: 'خطا',
  online: 'آنلاین',
  offline: 'آفلاین',
  pending: 'در انتظار',
  fresh: 'به‌روز',
  stale: 'گزارش قدیمی',
  inbound: 'ورودی',
  outbound: 'خروجی',
  entry: 'ورودی',
  relay: 'واسطه',
  exit: 'خروجی',
  hybrid: 'ترکیبی',
  owner: 'مالک',
  operator: 'اپراتور',
  viewer: 'بیننده',
  warn: 'هشدار',
  warning: 'هشدار',
  critical: 'بحرانی',
  info: 'اطلاع',
  success: 'موفق',
  debug: 'اشکال‌زدایی',
  failed: 'ناموفق',
  unknown: 'نامشخص',
  suspect: 'مشکوک',
  connecting: 'در حال اتصال',
  standby: 'پشتیبان',
  closed: 'بسته',
  disabled: 'غیرفعال',
  enabled: 'فعال',
  local: 'محلی',
};
export function displayLabel(value: string | undefined, fa: boolean) {
  return value && fa && Object.hasOwn(labels, value) ? labels[value] : value;
}
export function panelDate(
  value: string | number,
  fa: boolean,
  options: Intl.DateTimeFormatOptions = { dateStyle: 'medium', timeStyle: 'short' },
) {
  const d = new Date(value);
  return Number.isNaN(d.getTime())
    ? '—'
    : new Intl.DateTimeFormat(fa ? 'fa-IR-u-ca-persian' : 'en-GB-u-ca-gregory', options).format(d);
}
