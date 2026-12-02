// Package appenv — API server o'qiydigan BARCHA muhit
// o'zgaruvchilarining yagona reyestri.
//
// ┌─ NEGA BU PAKET BOR (bug.md 42, 52, 53, 99-bandlar) ────────────────┐
// Loyihada bir xil xato KAMIDA TO'RT marta takrorlangan: kod
// `os.Getenv("X")` ni o'qiydi, `deploy/docker-compose.prod.yml` ning
// `environment:` ro'yxatida esa `X` yo'q. Docker Compose `.env`
// dagi o'zgaruvchini konteynerga AVTOMATIK uzatmaydi — u faqat
// compose faylining o'zida almashtirish uchun ishlatiladi.
//
// Natija har safar bir xil: lokalda hammasi ishlaydi, production'da
// funksiya JIMGINA o'chadi. Xato xabari yo'q, log yo'q — kod
// shunchaki bo'sh satr oladi va "o'chirilgan" shoxga tushadi.
//
//	R2_*                 → rasmlar konteyner ichida qoldi (har deploy'da yo'qoldi)
//	GOOGLE_MAPS_API_KEY  → panelda "config/maps -> 503"
//	OCTO_*               → karta to'lovi umuman yoqilmagan
//	PUBLIC_API_URL       → Octo callback manzili "/payments/octo/callback"
//	SHADDIY_*, GEMINI_*  → AI va ovozli rejim o'chiq
//
// Compose faylidagi izoh bu tuzoq haqida IKKI MARTA ogohlantiradi va
// baribir takrorlandi. Sabab tizimli: **ro'yxat qo'lda yuritiladi va
// uni hech narsa tekshirmaydi.**
//
// Shuning uchun reyestr shu yerda, KODDA turadi va ikki tomondan
// qulflangan:
//
//  1. `appenv_test.go` manba kodini skanerlab, `os.Getenv("X")`
//     bilan o'qilgan HAR BIR nom shu reyestrda borligini tekshiradi.
//     Yangi o'zgaruvchi qo'shgan odam reyestrni to'ldirmasa, CI
//     yiqiladi.
//  2. O'sha test `deploy/docker-compose.prod.yml` mavjud bo'lsa,
//     `DeployRequired` deb belgilangan har bir nom uning ichida
//     borligini ham tekshiradi.
//
// Va `Report()` server ishga tushganda yo'q o'zgaruvchilarni ULAR
// NIMANI O'CHIRISHI bilan birga logga chiqaradi — ya'ni "jimgina
// o'chgan funksiya" endi jim emas.
// └────────────────────────────────────────────────────────────────────┘
package appenv

import (
	"log/slog"
	"os"
	"sort"
	"strings"
)

// Var — bitta muhit o'zgaruvchisi haqidagi yozuv.
type Var struct {
	// Name — `os.Getenv` ga beriladigan nom.
	Name string

	// Effect — bu o'zgaruvchi BO'LMASA nima ishlamaydi. Log xabarida
	// aynan shu matn ko'rinadi, shuning uchun u "sozlanmagan" emas,
	// FUNKSIYA tilida yozilishi kerak.
	Effect string

	// ProdRequired — production'da yo'qligi server ishga tushishini
	// TO'XTATADI (kod o'zi `os.Exit(1)` qiladi). Bu yerda faqat
	// hujjat sifatida belgilanadi.
	ProdRequired bool

	// DeployRequired — `deploy/docker-compose.prod.yml` ning
	// `environment:` ro'yxatida SANAB CHIQILGAN bo'lishi shart.
	//
	// `false` bo'lgan yagona holat — o'zgaruvchi faqat DEV uchun
	// (masalan `OCTO_TRUST_CALLBACK_DEV`) yoki compose'da boshqa
	// mexanizm bilan beriladi.
	DeployRequired bool

	// Alternatives — shu o'zgaruvchi o'rniga ishlaydigan boshqa nomlar
	// (masalan eski nom moslik uchun). Ulardan biri o'rnatilgan bo'lsa
	// o'zgaruvchi "yo'q" deb log'ga YOZILMAYDI — aks holda ishlab turgan
	// funksiya haqida yolg'on ogohlantirish chiqardi (audit 480:
	// PAYMENT_RETURN_URL yo'q, lekin OCTO_RETURN_URL bor edi).
	Alternatives []string

	// ToolOnly — faqat `cmd/` dagi bir martalik vosita o'qiydi (masalan
	// `cmd/migrateshop`), API server EMAS: server ishga tushganda yo'qligi
	// haqida ogohlantirilmaydi va compose'ga kirmaydi.
	ToolOnly bool

	// Default — yo'qligi NOSOZLIK EMAS: kod to'g'ri standart qiymatni
	// oladi yoki funksiya ataylab xavfsiz holatda o'chiq (TEST_OTP, QA_*,
	// faqat-dev bayroqlar). Production'da bular bitta INFO qatorga
	// yig'iladi, WARN emas (ONDEXECOSY-552): 2026-11-30 da startda 49 ta
	// WARN chiqardi va haqiqiy kamchiliklar (ADMIN_ALLOWED_CIDRS,
	// SMTP_FROM) shu shovqin ichida ko'rinmay qolardi.
	Default bool
}

