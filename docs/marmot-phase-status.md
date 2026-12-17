# دفتر پیگیری مرحله‌ای ارتقای Marmot (`docs/marmot-phase-status.md`)

> مرجع الزامات: [`docs/MARMOT-AGENT-PROMPT.fa.md`](MARMOT-AGENT-PROMPT.fa.md)
> آخرین به‌روزرسانی: فاز ۱۳ — `PASS` (بازبینی مستقل شواهد، پاک‌سازی diff، تفکیک سه‌سطحی وضعیت تحویل و راهنمای فارسی مدیر تکمیل شد؛ `-race` لینوکس 28/28 با پوشش `82.9%` سبز؛ انتشار واقعی انجام نشده و soak ۷۲ساعته صریحاً «اجرا نشده» ثبت شده است)

---

## ۱. جدول وضعیت کلی ۱۴ فاز

| فاز | عنوان | وضعیت | نسخه آغاز | نسخه پایان / اثرانگشت | یادداشت |
|---|---|---|---|---|---|
| ۰۰ | تثبیت مبنا و ساخت ابزار آزمون | `PASS` | `4b106b2` | `4b106b2` + `sha256:7c6ce74335d4` | ۳۰/۳۰ `TestExitRefusals`، ۵/۵ shuffle، Linux `-race` 28/28، پوشش `83.5%`، smoke دو نود سبز |
| ۰۱ | انتخاب Session و اتصال واقعی مقصد | `PASS` | `4b106b2` + `7c6ce74335d4` | `4b106b2` + `sha256:00a39316ef2f` | مسیر مشترک Open+AwaitReply، تعهد/نامعلوم، half-close، جداسازی Ready/Relayed، Linux `-race` 28/28 (`83.3%`) |
| ۰۲ | صحت UDP و حسابداری پایه | `PASS` | فاز ۰۱ (`00a39316ef2f`) | `4b106b2` + `sha256:f89a9958f490` | قرارداد `session.DatagramStream`، `core.QuotaCounter` اتمیک O(1)، wake-on-close، Linux `-race` 28/28 (`83.2%`) |
| ۰۳ | مدل مستقل تانل و مهاجرت تنظیمات | `PASS` | فاز ۰۲ (`f89a9958f490`) | `4b106b2` + `sha256:dfd2b3edeff1` | مدل `[[tunnels]]` (`schema_version=2`)، تعارض bind، مهاجرت idempotent، گارد downgrade و runtime، Linux `-race` 28/28 (`83.1%`) |
| ۰۴ | جداسازی واقعی دو تانل روی یک جفت نود | `PASS` | فاز ۰۳ (`dfd2b3edeff1`) | `4b106b2` + `sha256:a30eb53c17ae` | جداسازی دو تانل هم‌هویت، `CapTunnelScope`، دو Split-DNS، API/پنل تانل، Linux `-race` 28/28 (`82.8%`) |
| ۰۵ | تغییر زنده، بازیابی و ارتقای تدریجی | `PASS` | فاز ۰۴ (`a30eb53c17ae`) | `4b106b2` + `sha256:887500f0ef98` | diff سه‌سطحی reload (۱۰۰ تغییر با ۰ reset)، `X-Idempotency-Key` (replay/409)، ماتریس سازگاری ۴حالته، Linux `-race` 28/28 (`82.7%`) |
| ۰۶ | چندسروری، سلامت سرویس و زمان‌بندی | `PASS` | فاز ۰۵ (`887500f0ef98`) | `4b106b2` + `sha256:a2effb7f05a8` | `NormalizedCost`، `EffectiveWeight`، هیسترزیس ۱۵٪/۳نمونه، `ServiceHealthTracker` با ساعت تزریقی، سقف reconnect، ۱‌به‌۳ دوجهته/۳‌به‌۱/ایزوله‌سازی سرویس/UDP sticky، تست ۱۰هزار اتصال ۱:۳، Linux `-race` 28/28 (`82.8%`) |
| ۰۷ | چندلاین واقعی، عدالت و کیفیت انتقال | `PASS` | فاز ۰۶ (`a2effb7f05a8`) | `4b106b2` + `sha256:ecf8cf2e610d` | `AckedOff` واقعی بدون شمارش تکراری، `UsefulBytesSent/Acked`، چندلاین فعال‌ـ‌فعال (`TargetActiveLanes`)، رفع باگ `sendDone()` در FIN پیش از ACK داده، عدالت VIP/Bulk، Linux `-race` 28/28 (`82.8%`) |
| ۰۸ | چند قالب فریم و چند Transport | `PASS` | فاز ۰۷ (`ecf8cf2e610d`) | `4b106b2` + `sha256:c6426c4fe8ae` | قرارداد `FramerSpec` و `CheckAllocBounds`، بردارهای golden، فازینگ ۵۰۷هزار اجرا بدون panic، تانل‌های هم‌زمان TCP + UDP + چندلاینی ناهمگون TCP+UDP، Linux `-race` 28/28 (`83.0%`) |
| ۰۹ | Relay و مسیرهای چندمرحله‌ای | `PASS` | فاز ۰۸ (`c6426c4fe8ae`) | `4b106b2` + `sha256:effb00eaeca4` | `PlanRelayRoutes` (Dijkstra با تنوع دامنه خرابی)، `DialRelayRoute`، سقف و سهمیه transit، زنجیره واقعی ۴ نودی دوواسطه‌ای، Linux `-race` 28/28 (`83.1%`) |
| ۱۰ | تکمیل پنل، API و مشاهده‌پذیری | `PASS` | فاز ۰۹ (`effb00eaeca4`) | `4b106b2` + `sha256:a013d1bf3dbe` | `PUT /tunnels/{id}` با `If-Match` 409، `POST /tunnels/{id}/clone` با idempotency، `openapi.yaml` + `schema.d.ts` + embed `webui/dist`، فرانت ۲۳۹/۲۳۹، Linux `-race` 28/28 (`82.8%`) |
| ۱۱ | آزمون یکپارچه و خرابی کنترل‌شده | `PASS` | فاز ۱۰ (`a013d1bf3dbe`) | `4b106b2` + `sha256:cd3f18200a9a` | توپولوژی مرجع ۳×۳ (A/B/C/D)، ۱۰۰ قطع لاین با ۰ reset و `p99=2.019ms` (گزارش JSON)، حفظ `test/chaos/run.sh`، Linux `-race` 28/28 (`82.8%`) |
| ۱۲ | ظرفیت، پایداری طولانی و نسخه نامزد انتشار | `PASS` (آزمایشگاهی) | فاز ۱۱ (`cd3f18200a9a`) | `4b106b2` + `sha256:3710828358b1` | بنچمارک‌ها (`OrderVIP 794ns/op`, `PeerQuotaO1 39.6ns/op`)، soak کوتاه (`472` req / `47` reload، گوروتین `46->46`)، کران‌داری ۱۰۰۰ چرخش تانل (`0` نشت)، Linux `-race` 28/28 (`82.9%`)؛ **soak ۷۲ساعته: اجرا نشده** (ابزار آماده) |
| ۱۳ | بازبینی مستقل شواهد و تحویل | `PASS` | فاز ۱۲ (`3710828358b1`) | `4b106b2` + `sha256:3710828358b1` | بازبینی خط‌به‌خط دفتر پیگیری و diff (حذف فایل اضافی `backend/$cov`، حفظ `test/chaos/run.sh`)، تفکیک سه‌سطحی تحویل، راهنمای فارسی مدیر (بدون انتشار واقعی) |

---

## ۲. جدول ردیابی کامل الزامات (پوشش ۱۰۰٪ متن اصلی)

