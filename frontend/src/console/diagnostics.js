const statuses = {
  ok: ['Success', 'موفق'],
  dial_timeout: ['No response', 'پاسخی نرسید'],
  dial_refused: ['Port closed or service stopped', 'پورت بسته است یا سرویس آن اجرا نیست'],
  dial_error: ['Connection failed', 'اتصال برقرار نشد'],
  noise_unknown_peer: ['Remote does not recognize this node', 'طرف مقابل این سرور را نمی‌شناسد'],
  noise_rejected: ['Connection rejected by remote', 'طرف مقابل اتصال را رد کرد'],
  noise_replay: ['Node clocks differ', 'ساعت دو سرور یکی نیست'],
  noise_timeout: ['Connected, authentication timed out', 'وصل شد ولی تأیید هویت بی‌پاسخ ماند'],
  handshake_error: ['Authentication failed', 'خطای تأیید هویت'],
  unavailable: ['Transport unavailable in this build', 'این حامل در این نسخه نیست'],
};
const hints = {
  'transport not compiled into this binary': 'این نسخه از حامل پشتیبانی نمی‌کند.',
  'try setting frag_bytes = 24 or check firewall/SNI':
    'مقدار frag_bytes = 24 یا دیوارهٔ آتش و SNI را بررسی کنید.',
  'check firewall, port_range, or reverse direction': 'دیوارهٔ آتش، port_range یا جهت معکوس را بررسی کنید.',
  'peer listener is not running on this port': 'شنوندهٔ همتا روی این پورت فعال نیست.',
  'check sni, fingerprint, or frag_bytes': 'مقادیر sni، fingerprint یا frag_bytes را بررسی کنید.',
  "this node's public_key is not configured on the peer": 'کلید public_key این سرور در همتا ثبت نشده است.',
  'peer rejected the handshake (check node id / version)':
    'همتا دست‌دادن را رد کرد. شناسه و نسخهٔ گره را بررسی کنید.',
  'clock skew > 60s between nodes; sync NTP': 'اختلاف ساعت بیش از ۶۰ ثانیه است. NTP را همگام کنید.',
  'verify peer public_key and transport options (e.g. udp mask)':
    'کلید public_key همتا و گزینه‌های حامل از جمله mask در UDP را بررسی کنید.',
  'Check the address and port.': 'آدرس و پورت را بررسی کنید.',
};
export const hintFa = (hint) =>
  hints[hint] ||
  (/^transport .* connected but Noise handshake timed out/.test(hint)
    ? 'اتصال برقرار شد ولی زمان دست‌دادن Noise تمام شد. حذف بسته توسط DPI یا ناسازگاری mask محتمل است.'
    : '');
export const diagnosticStatus = (row, t) =>
  t(...(statuses[row.status] || [row.status || 'Unknown', row.status || 'نامشخص']));
export function diagnosticFields(r) {
  return {
    peer: r.peer,
    transport: r.transport,
    status: r.status,
    ok: r.ok,
    local: r.local,
    remote: r.remote,
    dial_ms: r.dial_ms,
    noise_ms: r.noise_ms,
    rtt_ms: r.rtt_ms,
    jitter_ms: r.jitter_ms,
    loss: r.loss ?? (r.ok ? 0 : undefined),
    loss_pct: r.loss != null ? Number((r.loss * 100).toFixed(4)) : r.ok ? 0 : undefined,
    score: r.score,
    error: r.error,
    hint: r.hint,
    datagram: !!r.datagram,
    ...(r.datagram ? { max_datagram_size: r.max_datagram_size } : {}),
  };
}