// Registry — API server o'qiydigan barcha o'zgaruvchilar.
//
// Tartib: mavzular bo'yicha, compose faylining tuzilishiga mos —
// ikkalasini yonma-yon solishtirish oson bo'lsin.
var Registry = []Var{
	// ---------- Asosiy ----------
	{Name: "APP_ENV", Effect: "dev rejim yoqilmaydi (production standarti)", DeployRequired: true},
	{Name: "JWT_SECRET", Effect: "server ishga tushmaydi", ProdRequired: true, DeployRequired: true},
	{Name: "ALLOWED_ORIGINS", Effect: "server ishga tushmaydi", ProdRequired: true, DeployRequired: true},
	{Name: "TRUSTED_PROXIES", Effect: "IP cheklovlari proksi ortida NOTO'G'RI ishlaydi (bug.md 18-band)", DeployRequired: true},
	// ---------- Markaziy sessiya (A2, internal/identity) ----------
	// A2 da ixtiyoriy (bo'lmasa /v2/auth/* 503); A3 dan production'da MAJBURIY
	// va DeployRequired bo'ladi.
	{Name: "AUTH_SIGNING_KEY_FILE", Effect: "markaziy sessiya O'CHIQ: /v2/auth/* va JWKS 503 (yangi kirish ishlamaydi)", Alternatives: []string{"AUTH_KMS"}},
	{Name: "AUTH_PREVIOUS_KEY_FILES", Effect: "kalit rotatsiyasidan keyin eski kalit bilan imzolangan tokenlar darhol rad etiladi", Alternatives: []string{"AUTH_KMS"}},
	{Name: "AUTH_PLATFORM_KEY_FILE", Effect: "admin markaziy kirishi (A6) O'CHIQ: admin faqat eski kirish bilan", DeployRequired: true, Alternatives: []string{"AUTH_KMS"}},
	{Name: "AUTH_PLATFORM_PREVIOUS_KEY_FILES", Effect: "platform kaliti rotatsiyasidan keyin eski admin tokenlari darhol rad etiladi", Alternatives: []string{"AUTH_KMS"}},
	// SSO-KMS: kalitlar OpenBao Transit'da (deploy/openbao/README.md). Berilsa
	// AUTH_*_KEY_FILE va SECRETS_ENC_KEY KERAK EMAS.
	{Name: "AUTH_KMS", Effect: "imzolash kalitlari DISKDAGI faylda (KMS yo'q) — server buzilsa kalit olib ketiladi"},
	{Name: "VAULT_ADDR", Effect: "AUTH_KMS=openbao bilan: KMS'ga ulanib bo'lmaydi, markaziy sessiya O'CHIQ"},
	{Name: "VAULT_ROLE_ID", Effect: "AUTH_KMS=openbao bilan: AppRole kirishi yo'q, markaziy sessiya O'CHIQ"},
	{Name: "VAULT_SECRET_ID_FILE", Effect: "AUTH_KMS=openbao bilan: AppRole kirishi yo'q, markaziy sessiya O'CHIQ"},
	{Name: "VAULT_TOKEN_FILE", Effect: "faqat dev: statik OpenBao tokeni (prod'da AppRole)", Default: true},
	{Name: "VAULT_CACERT", Effect: "OpenBao TLS o'z CA bilan bo'lsa tekshirib bo'lmaydi", Default: true},
	{Name: "VAULT_TRANSIT_MOUNT", Effect: "Transit standart 'transit' yo'lida qidiriladi", Default: true},
	{Name: "AUTH_KMS_SIGNING_KEY", Effect: "asosiy kalit nomi standart 'ondex-identity'", Default: true},
	{Name: "AUTH_KMS_PLATFORM_KEY", Effect: "admin kaliti nomi standart 'ondex-platform'", Default: true},
	{Name: "AUTH_KMS_DERIVE_KEY", Effect: "yordamchi sirlar HMAC kaliti nomi standart 'ondex-derive'", Default: true},
	{Name: "AUTH_KMS_PUBLISH_DELAY", Effect: "rotatsiyada yangi kalit 15 daqiqadan keyin imzoga o'tadi (standart)", Default: true},
	{Name: "SECRETS_ENC_KEY_WRAPPED", Effect: "SECRETS_ENC_KEY ochiq holda env'dan o'qiladi (KMS bilan o'ralmagan)"},
	{Name: "SECRETS_KMS_KEY", Effect: "o'ralgan kalit Transit'dagi 'ondex-secrets' bilan ochiladi (standart)", Default: true},
	{Name: "WEBAUTHN_RP_ID", Effect: "RP ID issuer'ning registrable domenidan olinadi (passport.ondex.uz -> ondex.uz) — standart holat to'g'ri", Default: true},
	{Name: "WEBAUTHN_ORIGINS", Effect: "passkey ruxsat etilgan origin faqat issuer origin'i", Default: true},
	// PK-1: native ilovalar (assetlinks.json / apple-app-site-association).
	{Name: "PASSKEY_ANDROID_APPS", Effect: "standart ro'yxat ishlatiladi (OnDexPro, OnDexGO, mijoz — release imzosi, cmd/api defaultAndroidApps); Play App Signing'ga o'tilsa shu yerga Play kaliti qo'shilsin", Default: true},
	{Name: "PASSKEY_APPLE_APP_IDS", Effect: "iOS ilovalarda passkey ishlamaydi — 'TEAMID.bundle.id,...'", Default: true},
	{Name: "PPROF_ADDR", Effect: "profiler o'chiq (faqat loopback, masalan 127.0.0.1:6060; yuklama testida yoqiladi)", Default: true},
	{Name: "METRICS_ADDR", Effect: "Prometheus metrikasi o'chiq — endpoint vaqti/xatolari kuzatilmaydi (prod: :9464, faqat monitoring tarmog'i)"},
	// Vertikal masshtab (kit/runtimex, MM-2.2): bo'sh bo'lsa CPU/cgroup'dan hisoblanadi.
	{Name: "GOMEMLIMIT", Effect: "Go xotira chegarasi konteyner cgroup chegarasining 90% i (chegarasiz konteynerda yo'q)", Default: true},
	{Name: "DB_MAX_CONNS", Effect: "Postgres pool chegarasi 4 x CPU, [20, 60] (DSN pool_max_conns ustun)", Default: true},
	{Name: "OUTBOX_WORKERS", Effect: "outbox parallel handlerlari 2 x CPU", Default: true},
	{Name: "OUTBOX_MAX_ATTEMPTS", Effect: "outbox hodisasi 12 urinishdan keyin dead (~2.5 soat)", Default: true},
	{Name: "ADMIN_ALLOWED_CIDRS", Effect: "admin kirishi va admin API har qanday tarmoqdan ochiq (TOTP + parol + kod baribir talab qilinadi)"},
	{Name: "AUTH_ISSUER", Effect: "token `iss` qiymati PUBLIC_API_URL dan olinadi", Default: true},
	// Faqat DEV: `ondex run` API logini faylga ham yozadi (o'lchov/tahlil).
	// Prod'da Docker loglari stdout'dan olinadi — compose'ga qo'shilmaydi.
	{Name: "API_LOG_FILE", Effect: "log faqat konsolga yoziladi (faylga saqlanmaydi)", Default: true},

	// ---------- Manzillar ----------
	// ┌─ IKKI O'XSHASH NOM ───────────────────────────────────────────┐
	// `PUBLIC_BASE_URL` — Telegram "qaytish" havolasi uchun.
	// `PUBLIC_API_URL`  — Octo to'lov callback'i uchun.
	// Compose'da birinchisi BOR edi, ikkinchisi YO'Q — va aynan
	// ikkinchisi pul oqimida turadi (bug.md 42-band).
	// └───────────────────────────────────────────────────────────────┘
	{Name: "PUBLIC_BASE_URL", Effect: "Telegram orqali kirish havolasi buziladi", DeployRequired: true},
	{Name: "PUBLIC_API_URL", Effect: "KARTA TO'LOVI O'LIK: Octo callback'i hech qachon kelmaydi, buyurtma 30 daqiqadan keyin bekor bo'ladi", DeployRequired: true},
	{Name: "WEB_PUBLIC_BASE_URL", Effect: "brauzerdan Telegram bilan kirish yakunlanmaydi", DeployRequired: true},

	// ---------- Ma'lumot omborlari ----------
	{Name: "DATABASE_URL", Effect: "server ishga tushmaydi", ProdRequired: true, DeployRequired: true},
	{Name: "REDIS_ADDR", Effect: "kesh va tezlik cheklovi o'chadi", DeployRequired: true},
	{Name: "REDIS_PASSWORD", Effect: "Redis'ga ulanib bo'lmaydi", DeployRequired: true},
	{Name: "MONGODB_URI", Effect: "server ishga tushmaydi (katalog faqat Mongo'da)", ProdRequired: true, DeployRequired: true},
	{Name: "MONGODB_DB", Effect: "standart baza nomi ishlatiladi", DeployRequired: true, Default: true},
	// Faqat cmd/migrateshop (ShoxPos Mongo -> shop, bir martalik ko'chirish).
	{Name: "SHOXPOS_MONGO_URI", Effect: "migrateshop ishlamaydi (ShoxPos Mongo manzili)", ToolOnly: true},
	{Name: "SHOXPOS_MONGO_DB", Effect: "migrateshop ishlamaydi (ShoxPos baza nomi)", ToolOnly: true},
	// Faqat cmd/planesync (Plane avtomatikasi, ONDEXECOSY-505): CI va server cron.
	{Name: "PLANE_API_KEY", Effect: "planesync ishlamaydi (Plane API kaliti)", ToolOnly: true},
	{Name: "PLANE_API_KEY_FILE", Effect: "planesync kalitni fayldan o'qiy olmaydi", ToolOnly: true},

	// ---------- Media (R2) ----------
	{Name: "R2_BUCKET", Effect: "server ishga tushmaydi (media ombori yo'q)", ProdRequired: true, DeployRequired: true},
	{Name: "R2_ACCOUNT_ID", Effect: "R2 sozlanmaydi", DeployRequired: true},
	{Name: "R2_ACCESS_KEY_ID", Effect: "R2 sozlanmaydi", DeployRequired: true},
	{Name: "R2_SECRET_ACCESS_KEY", Effect: "R2 sozlanmaydi", DeployRequired: true},
	{Name: "R2_PUBLIC_URL", Effect: "R2 sozlanmaydi", DeployRequired: true},
	// Ixtiyoriy: rasm domeni almashtirilganda ESKI ochiq domenlar (vergul bilan).
	// Bo'sh bo'lsa faqat R2_PUBLIC_URL tan olinadi.
	{Name: "R2_LEGACY_PUBLIC_URLS", Effect: "eski ochiq domenli rasm/maket manzillari tan olinmaydi"},
	// 3D maketlar uchun ALOHIDA, ommaviy BO'LMAGAN bucket. Bo'sh
	// bo'lsa maket ommaviy bucket'dan beriladi — havola faqat kirgan
	// foydalanuvchiga ko'rsatiladi, lekin muddatsiz bo'ladi.
	{Name: "R2_SCENES_BUCKET", Effect: "3D maket ommaviy bucket'dan, MUDDATSIZ havola bilan beriladi", DeployRequired: true},
	// Ixtiyoriy: maketlar uchun ALOHIDA, faqat-o'qish tokeni. Berilmasa
	// rasmlar tokeni ishlatiladi — u ishlaydi, lekin yozish huquqiga
	// ham ega (eng kam huquq tamoyiliga zid).
	{Name: "R2_SCENES_ACCESS_KEY_ID", Effect: "maket uchun rasmlar tokeni ishlatiladi (yozish huquqi bilan)", DeployRequired: true},
	{Name: "R2_SCENES_SECRET_ACCESS_KEY", Effect: "maket uchun rasmlar tokeni ishlatiladi (yozish huquqi bilan)", DeployRequired: true},

	// ---------- Push (FCM) ----------
	{Name: "FIREBASE_SERVICE_ACCOUNT_FILE", Effect: "push bildirishnomalar o'chadi", DeployRequired: true, Alternatives: []string{"FIREBASE_SERVICE_ACCOUNT_JSON"}},
	{Name: "FIREBASE_SERVICE_ACCOUNT_JSON", Effect: "push uchun muqobil manba (FILE afzal)", DeployRequired: false, Alternatives: []string{"FIREBASE_SERVICE_ACCOUNT_FILE"}},
	{Name: "FIREBASE_PROJECT_ID", Effect: "push bildirishnomalar o'chadi", DeployRequired: true},

	// ---------- Telegram ----------
	{Name: "TELEGRAM_BOT_TOKEN", Effect: "Telegram orqali kirish va bot bildirishnomalari o'chadi", DeployRequired: true},
	{Name: "TELEGRAM_MINIAPP_SHORT_NAME", Effect: "stol QR havolalari standart nomga tushadi", DeployRequired: true, Default: true},

	// ---------- Email ----------
	{Name: "SMTP_HOST", Effect: "email yuborilmaydi", DeployRequired: true},
	{Name: "SMTP_PORT", Effect: "standart port ishlatiladi", DeployRequired: true, Default: true},
	{Name: "SMTP_USERNAME", Effect: "email yuborilmaydi", DeployRequired: true},
	{Name: "SMTP_PASSWORD", Effect: "email yuborilmaydi", DeployRequired: true},
	// SMTP_FROM yo'q bo'lsa kod SMTP_USERNAME ga tushadi, u esa
	// Resend'da aynan "resend" — email manzili EMAS. Natijada
	// `From: OnDex <resend>` yaroqsiz bo'ladi va xatlar rad etiladi.
	{Name: "SMTP_FROM", Effect: "jo'natuvchi manzili YAROQSIZ bo'ladi va xatlar rad etiladi/spamga tushadi", DeployRequired: true},
	{Name: "SMTP_FROM_NAME", Effect: "jo'natuvchi nomi ko'rsatilmaydi", DeployRequired: true},
	{Name: "EMAIL_LOGIN_ENABLED", Effect: "email bilan kirish o'chiq qoladi", DeployRequired: true},

	// ---------- Xarita va geo ----------
	{Name: "GOOGLE_MAPS_API_KEY", Effect: "panelda xarita ochilmaydi (/config/maps → 503)", DeployRequired: true},
	{Name: "GOOGLE_GEOCODING_API_KEY", Effect: "manzil aniqlash va masofa hisobi o'chadi", DeployRequired: true},
	{Name: "YANDEX_GEOCODER_API_KEY", Effect: "manzil aniqlash faqat Google'ga tayanadi", DeployRequired: true},
	{Name: "DGIS_API_KEY", Effect: "manzil aniqlash faqat Google'ga tayanadi", DeployRequired: true},
	// `GOOGLE_MAP=false` — hamma joyda OnDexMap (Google faqat zaxira). Bo'sh/
	// tushunarsiz qiymat Google'ni beradi, shuning uchun yo'q bo'lishi hech
	// narsani buzmaydi, faqat almashtirish imkoni yo'qoladi.
	{Name: "GOOGLE_MAP", Effect: "xarita manbasini almashtirib bo'lmaydi: doim Google (OnDexMap yoqilmaydi)", DeployRequired: true},
	{Name: "ONDEXMAP_API_URL", Effect: "standart OnDexMap manzili (https://maps.ondex.uz) ishlatiladi", Default: true},

	// ---------- SMS ----------
	{Name: "ESKIZ_EMAIL", Effect: "SMS yuborilmaydi — OTP kodlar LOGGA tushadi (bug.md 47-band)", DeployRequired: true},
	{Name: "ESKIZ_PASSWORD", Effect: "SMS yuborilmaydi", DeployRequired: true},
	{Name: "ESKIZ_FROM", Effect: "SMS sinov jo'natuvchisidan ketadi", DeployRequired: true},
	// `ESKIZ_ENABLED=false` — SMS kanalini ATAYLAB o'chirish. Busiz
	// production'da `ESKIZ_*` sozlanmagan bo'lsa server to'xtaydi
	// (47-band). Diqqat: bu o'zgaruvchi `parseEnvBool` orqali
	// o'qiladi, ya'ni manba skaneri (`appenv_test.go`) uni `os.Getenv`
	// literali sifatida TOPMAYDI — qo'lda qo'shildi.
	{Name: "ESKIZ_ENABLED", Effect: "SMS kanali yoqiq; `false` bo'lsa kod faqat Telegram/Firebase orqali ketadi", DeployRequired: true},
	{Name: "ESKIZ_BASE_URL", Effect: "standart Eskiz manzili ishlatiladi", DeployRequired: true, Default: true},
	// `TEST_OTP=true` — do'kon sharhlovchisi uchun sobit OTP'li test
	// akkaunti (`internal/users/test_login.go`). Bo'sh = O'CHIQ, ya'ni
	// "yo'q" bo'lishi XAVFSIZ standart. Compose'da SANALGAN bo'lishi
	// shart: busiz `.env` ga yozilgan `true` konteynerga yetmaydi va
	// sharhlovchi jimgina kira olmaydi. `parseEnvBool` orqali o'qiladi —
	// manba skaneri uni topmaydi, qo'lda qo'shildi.
	{Name: "TEST_OTP", Effect: "test akkaunti (sobit OTP) o'chiq — xavfsiz standart", DeployRequired: true, Default: true},
	// TEST_OTP_CODE — test akkauntlarining MAXFIY kodi (production'da majburiy,
	// ommaviy standart qabul qilinmaydi — audit 480).
	{Name: "TEST_OTP_CODE", Effect: "TEST_OTP yoqilgan bo'lsa ham test akkauntlari production'da ishlamaydi", DeployRequired: true, Default: true},
	// Shaddiy QA agenti (ONDEXECOSY-509, users/qa_login.go): ikkalasi ham
	// bo'lsagina QA raqamlarining kodi QA qutisiga tushadi.
	{Name: "QA_PHONES", Effect: "QA agenti kirishi o'chiq — xavfsiz standart", DeployRequired: true, Default: true},
	{Name: "QA_KEY_SHA256", Effect: "QA qutisi endpointi (GET /v2/qa/otp) o'chiq", DeployRequired: true, Default: true},
	{Name: "QA_RESTAURANTS", Effect: "QA sandbox o'chiq — test restoranlari hammaga ko'rinadi", DeployRequired: true, Default: true},
	// ONDEXECOSY-521: Shaddiy admin akkaunti (QA_PHONES ichida, faqat o'qiydi).
	{Name: "QA_ADMIN_PHONE", Effect: "Shaddiy admin panelni sinay olmaydi (QA admin yo'q)", DeployRequired: true, Default: true},

	// ---------- To'lov (Octo) ----------
	{Name: "OCTO_SHOP_ID", Effect: "karta orqali to'lov O'CHIQ — faqat naqd", DeployRequired: true},
	{Name: "OCTO_SECRET", Effect: "karta orqali to'lov o'chiq", DeployRequired: true},
	{Name: "OCTO_SIGNATURE_KEY", Effect: "callback imzosi o'rniga to'lov holati har safar Octo API'dan so'raladi (xavfsiz; API javob bermasa to'lov qo'lda ko'rib chiqishga tushadi)", DeployRequired: true, Default: true},
	{Name: "OCTO_TEST", Effect: "to'lov SINOV rejimida qoladi — haqiqiy pul olinmaydi (bug.md 43-band)", DeployRequired: true},
	{Name: "OCTO_RETURN_URL", Effect: "to'lovdan keyin mijoz ilovaga qaytmaydi", DeployRequired: true, Alternatives: []string{"PAYMENT_RETURN_URL"}},
	// FAQAT DEV: production'da bu bayroq YOQILMASLIGI kerak, shuning
	// uchun compose'da ataylab yo'q.
	{Name: "OCTO_TRUST_CALLBACK_DEV", Effect: "faqat dev: imzosiz callback qabul qilinadi", DeployRequired: false, Default: true},

	// ---------- To'lov (Multicard / Rahmat) ----------
	//
	// Bular OnDex'ning PLATFORMA kalitlari, restoranniki emas: har
	// restoran alohida `store_id` bilan ajratiladi (`multicard_store_id`).
	{Name: "MULTICARD_BASE_URL", Effect: "Moliya bo'limi O'CHIQ — tushum reestri ko'rinmaydi", DeployRequired: true},
	{Name: "MULTICARD_APPLICATION_ID", Effect: "Moliya bo'limi o'chiq", DeployRequired: true},
	{Name: "MULTICARD_SECRET", Effect: "Moliya bo'limi o'chiq", DeployRequired: true},
	// Restoran O'Z to'lov kalitlarini kiritganda ular shu kalit bilan
	// shifrlanadi. Yo'q bo'lsa "hisobni ulash" tugmasi umuman
	// ishlamaydi — sirni ochiq matnda saqlashdan ko'ra shunisi to'g'ri.
	{Name: "SECRETS_ENC_KEY", Effect: "restoran o'z to'lov hisobini ULAY OLMAYDI (kalitlarni shifrlab bo'lmaydi)", DeployRequired: true, Alternatives: []string{"SECRETS_ENC_KEY_WRAPPED"}},
	// To'lovdan keyin mijoz qaytariladigan manzil — provayderdan
	// mustaqil nom. Eski `OCTO_RETURN_URL` moslik uchun qoladi.
	{Name: "PAYMENT_RETURN_URL", Effect: "to'lovdan keyin mijoz to'lov sahifasida qolib ketadi", DeployRequired: true, Alternatives: []string{"OCTO_RETURN_URL"}},
	//
	// `MULTICARD_LIVE` va `MULTICARD_STORE_ID` bu ro'yxatda ATAYIN yo'q:
	// ular faqat `payments/multicard/live_test.go` da o'qiladi, serverga
	// aloqasi yo'q. Reyestr ishlab chiqarish kodi o'qiydigan nomlarni
	// sanaydi (`TestRegistryHasNoStaleEntries` shuni qulflaydi).

	// ---------- AI (Shaddiy + Gemini) ----------
	{Name: "SHADDIY_AI_URL", Effect: "AI yordamchisi BUTUNLAY o'chiq (/ai/* → 503)", DeployRequired: true},
	{Name: "SHADDIY_API_KEY", Effect: "AI yordamchisi butunlay o'chiq", DeployRequired: true},
	{Name: "GEMINI_API_KEY", Effect: "ovozli rejim o'chiq", DeployRequired: true},
	{Name: "GEMINI_LIVE_MODEL", Effect: "standart Gemini modeli ishlatiladi", DeployRequired: true, Default: true},
	// Kuryerning ovozli yo'l ko'rsatishi (`internal/voice`). Bo'sh — egasi
	// tanlagan standart: gemini-2.5-flash-preview-tts, "Kore".
	{Name: "GEMINI_TTS_MODEL", Effect: "ovozli yo'l ko'rsatishda standart TTS modeli ishlatiladi", Default: true},
	{Name: "GEMINI_TTS_VOICE", Effect: "ovozli yo'l ko'rsatishda standart ovoz (Kore) ishlatiladi", Default: true},

	// ---------- OnDex OIDC provayderi (A4c, `internal/identity/oidc.go`) ----------
	{Name: "OIDC_MERCHANT_WEB_SECRET", Effect: "Merchant web (ShoxPos) OnDex OIDC orqali kira olmaydi (/v2/oauth/* → 503)", DeployRequired: true},
	{Name: "OIDC_MERCHANT_WEB_REDIRECT_URIS", Effect: "OIDC yoqilmaydi (ruxsat etilgan qaytish manzili yo'q)", DeployRequired: true},
	{Name: "OIDC_MERCHANT_WEB_POST_LOGOUT_URIS", Effect: "chiqishdan keyin ilovaga qaytarilmaydi (OnDex sahifasida qoladi)"},
	{Name: "OIDC_MERCHANT_WEB_BACKCHANNEL_URI", Effect: "markazda yopilgan sessiya ShoxPos'da darhol emas, keyingi refresh'da (≤10 daqiqa) tugaydi"},

	// ---------- Merchant web panel BFF (RS-7, `httpapi/panelweb_bff.go`) ----------
	{Name: "PANEL_WEB_ORIGIN", Effect: "web panel manbasi https://merchant.ondex.uz deb olinadi (boshqa domendan ishlatilsa CSRF tekshiruvi 403 beradi)", Default: true},
	{Name: "ADMIN_WEB_ORIGIN", Effect: "admin web panel manbasi https://admin.ondex.uz deb olinadi (boshqa domendan ishlatilsa CSRF tekshiruvi 403 beradi)", Default: true},
	{Name: "ONDEXMAP_ADMIN_URL", Effect: "admin web OnDexMap proksisi https://maps.ondex.uz/admin ga ulanadi", Default: true},

	// ---------- Yagona kirish (SSO, `internal/sso`) ----------
	{Name: "QURT_POS_WEBHOOK_URL", Effect: "qurt buyurtmasi do'kon panelida jonli signalsiz qoladi (panel davriy so'raydi)"},
	{Name: "QURT_POS_WEBHOOK_SECRET", Effect: "qurt buyurtmasi do'kon panelida jonli signalsiz qoladi (panel davriy so'raydi)"},
	{Name: "QURT_DELIVERY_DAYS", Effect: "qurt reys kunlari standart (seshanba va juma) bo'ladi", Default: true},
	{Name: "QURT_ORDER_CUTOFF_HOUR", Effect: "qurt buyurtma qabul qilish muddati standart (reysdan bir kun oldin 18:00) bo'ladi", Default: true},
	{Name: "QURT_NEW_ORDER_TTL_HOURS", Effect: "do'kon qabul qilmagan qurt buyurtmasi standart 24 soatdan keyin avtomatik bekor qilinadi (1..168)", Default: true},

	// ---------- 3D model (Tripo) ----------
	{Name: "TRIPO_API_KEY", Effect: "rasmdan 3D model yaratish o'chiq (endpointlar 503)", DeployRequired: true},
	{Name: "TRIPO_BASE_URL", Effect: "standart Tripo manzili ishlatiladi", DeployRequired: true, Default: true},
	{Name: "TRIPO_MODEL_VERSION", Effect: "standart model versiyasi ishlatiladi", DeployRequired: true, Default: true},

	// ---------- Qidiruv (MeiliSearch) ----------
	// Ikkalasi ham FAQAT DEV: hozircha `docker-compose.yml`da (lokal
	// dev) turibdi, `deploy/docker-compose.prod.yml`da YO'Q. Production
	// ishga tushirilganda shu ikkovi ham compose'ga qo'shiladi va
	// `DeployRequired: true` ga o'zgartiriladi.
	{Name: "MEILI_HOST", Effect: "tezkor qidiruv o'chiq — eski Mongo substring skaneri ishlatiladi", DeployRequired: false},
	{Name: "MEILI_API_KEY", Effect: "MeiliSearch'ga master-key'siz so'raladi (faqat lokal, 127.0.0.1 portida xavfsiz)", DeployRequired: false, Default: true},

	// ---------- Boshqaruv ----------
	{Name: "BOOTSTRAP_ADMIN_PHONE", Effect: "yangi bazada hech kim ADMIN bo'la olmaydi", DeployRequired: true},
	{Name: "ARGON_MAX_CONCURRENCY", Effect: "parol xeshlash cheklovi standart qiymatda", DeployRequired: true, Default: true},
}