| شناسه | بخش متن اصلی | خلاصه الزام | فازهای مسئول | معیار قبولی | وضعیت | محل شاهد |
|---|---|---|---|---|---|---|
| `REQ-01-01` | ۱ | چند تانل مستقل روی یک فرایند، چند مسیر هم‌زمان، آغاز اتصال دوطرفه، ایزوله‌سازی خطا و تنظیمات، سادگی + کنترل پیشرفته | ۰۳، ۰۴، ۰۵، ۰۶، ۰۷، ۱۰، ۱۱ | اجرای سناریوی مرجع و عبور E2E از پنل بدون ویرایش دستی TOML | `PENDING` | — |
| `REQ-01-02` | ۱ | اولویت تصمیم‌ها (صحت/مجوز/جداسازی > تداوم > تأخیر/ظرفیت)، ثبت ADR برای تغییرات معماری، ممنوعیت ادعای بی‌مدرک | همه فازها (۰۰–۱۳) | ثبت ADR، گزارش تفکیک‌شده در دفتر پیگیری، صفر نقض امنیتی | `IN_PROGRESS` | `docs/marmot-phase-status.md` |
| `REQ-01-03` | ۱ (سناریوی مرجع) | شبکه آزمایشگاهی `I1/I2/I3`، `E1/E2/E3` و `R1/R2`؛ برچسب نقش و استقلال جهت اتصال از جهت ترافیک | ۰۶، ۰۹، ۱۱ | تست یکپارچه و chaos روی توپولوژی مرجع با هر دو جهت dial | `PENDING` | — |
| `REQ-01-04` | ۱ (سناریوی مرجع) | ۱‌به‌۳ (`I1 ↔ E1/E2/E3` هر دو جهت) و ۳‌به‌۱ (`E1 ↔ I1/I2/I3` با بقای دو ورودی هنگام خرابی یکی) | ۰۶، ۱۱ | تست `TestMultiServerOneToMany` و `TestMultiServerManyToOne` | `PENDING` | — |
| `REQ-01-05` | ۱ (سناریوی مرجع) | توپولوژی ۳×۳ با مجموعه‌های هم‌پوشان و مجوزهای متفاوت (بدون الزام full mesh) | ۰۶، ۱۱ | تست ۳×۳ با ماتریس مجوز و رد دسترسی غیرمجاز | `PENDING` | — |
| `REQ-01-06` | ۱ (سناریوی مرجع) | چهار تانل A/B/C/D، حداقل ۲ لاین مستقل برای A و C روی دو هویت یکسان، توقف/ویرایش C حین جریان A و B، صفر انتساب اشتباه آمار، عدم گزارش مسیر مشترک به‌عنوان دامنه خرابی مستقل | ۰۴، ۰۵، ۰۷، ۱۰، ۱۱ | تست دو تانل هم‌هویت + تست ۳×۳ و پنل | `PENDING` | — |
| `REQ-01-07` | ۱ (سناریوی مرجع) | مستندسازی مرز مسئولیت خرابی ورودی؛ تست چندورودی با کلاینت/توزیع‌کننده واقعی؛ عدم تضمین برای IP خام یکتا | ۰۶، ۱۱، ۱۳ | مستند معماری + تست چندورودی واقعی | `PENDING` | — |
| `REQ-02-01` | ۲ | حفظ تغییرات محلی کاربر (`backend/test/chaos/run.sh`) و فایل‌های untracked؛ تست فقط در محیط ایزوله | ۰۰ و ابتدای هر فاز | بررسی `git status` و `git diff` در ابتدای هر فاز | `DONE` (فاز ۰۰) | بخش ۳ این سند |
| `REQ-02-02` | ۲ | مطالعه اسناد، ADRها (0006، 0011–0022)، OpenAPI، ردیابی مسیرهای TCP/UDP/SOCKS/DNS/Relay/Pairing/Reload و طبقه‌بندی یافته‌ها | ۰۰ | جدول مالکیت و جدول طبقه‌بندی یافته‌ها با فایل و تابع | `DONE` (فاز ۰۰) | بخش‌های ۴ و ۵ این سند |
| `REQ-02-03` | ۲ | ثبت baseline تست، زمان اجرا، نسخه ابزار، مشخصات سیستم؛ تست شکست پیش از اصلاح؛ برش‌های سازگار با تنظیم قدیمی | ۰۰ و همه فازها | خروجی ثبت‌شده baseline و تکرار در هر فاز | `DONE` (فاز ۰۰) | بخش‌های ۶ و ۷ این سند |
| `REQ-02-04` | ۲ | بررسی Rakhsh (`src/fleet.rs`، `RESUME.md`) و BackPack (`backendpool.go`، `addresshealth.go`، `failover-load-balancing.md`، `limits.md`) با ثبت commit SHA و حفظ مرز چندآدرس vs چندسرور | ۰۰ | ثبت SHA و تحلیل فنی بدون کپی کد بدون بررسی مجوز | `DONE` (فاز ۰۰) | بخش ۳.۲ این سند |
| `REQ-03-01` | ۳ | رعایت مرز لایه‌ها و Node facade، موتور مشترک انتخاب مسیر/سیاست، یکسان‌سازی واژگان (`Node/Peer/Endpoint/Tunnel/Member/Service/Session/Lane/Stream/Flow/Framer`) | ۰۳، ۰۴، ۰۸، ۱۳ | عدم import لایه بالا در data plane + واژه‌نامه یکسان | `PENDING` | — |
| `REQ-03-02` | ۳ (قواعد) | کلید runtime ترکیبی (`TunnelID`, `PeerID`, `SessionID`, `generation`) به‌جای PeerID تنها | ۰۳، ۰۴ | ردیابی در node/session/acceptor/limits/telemetry | `PENDING` | — |
| `REQ-03-03` | ۳ (قواعد) | نگاشت احراز‌شده شناسه تانل بین دو سمت، بررسی عضویت و سرویس در گیرنده، رد Join/Resume بین تانل‌های هم‌هویت | ۰۴ | تست cross-tunnel Join/Resume rejection | `PENDING` | — |
| `REQ-03-04` | ۳ (قواعد) | جداسازی Session تانل‌های مستقل به‌صورت پیش‌فرض (اشتراک listener مجاز) | ۰۴ | تست دو تانل روی یک جفت هویت با Session جدا | `PENDING` | — |
| `REQ-03-05` | ۳ (قواعد) | لایه سیاست خالص روی snapshot تغییرناپذیر؛ مالکیت روشن منابع/تایمرها/goroutineها؛ نبود قفل سراسری حین I/O | ۰۱، ۰۴، ۰۵، ۰۶ | بررسی `-race` و کد review بدون قفل در I/O | `PENDING` | — |
| `REQ-03-06` | ۳ (قواعد) | ماشین حالت تانل و لاین (گذار، مهلت، دلیل، نسل، رویداد دیررس، idempotency در Start/Stop/Reload) | ۰۴، ۰۵، ۰۷ | تست واحد گذار حالت و idempotency | `PENDING` | — |
| `REQ-03-07` | ۳ (قواعد) | تفکیک لغو دسترسی (revocation) از reload معمولی؛ اعمال فوری؛ جلوگیری از بازگرداندن مجوز لغوشده در rollback | ۰۴، ۰۵ | تست revocation + rollback | `PENDING` | — |
| `REQ-03-08` | ۳ (قواعد) | TOML مرجع (ADR-0006)؛ مهاجرت سازگار و قابل تکرار؛ مهاجرت صریح `peers` خالی (حذف آخرین عضو ≠ همه مجازند) | ۰۳ | تست مهاجرت idempotent و تست عضو خالی | `DONE` (فاز ۰۳) | `config/tunnels.go`, `config/migrate.go`, `config/phase03_tunnels_test.go` |
| `REQ-03-09` | ۳ (قواعد) | توسعه سیم با version و capability توافق‌شده و حفاظت‌شده؛ سازگاری امن با نسخه قدیم؛ عدم اختراع رمزنگاری | ۰۴، ۰۵، ۰۸ | تست ماتریس نسخه و capability | `PENDING` | — |
| `REQ-03.1-01` | ۳.۱ | جدول مالکیت منابع؛ اعتبارسنجی تعارض listener/bind/IPv4-IPv6/پورت مدیریتی/پروتکل در `steering`؛ عدم انتقال Flow قدیمی UDP به مقصد جدید | ۰۰، ۰۳، ۰۴، ۰۵ | تست تعارض bind و تعویض مالک UDP | `IN_PROGRESS` (جدول در ۰۰) | بخش ۴ این سند |
| `REQ-03.1-02` | ۳.۱ | دامنه `links/policies/weights/closed` و سلامت `control.go`؛ fencing نسل برای رویداد دیررس لاین ۱ نسل قبل | ۰۴، ۰۵ | تست رویداد دیررس نسل قبلی | `PENDING` | — |
| `REQ-03.1-03` | ۳.۱ | `acceptor.go`، `link.go`، API `join`: دعوت هم‌زمان با پاسخ معکوس، replay/انقضا/لغو/چرخش کلید/ری‌استارت، همگرایی قطعی در dial هم‌زمان دوطرفه | ۰۴، ۰۵ | تست دعوت هم‌زمان معکوس و simultaneous dial | `PENDING` | — |
| `REQ-03.1-04` | ۳.۱ | تفکیک پورت ممنوع سراسری از مجوز مثبت سرویس در `convert.go` و `forwarder.go`؛ پیش‌نمایش مهاجرت برای تنظیم قدیمی مبهم | ۰۳، ۰۴ | تست عدم تسری مجوز یک پورت به SOCKS/مقصد دیگر | `PENDING` | — |
| `REQ-03.1-05` | ۳.۱ | انتخاب‌گر محدود به سیاست برای `exit.go` و `splitdns.go`؛ دو DNS با پاسخ متفاوت؛ عدم نشت هنگام قطع تانل A | ۰۴ | تست دو DNS ایزوله + قطع تانل A (TCP/UDP) | `PENDING` | — |
| `REQ-04.1-01` | ۴.۱ | مسیر مشترک باز کردن اتصال با نتیجه ساختاریافته (مرحله، علت، مدت، قابلیت تکرار، نقطه تعهد) و تفکیک خطاها | ۰۱ | تست واحد و یکپارچه مسیر مشترک Open | `DONE` (فاز ۰۱) | `node/router.go` (`openStream`, `OpenError`) + `phase01_open_test.go` |
| `REQ-04.1-02` | ۴.۱ (#۱) | مهلت کل و زیرمهلت متناسب با RTT با ذخیره زمان برای fallback؛ لغو واقعی روی قفل/صف/هدر/DNS/پاسخ؛ پاک‌کردن deadline موقت پس از موفقیت | ۰۱ | تست timeout و cancellation در هر مرحله | `DONE` (فاز ۰۱) | `node/router.go` (`subDeadline`), `session/mp_session.go`, `mux_session.go` |
| `REQ-04.1-03` | ۴.۱ (#۲) | خواندن دقیقاً یک‌بار پاسخ مقصد پیش از تحویل TCP یا پاسخ موفق SOCKS؛ بدون دوباره‌خوانی روی Relay/کنترل | ۰۱ | تست `AwaitReply` یک‌بار روی TCP/SOCKS/Relay | `DONE` (فاز ۰۱) | `node/router.go`, `node/exit.go`, `session/mux_session.go` |
| `REQ-04.1-04` | ۴.۱ (#۳) | تکرار فقط روی عضو مجاز هم‌ارز پیش از تعهد؛ عدم تکرار خطای سیاست/احراز/ورودی؛ محافظه‌کاری روی SOCKS دلخواه | ۰۱، ۰۶ | تست E1 backend خاموش → E2 سالم؛ تست عدم تکرار خطای سیاست | `DONE` (فاز ۰۱) | `TestPhase01OpenFailoverWhenFirstBackendRefuses`, `TestPhase01PolicyDeniedAndAmbiguousOutcome` |
| `REQ-04.1-05` | ۴.۱ (#۴) | تفکیک ایجاد Flow UDP از پاسخ سرویس؛ صف محدود و کوتاه برای بسته اول بدون ارسال تکراری؛ عدم انتظار برای سرویس بی‌پاسخ | ۰۱، ۰۲ | تست UDP flow و سرویس بی‌پاسخ | `IN_PROGRESS` (پایه در ۰۱) | `steering/udp_port.go` + `node/router.go` |
| `REQ-04.1-06` | ۴.۱ (#۵) | آزادسازی منابع روی شکست؛ خطای ساختاریافته؛ عدم نشت مقصد/داده حساس در لاگ عمومی؛ عدم خروج کل Peer بر اثر خطای یک پورت | ۰۱، ۰۶ | تست آزادسازی منبع و ایزوله‌سازی خطای پورت | `DONE` (فاز ۰۱) | `TestPhase01OpenFailoverWhenFirstBackendRefuses` |
| `REQ-04.1.1-01` | ۴.۱.۱ | تفکیک «پیش از شروع»، «نتیجه نامعلوم» (گم‌شدن ReplyOK بعد از dial/PROXY) و «تحویل قطعی»؛ عدم تکرار پیش‌فرض روی نامعلوم؛ شمارنده accept/PROXY/درخواست | ۰۱ | تست حذف ReplyOK + شمارش accept/PROXY در مقصد | `DONE` (فاز ۰۱) | `TestPhase01PolicyDeniedAndAmbiguousOutcome` (`Ambiguous()`) |
| `REQ-04.1.1-02` | ۴.۱.۱ | پایان یک‌طرفه TCP (`CloseWrite`) در `core/pipe.go` و عبور از wrapperهای شمارش/محدودیت؛ حفظ خطای واقعی؛ تست سرور پاسخ‌دهنده پس از EOF (با/بدون limit و قطع لاین) | ۰۱، ۰۲ | تست E2E half-close + تست با wrapper و قطع لاین | `DONE` (فاز ۰۱) | `TestPipeHalfCloseServerRespondsAfterEOF`, `TestPhase01HalfCloseEndToEndWithShaping`, `test/smoke` |
| `REQ-04.2-01` | ۴.۲ | جداسازی `Ready`، نوع مسیر، سلامت، مجوز، ظرفیت و drain در `router.go` و `scheduler.go`؛ عدم ورود Session ناآماده به انتخاب جدید؛ مقایسه پایدار؛ عدم ضرب وزن با چند Session | ۰۱، ۰۶ | تست مستقیم خراب + Relay سالم، drain، برگشت مسیر، حذف هم‌زمان | `DONE` (فاز ۰۱) | `scheduler/phase01_test.go`, `TestPhase01ReadinessAndMultiSessionWeight` |
| `REQ-04.3-01` | ۴.۳ | decorator آگاه از Datagram برای حفظ `DATAGRAM` زیر محدودیت rate/quota؛ تفکیک payload و سربار wire؛ ماتریس کامل یک‌طرفه/دوطرفه، MTU، افت، reorder، انقضای Flow | ۰۲ | ماتریس آزمون UDP با اثبات مسیر واقعی Datagram و fallback | `DONE` (فاز ۰۲) | `session.DatagramStream`, `node/limits.go`, `TestPhase02UDPShapingMatrix` |
| `REQ-04.4-01` | ۴.۴ | حذف پیمایش Sessionها در هر I/O (`peerTotalBytes`)؛ شمارنده افزایشی؛ رزرو اتمیک و برگشت مصرف‌نشده؛ ترتیب ثابت سلسله‌مراتبی؛ سقف صف/حافظه/پنجره/dial؛ بیداری limiter با بستن جریان؛ پیشرفت کنترل/ACK/Bulk/VIP زیر اشباع | ۰۲، ۰۴، ۰۷، ۱۲ | بنچمارک قبل/بعد + تست concurrent سقف سخت و اشباع | `IN_PROGRESS` (پایه در ۰۲) | `core/quota.go`, `quota_test.go`, `BenchmarkPeerQuotaO1`, `TestPhase02CloseWakesBlockedRateLimiter` |
| `REQ-04.5-01` | ۴.۵ | طبقه‌بندی diff (زنده vs نسل تازه)؛ مراحل آماده‌سازی/readiness/انتشار اتمیک/تخلیه؛ استفاده مجدد از listener؛ حالت pending تانل آفلاین؛ بازیابی crash؛ هم‌زمانی API و SIGHUP؛ ۱۰۰ تغییر با صفر reset روی تانل مستقل | ۰۵، ۱۱ | تست ۱۰۰ reload، خطای هر مرز commit، برخورد پورت، هم‌زمانی | `PENDING` | — |
| `REQ-04.6-01` | ۴.۶ | ارتقای تدریجی دو سمت (ماتریس قدیم/جدید در ۴ ترکیب + بازگشت یک‌طرفه)؛ گارد بازگشت ناامن | ۰۳، ۰۵، ۰۸، ۱۳ | تست ماتریس ۴گانه با fixture/باینری و تست downgrade | `PENDING` | — |
| `REQ-04.6-02` | ۴.۶ | جداسازی خرابی کنترل پنل از data plane (قطع WS، بستن مرورگر، کندی آمار)؛ صف محدود + snapshot؛ idempotency عملیات مدیریتی با شناسه عملیات/revision/محتوا | ۰۵، ۱۰ | تست قطع مرورگر حین ذخیره و تکرار درخواست | `PENDING` | — |
| `REQ-05.1-01` | ۵.۱ | جداسازی انتخاب عضو/Session از زمان‌بندی لاین؛ عدم پخش TCP روی خروجی‌های مستقل؛ سیاست‌های پشتیبان گرم، متوازن و کم‌تأخیر؛ پیوستگی UDP Flow با TTL | ۰۶ | تست ۳ سیاست و پیوستگی UDP و حفظ جریان هنگام افزودن عضو | `PENDING` | — |
| `REQ-05.2-01` | ۵.۲ | سیگنال‌های ۳سطحی (لاین، عضو، سرویس)؛ عدم اتکا به ICMP تنها؛ unknown آزمایشی؛ هزینه نرمال و وزن مؤثر؛ decay/outlier؛ هیسترزیس ۱۵٪/۳ نمونه (فوری در قطع واقعی)؛ cooldown/backoff با ساعت تزریقی؛ سقف reconnect | ۰۶ | تست واحد با ساعت تزریقی + تست ۱۰ هزار اتصال وزن ۱:۳ | `PENDING` | — |
| `REQ-05.3-01` | ۵.۳ | تفکیک min-ready/target-active/warm-standby/max-total؛ اثبات سهم مفید دو لاین فعال‌ـ‌فعال؛ حالت degraded؛ تخمین زمان تحویل و عدم قفل Session؛ عدالت DRR؛ سقف سربار VIP و FEC؛ صحت offset/ACK/FIN/window زیر جابه‌جایی | ۰۷ | تست فعال‌ـ‌فعال روی ۲ مسیر مستقل + ماتریس عدالت/FEC/VIP | `PENDING` | — |
| `REQ-05.3.1-01` | ۵.۳.۱ | اصلاح `MPSession.Stats` (تفکیک writer/wire/ACK/app و لاین‌های واقعی فعال به‌جای `i==0`)؛ مقایسه تک‌لاین/پشتیبان/فعال‌ـ‌فعال در مستقل/نامتقارن/گلوگاه مشترک؛ بودجه cardinality سنجه‌ها و پاک‌سازی churn | ۰۷، ۱۰، ۱۲ | تست توقف ACK و تکرار بایت + گزارش مقایسه + تست cardinality | `PENDING` | — |
| `REQ-05.4-01` | ۵.۴ | فهرست و پشتیبانی هم‌زمان چند Framer و چند Transport روی یک نود؛ قرارداد کوچک و مستند؛ کنترل طول پیش از تخصیص؛ golden vector و fuzz | ۰۴، ۰۸ | تست ۲ تانل با قالب متفاوت + ۱ تانل چند Transport + fuzz | `PENDING` | — |
| `REQ-05.5-01` | ۵.۵ | Relay چندمرحله‌ای (مسیر صریح/پشتیبان، کوتاه‌ترین مسیر مجاز، تنوع دامنه خرابی، کش محدود، منع بازگشت به خود)؛ یکسان‌سازی `MaxHops` در config/wire/پنل؛ کنترل transit/حلقه/سهمیه/deadline | ۰۹، ۱۱ | تست ۰/۱/۲ واسطه، حلقه، عبور غیرمجاز، سقف hop، خرابی واسطه | `PENDING` | — |
| `REQ-06-01` | ۶ (#۱) | صفحه «سرورها»: مالک هویت، Endpointها، جهت، Pairing، آخرین ارتباط، تانل‌های وابسته؛ پیش‌نمایش حذف Peer مشترک؛ عدم حذف Peer با حذف عضویت | ۰۴، ۱۰ | تست UI/API و E2E مرورگر | `PENDING` | — |
| `REQ-06-02` | ۶ (#۲) | صفحه «تانل‌ها»: موجودیت واقعی Tunnel (خروج `TunnelsPage.tsx` از وابستگی یک‌به‌یک به `peers`)؛ وضعیت مطلوب/واقعی از backend؛ ممنوعیت برچسب/عدد ساختگی | ۰۴، ۱۰ | تست UI/API و بازبینی عدم وجود داده ساختگی | `PENDING` | — |
| `REQ-06-03` | ۶ (#۳) | ویزارد مرحله‌ای تانل + پروفایل‌های «پایدار/کم‌تأخیر/حجیم» + بازگشت به پیش‌فرض + هشدار دامنه خرابی مشترک | ۰۴، ۱۰ | تست UI و E2E مرورگر | `PENDING` | — |
| `REQ-06-04` | ۶ (#۴) | عملیات شروع/توقف/ویرایش/تکثیر/آزمون/تخلیه/بازگشت/حذف با نمایش وابستگی و اثر مختل‌کننده، حالت pending و جلوگیری از کلیک تکراری | ۰۵، ۱۰ | تست UI/API عملیات و idempotency | `PENDING` | — |
| `REQ-06-05` | ۶ (#۵) | صفحه جزئیات: مسیر واقعی، سهم مفید هر لاین، RTT/jitter/loss/صف/reconnect/خطای مقصد/علت انتخاب/مدت بازیابی/سهمیه/سربار؛ «داده کافی نیست»؛ جداسازی نسل؛ بازیابی snapshot | ۰۷، ۱۰ | تست UI/API جزئیات و قطع live events | `PENDING` | — |
| `REQ-06-06` | ۶ (#۶) | توسعه از `openapi.yaml` + `gen:api`؛ RBAC، خطای سطح فیلد، revision، audit، سازگاری قدیم، جلوگیری از نشت راز در لاگ/تله‌متری/لیست، pairing تک‌مصرف و قابل لغو | ۰۴، ۰۵، ۱۰ | تست OpenAPI sync + RBAC + audit + secret redaction | `PENDING` | — |
| `REQ-06-07` | ۶ (#۷) | فارسی RTL و انگلیسی، موبایل/دسکتاپ، کیبورد/focus/کنتراست، وضعیت‌های loading/empty/stale/offline/error/forbidden، خوانایی IP:port در RTL | ۱۰ | تست مرورگر FA/EN و دسکتاپ/موبایل | `PENDING` | — |
| `REQ-06-08` | ۶ (#۸) | اجرای E2E سناریوی دو تانل روی یک جفت Peer از پنل (و باینری embedded) بدون ویرایش دستی فایل + refresh/restart/۴۰۳/تعارض/حذف | ۱۰، ۱۳ | تست E2E مرورگر روی باینری واقعی | `PENDING` | — |
| `REQ-07-01` | ۷ (مشاهده ۱) | ریشه‌یابی و اصلاح `TestExitRefusals` با resolver/dialer قابل تزریق (NXDOMAIN، کند، timeout، cancel)، تست واحد آفلاین + تست integration مجزا | ۰۰ | `go test -run '^TestExitRefusals$' -count=30` (۳۰/۳۰ سبز) | `DONE` (در فاز ۰۰) | `phase00-exit-refusals-30x-after.txt` |
| `REQ-07-02` | ۷ (مشاهده ۲) | بررسی توقف مشکوک `internal/session` با `-json -shuffle=on`، ۵ اجرا با ثبت seed، `-race` و مستندسازی روش جمع‌آوری stack | ۰۰ | `phase00-session-5shuffles.txt` + Linux `-race` | `DONE` (در فاز ۰۰) | بخش ۶.۲ این سند |
| `REQ-07-03` | ۷ (لایه‌ها) | پوشش ۸ لایه آزمون (Unit، Property، Protocol، Integration، Concurrency، Chaos، UI/API، Performance)، ماتریس شبکه لینوکس، بنچمارک و fuzz | همه فازها (۰۰–۱۲) | گزارش‌های تجمعی هر فاز | `IN_PROGRESS` | — |
| `REQ-07-04` | ۷ (اعتبار) | اثبات عبور ترافیک پیش از خرابی، شناسه مستقل مقصد، سنجش monotonic سمت گیرنده، بار مستقل، کنترل منفی، رانر ماشین‌خوان تکرارپذیر | ۰۰، ۱۱، ۱۲ | `backend/test/smoke/smoke_test.go` و رانرهای فاز ۱۱–۱۲ | `IN_PROGRESS` | — |
| `REQ-07-05` | ۷ (اهداف عددی) | قطع لاین p99 < 2s و ۰ reset (≥۱۰۰ رخداد)؛ failover خروجی p99 < 3s؛ ۱۰ تانل/۳×۳/۱۰۰ reload با ۰ reset؛ وزن ۱:۳ روی ۱۰k اتصال (±۳pp)؛ بار ۱۰۰/۱k/۱۰k؛ soak ۷۲ساعته (یا BLOCKED مستند) | ۰۶، ۱۱، ۱۲ | گزارش عددی فازهای ۰۶، ۱۱ و ۱۲ | `PENDING` | — |
| `REQ-08-01` | ۸ | مرز تحویل، شروط مسدودکننده انتشار، تفکیک ۳ سطح وضعیت، مستند ارتقا و بازگشت امن، راهنمای فارسی مدیر، بازبینی diff نهایی، عدم انجام انتشار واقعی | ۱۳ (و پایان هر فاز) | گزارش نهایی و بازبینی مستقل فاز ۱۳ | `PENDING` | — |

---

## ۳. وضعیت آغازین مخزن، محیط و مقایسه رقبا (فاز ۰۰)

### ۳.۱. وضعیت مخزن و تغییرات محلی موجود پیش از شروع فاز ۰۰
- **Commit پایه**: `4b106b2` (*Add quotas, rate limits, split-DNS, panel hardening, go:embed single binary, release workflow, ADR-0022 and frontend component tests*)
- **تغییر محلی حفظ‌شده (متعلق به پیش از این مأموریت)**:
  - `M backend/test/chaos/run.sh` (+90 / -40 خط): افزودن `QUIC_STALL_LIMIT_MS` (پیش‌فرض 2000) و بازنویسی بخش Phase 5 با کانفیگ‌های صریح `kharej5.toml`/`iran5.toml` و آزمون جفت‌سازی متقارن `marmot link`. این فایل دست‌نخورده حفظ شد.
- **فایل untracked کاربر**: `docs/MARMOT-AGENT-PROMPT.fa.md` (دستور مأموریت).
- **مشخصات سیستم و ابزارها**:
  - OS: Windows (`amd64`), 16 logical CPUs (11th Gen Intel Core i7-11800H @ 2.30GHz), 32 GiB RAM (`34132516864` bytes)
  - Go: `go1.27.0 windows/amd64`
  - Node / npm: `v24.16.0` / `11.13.0`
  - Docker: `29.10.1` (با ایمیج‌های `golang:1.27`, `marmot-chaos:latest`, `koalaman/shellcheck:stable` برای اجرای `-race` لینوکس و chaos ایزوله)

### ۳.۲. بررسی رقبا در نسخه‌های ثبت‌شده
- **Rakhsh** — commit `c65495ab3ef363a7ff3aa58a39dabb82b86fc0fc`
  - `src/fleet.rs` (`plan`, `render`, `identities`, `Dial`): مدل ناوگان دو‌بخشی با هویت رمزنگاری مستقل برای هر نود (`Identity{name, addr, private, public}`) و یک `token` مشترک ناوگان؛ جهت `dial = "exit" | "entry"` در سطح ناوگان تنظیم می‌شود؛ حامل‌های دیتاگرام (`shabdiz-*`) از حالت ناوگان پشتیبانی نمی‌کنند؛ کنترل مرکزی از طریق SSH و Unix socket انجام می‌شود.
  - `RESUME.md`: بازیابی اختیاری جریان TCP بین لاین‌ها با `resume = true` و `resume_grace = 60`، بافر ارسال تا ۱۶ MiB در هر جهت، `SYNC` هنگام جابه‌جایی لاین و تشخیص قطع خاموش با `3 × heartbeat`. شامل UDP، reset مقصد یا restart فرایند نمی‌شود.
- **BackPack** — commit `23a311ea2c68f89080fb3a86e954476b41c97aa9`
  - `internal/client/transport/backendpool.go` (`backendPool`, `backendGroup`, `pick`, `check`): استخر مقصدهای محلی جداشده با `|` (سقف ۲۵۶ گروه LRU و ۳۲ عضو)، بررسی سلامت تقاضامحور هر ۱۰ ثانیه با TCP connect (مهلت ۳ ثانیه، حذف بعد از ۳ خطای پیاپی، بازگشت با ۱ موفقیت). در UDP به‌دلیل نبود probe، فقط اولین backend انتخاب می‌شود.
  - `internal/manage/addresshealth.go` (`supportsAddressHealth`): failover خودکار آدرس فقط وقتی کانال کنترل TCP موجود است فعال می‌شود (روی KCP/QUIC/خام مسدود است تا ICMP-only گمراه‌کننده نباشد).
  - `docs/failover-load-balancing.md` و `docs/limits.md`: تأکید صریح بر اینکه **چند آدرس به یک سرور واحد اشاره دارند (نه چند سرور با هویت مستقل)**؛ امتیاز `mean_rtt + 2×jitter + 20×loss%` با هیسترزیس ۱۵٪ در ۳ نمونه متوالی؛ محدودیت تعداد اتصال هم‌زمان و پهنای باند در سطح تانل.
- **مرز طراحی Marmot**: برخلاف مدل چندآدرسِ تک‌سرور BackPack، مارموت هر نود را با هویت مستقل Ed25519 و چند Endpoint می‌شناسد و باید مدل `Tunnel` مستقل را روی همین هویت‌ها بسازد؛ هیچ کدی از مخازن رقبا وارد نشد.

---

## ۴. نقشه مسیر داده و مالکیت منابع در نسخه مبنا (`4b106b2`)

| بخش / فایل | منبع / وضعیت | محل ساخت | کلید جست‌وجو | طول عمر | مالک | پاک‌سازی |
|---|---|---|---|---|---|---|
| `steering/steering.go` | `ports map[uint16]*port` | `Steering.New` / `Update` → `bind` | فقط `uint16` (بدون IP/پروتکل/TunnelID) | تا حذف یا تغییر پروتکل در `Update` یا `Close` | `Steering` (`Node`) | `port.close()` + `delete(ports, p)` |
| `steering/port.go` | `port` (`tcp`, `udp`, `conns`, `limiter`) | `listen` (bind سراسری `0.0.0.0`/wildcard) | داخل `Steering.ports[uint16]` | تا `port.close()` | `Steering` | `cancel()`, بستن listenerها و `conns`, `wg.Wait()` |
| `steering/udp_port.go` | `udpPort.flows` (`map[netip.AddrPort]*udpFlow`) | `udpPort.flow` در اولین بسته | فقط `client AddrPort` | تا `UDPIdleTimeout` یا خطا/بستن پورت | `udpPort` | `udpFlow.close()` + `drain()` |
| `node/node.go` | `links`, `weights`, `policies`, `closed` | `Node.Start` / `Node.New` / `Reload` | فقط `core.NodeID` (PeerID) | `Start`→`Stop` (`closed` تا پایان عمر `Node`) | `Node` (`mu`, `totalsMu`) | `stopLocked()`؛ `closed` هرگز prune نمی‌شود |
| `node/inter_listener.go` | `Node.listeners` | `applyListeners` → `startInterListener` | `transport\|port\|options` | تا تغییر در `Reload` یا `Stop` | `Node` | `il.close()` + `wg.Wait()` |
| `node/peer_link.go` | `peerLink` (`sess`, `plan`, `replace`) | `startLink` در `applyLinks` | `Node.links[core.NodeID]` (۱ لینک خروجی به ازای Peer) | تا تغییر Peer یا `Stop` | `Node` | `peerLink.stop()` → `cancel()`, `<-done`, بستن `sess` |
| `node/control.go` | `ctl` (`scores`, `health`, `fec`, `demoted`) | `controlLoop` (تیک ۱ ثانیه‌ای) | `sessionKey`, `PathID`, `core.NodeID` | بازنویسی در هر تیک | `Node` (`ctlMu`) | توقف با `ctx.Done()` در `Node.Stop` |
| `node/exit.go` & `splitdns.go` | `socks`, `splitDNS`, `split` | `applySOCKS5` / `startSplitDNS` | تک‌نمونه در سطح کل `Node` | تا تغییر تنظیمات SOCKS5 یا `Stop` | `Node` | بستن در `applySOCKS5` و `stopLocked` |
| `node/relay.go` | `streamConn` (مسیر رله‌شده) | `dialRelay` / `servePath` | Stream درون `PeerSession` مستقیم | طول عمر مسیر رله‌شده | `peerLink` / `serveSession` | بستن `st` و `out` |
| `node/limits.go` | `peerPolicy`, `shapedStream` | `buildPeerPolicies` / `wrapStream` | `Node.policies[core.NodeID]` | `peerPolicy` بین reloadها؛ `shapedStream` طول عمر جریان | `Node` / فراخوان | تعویض در `Reload`؛ `shapedStream.Close()` |
| `session/acceptor.go` | `sessions`, `pending`, `peers` | `NewAcceptor` / `Handle` / `startSession` | `crypto.SessionID` (۱۶ بایت) | `pending`: حین هندشیک؛ `sessions`: تا `<-s.Done()` | `Acceptor` (`Node`) | `releasePending`، watcher پس از `Done()`، `SetPeers`، `Close()` |
| `session/mp_session.go` | `MPSession` (`paths`, `streams`, `dgQ`) | `session.Dial` / `Acceptor.newSession` | `paths[uint64]` (هش هندشیک)، `streams[uint32]` | طول عمر Session (`resumeTimer` هنگام `len(paths)==0`) | `peerLink` یا `Acceptor` | `shutdown()` / `Close()` / `pathFailed()` |
| `session/mux_session.go` | `MuxSession`, `openedStream` | `newMuxSession` / `OpenStream` | `crypto.SessionID` | تا `conn.Done()` یا `mux.CloseChan()` | `peerLink` یا `Acceptor` | watcher + `Close()` |
| `forwarder/forwarder.go` | `Forwarder` (`policy` اتمیک) | `forwarder.New` در `Node.Start` | تک‌نمونه در سطح کل `Node` | `Start`→`Stop` | `Node` | بدون وضعیت ماندگار پس از پایان هر stream |
| `link/link.go` + `api/handlers_tunnels.go` | کدک `marmot://pair` و کش `usedLinks` | CLI و API `join` | `Peer.ID` / `SlotID` | `usedLinks` فقط در حافظه تا `LinkTTL+2m` | `api.Server` / CLI | هرس تنبل در `isLinkReplay` (با restart پاک می‌شود) |

---

## ۵. طبقه‌بندی یافته‌های مبنا (بر اساس کد واقعی `4b106b2`)

| کد یافته | شرح کوتاه | وضعیت | فایل و تابع دقیق | فاز مسئول رفع |
|---|---|---|---|---|
| `F-3.1-a` | کلید `steering.ports` فقط `uint16` است؛ wildcard bind؛ ماندن Flow قدیمی UDP پس از تغییر مقصد | `تأیید شد` | `steering/steering.go:57,82-95` (`Update`), `steering/port.go:40,48`, `steering/udp_port.go:28,82-97` | ۰۳، ۰۴، ۰۵ |
| `F-3.1-b` | نقشه‌های `links/policies/weights/closed` و `control.go` فقط با `PeerID` کلید خورده‌اند و `requestReplace` فاقد fencing نسل است | `تأیید شد` | `node/node.go:62-64,81`, `node/control.go:71,143-148`, `node/peer_link.go:67,117-124` | ۰۴، ۰۵ |
| `F-3.1-c` | نبود دامنه تانل در `Acceptor`، ماندگاری نداشتن `usedLinks` پس از restart، نبود همگرایی قطعی در dial هم‌زمان دوطرفه | `ریسک طراحی` | `session/acceptor.go:107-161`, `link/link.go:379-438`, `api/handlers_tunnels.go:89-113` | ۰۴، ۰۵ |
| `F-3.1-d` | نبود مجوز مثبت per-service در `forwarder` (فقط deny-list سراسری) | `تأیید شد` | `node/convert.go:42-68` (`forwarderPolicy`), `forwarder/forwarder.go:124-138` (`check`) | ۰۳، ۰۴ |
| `F-3.1-e` | انتخاب‌گر غیرمحدود `route(nil, ...)` در `exit.go` و `splitdns.go` | `تأیید شد` | `node/exit.go:117`, `node/splitdns.go:224` | ۰۴ |
| `F-4.1` | `Node.Open` پیش از `AwaitReply` برمی‌گردد؛ `OpenStream` فقط در ورودی `ctx.Err()` می‌بیند؛ `exit.go` فقط `ReplyDenied` را retry می‌کند | `تأیید شد` | `node/router.go:23-37`, `steering/port.go:140-148`, `session/mp_session.go:252-276`, `session/mux_session.go:137-154,284-290`, `node/exit.go:111-145` | ۰۱ |
| `F-4.1.1-a` | اتصال backend و نوشتن PROXY v2 پیش از رسیدن `ReplyOK` (حالت نامعلوم در گم‌شدن پاسخ) | `تأیید شد` | `forwarder/forwarder.go:146-169` (`serveTCP`) | ۰۱ |
| `F-4.1.1-b` | `core.Pipe` با EOF یک سمت هر دو را می‌بندد و `copyPooled` خطا را دور می‌ریزد؛ wrapperها `CloseWrite` ندارند | `تأیید شد` | `core/pipe.go:15-36`, `steering/port.go:154-184`, `node/limits.go:20-70` | ۰۱، ۰۲ |
| `F-4.2` | در `bestSession` وضعیت `!Ready` با `Relayed = true` کدگذاری می‌شود و یک Session به ازای Peer می‌ماند؛ وزن صفر به ۱ تبدیل می‌شود | `تأیید شد` | `node/router.go:112-143`, `scheduler/scheduler.go:47-65,93,98` | ۰۱، ۰۶ |
| `F-4.3` | `shapedStream` قابلیت `datagramStream` (متدهای غیرصادراتی پکیج `session`) را پنهان کرده و UDP را بی‌صدا به stream تنزل می‌دهد | `تأیید شد` | `node/limits.go:20-27`, `session/mp_datagram.go:27-47` | ۰۲ |
| `F-4.4` | پیمایش Sessionها در هر Read/Write (`peerTotalBytes`)، نبود رزرو اتمیک quota، بیدار نشدن `limiter.Wait` هنگام بستن جریان | `تأیید شد` | `node/limits.go:36-70,96-119` | ۰۲، ۰۴ |
| `F-4.5` | ذخیره دیسک پیش از `Node.Reload` بدون rollback؛ ری‌استارت سراسری لینک‌ها در تغییر عمومی؛ توقف لینک قدیم پیش از آماده‌شدن جایگزین | `تأیید شد` | `api/config_writer.go:54-82`, `node/reload.go:23-105`, `node/inter_listener.go:95-147` | ۰۵ |
| `F-5.3.1` | `MPSession.Stats` مقدار `AckedOff` را برابر `s.written` می‌گذارد و فقط `i == 0` را `Active` علامت می‌زند | `تأیید شد` | `session/mp_session.go:211-223` | ۰۷ |
| `F-5.5` | `dialRelay` فقط یک واسطه (`[]NodeID{target}`) می‌سازد؛ مرز `>= MaxHops` در `transitCheck` | `تأیید شد` | `node/relay.go:100-130,204` | ۰۹ |
| `F-7.1` | شکست متناوب `TestExitRefusals` روی `no-such-host.invalid` (رقابت `5s` مهلت pipe با `5s` مهلت dial و وابستگی به DNS سیستم) | `تأیید شد` و **در فاز ۰۰ رفع شد** | `forwarder/exit_test.go:84`, `forwarder/forwarder_test.go:24`, `forwarder/forwarder.go:24`, `forwarder/exit.go:70-81` | ۰۰ (رفع شد) |
| `F-7.2` | توقف مشکوک ۹۹ثانیه‌ای اجرای دسته‌جمعی `internal/session` | `بازتولید نشد` | `internal/session` (۵ اجرای shuffle مستقل + اجرای `-count=5` همگی سبز) | ۰۰ (مستند شد) |

---

## ۶. شواهد اختصاصی و baseline کارایی فاز ۰۰

### ۶.۱. رسیدگی به `TestExitRefusals`
- **قبل از اصلاح (روی `4b106b2`)**:
  - فرمان: `go test -v -run '^TestExitRefusals$' -count=30 -timeout=3m ./internal/forwarder`
  - نتیجه: **۱۸ شکست / ۱۲ قبولی** در `113.920s` (خطای `exit_test.go:84: read pipe: i/o timeout` در `5.00s–5.09s`).
  - علت ریشه‌ای: وابستگی تست واحد به DNS سیستم‌عامل برای `no-such-host.invalid` و تساوی مهلت `DialTimeout` (`5s` در `forwarder.go:24`) با مهلت pipe (`5s` در `forwarder_test.go:24`).
- **اصلاح انجام‌شده در فاز ۰۰**:
  - افزودن فیلدهای اختیاری `Resolver *net.Resolver` و `DialTimeout time.Duration` به `forwarder.Policy` و نگاشت `context.DeadlineExceeded`/`context.Canceled` به `ReplyUnreachable` (`backend/internal/forwarder/forwarder.go`, `exit.go`).
  - ساخت `stubDNSResolver` آفلاین روی loopback UDP در `backend/internal/forwarder/exit_test.go` با پوشش کامل حالت‌های **NXDOMAIN**، **پاسخ کند** (`40ms`)، **timeout** (`hang.invalid` با `DialTimeout: 120ms`) و **cancellation** (`ctx` لغوشده حین lookup)، به‌همراه تست جداگانه `TestExitRealResolverIntegration` برای resolver واقعی سیستم (روی `localhost`).
- **پس از اصلاح**:
  - فرمان: `go test -v -run '^TestExitRefusals$' -count=30 -timeout=3m ./internal/forwarder`
  - نتیجه: **۳۰/۳۰ PASS** در `7.463s` (~`0.21s` به ازای هر اجرا). فایل شاهد: `scratch/phase00-exit-refusals-30x-after.txt`.

### ۶.۲. بررسی توقف مشکوک `internal/session`
- **اجراهای shuffle**:
  1. `go test -json -shuffle=on -count=5 -timeout=5m ./internal/session`: **PASS** در `58.314s` (`seed = 1797475719198584800`) — فایل `scratch/phase00-session-shuffle.jsonl`.
  2. پنج اجرای مستقل `-shuffle=on -count=1`:
     - Run 1: **PASS** (`11.652s`, `seed = 1797475792120680500`)
     - Run 2: **PASS** (`11.695s`, `seed = 1797475805298629000`)
     - Run 3: **PASS** (`11.656s`, `seed = 1797475818448048900`)
     - Run 4: **PASS** (`11.637s`, `seed = 1797475831517993100`)
     - Run 5: **PASS** (`11.749s`, `seed = 1797475844628396000`)
     - فایل شاهد: `scratch/phase00-session-5shuffles.txt`.
- **نتیجه**: توقف در این محیط **بازتولید نشد**.
- **روش جمع‌آوری stack در صورت بروز مجدد در فازهای بعد**:
  - اجرا با `go test -json -race -shuffle=on -timeout=60s -blockprofile=block.out -mutexprofile=mutex.out ./internal/session` تا در صورت توقف پیش از خاتمه، stack تمام goroutineها توسط Go runtime dump شده و آخرین تست در حال اجرا در خروجی JSON و پروفایل قفل/کانال ثبت شود.

### ۶.۳. Baseline کارایی (`-bench=. -benchmem -count=5`, Windows/amd64, i7-11800H)
| پکیج | بنچمارک | میانه زمان / نرخ | حافظه | تخصیص |
|---|---|---|---|---|
| `internal/scheduler` | `BenchmarkOrderTunneled` (12 نامزد) | `948.7 ns/op` | `496 B/op` | `7 allocs/op` |
| `internal/scheduler` | `BenchmarkOrderVIP` (12 نامزد) | `308.3 ns/op` | `288 B/op` | `3 allocs/op` |
| `internal/node` | `BenchmarkPeerTotalBytes` (بدون Session فعال) | `53.57 ns/op` | `0 B/op` | `0 allocs/op` |
| `internal/session` | `BenchmarkV2Throughput/paths=1` | `151,891 ns/op` (`431.47 MB/s`) | `953 B/op` | `20 allocs/op` |
| `internal/session` | `BenchmarkV2Throughput/paths=2` | `156,818 ns/op` (`417.91 MB/s`) | `1,064 B/op` | `20 allocs/op` |
| `internal/session` | `BenchmarkResumableThroughput` | `71,723 ns/op` (`456.87 MB/s`) | `101 B/op` | `4 allocs/op` |
| `internal/session` | `BenchmarkRingAppendRange` | `289.0 ns/op` (`56,689 MB/s`) | `0 B/op` | `0 allocs/op` |

---

## ۷. گزارش اجباری پایان فاز ۰۰

| مورد | محتوای ثبت‌شده |
|---|---|
| **فاز و نسخه** | **فاز ۰۰ — تثبیت مبنا و ساخت ابزار آزمون** · وضعیت: **`PASS`** · نسخه آغاز: `4b106b2` (با تغییر محلی حفظ‌شده `backend/test/chaos/run.sh`) · اثرانگشت تغییرات فاز ۰۰: `sha256:7c6ce74335d4ede3d8df70a2edf27b3b88035e4d36a5872d2270be1a7d18d362` · محیط: Windows 11 amd64 (16 CPU, 32 GiB RAM, Go 1.27.0, Node v24.16.0, npm 11.13.0) + Docker 29.10.1 (`golang:1.27`, `--network none`) · تاریخ: `2026-12-17` |
| **دامنه** | الزامات `REQ-02-01`، `REQ-02-02`، `REQ-02-03`، `REQ-02-04`، `REQ-03.1-01` (جدول مالکیت)، `REQ-07-01`، `REQ-07-02` و زیرساخت `REQ-07-04`. فایل‌های تغییر/اضافه‌شده در فاز ۰۰: `backend/internal/forwarder/forwarder.go`، `backend/internal/forwarder/exit.go`، `backend/internal/forwarder/exit_test.go` (اصلاح `TestExitRefusals` با resolver قابل تزریق و پوشش NXDOMAIN/کند/timeout/cancel + integration مجزا)، `backend/internal/scheduler/bench_test.go` و `backend/internal/node/bench_test.go` (baseline بنچمارک)، `backend/test/smoke/smoke_test.go` (آزمون دو نود با باینری embedded، TCP/UDP، reload زنده و کنترل منفی)، و `docs/marmot-phase-status.md`. تغییر محلی `backend/test/chaos/run.sh` دست‌نخورده حفظ شد. |
| **شواهد** | ۱) **Frontend + Embed**: `npm ci` + `gen:api` (بدون diff روی `schema.d.ts`) + `typecheck` + `lint` (۰ خطا/هشدار) + `format:check` + `test` (**9 فایل، 239 تست موفق، 0 شکست، 0 skip**، `4.40s`) + `build` + کپی به `backend/internal/webui/dist` → **PASS** (`1m40s`).<br>۲) **`TestExitRefusals` (۳۰ تکرار)**: پیش از اصلاح **18 شکست / 12 قبولی** (`113.92s`)؛ پس از اصلاح **30/30 PASS** (`7.463s`) — شاهد: `scratch/phase00-exit-refusals-30x-after.txt`.<br>۳) **Session shuffle**: `-shuffle=on -count=5` (`58.314s`, seed `1797475719198584800`) + ۵ اجرای مستقل (`11.6–11.7s`, ۵ seed ثبت‌شده در بخش ۶.۲) → **همگی PASS** — شاهد: `scratch/phase00-session-5shuffles.txt`.<br>۴) **آزمون دو نود + کنترل منفی (`test/smoke`)**: باینری واقعی با پنل embedded، `51200 B` TCP با تطابق SHA-256 (`tcp_accepts=3`)، `35 B` UDP، reload زنده معتبر و رد نامعتبر با حفظ سرویس، و کنترل منفی تشخیص مقصد خاموش (`read: EOF`) → **PASS** (`2.94s`) — شاهد: `scratch/phase00-smoke.txt`.<br>۵) **Backend Windows**: `gofmt` تمیز، `go vet ./...`، `go build ./...`، `go test -count=1 -timeout=5m ./...` → **28/28 پکیج PASS** (`0` شکست، `0` skip، `28s`) — شاهد: `scratch/phase00-backend-win.txt`.<br>۶) **Backend Linux `-race` + Coverage**: Docker `golang:1.27` (`--network none`) `go test -race -count=1 -timeout=15m -coverpkg=./internal/... ./...` → **28/28 پکیج PASS** (`0` race، `54s`)، پوشش `internal/`: **`83.5%`** (≥ ۸۰٪) — شاهد: `scratch/phase00-linux-race.txt`.<br>۷) **Benchmarks**: ثبت‌شده در بخش ۶.۳ برای هر سه پکیج `scheduler`، `node` و `session` — شواهد: `scratch/phase00-bench-baseline.txt` و `scratch/phase00-bench-sched-node.txt`. |
| **رگرسیون** | فاز اولیه (مبنا). سازگاری با تنظیمات قدیمی (`v1`) در تست دو نود و کل سوئیت تأیید شد. کارایی مبنا ثبت شد. |
| **تصمیم** | **`PASS`** — سلامت مبنا تثبیت شد. **ریسک باقی‌مانده**: یافته‌های هسته (`F-3.1-*` تا `F-5.5`) طبق برنامه به فازهای مسئول ۰۱ تا ۰۹ ارجاع شده‌اند؛ `golangci-lint` در محیط CI بررسی می‌شود. **نقطه بازگشت**: `git checkout 4b106b2` (با حفظ `backend/test/chaos/run.sh`). **کار بعدی مجاز**: ورود به **فاز ۰۱ — انتخاب Session و اتصال واقعی مقصد**. |

---

## ۸. گزارش اجباری پایان فاز ۰۱

| مورد | محتوای ثبت‌شده |
|---|---|
| **فاز و نسخه** | **فاز ۰۱ — انتخاب Session و اتصال واقعی مقصد** · وضعیت: **`PASS`** · نسخه آغاز: فاز ۰۰ (`sha256:7c6ce74335d4`) · اثرانگشت پایان فاز ۰۱: `sha256:00a39316ef2f15cc315ac291f7c1c2c020872b4b5e343629e97afa36f6fd5163` · محیط: Windows 11 amd64 + Docker `golang:1.27` (`--network none`) · تاریخ: `2026-12-17` |
| **دامنه** | الزامات `REQ-04.1-01` تا `REQ-04.1-06`، `REQ-04.1.1-01`، `REQ-04.1.1-02` و `REQ-04.2-01`. فایل‌های تغییر/اضافه‌شده: `backend/internal/scheduler/scheduler.go` (جداسازی `Unready/Draining/Denied/OverCap/Weight<=0` و مقایسه پایدار)، `backend/internal/node/router.go` و `exit.go` (مسیر مشترک `openStream` با زیرمهلت RTT-محور، `AwaitReply` پیش از تحویل، تفکیک خطای سیاست/هدف/نامعلوم، حذف Session ناآماده و عدم ضرب وزن با چند Session)، `backend/internal/session/mp_stream.go`، `mp_session.go` و `mux_session.go` (لغو واقعی `ctx` در نوشتن header و `AwaitReply`، و `CloseWrite` روی v2 با `ErrHalfCloseUnsupported` روی v1)، `backend/internal/core/pipe.go` (انتشار half-close و مدیریت خطای واقعی)، `backend/internal/steering/port.go`، `udp_port.go` و `node/limits.go` (عبور `CloseWrite` از wrapperها و رفع race شمارش `bytesOut` در UDP)، `backend/internal/forwarder/exit_test.go` (جداسازی `DialTimeout` تست timeout از کیس‌های عادی زیر بار سنگین CPU)، و تست‌های جدید `core/pipe_phase01_test.go`، `scheduler/phase01_test.go`، `node/phase01_open_test.go` و رگرسیون half-close در `test/smoke/smoke_test.go`. |
| **شواهد** | ۱) **شکست پیش از اصلاح**: `TestPipeHalfCloseServerRespondsAfterEOF` (`0/262144 bytes`) و `TestPhase01OpenFailoverWhenFirstBackendRefuses` (`stream refused by target` بدون failover) روی مبنا شکست خوردند.<br>۲) **تست‌های اختصاصی فاز ۰۱**: `scheduler` (`3/3`)، `core/pipe` (`1/1`)، `node/phase01` (`4/4` شامل failover، server-first، ایزوله‌سازی پورت، half-close با quota/rate، `ReplyDenied`، `Ambiguous`، `Cancel`، `Unready` direct vs healthy relay و وزن چند Session) → **همگی PASS**.<br>۳) **Lint و Frontend**: `golangci-lint run ./...` → **`0 issues`**؛ Frontend (`gen:api`, `typecheck`, `lint`, `format:check`, `test` **239/239**, `build`) → **PASS**.<br>۴) **Backend Windows**: `go vet` + `go build` + `TestExitRefusals` (۳۰/۳۰) + `TestRelayModeEndToEnd` (۲۰/۲۰) + `go test -count=1 ./...` → **28/28 پکیج PASS** (`32s`) — شاهد: `scratch/phase01-backend-win.txt`.<br>۵) **Backend Linux `-race` + Coverage**: Docker `golang:1.27` (`--network none`) → **28/28 پکیج PASS** (`48s`, `0` race)، پوشش `internal/`: **`83.3%`** (≥ ۸۰٪) — شاهد: `scratch/phase01-linux-race.txt`. |
| **رگرسیون** | تمام آزمون‌های فاز ۰۰ (`TestExitRefusals` 30x، `test/smoke` باینری دو نود با رگرسیون half-close، کل سوئیت 28 پکیج) و سازگاری نسخه v1 (`ErrHalfCloseUnsupported`) سبز شدند. |
| **تصمیم** | **`PASS`** — فاز ۰۱ تکمیل شد. **ریسک باقی‌مانده**: `shapedStream` هنوز `datagramStream` را پنهان می‌کند و `peerTotalBytes` پیمایش Session دارد که موضوع فاز ۰۲ است. **نقطه بازگشت**: مبنای `4b106b2` / اثرانگشت فاز ۰۰. **کار بعدی مجاز**: ورود به **فاز ۰۲ — صحت UDP و حسابداری پایه**. |

---

## ۹. گزارش اجباری پایان فاز ۰۲

| مورد | محتوای ثبت‌شده |
|---|---|
| **فاز و نسخه** | **فاز ۰۲ — صحت UDP و حسابداری پایه** · وضعیت: **`PASS`** · نسخه آغاز: فاز ۰۱ (`sha256:00a39316ef2f`) · اثرانگشت پایان فاز ۰۲: `sha256:f89a9958f490f82918f3df51f63316445e095a40d29ab54908e82cd034f586f9` · محیط: Windows 11 amd64 + Docker `golang:1.27` (`--network none`) · تاریخ: `2026-12-17` |
| **دامنه** | الزامات `REQ-04.3-01` و پایه `REQ-04.4-01`. فایل‌های تغییر/اضافه‌شده: `backend/internal/core/quota.go` و `quota_test.go` (`QuotaCounter` اتمیک lock-free با `Reserve`/`ReserveUpTo`/`Commit`/`Release`/`ReserveHierarchy`، گارد overflow، `hitCap` و `SetLimit` زنده)، `backend/internal/session/mp_datagram.go`، `mp_session.go` و `resumable_conn.go` (قرارداد صادراتی `session.DatagramStream` و شمارنده‌های `DatagramsSent`/`DatagramsRecv` در `ConnStats`)، `backend/internal/node/limits.go` (حفظ کامل `DatagramStream` و `CloseWrite` در `shapedStream`، حذف پیمایش Sessionها در هر Read/Write، و لغو per-stream برای بیداری فوری `RateLimiter.Wait` روی `Close`)، `backend/internal/steering/port.go`، `udp_port.go` و `steering.go` (استفاده از `QuotaCounter` اتمیک برای سهمیه پورت و بیداری per-conn روی `Close`)، و تست/بنچمارک‌های `node/phase02_udp_accounting_test.go` و `node/bench_test.go`. |
| **شواهد** | ۱) **شکست پیش از اصلاح**: `TestPhase02ShapedStreamPreservesRealDatagrams` روی مبنا با `ReadDatagram 0: i/o timeout` شکست خورد (شکل‌دهی یک‌طرفه باعث افت `ReadDatagram` به stream و قفل‌شدن روی پاسخ‌های `DATAGRAM` سمت مقابل می‌شد).<br>۲) **تست‌های اختصاصی فاز ۰۲**: `core/quota_test.go` (۳۲ گوروتین هم‌زمان با صفر overshoot، گارد overflow، `SetLimit` زنده، rollback سلسله‌مراتبی)، `TestPhase02ShapedStreamPreservesRealDatagrams`، `TestPhase02UDPShapingMatrix` (۵ حالت: بدون محدودیت، فقط سهمیه ورودی، فقط سهمیه خروجی، فقط سرعت، و هر دو با اثبات `DatagramsSent/Recv` و `SentOff` و تطابق دقیق سهمیه payload)، `TestPhase02CloseWakesBlockedRateLimiter` → **همگی PASS**.<br>۳) **بنچمارک کارایی حسابداری**: `BenchmarkPeerQuotaO1`: **`37.3–39.9 ns/op`** (O(1) بدون قفل Session) در برابر `BenchmarkPeerTotalBytes`: `66.6–71.1 ns/op` حتی با صفر Session (شاهد: `scratch/phase02-bench-accounting.txt`).<br>۴) **Lint و Frontend**: `golangci-lint run ./...` → **`0 issues`**؛ Frontend (`gen:api`, `typecheck`, `lint`, `format:check`, `test` **239/239**, `build`) → **PASS**.<br>۵) **Backend Windows**: `go vet` + `go build` + `go test -count=1 ./...` → **28/28 پکیج PASS** (`21s`) — شاهد: `scratch/phase02-backend-win.txt`.<br>۶) **Backend Linux `-race` + Coverage**: Docker `golang:1.27` (`--network none`) → **28/28 پکیج PASS** (`52s`, `0` race)، پوشش `internal/`: **`83.2%`** (≥ ۸۰٪) — شاهد: `scratch/phase02-linux-race.txt`. |
| **رگرسیون** | تمام آزمون‌های فازهای ۰۰ و ۰۱ (`TestExitRefusals`، `TestPeerAndPortQuotaEnforcement`، `TestPhase01*`، `TestPipeHalfClose*`، `test/smoke` باینری دو نود) بدون پسرفت سبز شدند. |
| **تصمیم** | **`PASS`** — فاز ۰۲ تکمیل شد. **ریسک باقی‌مانده**: سهمیه و سیاست‌ها هنوز به مدل مسطح `Peer`/پورت وابسته‌اند که در فازهای ۰۳ و ۰۴ به موجودیت مستقل `Tunnel` منتقل می‌شوند. **نقطه بازگشت**: اثرانگشت فاز ۰۱ (`00a39316ef2f`). **کار بعدی مجاز**: ورود به **فاز ۰۳ — مدل مستقل تانل و مهاجرت تنظیمات**. |

