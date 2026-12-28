// The peer form's fields that have no place in the shared catalog.
const en = {
  sources: 'Local source IPs for this peer',
  sourcesHint: 'Separate local addresses with commas. Each omitted IP family uses node defaults.',
  unlimited: '0 (Unlimited)',
  udpLook: 'UDP look',
  moreOptions: 'More options',
  family: 'Address family',
  hopInterval: 'Hop interval',
  sameBothEnds: 'Use the same value at both ends',
  show: 'Show',
  hide: 'Hide',
  generate: 'Generate',
  caPem: 'CA (PEM)',
};

const fa: typeof en = {
  sources: 'IPهای مبدأ این سرور برای اتصال به همتا',
  sourcesHint:
    'آدرس‌های همین سرور را با ویرگول جدا کنید. برای هر خانواده خالی، تنظیم پیش‌فرض نود اعمال می‌شود.',
  unlimited: '0 (Unlimited)',
  udpLook: 'UDP look',
  moreOptions: 'گزینه‌های بیشتر',
  family: 'خانوادهٔ آدرس',
  hopInterval: 'فاصلهٔ پرش',
  sameBothEnds: 'در دو سمت یکسان',
  show: 'نمایش',
  hide: 'پنهان',
  generate: 'ساخت تصادفی',
  caPem: 'CA (PEM)',
};

export const peersText = (isFa: boolean) => (isFa ? fa : en);