// set — o'zgaruvchining o'zi yoki muqobil nomlaridan biri o'rnatilganmi.
func (v Var) set() bool {
	for _, n := range append([]string{v.Name}, v.Alternatives...) {
		if strings.TrimSpace(os.Getenv(n)) != "" {
			return true
		}
	}
	return false
}

// Missing — hozir o'rnatilmagan (bo'sh) o'zgaruvchilar.
func Missing() []Var {
	var out []Var
	for _, v := range Registry {
		if !v.ToolOnly && !v.set() {
			out = append(out, v)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// Report — server ishga tushganda yo'q o'zgaruvchilarni ULAR NIMANI
// O'CHIRISHI bilan birga logga chiqaradi.
//
// Dev'da bu shovqin bo'lardi (u yerda ko'p narsa ataylab yo'q),
// shuning uchun faqat production'da to'liq chiqadi.
func Report(devMode bool) {
	missing := Missing()
	if len(missing) == 0 {
		slog.Info("muhit: barcha ma'lum o'zgaruvchilar o'rnatilgan", "jami", len(Registry))
		return
	}
	if devMode {
		names := make([]string, len(missing))
		for i, v := range missing {
			names[i] = v.Name
		}
		slog.Info("muhit: o'rnatilmagan o'zgaruvchilar (dev — odatiy holat)",
			"soni", len(missing), "nomlar", strings.Join(names, ", "))
		return
	}
	// Production: standart qiymatlilar bitta INFO qatorda; qolganlari
	// har biri ALOHIDA WARN qatorda, oqibati bilan. Bu xabarlar aynan
	// "jimgina o'chgan funksiya" ni ko'rinadigan qiladi — 42 va
	// 99-bandlardagi beshta funksiya shu sababdan oylab o'lik turgan edi.
	warn, defaults := splitDefaults(missing)
	if len(defaults) > 0 {
		slog.Info("muhit: standart qiymat ishlatiladi (nosozlik emas)",
			"soni", len(defaults), "nomlar", strings.Join(defaults, ", "))
	}
	if len(warn) == 0 {
		return
	}
	slog.Warn("muhit: o'rnatilmagan o'zgaruvchilar bor — quyidagi funksiyalar ISHLAMAYDI",
		"soni", len(warn))
	for _, v := range warn {
		slog.Warn("muhit: o'zgaruvchi yo'q", "nom", v.Name, "oqibati", v.Effect)
	}
}

// splitDefaults — yo'q o'zgaruvchilarni haqiqiy kamchilik va standart
// qiymatlilarga (faqat nomlari) ajratadi.
func splitDefaults(missing []Var) (warn []Var, defaults []string) {
	for _, v := range missing {
		if v.Default {
			defaults = append(defaults, v.Name)
		} else {
			warn = append(warn, v)
		}
	}
	return warn, defaults
}