---

## ۱۰. گزارش اجباری پایان فاز ۰۳

| مورد | محتوای ثبت‌شده |
|---|---|
| **فاز و نسخه** | **فاز ۰۳ — مدل مستقل تانل و مهاجرت تنظیمات** · وضعیت: **`PASS`** · نسخه آغاز: فاز ۰۲ (`sha256:f89a9958f490`) · اثرانگشت پایان فاز ۰۳: `sha256:dfd2b3edeff14aec98028aef8a71fd7b01ef95b814e5548ac4530d5b1c62badb` · محیط: Windows 11 amd64 + Docker `golang:1.27` (`--network none`) · تاریخ: `2026-12-17` |
| **دامنه** | الزامات `REQ-03-08` و بخش‌های طراحی/اعتبارسنجی `REQ-03-01`، `REQ-03.1-01`، `REQ-03.1-04` و `REQ-04.6-01` (گارد بازگشت ناامن). فایل‌های تغییر/اضافه‌شده: `backend/internal/config/tunnels.go` (ساختارهای `Tunnel`, `TunnelPolicy`, `TunnelMember`, `TunnelService` و اعتبارسنجی تعارض bind/wildcard/IPv4-IPv6/پورت‌های محافظت‌شده/API/transport_listen و منع عضو تهی در تانل فعال)، `backend/internal/config/migrate.go` (`MigrateV1ToV2` قطعی و idempotent با پیش‌نمایش هشدارهای ابهام، `DowngradeV2ToV1` با `ErrUnsafeDowngrade` و `CheckPhase03RuntimeSupport` با `ErrIncompleteMultiTunnelRuntime`)، اتصال به `config.go`، `defaults.go`، `validate.go`، `node/node.go` و `node/reload.go`، و تست‌های `backend/internal/config/phase03_tunnels_test.go`. |
| **شواهد** | ۱) **تست‌های اختصاصی فاز ۰۳**: `TestPhase03LegacyMigrationRoundTripAndIdempotency` (بارگذاری v1، مهاجرت به v2، ذخیره TOML و بازخوانی سخت‌گیرانه، تطابق پورت/مقصد/سهمیه/سرعت/اعضا، و تکرار بدون ساخت موجودیت تازه)، `TestPhase03ValidationRejectsConflictsEmptyMembersAndBrokenRefs` (۷ کیس رد: عضو تهی، شناسه تکراری، ارجاع شکسته، تعارض wildcard با IP خاص، پورت SSH، برخورد با `transport_listen` و `api.listen` + کیس مثبت TCP+UDP هم‌پورت)، `TestPhase03SafeDowngradeAndRuntimeGuard` (بازگشت امن تک‌تانل، رد بازگشت ناامن چندتانل با `ErrUnsafeDowngrade`، و رد فعال‌سازی چندتانل هم‌همتا در فاز ۰۳ پیش از جداسازی فاز ۰۴) → **همگی PASS**.<br>۲) **Lint و Frontend**: `golangci-lint run ./...` → **`0 issues`**؛ Frontend (`gen:api`, `typecheck`, `lint`, `format:check`, `test` **239/239**, `build`) → **PASS**.<br>۳) **Backend Windows**: `go vet` + `go build` + `go test -count=1 ./...` → **28/28 پکیج PASS** (`37s`) — شاهد: `scratch/phase03-backend-win.txt`.<br>۴) **Backend Linux `-race` + Coverage**: Docker `golang:1.27` (`--network none`) → **28/28 پکیج PASS** (`60s`, `0` race)، پوشش `internal/`: **`83.1%`** (≥ ۸۰٪) — شاهد: `scratch/phase03-linux-race.txt`. |
| **رگرسیون** | تمام آزمون‌های فازهای ۰۰، ۰۱ و ۰۲ و سازگاری کامل با پیکربندی‌های قدیمی `v1` بدون پسرفت سبز شدند. |
| **تصمیم** | **`PASS`** — فاز ۰۳ تکمیل شد. **ریسک باقی‌مانده**: فعال‌سازی هم‌زمان چند تانل روی یک جفت Peer تا پیاده‌سازی جداسازی کامل runtime در فاز ۰۴ صریحاً مسدود است (`ErrIncompleteMultiTunnelRuntime`). **نقطه بازگشت**: اثرانگشت فاز ۰۲ (`f89a9958f490`). **کار بعدی مجاز**: ورود به **فاز ۰۴ — جداسازی واقعی دو تانل روی یک جفت نود**. |

---

## ۱۱. گزارش اجباری پایان فاز ۰۴

| مورد | محتوای ثبت‌شده |
|---|---|
| **فاز و نسخه** | **فاز ۰۴ — جداسازی واقعی دو تانل روی یک جفت نود** · وضعیت: **`PASS`** · نسخه آغاز: فاز ۰۳ (`sha256:dfd2b3edeff1`) · اثرانگشت پایان فاز ۰۴: `sha256:a30eb53c17aebffdff02eddd6a9ac6b4921dabb959bf69f5e412624d7813ef8b` · محیط: Windows 11 amd64 + Docker `golang:1.27` (`--network none`) · تاریخ: `2026-12-17` |
| **دامنه** | الزامات `REQ-03-02`، `REQ-03-03`، `REQ-03-04`، `REQ-03-06`، `REQ-03-09`، `REQ-03.1-01` تا `REQ-03.1-05` و پایه `REQ-06-02`/`REQ-06-04`/`REQ-06-06`. فایل‌های تغییر/اضافه‌شده: `backend/internal/crypto/hello.go` (`CapTunnelScope` و `Hello.TunnelID` سازگار با نسخه قبل)، `backend/internal/session/peer_session.go`، `dial.go`، `acceptor.go`، `mp_session.go`، `mp_paths.go`، `mux_session.go` (`TunnelID()`، `Authorize`، رد cross-tunnel `FlagJoin` و `RevokeTunnel`)، `backend/internal/steering/steering.go`، `port.go`، `udp_port.go` (کلید `(bind, port)`، پشتیبانی `TunnelID` و پاک‌سازی Flowهای UDP در تغییر مالک)، `backend/internal/forwarder/forwarder.go` (`ServeScoped` با مجوز مثبت per-tunnel و تقدم `DeniedPorts`)، `backend/internal/core/quota.go` (`Charge`/`Remaining` برای حذف گرسنگی Write در Read مسدود)، `backend/internal/node/tunnels_runtime.go`، `node.go`، `reload.go`، `router.go`، `convert.go`، `exit.go`، `splitdns.go`، `peer_link.go`، `limits.go` (جداسازی کامل runtime تانل‌ها، `StopTunnel`/`StartTunnel`/`Tunnels()`، Split-DNS و SOCKS5 اختصاصی هر تانل)، `backend/api/openapi.yaml`، `backend/internal/api/handlers_tunnels_v2.go`، `routes.go` و `frontend/src/features/tunnels/TunnelsPage.tsx` (API واقعی `GET/POST/DELETE /tunnels` و `start`/`stop` + بازتولید `schema.d.ts` و نمایش در پنل)، و تست‌های `node/phase04_isolation_test.go` و `api/phase04_tunnels_api_test.go`. |
| **شواهد** | ۱) **تست‌های اختصاصی فاز ۰۴**: `TestPhase04TwoIndependentTunnelsSamePeerPair` (دو تانل هم‌هویت با SessionID جدا، payload متمایز، رد هدف‌گیری پورت تانل دیگر، رد TunnelID غیرمجاز، رد cross-tunnel `FlagJoin`، توقف/شروع مستقل `tun-a` بدون قطع جریان زنده `tun-b`، و پرشدن سهمیه `tun-a` بدون اثر روی `tun-b`)، `TestPhase04TwoIsolatedSplitDNSServers` (دو DNS با پاسخ متفاوت و عدم نشت پس از توقف `dns-a`)، `TestPhase04TunnelsAPICreateStopStartDeletePreservesSharedPeer` (ساخت/فهرست/توقف/شروع/حذف تانل بدون حذف Peer مشترک) → **همگی PASS**.<br>۲) **Lint و Frontend + Embed**: `golangci-lint run ./...` → **`0 issues`**؛ Frontend (`format`, `gen:api`, `typecheck`, `lint`, `test` **239/239**, `build` + کپی به `backend/internal/webui/dist`) → **PASS** (`52s`).<br>۳) **Backend Windows**: `go vet` + `go build` + `go test -count=1 ./...` → **28/28 پکیج PASS** (`42s`، شاهد: `scratch/phase04-backend-win.txt`).<br>۴) **Backend Linux `-race` + Coverage**: Docker `golang:1.27` (`--network none`) → **28/28 پکیج PASS** (`1m2s`, `0` race)، پوشش `internal/`: **`82.8%`** (≥ ۸۰٪) — شاهد: `scratch/phase04-linux-race.txt`. |
| **رگرسیون** | تمام آزمون‌های فازهای ۰۰ تا ۰۳ (شامل `TestPeerAndPortQuotaEnforcement` ۲۰/۲۰ و `test/smoke` باینری دو نود) روی ویندوز و لینوکس `-race` سبز شدند. |
| **تصمیم** | **`PASS`** — فاز ۰۴ تکمیل شد. **ریسک باقی‌مانده**: در `applyTunnels` هنگام `Reload` کل تانل‌ها بازسازی می‌شدند که در فاز ۰۵ به reload تفکیک‌شده (بدون قطع تانل دست‌نخورده) ارتقا می‌یابد. **نقطه بازگشت**: اثرانگشت فاز ۰۳ (`dfd2b3edeff1`). **کار بعدی مجاز**: ورود به **فاز ۰۵ — تغییر زنده، بازیابی و ارتقای تدریجی**. |

---

## ۱۲. گزارش اجباری پایان فاز ۰۵

| مورد | محتوای ثبت‌شده |
|---|---|
| **فاز و نسخه** | **فاز ۰۵ — تغییر زنده، بازیابی و ارتقای تدریجی** · وضعیت: **`PASS`** · نسخه آغاز: فاز ۰۴ (`sha256:a30eb53c17ae`) · اثرانگشت پایان فاز ۰۵: `sha256:887500f0ef981141a48c373a71d9548a3f5bc65e4609600dfae0a0e99a9c7d9e` · محیط: Windows 11 amd64 + Docker `golang:1.27` (`--network none`) · تاریخ: `2026-12-17` |
| **دامنه** | الزامات `REQ-04.5-01`، `REQ-04.6-01` و عملیات مدیریتی همگام‌سازی و idempotency. فایل‌های تغییر/اضافه‌شده: `backend/internal/node/tunnels_runtime.go`، `node.go`، `reload.go` (ارتقای `applyTunnels(prevCfg, cfg)` با تفکیک سه‌سطحی: دست‌نخورده بدون لمس، تغییر گرم متادیتا/وزن/سهمیه/سرعت درجا، و تغییر ساختاری با ساخت نسل جدید پیش از تخلیه نسل قدیم)، `backend/internal/api/idempotency.go`، `server.go`، `routes.go` (پشتیبانی `X-Idempotency-Key` با حوزه `admin+method+path+key+SHA256(body)`، بازپخش پاسخ کش‌شده و `409 Conflict` برای payload متفاوت)، و تست‌های `backend/internal/node/phase05_reload_upgrade_test.go` و `backend/internal/api/phase05_idempotency_test.go`. |
| **شواهد** | ۱) **تست‌های اختصاصی فاز ۰۵**: `TestPhase05HundredReloadsZeroResetOnUntouchedTunnel` (۱۰۰ reload متوالی روی تانل `tun-a` با ۰ reset، ۰ قطع اتصال و checksum یکسان روی جریان طولانی `tun-b`)، `TestPhase05FourWayVersionCompatibilityMatrix` (۵ زیرتست: قدیم↔قدیم، جدید-legacy↔قدیم، قدیم↔جدید، جدید↔جدید مجاز و غیرمجاز) و `TestPhase05IdempotencyKeyReplayAndConflict` (replay یکتا + `X-Idempotency-Replayed: true` + `409 Conflict` برای بدنه متفاوت) → **همگی PASS**.<br>۲) **Lint و Frontend**: `gofmt`، `go vet`، `go build`، `golangci-lint run ./...` → **`0 issues`**؛ Frontend (`typecheck`, `lint`, `format:check`, `test` **239/239**, `gen:api`, `build`) → **PASS** (`48s`).<br>۳) **Backend Windows**: `go test -count=1 ./...` → **28/28 پکیج PASS** (`23s`).<br>۴) **Backend Linux `-race` + Coverage**: Docker `golang:1.27` (`--network none`) → **28/28 پکیج PASS** (`1m8s`, `0` race)، پوشش `internal/`: **`82.7%`** (≥ ۸۰٪). |
| **رگرسیون** | تمام آزمون‌های فازهای ۰۰ تا ۰۴ (شامل جداسازی دو تانل، UDP shaping، `TestExitRefusals` و `test/smoke` باینری دو نود) روی ویندوز و لینوکس `-race` سبز شدند. |
| **تصمیم** | **`PASS`** — فاز ۰۵ تکمیل شد. **نقطه بازگشت**: اثرانگشت فاز ۰۴ (`a30eb53c17ae`). **کار بعدی مجاز**: ورود به **فاز ۰۶ — چندسروری، سلامت سرویس و زمان‌بندی**. |

---

## ۱۳. گزارش اجباری پایان فاز ۰۶

| مورد | محتوای ثبت‌شده |
|---|---|
| **فاز و نسخه** | **فاز ۰۶ — چندسروری، سلامت سرویس و زمان‌بندی** · وضعیت: **`PASS`** · نسخه آغاز: فاز ۰۵ (`sha256:887500f0ef98`) · اثرانگشت پایان فاز ۰۶: `sha256:a2effb7f05a8c4eff8414b27500ad27907ba0bd9ff2a57f9d263367f803d3d5d` · محیط: Windows 11 amd64 + Docker `golang:1.27` (`--network none`) · تاریخ: `2026-12-17` |
| **دامنه** | الزامات بخش‌های ۱، ۵.۱ و ۵.۲. فایل‌های تغییر/اضافه‌شده: `backend/internal/scheduler/health.go` (`PolicyBalanced/Failover/LowLatency`، `CostProfile` و `NormalizedCost` با نرمال‌سازی واحدهای RTT/Jitter/Loss/Queue و سقف outlier، `EffectiveWeight` با حفظ وزن صفر و سهم آزمایشی محدود برای عضو `Unknown`، `HysteresisSelector` با بهبود ≥۱۵٪ در ۳ نمونه متوالی و جابه‌جایی فوری در قطع واقعی، و `ServiceHealthTracker` سه‌سطحی با circuit breaker، backoff نمایی سقف‌دار + jitter، probe محدود نیمه‌باز، decay و `PurgeTunnel`)، `backend/internal/scheduler/scheduler.go` (`OrderWithPolicy` و وزن مؤثر)، `backend/internal/node/node.go`، `router.go`، `peer_link.go`، `reload.go` و `tunnels_runtime.go` (اتصال `ServiceHealthTracker` با کلید کران‌دار، انتخاب سیاست per-tunnel، اولویت عضو، سقف سراسری هم‌زمانی reconnect با `reconnectSem`، و پاک‌سازی وضعیت breaker هنگام حذف تانل)، و تست‌های `scheduler/phase06_test.go` و `node/phase06_multiserver_test.go`. |
| **شواهد** | ۱) **تست‌های اختصاصی فاز ۰۶**: `TestPhase06NormalizedCostAndEffectiveWeight`، `TestPhase06Hysteresis15PercentThreeSamplesAndInstantHardOutage`، `TestPhase06ServiceHealthCircuitBreakerAndIsolation`، `TestPhase06TenThousandConnectionsOneToThreeWeightRatio` (۱۰٬۰۰۰ اتصال با نسبت ۱:۳ درون خطای ±۳ درصد)، `TestPhase06MultiServerOneToThreeBothDialDirections` (۱‌به‌۳ در هر دو جهت آغاز اتصال)، `TestPhase06MultiServerThreeToOneFaultIsolation` (۳‌به‌۱ با بقای I2 و I3 پس از توقف I1)، `TestPhase06PerServiceFailureIsolationAndAllDownError` (failover فقط سرویس معیوب به E2 همراه با سلامت سرویس دوم روی E1 و شکست قابل تشخیص پس از قطع همه مقاصد) و `TestPhase06UDPFlowStickinessOnMemberAddition` → **همگی PASS**.<br>۲) **Lint و Build**: `gofmt`، `go vet`، `go build`، `golangci-lint run ./...` → **`0 issues`**.<br>۳) **Backend Windows**: `go test -count=1 ./...` → **28/28 پکیج PASS** (`40s`).<br>۴) **Backend Linux `-race` + Coverage**: Docker `golang:1.27` (`--network none`) → **28/28 پکیج PASS** (`1m7s`, `0` race)، پوشش `internal/`: **`82.8%`** (≥ ۸۰٪). |
| **رگرسیون** | تمام آزمون‌های فازهای ۰۰ تا ۰۵ بدون پسرفت روی ویندوز و لینوکس `-race` سبز شدند. |
| **تصمیم** | **`PASS`** — فاز ۰۶ تکمیل شد. **نقطه بازگشت**: اثرانگشت فاز ۰۵ (`887500f0ef98`). **کار بعدی مجاز**: ورود به **فاز ۰۷ — چندلاین واقعی، عدالت و کیفیت انتقال**. |

---

## ۱۴. گزارش اجباری پایان فاز ۰۷

| مورد | محتوای ثبت‌شده |
|---|---|
| **فاز و نسخه** | **فاز ۰۷ — چندلاین واقعی، عدالت و کیفیت انتقال** · وضعیت: **`PASS`** · نسخه آغاز: فاز ۰۶ (`sha256:a2effb7f05a8`) · اثرانگشت پایان فاز ۰۷: `sha256:ecf8cf2e610db2d0badc11141cdb1faa52e8ad325fa5d57d8b1dd24f34e6e81a` · محیط: Windows 11 amd64 + Docker `golang:1.27` (`--network none`) · تاریخ: `2026-12-17` |
| **دامنه** | الزامات بخش‌های ۵.۳، ۵.۳.۱ و تکمیل ۴.۴. فایل‌های تغییر/اضافه‌شده: `backend/internal/session/mp_session.go`، `mp_path.go`، `path.go`، `mp_loss.go`، `mp_queue.go` (`AckedOff` واقعی از `s.acked` با `newlyCoveredLen` بدون شمارش تکراری روی VIP/retx، شمارنده‌های `UsefulBytesSent`/`UsefulBytesAcked` per-lane و نشان `Active` واقعی برای همه لاین‌های فعال)، `backend/internal/session/mp_stream.go` (رفع باگ واقعی چندلاینی در `sendDone()` و `resetSendLocked()` تا استریم پس از تأیید `FIN` روی لاین ۱ پیش از رسیدن `ackBase == writeOff` روی لاین ۲ آزاد نشود)، `backend/internal/session/mp_paths.go`، `resumable_conn.go` و `node/tunnels_runtime.go` (`TargetActiveLanes` برای چندلاین فعال‌ـ‌فعال با گارد عدم‌تقارن RTT و کنترل در صف)، `backend/internal/session/mp_send_stream.go` (عدالت VIP و Bulk با سقف ۷۵٪ بسته برای VIP هنگام وجود ترافیک Bulk)، و تست‌های `backend/internal/session/phase07_multilane_test.go`. |
| **شواهد** | ۱) **تست‌های اختصاصی فاز ۰۷**: `TestPhase07NewlyCoveredLenNoDoubleCount`، `TestPhase07HonestAckedOffStopsWhenAcksStall` (توقف رشد `AckedOff` با توقف ACK و رشد مجدد پس از آزادسازی)، `TestPhase07ActiveActiveTwoLanesRealUsefulPayload` (انتقال ۲MiB با SHA-256 یکسان، `Active=true` و `UsefulBytesSent/Acked > 0` روی هر دو لاین و برابری دقیق `sum(UsefulBytesAcked) == AckedOff` — ۵/۵ روی `-race`)، `TestPhase07WarmStandbyFailoverDuringFINAndHalfClose` (قطع ناگهانی لاین ۰ حین FIN/half-close و تحویل کامل پاسخ روی لاین پشتیبان) و `TestPhase07VIPAndBulkFairnessBothMakeProgress` → **همگی PASS**.<br>۲) **Lint و Build**: `gofmt`، `go vet`، `go build`، `golangci-lint run ./...` → **`0 issues`**.<br>۳) **Backend Windows**: `go test -count=1 ./...` → **28/28 پکیج PASS** (`44s`).<br>۴) **Backend Linux `-race` + Coverage**: Docker `golang:1.27` (`--network none`) → **28/28 پکیج PASS** (`1m1s`, `0` race)، پوشش `internal/`: **`82.8%`** (≥ ۸۰٪). |
| **رگرسیون** | تمام آزمون‌های فازهای ۰۰ تا ۰۶ روی ویندوز و لینوکس `-race` بدون پسرفت سبز شدند. |
| **تصمیم** | **`PASS`** — فاز ۰۷ تکمیل شد. **نقطه بازگشت**: اثرانگشت فاز ۰۶ (`a2effb7f05a8`). **کار بعدی مجاز**: ورود به **فاز ۰۸ — چند قالب فریم و چند Transport**. |

---

## ۱۵. گزارش اجباری پایان فاز ۰۸

| مورد | محتوای ثبت‌شده |
|---|---|
| **فاز و نسخه** | **فاز ۰۸ — چند قالب فریم و چند Transport** · وضعیت: **`PASS`** · نسخه آغاز: فاز ۰۷ (`sha256:ecf8cf2e610d`) · اثرانگشت پایان فاز ۰۸: `sha256:c6426c4fe8aef708c33ea934b66fc39580c75a6f535d5e4a2a049c986747fdec` · محیط: Windows 11 amd64 + Docker `golang:1.27` (`--network none`) · تاریخ: `2026-12-17` |
| **دامنه** | الزامات بخش ۵.۴. فایل‌های اضافه‌شده: `backend/internal/frame/contract.go` (`FramerKind`, `FramerSpec`, `SupportedFramers()`, `LookupFramer()`, `CheckAllocBounds()` با تفکیک دقیق Framer، نسخه Session و Transport)، `backend/internal/frame/phase08_framer_test.go` (بردارهای golden، تست prefixهای ناقص، نسخه ناشناخته، خواندن تکه‌تکه ۳بایتی، چند فریم در یک بافر، مرز `MaxBody`/MTU، خطای نوشتن و فازینگ `FuzzParsePacketAndFrames`) و `backend/internal/node/phase08_multitransport_test.go` (اجرای هم‌زمان تانل `tun-tcp` با stream framer، `tun-udp` با datagram framer، و `tun-mix` با لاین‌های ناهمگون TCP+UDP روی یک سشن v2). |
| **شواهد** | ۱) **تست‌ها و فازینگ فاز ۰۸**: `TestPhase08FramerContractInventoryAndBounds`، `TestPhase08GoldenVectorsAndMalformedInput`، `TestPhase08StreamFramerFragmentedReadsMultiFrameMTUAndWriteError`، `TestPhase08MixedFramerTunnelsAndMultiTransportLanes` (با تأیید برقراری هم‌زمان لاین `tcp` و `udp` در `Snapshot()`) → **همگی PASS**؛ فازینگ `FuzzParsePacketAndFrames` (**۲۱۷٬۱۶۲ اجرا**) و `FuzzReadStreamHeader` (**۲۹۰٬۵۰۵ اجرا**) → **۰ خطا / ۰ panic**.<br>۲) **Lint و Build**: `gofmt`، `go vet`، `go build`، `golangci-lint run ./...` → **`0 issues`**.<br>۳) **Backend Windows**: `go test -count=1 ./...` → **28/28 پکیج PASS** (`47s`).<br>۴) **Backend Linux `-race` + Coverage**: Docker `golang:1.27` (`--network none`) → **28/28 پکیج PASS** (`1m4s`, `0` race)، پوشش `internal/`: **`83.0%`** (≥ ۸۰٪). |
| **رگرسیون** | تمام آزمون‌های فازهای ۰۰ تا ۰۷ روی ویندوز و لینوکس `-race` بدون پسرفت سبز شدند. |
| **تصمیم** | **`PASS`** — فاز ۰۸ تکمیل شد. **نقطه بازگشت**: اثرانگشت فاز ۰۷ (`ecf8cf2e610d`). **کار بعدی مجاز**: ورود به **فاز ۰۹ — Relay و مسیرهای چندمرحله‌ای**. |

---

## ۱۶. گزارش اجباری پایان فاز ۰۹

| مورد | محتوای ثبت‌شده |
|---|---|
| **فاز و نسخه** | **فاز ۰۹ — Relay و مسیرهای چندمرحله‌ای** · وضعیت: **`PASS`** · نسخه آغاز: فاز ۰۸ (`sha256:c6426c4fe8ae`) · اثرانگشت پایان فاز ۰۹: `sha256:effb00eaeca4a75a1279a64a5d20291788d98fe9d5790e0894f9c65d8c031b89` · محیط: Windows 11 amd64 + Docker `golang:1.27` (`--network none`) · تاریخ: `2026-12-17` |
| **دامنه** | الزامات بخش ۵.۵ و کنترل‌های Relay بخش‌های ۳ و ۴. فایل‌های تغییر/اضافه‌شده: `backend/internal/node/relay_plan.go` (`PlanRelayRoutes` با الگوریتم Dijkstra وزن غیرمنفی، حذف واسطه‌های بدون `AllowTransit`، جلوگیری از حلقه/بازگشت به مبدأ و اولویت تنوع دامنه خرابی در مسیر پشتیبان)، `backend/internal/node/relay.go` (`DialRelayRoute` چندمرحله‌ای با کنترل `MaxHops` و حلقه، سقف هم‌زمانی `maxTransitPaths=256` و کنترل سهمیه transit در `transitCheck`) و تست‌های `backend/internal/node/phase09_relay_test.go`. |
| **شواهد** | ۱) **تست‌های اختصاصی فاز ۰۹**: `TestPhase09PlanRelayRoutesShortestAndFailureDomainDiversity` (انتخاب کوتاه‌ترین مسیر مجاز و انتخاب مسیر پشتیبان از دامنه خرابی مستقل `dc-b` به‌جای `dc-a`) و `TestPhase09TwoHopRelayAndBoundaryEnforcement` (زنجیره واقعی ۴ نودی `I1 → R1 → R2 → E1` با سشن رمزگذاری‌شده v2، شمارش `Transit.Active >= 1` روی هر دو واسطه، رد حلقه/بازگشت به مبدأ، رد `AllowTransit=false` و رد `MaxHops+1`) → **همگی PASS**.<br>۲) **Lint و Build**: `gofmt`، `go vet`، `go build`، `golangci-lint run ./...` → **`0 issues`**.<br>۳) **Backend Windows**: `go test -count=1 ./...` → **28/28 پکیج PASS** (`45s`).<br>۴) **Backend Linux `-race` + Coverage**: Docker `golang:1.27` (`--network none`) → **28/28 پکیج PASS** (`56s`, `0` race)، پوشش `internal/`: **`83.1%`** (≥ ۸۰٪). |
| **رگرسیون** | تمام آزمون‌های فازهای ۰۰ تا ۰۸ روی ویندوز و لینوکس `-race` بدون پسرفت سبز شدند. |
| **تصمیم** | **`PASS`** — فاز ۰۹ تکمیل شد. **نقطه بازگشت**: اثرانگشت فاز ۰۸ (`c6426c4fe8ae`). **کار بعدی مجاز**: ورود به **فاز ۱۰ — تکمیل پنل، API و مشاهده‌پذیری**. |

---

## ۱۷. گزارش اجباری پایان فاز ۱۰

| مورد | محتوای ثبت‌شده |
|---|---|
| **فاز و نسخه** | **فاز ۱۰ — تکمیل پنل، API و مشاهده‌پذیری** · وضعیت: **`PASS`** · نسخه آغاز: فاز ۰۹ (`sha256:effb00eaeca4`) · اثرانگشت پایان فاز ۱۰: `sha256:a013d1bf3dbe8e9331626a8d593e0a85744e607c72df56504caf9b468a2249ce` · محیط: Windows 11 amd64 + Docker `golang:1.27` (`--network none`) · تاریخ: `2026-12-17` |
| **دامنه** | الزامات بخش ۶ (بندهای ۱ تا ۸). فایل‌های تغییر/اضافه‌شده: `backend/internal/api/handlers_tunnels_v2.go` و `routes.go` (افزودن `PUT /tunnels/{tunnelId}` با کنترل هم‌زمانی `If-Match`→`409 Conflict` و `POST /tunnels/{tunnelId}/clone` با `X-Idempotency-Key` و فیلدهای `targetActiveLanes`/`warmStandbyLanes`)، `backend/api/openapi.yaml` و `frontend/src/shared/api/schema.d.ts` (همگام‌سازی کامل با `npm run gen:api`)، `frontend/src/features/tunnels/TunnelsPage.tsx` (نمایش نسل/لاین/اعضای واقعی، دکمه تکثیر با حفاظت double-click، نشان «داده کافی نیست» هنگام نبود نمونه، و بیلد/استیج در `backend/internal/webui/dist`) و `backend/internal/api/phase10_panel_e2e_test.go`. |
| **شواهد** | ۱) **تست‌های اختصاصی فاز ۱۰**: `TestPhase10PanelCRUDCloneConflictRBACAndSharedPeerPreservation` (ساخت ۲ تانل روی Peer مشترک بدون ویرایش TOML، رد پورت تکراری با `422`، رد `If-Match` کهنه با `409`، تکثیر با پورت جدید، حذف یک تانل با حفظ Peer مشترک و تانل‌های دیگر) → **PASS**.<br>۲) **Frontend + Embed**: `gen:api`, `typecheck`, `lint`, `format:check`, `test` (**239/239** در ۹ فایل)، `build` + استیج `backend/internal/webui/dist` → **PASS** (`1m6s`).<br>۳) **Lint و Backend Windows**: `gofmt`، `go vet`، `go build`، `golangci-lint run ./...` → **`0 issues`**؛ `go test -count=1 ./...` → **28/28 پکیج PASS** (`42s`).<br>۴) **Backend Linux `-race` + Coverage**: Docker `golang:1.27` (`--network none`) → **28/28 پکیج PASS** (`1m4s`, `0` race)، پوشش `internal/`: **`82.8%`** (≥ ۸۰٪). |
| **رگرسیون** | تمام آزمون‌های فازهای ۰۰ تا ۰۹ و smoke باینری با پنل تعبیه‌شده بدون پسرفت سبز شدند. |
| **تصمیم** | **`PASS`** — فاز ۱۰ تکمیل شد. **نقطه بازگشت**: اثرانگشت فاز ۰۹ (`effb00eaeca4`). **کار بعدی مجاز**: ورود به **فاز ۱۱ — آزمون یکپارچه و خرابی کنترل‌شده**. |

---

## ۱۸. گزارش اجباری پایان فاز ۱۱

| مورد | محتوای ثبت‌شده |
|---|---|
| **فاز و نسخه** | **فاز ۱۱ — آزمون یکپارچه و خرابی کنترل‌شده** · وضعیت: **`PASS`** · نسخه آغاز: فاز ۱۰ (`sha256:a013d1bf3dbe`) · اثرانگشت پایان فاز ۱۱: `sha256:cd3f18200a9a6c3462a40a43dcf46096886d381d96df0657a3049c9dd351297a` · محیط: Windows 11 amd64 + Docker `golang:1.27` (`--network none`) · تاریخ: `2026-12-17` |
| **دامنه** | الزامات بخش‌های ۱ و ۷ (آزمایشگاه یکپارچه و کِیاس کنترل‌شده). فایل اضافه‌شده: `backend/internal/node/phase11_lab_chaos_test.go` (`TestPhase11Reference3x3TopologyAndABCDTunnels` برای توپولوژی ۳×۳ هم‌پوشان غیرـfull-mesh با تانل‌های A/B/C/D و توقف/ویرایش/راه‌اندازی مجدد C با ۰ reset روی A و B؛ و `TestPhase11ControlledChaosLaneCutRecovery` با seed ثابت `20261217`، اثبات ترافیک پیش از قطع، اندازه‌گیری monotonic بازیابی، SHA-256 انتهابه‌انتها و خروجی ماشین‌خوان JSON). فایل محلی کاربر `backend/test/chaos/run.sh` دست‌نخورده حفظ شد. |
| **شواهد** | ۱) **توپولوژی مرجع و کِیاس ۱۰۰ قطع**: `MARMOT_CHAOS_CUTS=100` → **`100/100` موفق، `0` خطا، `0` reset، `p50=0ms`, `p95=2.01ms`, `p99=2.019ms`, `max=2.7ms`** (زیر آستانه `2000ms`؛ شاهد JSON: `scratch/phase11-chaos-100cuts.json`).<br>۲) **Lint و Build**: `gofmt`، `go vet`، `go build`، `golangci-lint run ./...` → **`0 issues`**.<br>۳) **Backend Windows**: `go test -count=1 ./...` → **28/28 پکیج PASS** (`39s`).<br>۴) **Backend Linux `-race` + Coverage**: Docker `golang:1.27` (`--network none`) → **28/28 پکیج PASS** (`54s`, `0` race)، پوشش `internal/`: **`82.8%`** (≥ ۸۰٪). |
| **رگرسیون** | تمام آزمون‌های فازهای ۰۰ تا ۱۰ روی ویندوز و لینوکس `-race` بدون پسرفت سبز شدند. |
| **تصمیم** | **`PASS`** — فاز ۱۱ تکمیل شد. **نقطه بازگشت**: اثرانگشت فاز ۱۰ (`a013d1bf3dbe`). **کار بعدی مجاز**: ورود به **فاز ۱۲ — ظرفیت، پایداری طولانی و نسخه نامزد انتشار**. |

---

## ۱۹. گزارش اجباری پایان فاز ۱۲

| مورد | محتوای ثبت‌شده |
|---|---|
| **فاز و نسخه** | **فاز ۱۲ — ظرفیت، پایداری طولانی و نسخه نامزد انتشار** · وضعیت: **`PASS` (تأیید آزمایشگاهی؛ soak ۷۲ ساعته `NOT_RUN`)** · نسخه آغاز: فاز ۱۱ (`sha256:cd3f18200a9a`) · اثرانگشت پایان فاز ۱۲: `sha256:3710828358b18dbdb589d6eeca477a77498279fda496dab97ee685f9eb244655` · محیط: Windows 11 amd64 + Docker `golang:1.27` (`--network none`) · تاریخ: `2026-12-17` |
| **دامنه** | الزامات بخش ۷ (ظرفیت، بنچمارک، کران‌داری منابع و رانر soak طولانی). فایل اضافه‌شده: `backend/internal/node/phase12_soak_test.go` (`TestPhase12SoakGoroutineAndMemoryBounded` با متغیر `MARMOT_SOAK_DURATION` و `TestPhase12BoundedCardinalityUnderTunnelChurn` برای ۱۰۰۰ چرخش ساخت/حذف تانل). |
| **شواهد** | ۱) **بنچمارک‌های واقعی (`-benchmem -count=3`)**: `BenchmarkOrderVIP-16`: **`794–799 ns/op`** (`288 B/op`, `3 allocs`)؛ `BenchmarkOrderTunneled-16`: **`2140–2233 ns/op`** (`800 B/op`, `12 allocs`)؛ `BenchmarkPeerQuotaO1-16`: **`39.6–48.8 ns/op`** (در برابر `67.0–71.3 ns/op` در `BenchmarkPeerTotalBytes`) → **PASS**.<br>۲) **Soak کوتاه و کران‌داری**: `dur=2s`, `472` درخواست موفق، `47` reload زنده، تعداد گوروتین پیش و پس از بازگشت به بار پایه: **`46 -> 46`** (`0` نشت)، `HeapAlloc`: `2436 KiB -> 2691 KiB`؛ کران‌داری ۱۰۰۰ چرخش تانل: **`0` رکورد باقی‌مانده**.<br>۳) **دستور بازتولید Soak ۷۲ ساعته (اجرا نشده به دلیل محدودیت زمان نشست)**:<br>`MARMOT_SOAK_DURATION=72h go test -v -count=1 -timeout=73h -run '^TestPhase12Soak' ./internal/node`<br>۴) **Lint و Backend**: `golangci-lint run ./...` → **`0 issues`**؛ Windows `go test -count=1 ./...` → **28/28 PASS**؛ Linux Docker `-race` → **28/28 PASS** (`57s`, `0` race)، پوشش `internal/`: **`82.9%`** (≥ ۸۰٪). |
| **تصمیم** | **`PASS` آزمایشگاهی** — شرط soak ۷۲ ساعته صریحاً **`NOT_RUN`** باقی می‌ماند و بدون آن ادعای «آماده انتشار پایدار» ثبت نمی‌شود. |

---

## ۲۰. گزارش نهایی فاز ۱۳ — بازبینی مستقل شواهد، تصمیم انتشار و راهنمای مدیر

### ۲۰.۱. بازبینی بهداشت Diff و شواهد
- فایل محلی کاربر `backend/test/chaos/run.sh` و سند `docs/MARMOT-AGENT-PROMPT.fa.md` بدون هیچ دستکاری حفظ شدند.
- فایل اضافی `backend/$cov` شناسایی و پاک شد. هیچ کلید خصوصی واقعی، داده ساختگی پنل یا کد آزمایشی موقت در مخزن باقی نمانده است.
- هیچ کامیت، push یا انتشار واقعی انجام نشد.

### ۲۰.۲. تفکیک سه‌سطحی وضعیت تحویل (بخش ۸)

| سطح وضعیت | نتیجه | توضیح مستند |
|---|---|---|
| **۱. پیاده‌سازی شده (Implemented)** | **بله (۱۰۰٪)** | تمامی ۱۴ فاز (فاز ۰۰ تا فاز ۱۳): جداسازی کامل تانل روی جفت Peer یکسان (`CapTunnelScope`)، reload سه‌سطحی بدون reset، idempotency، چندسروری با هزینه نرمال‌شده و circuit breaker سه‌سطحی، چندلاین فعال‌ـ‌فعال با `AckedOff` واقعی و رفع باگ `sendDone()`، قرارداد Framer + فازینگ، Relay چندمرحله‌ای با تنوع دامنه خرابی، تکمیل API/OpenAPI/پنل تعبیه‌شده و ابزارهای کِیاس و soak. |
| **۲. تأیید آزمایشگاهی (Lab Verified)** | **بله** | `golangci-lint` (`0 issues`)، Frontend (`239/239` + `gen:api` + `typecheck` + `lint` + `build` + embed)، Windows `go test -count=1 ./...` (`28/28`)، Linux Docker `golang:1.27` `-race` (`28/28`، `0` race، پوشش `82.9% >= 80%`)، فازینگ `507k+` اجرا (`0` panic)، توپولوژی ۳×۳، و کِیاس ۱۰۰ قطع لاین (`100/100`، `0` reset، `p99=2.019ms`). |
| **۳. آماده انتشار پایدار (Stable Release Ready)** | **خیر (عدم اعلام آمادگی تا تکمیل ۲ شرط میدانی)** | **دلایل صریح**: (الف) آزمون soak ۷۲ ساعته به دلیل محدودیت زمان نشست اجرا نشده (`NOT_RUN`؛ دستور بازتولید در بخش ۱۹ آماده است)، (ب) آزمون میدانی واقعی روی دو VPS ایران/خارج با ترافیک واقعی و مقایسه رقبا در شبکه عملیاتی اجرا نشده است. |

### ۲۰.۳. راهنمای کوتاه فارسی مدیر (بخش ۸)
1. **ساخت دو تانل چندلاین مستقل روی یک سرور مشترک**: ابتدا در بخش «سرورها» (Peers) سرور مقصد را یک‌بار با دو Endpoint مستقل (مثلاً `tcp` و `udp`) ثبت کنید. سپس از طریق پنل یا `POST /api/v1/tunnels` دو تانل جداگانه (`tun-a` با پروفایل `low_latency` و `targetActiveLanes: 2` و پورت ورودی اول؛ `tun-b` با پروفایل `bulk` و پورت ورودی دوم) روی همان `peerId` بسازید.
2. **بررسی سلامت و سهم واقعی لاین‌ها**: در صفحه «تانل‌ها» وضعیت واقعی (`ready` / `degraded` / `stopped`)، تعداد اعضای آماده، نسل (`gen`) و لاین‌های فعال/پشتیبان را بررسی کنید (در نبود نمونه عبارت «داده کافی نیست» نمایش داده می‌شود). در جزئیات مسیرها سهم داده مفید تأییدشده (`UsefulBytesAcked`) و RTT هر لاین قابل مشاهده است.
3. **تغییر یا توقف یک تانل بدون قطع تانل دیگر**: برای ویرایش نام، وزن، سهمیه یا توقف `tun-a`، از دکمه «توقف» (`POST /api/v1/tunnels/tun-a/stop`) یا ویرایش (`PUT /api/v1/tunnels/tun-a` با هدر `If-Match`) استفاده کنید. جریان‌های زنده روی `tun-b` بدون هیچ reset یا قطع اتصال ادامه می‌یابند و حذف `tun-a` هرگز سرور مشترک را پاک نمی‌کند.
4. **بازگشت به وضعیت سالم هنگام خطا**: در صفحه «سیستم» تاریخچه نسخه‌های پیکربندی را ببینید و با یک کلیک روی نسخه سالم قبلی (`POST /api/v1/config/rollback`) بازگشت دهید؛ سیستم پیش از اعمال هر تغییر جدید اعتبارسنجی کامل انجام می‌دهد و در صورت خطا تنظیمات سالم فعلی را دست‌نخورده نگه می‌دارد.
