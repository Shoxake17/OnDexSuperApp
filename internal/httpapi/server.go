// Package httpapi — API'ning HTTP qatlami.
//
// TUZILISH (Express.js bilan taqqoslash uchun):
//
//	server.go        ~ app.js        — bog'lash (wiring) va router ro'yxati
//	middleware.go    ~ middleware/   — auth, CORS, tana chegarasi, rate limit
//	respond.go       ~ res helpers   — javob yozishning yagona joyi
//	authz.go         ~ policies      — "kim nimani ko'ra oladi" qoidalari
//	routes_*.go      ~ routes/       — endpointlar mavzu bo'yicha
//	internal/{orders,catalog,users,...}  ~ services/models
//
// NEGA AJRATILDI: avval hammasi `cmd/api/main.go` da edi — 3200 qator,
// 49 ta route, bitta funksiya (`main`) ichida. Bunday faylda (a) biror
// endpointni topish qiyin, (b) yangi modul qo'shilganda u yanada
// o'sadi, (c) handler'lar `main` ning lokal o'zgaruvchilarini
// yopilma (closure) orqali ushlagani uchun ularni alohida testlash
// IMKONSIZ edi. Endi bog'liqliklar `Server` maydonlari — har bir
// handler'ni soxta (fake) repo bilan chaqirib testlash mumkin.
package httpapi

import (
	"context"
	"net/http"
	"net/netip"
	"time"

	"chustapp/internal/kit/health"
	"chustapp/internal/kit/ratelimit"
	"chustapp/internal/kit/ttlcache"
	"chustapp/internal/modules/assistant"
	"chustapp/internal/modules/assistant/assistanthttp"
	"chustapp/internal/modules/assistant/voice"
	"chustapp/internal/modules/assistant/voice/voicehttp"
	"chustapp/internal/modules/books"
	"chustapp/internal/modules/catalog"
	"chustapp/internal/modules/catalog/banners"
	"chustapp/internal/modules/catalog/cataloghttp"
	"chustapp/internal/modules/catalog/favorites"
	"chustapp/internal/modules/catalog/promotions"
	"chustapp/internal/modules/catalog/ratings"
	"chustapp/internal/modules/couriers"
	"chustapp/internal/modules/couriers/couriershttp"
	"chustapp/internal/modules/features/featureshttp"
	"chustapp/internal/modules/flags"
	"chustapp/internal/modules/flags/flagshttp"
	"chustapp/internal/modules/kassa"
	"chustapp/internal/modules/kassa/kassahttp"
	"chustapp/internal/modules/listings"
	"chustapp/internal/modules/listings/listingshttp"
	// newmodule:imports
	"chustapp/internal/modules/flow"
	"chustapp/internal/modules/flow/flowhttp"
	"chustapp/internal/modules/geo/geohttp"
	"chustapp/internal/modules/geo/mapprovider"
	"chustapp/internal/modules/geo/ondexmap"
	"chustapp/internal/modules/identity"
	"chustapp/internal/modules/identity/authz"
	"chustapp/internal/modules/identity/firebaseauth"
	"chustapp/internal/modules/identity/identityhttp"
	"chustapp/internal/modules/identity/revoke"
	"chustapp/internal/modules/identity/users"
	"chustapp/internal/modules/media/images"
	"chustapp/internal/modules/media/model3d"
	"chustapp/internal/modules/media/scenes"
	"chustapp/internal/modules/merchant/staff"
	"chustapp/internal/modules/merchant/staff/staffhttp"
	"chustapp/internal/modules/merchant/stats"
	"chustapp/internal/modules/merchant/stats/statshttp"
	"chustapp/internal/modules/notify"
	"chustapp/internal/modules/notify/alerts"
	"chustapp/internal/modules/notify/telegram"
	"chustapp/internal/modules/orders"
	"chustapp/internal/modules/orders/delivery"
	"chustapp/internal/modules/orders/ordershttp"
	"chustapp/internal/modules/orders/tracking"
	"chustapp/internal/modules/orders/trackinghttp"
	"chustapp/internal/modules/partner/agentapi"
	"chustapp/internal/modules/partner/agenthttp"
	"chustapp/internal/modules/payments"
	"chustapp/internal/modules/payments/financehttp"
	"chustapp/internal/modules/payments/mcconnect"
	"chustapp/internal/modules/payments/octo"
	"chustapp/internal/modules/payments/paymentshttp"
	"chustapp/internal/modules/platform/adminhttp"
	"chustapp/internal/modules/qurt"
	"chustapp/internal/modules/qurt/qurthttp"
	"chustapp/internal/modules/qurt/qurtorders"
	"chustapp/internal/modules/realtime/ws"
	"chustapp/internal/modules/realtime/wshttp"
	"chustapp/internal/modules/reservation"
	"chustapp/internal/modules/reservation/reservationhttp"
	"chustapp/internal/modules/shop"
	"chustapp/internal/modules/support"
	"chustapp/internal/modules/support/supporthttp"
	"chustapp/internal/modules/tablebill"
	"chustapp/internal/modules/tables"
	"chustapp/internal/modules/wallet"

	"chustapp/internal/kit/cache"
)

// Deps — `main()` yig'adigan bog'liqliklar. Alohida struct sifatida:
// yangi bog'liqlik qo'shilganda `New` imzosi o'zgarmaydi va chaqiruv
// joyida qaysi qiymat qayerga borayotgani nom bilan ko'rinadi.
type Deps struct {
	OrderRepo   orders.Repository
	CourierRepo couriers.Repository
	UserRepo    users.Repository
	CatalogRepo catalog.Repository
	// BookRepo — kafe kutubxonasi. IXTIYORIY: faqat Postgres rejimida
	// ulanadi. `nil` bo'lsa kitob endpointlari xizmat yo'qligini
	// aytadi, qolgan API esa ishlayveradi.
	BookRepo       catalog.BookRepository
	PromotionsRepo promotions.Repository
	FavoritesRepo  favorites.Repository
	// BannerRepo — reklama/aksiya bannerlari (`internal/banners`,
	// Yandex Eats/Go uslubi, admin panelidan boshqariladi). `nil`
	// bo'lsa (Postgres ham, xotira zaxirasi ham yo'q — amalda
	// bo'lmasligi kerak) `/promo-banners` va `/admin/banners`
	// RO'YXATGA OLINMAYDI.
	BannerRepo banners.Repository
	// RatingsRepo — mijoz buyurtmadan keyin restoranga qo'ygan baho
	// (`internal/ratings`). `nil` bo'lsa `/orders/{id}/rating`
	// RO'YXATGA OLINMAYDI va `catalog.Restaurant.Rating`/`RatingCount`
	// doim 0 qaytadi (`scene_access.go`, `withRating`).
	RatingsRepo ratings.Repository
	// RouteRepo — buyurtmaga biriktirilgan yetkazish yo'li (A→B,
	// `internal/tracking`). `nil` bo'lsa kuzatuv faqat jonli qismini beradi.
	RouteRepo tracking.Repository
	// Directions — yo'l hisoblovchi. `nil` — Google Directions API
	// (`directions.go`); testlar soxtasini beradi.
	Directions geohttp.DirectionsFunc
	// MapMode — GOOGLE_MAP bayrog'i (internal/mapprovider). Bo'sh qiymat —
	// Google. OnDexMap rejimi faqat OndexMap ham berilgan bo'lsa ishlaydi.
	MapMode mapprovider.Mode
	// OndexMap — OnDexMap /v1 mijozi. nil bo'lsa hamma narsa Google'da qoladi.
	OndexMap ondexmap.API
	// OndexMapBase — ilovalarga /config/maps orqali beriladigan OnDexMap manzili.
	OndexMapBase string
	// Voice — ovozli yo'l ko'rsatish (restoran nomi bor ibora, Gemini TTS).
	// `nil` bo'lsa endpoint 503, ilova umumiy iborani aytadi.
	Voice *voice.Service
	// StatsSource — restoran paneli "Statistika" sahifasi uchun buyurtma
	// qatorlari (`internal/stats`). `nil` bo'lsa `/restaurants/{id}/stats`
	// 503 qaytaradi, qolgan API ishlayveradi.
	StatsSource stats.Source
	// HistorySource — "Barcha buyurtmalar" sahifasi (restoran ochilgandan
	// beri, sahifalab). `nil` bo'lsa `/restaurants/{id}/orders/history`
	// 503 qaytaradi.
	HistorySource stats.HistorySource

	Cache      *cache.Cache
	Revoked    *revoke.Store
	Hub        *ws.Hub
	WsTickets  *ws.TicketStore
	ImageStore images.Store

	// Scenes — 3D maket fayllari uchun muddatli havola beruvchi
	// (`internal/scenes`). `nil` bo'lsa maket manzili saqlanganidek
	// qaytadi, lekin FAQAT kirgan foydalanuvchiga
	// (`scene_access.go` izohiga qarang).
	Scenes *scenes.Signer
	// MediaPublicBaseURL — `R2_PUBLIC_URL`. Saqlangan to'liq manzildan
	// obyekt kalitini ajratish uchun kerak (`scenes.ObjectKey`).
	MediaPublicBaseURL string
	// KassaPublicURL — `PUBLIC_API_URL`: Poster OAuth havolasi shu manzilda.
	KassaPublicURL string
	// ScenesUnavailable — `R2_SCENES_BUCKET` BERILGAN, lekin unga
	// kirib bo'lmadi (ko'pincha R2 tokenida shu bucket uchun ruxsat
	// yo'q).
	//
	// Bunda maket taklifi UMUMAN ko'rsatilmaydi. Saqlangan ommaviy
	// manzilni qaytarish YARAMAYDI: fayl allaqachon yopiq bucket'ga
	// ko'chirilgan bo'lsa u yerda 404 bo'lardi va mijoz 220 MB ni
	// yuklab bo'lgach xato ko'rardi.
	ScenesUnavailable bool

	AuthSvc    *users.Service
	OrderSvc   *orders.Service
	CatalogSvc *catalog.Service
	Dispatcher *couriers.Dispatcher

	// TableSvc — stol QR kodlari (dine_in buyurtmalar). `nil` bo'lsa
	// stol buyurtmalari 503 qaytaradi, qolgan hamma narsa ishlayveradi
	// — bu funksiyani bosqichma-bosqich yoqish uchun.
	TableSvc *tables.Service

	// ReservationSvc — stol broni va zaklad (RS-3, `internal/modules/reservation`).
	// nil — bron endpointlari 503.
	ReservationSvc *reservation.Service
	// FlowSvc — OnDexFlow (o'z OTA yangilanishi, internal/modules/flow).
	FlowSvc *flow.Service
	// FlagsSvc — feature flag'lar (AS-1.2, internal/modules/flags). nil = o'chiq.
	FlagsSvc *flags.Service
	// ListingsSvc — E'lonlar: IshJoy (keyin uy-joy, avto) (ONDEXECOSY-623). nil = o'chiq.
	ListingsSvc *listings.Service
	// KassaSvc — Kassa integratsiyalari: Poster va iiko (ONDEXECOSY-232). nil = o'chiq.
	KassaSvc *kassa.Service
	// newmodule:fields
	// PickupCodeKey — olib ketish kodi kaliti (DerivePickupCodeKey(JWT_SECRET)).
	PickupCodeKey []byte

	// TableBillSvc — stolda hisobni bo'lish (RS-5, `internal/modules/tablebill`).
	TableBillSvc *tablebill.Service
	// ShopSvc — OnDex POS: do'kon/qurt/dorixona (POS-1, `internal/modules/shop`).
	// nil — `/merchant/shop/*` 503.
	ShopSvc *shop.Service
	// ProductLookup — shtrix-kod bo'yicha tashqi nom (nil = OpenFoodFacts; testda soxta).
	ProductLookup func(ctx context.Context, barcode string) (string, error)
	// TableOrders — joylar holati (band/bo'sh) uchun stol buyurtmalari.
	// `nil` bo'lsa holatlar buyurtmasiz hisoblanadi (hamma joy "bo'sh").
	TableOrders tables.OrdersSource

	// StaffSvc — "Xodimlar" bo'limi (`internal/staff`). `nil` bo'lsa
	// xodim endpointlari 503 qaytaradi.
	StaffSvc *staff.Service
	// AlertsSvc — restoran "Bildirishnomalar" markazi (`internal/alerts`).
	// `nil` bo'lsa tegishli endpointlar 503 qaytaradi.
	AlertsSvc *alerts.Service
	// SupportSvc — aloqa ma'lumotlari va restoran ↔ OnDex admin chati
	// (`internal/support`). `nil` bo'lsa tegishli endpointlar 503 qaytaradi.
	SupportSvc *support.Service

	// Payments — karta orqali to'lov. `nil` bo'lsa to'lov endpointlari
	// 503 qaytaradi va buyurtmalar faqat NAQD bo'ladi (tizimning
	// qolgan qismi normal ishlaydi).
	Payments *payments.Service
	// OctoClient — callback imzosini tekshirish uchun. `Payments`
	// bilan birga to'ldiriladi.
	OctoClient *octo.Client

	// Multicard — Multicard (Rahmat) shlyuzi: restoran Moliya
	// bo'limidagi tushum reestri. `nil` bo'lsa Moliya sahifasi
	// "shlyuz sozlanmagan" holatini ko'rsatadi va qolgan hamma narsa
	// normal ishlayveradi (Octo'dan MUSTAQIL — ikkisi bir-birini
	// bilmaydi).
	// MC — restoranning to'lov shlyuzi ulanishi
	// (`internal/payments/mcconnect`). Reyestr ichida: platforma
	// kalitlari, shlyuz manzili, sirlarni shifrlagich va klient keshi.
	//
	// `nil` bo'lsa Moliya bo'limi butunlay o'chiq va karta orqali
	// to'lov yaratilmaydi; qolgan hamma narsa ishlayveradi.
	MC *mcconnect.Registry

	// WalletSvc — OnDex Wallet (`internal/wallet`). `nil` bo'lsa
	// `GET /wallet` 503 qaytaradi, checkout'da "wallet" to'lov usuli
	// `orders.Service`da xuddi shunday yopiq bo'ladi.
	WalletSvc *wallet.Service

	// Identity — MARKAZIY sessiya va token xizmati (`internal/identity`, A2):
	// Ed25519 tokenlar, JWKS, refresh rotatsiyasi. `nil` bo'lsa `/v2/auth/*`
	// va `/.well-known/jwks.json` 503 qaytaradi; eski `/auth/*` ishlayveradi.
	Identity *identity.Service

	// AdminAllowedNets — admin kirishi va admin API faqat shu tarmoqlardan
	// (CC-0.2, `ADMIN_ALLOWED_CIDRS`). Bo'sh — cheklov yo'q.
	AdminAllowedNets []netip.Prefix

	// Authz — merchant ruxsatlari (`internal/identity/authz`, A3): tashkilot,
	// biznes, rol, a'zolik. `nil` bo'lsa `/v2/merchant/*` 503 qaytaradi.
	Authz *authz.Authorizer

	// MerchantAuth — merchant realmiga kirish (A3b: parol/kod + majburiy TOTP
	// egasi uchun). `nil` bo'lsa `/v2/auth/merchant/*`, `/v2/auth/mfa/*` 503.
	MerchantAuth *identity.MerchantAuth

	// OIDC — OnDex OIDC provayderi (A4c): `/v2/oauth/*`, discovery. `nil`
	// bo'lsa bu marshrutlar 503 (klient sozlanmagan).
	OIDC *identity.Provider

	// Avatars — akkaunt rasmi (0073). `nil` bo'lsa /v2/me/avatar 503.
	Avatars identityhttp.AvatarStore

	// QurtRepo — qurt do'konlari mahsulotlari (internal/qurt): POS serveri
	// yozadi, mijoz ilovasi o'qiydi. `nil` bo'lsa /qurt/* va /merchant/qurt/*
	// 503 qaytaradi, qolgan API o'zgarishsiz ishlaydi.
	QurtRepo qurt.Repository
	// QurtOrderSvc — qurt buyurtmalari va reys logistikasi (internal/qurtorders).
	QurtOrderSvc *qurtorders.Service

	// DevMode — dev rejim (faqat aniq `APP_ENV=development`). Ba'zi
	// javoblar (masalan OTP kodi) faqat shu rejimda qaytariladi.
	DevMode bool

	// QAKeyHash — Shaddiy QA kalitining SHA-256 izi (`QA_KEY_SHA256`,
	// routes_qa.go). Bo'sh — QA qutisi endpointi o'chiq.
	QAKeyHash []byte
	// QARestaurants — Shaddiy test restoranlari (`QA_RESTAURANTS`,
	// qa_sandbox.go): faqat QA akkauntlariga ko'rinadi. Bo'sh — o'chiq.
	QARestaurants map[string]bool

	// PanelWebOrigin — Flutter web panel manbasi (RS-7 BFF CSRF tekshiruvi,
	// `PANEL_WEB_ORIGIN`). Bo'sh — https://merchant.ondex.uz.
	PanelWebOrigin string
	// AdminWebOrigin — admin web panel manbasi (Plane 479 BFF CSRF; bo'sh = https://admin.ondex.uz).
	AdminWebOrigin string
	// OndexMapAdminURL — admin web OnDexMap proksisi manzili (bo'sh = https://maps.ondex.uz/admin).
	OndexMapAdminURL string

	// PlatformCouriers — OnDex platforma kuryerlari (o'zi ro'yxatdan
	// o'tadigan) YOQILGANMI. Hozircha `false` (2026-09-15, foydalanuvchi
	// qarori): yetkazishni restoranning O'Z kuryerlari bajaradi va
	// `POST /couriers/register` yopiq. `main.go` buni o'rnatmaydi —
	// yoqish ongli kod o'zgarishi bo'lishi kerak (dispatch'ga platforma
	// bosqichi qo'shilgan kuni).
	PlatformCouriers bool

	// EmailConfigured — HAQIQIY SMTP ulanganmi.
	//
	// NEGA KERAK: `dev_code` javobda qaytarilishining YAGONA sababi —
	// haqiqiy yetkazish kanali yo'qligi (SMS uchun Eskiz.uz hali
	// ulanmagan, shuning uchun kodni boshqa yo'l bilan olib
	// bo'lmaydi). SMTP ulangач email kodi HAQIQATAN pochtaga boradi,
	// ya'ni uni javobda ham qaytarish endi:
	//   * keraksiz — ilova uni avtomatik to'ldirib, foydalanuvchi
	//     xatni umuman ochmaydi va yetkazish muammolari YASHIRINADI;
	//   * xavfli — `APP_ENV` ni production'ga o'tkazish unutilsa,
	//     kod API javobida ochiq ketaveradi.
	// Shu sabab email kodi SMTP ulangan zahoti javobdan chiqariladi.
	EmailConfigured bool

	// EmailLoginEnabled — email orqali kirish/ro'yxatdan o'tish
	// endpointlari ochiqmi (`emailLoginReady` izohiga qarang).
	// `.env` dagi `EMAIL_LOGIN_ENABLED`, standart — O'CHIQ.
	EmailLoginEnabled bool

	// Firebase — Phone Auth ID tokenlarini tekshiruvchi. `nil` yoki
	// loyiha ID'si bo'sh bo'lsa `/auth/firebase` 503 qaytaradi.
	Firebase *firebaseauth.Verifier

	// Telegram — bot orqali kod yetkazish (birinchi pog'ona).
	// Sozlanmagan bo'lsa `/auth/telegram/start` 503 qaytaradi va
	// ilova keyingi pog'onaga (Firebase) o'tadi.
	Telegram *telegram.Verifier

	// TelegramBotToken — Mini App `initData` imzosini tekshirish uchun
	// (`POST /auth/telegram/miniapp`).
	//
	// NEGA ALOHIDA: `Verifier` tokenni ichida saqlaydi, lekin uni
	// TASHQARIGA BERMAYDI — bu ataylab shunday (sir bitta joyda
	// qolsin). `initData` tekshiruvi esa xuddi shu tokenni talab
	// qiladi, shuning uchun u bu yerga ALOHIDA beriladi.
	//
	// Bo'sh bo'lsa Mini App kirishi ishlamaydi va `ValidateInitData`
	// aniq xato qaytaradi — jimgina "hammasi joyida" demaydi.
	TelegramBotToken string

	// Devices — foydalanuvchi qaysi mijoz dasturidan (TMA, mobil
	// ilova, brauzer) kirgani qaydi — superadmin panelidagi "Qurilma"
	// ustuni uchun. `nil` bo'lsa qayd YURITILMAYDI va qolgan hamma
	// narsa o'zgarishsiz ishlaydi (`devices.go`).
	Devices users.DeviceStore

	// Model3D — taom rasmidan 3D model generatsiyasi. `nil` bo'lsa
	// tegishli endpointlar 503 qaytaradi va qolgan hamma narsa
	// o'zgarishsiz ishlaydi (`TRIPO_API_KEY` sozlanmagan holat).
	Model3D *model3d.Service
	// Model3DLimiter — restoran bo'yicha tezlik chegarasi. Har chaqiruv
	// tashqi xizmatda PUL sarflaydi, shuning uchun chegara SHART.
	Model3DLimiter *ratelimit.Limiter

	// UploadLimiter — media yuklash uchun xodim bo'yicha chegara.
	//
	// ┌─ NEGA YUKLASHGA HAM CHEGARA KERAK ─────────────────────────────┐
	// Yuklash autentifikatsiya talab qiladi, shuning uchun uzoq vaqt
	// chegarasiz qoldirilgandi. Lekin kitob PDF i qo'shilgach hisob
	// o'zgardi: bitta so'rov 25 MB qabul qiladi, uni R2 ga yozadi
	// (JOY VA PUL) va ustiga 2000 sahifagacha PDF tahlil qiladi
	// (PROTSESSOR). Ya'ni o'g'irlangan restoran tokeni bilan bir necha
	// daqiqada bucket'ni ham, protsessorni ham band qilib bo'ladi.
	//
	// Rasm yuklash ham shu chegaraga tushadi: u yengilroq, lekin
	// alohida hisoblagich saqlashga arzimaydi.
	// └────────────────────────────────────────────────────────────────┘
	UploadLimiter *ratelimit.Limiter

	// Notifications — saqlangan bildirishnomalar ombori
	// (`GET /notifications`). `nil` bo'lsa endpointlar 503 qaytaradi.
	Notifications notify.Store
	// PushTokens — qurilma push tokenlari (`POST /me/push-token`).
	PushTokens notify.TokenStore
	// Notifier — bildirishnomani BIR chaqiruvda saqlaydi, WebSocket
	// bilan yuboradi va ilova yopiq bo'lsa push qiladi.
	//
	// `Notifications`/`PushTokens` dan farqi: ular xom omborlar
	// (handler'lar ro'yxatni o'qish uchun ishlatadi), bu esa
	// YUBORISH yo'li. `nil` bo'lsa xabar yuborilmaydi, qolgan
	// hamma narsa ishlayveradi.
	Notifier *notify.Service

	// AgentSvc — tashqi AI agentlar integratsiyasi
	// (`internal/agentapi`). `nil` bo'lsa `/agent/v1/*` va
	// `/me/agent/*` 503 qaytaradi va qolgan API o'zgarishsiz
	// ishlaydi — bazasiz (xotira) dev rejimida aynan shunday
	// bo'ladi.
	AgentSvc *agentapi.Service

	// Assistant — ILOVA ICHIDAGI AI yordamchi (`internal/assistant`).
	//
	// `AgentSvc` bilan chalkashtirmang: u tashqi serverga eshik
	// ochadi, bu esa OnDex ilovasining o'z chat/ovoz oynasini
	// ta'minlaydi va buyurtma YARATA OLMAYDI — faqat savat taklifi.
	//
	// `SHADDIY_AI_URL` yoki `SHADDIY_API_KEY` bo'lmasa `nil` va
	// `/ai/*` 503 qaytaradi.
	Assistant *assistant.Service

	// AssistantLive — OVOZLI rejim sozlamasi (Gemini Live).
	//
	// Matnli chatdan MUSTAQIL: `Assistant` bor bo'lib, bu `nil`
	// bo'lishi mumkin (kalit qo'yilmagan) — bunda ilova chat oynasini
	// ko'rsatadi, mikrofon tugmasini esa yo'q. Teskarisi bo'lmaydi:
	// ovoz `Assistant` ning tool'lariga tayanadi.
	//
	// `GEMINI_API_KEY` bo'lmasa `nil` va `GET /ai/live` marshruti
	// UMUMAN ro'yxatga olinmaydi.
	AssistantLive *assistant.LiveConfig
}

// Server — HTTP qatlamining holati. Barcha handler'lar shu turning
// metodlari, ya'ni bog'liqliklar oshkora va almashtiriladigan.
type Server struct {
	trackinghttpH *trackinghttp.HTTP // MM-1.3: holatli modul (New yaratadi)
	geohttpH      *geohttp.HTTP      // MM-1.3: holatli modul (New yaratadi)
	Deps

	// qaUsers — QA akkaunti keshi (qa_sandbox.go).
	qaUsers qaUserCache

	// speedGate — kuryer koordinatasining "teleport" qilishini
	// aniqlaydi (GPS soxtalashtirishga qarshi).
	speedGate *delivery.SpeedGate

	// restDerived — restoranning HISOBLANADIGAN ko'rsatkichlari (reyting,
	// yetkazish vaqti oralig'i) keshi. Sabab va ziddiyatsizlik qoidalari:
	// `restaurant_derived.go`.
	restDerived *ttlcache.Cache[restaurantDerived]

	// catL1 — ochiq katalog (restoranlar ro'yxati, menyu) uchun Redis oldidagi
	// qisqa jarayon ichidagi kesh (`catalog_l1.go`).
	catL1 catalogL1

	// statsLimiter — statistika uchun xodim bo'yicha chegara (faqat kesh
	// o'tkazib yuborilganda, ya'ni haqiqiy baza ishi bo'lganda sanaladi).
	// 30 ta so'rovga bir zumda ruxsat, keyin daqiqasiga 30 ta.
	statsLimiter *ratelimit.Limiter

	// historyLimiter — buyurtmalar tarixi sahifalari uchun xodim bo'yicha
	// chegara. Sahifa arzon (indeks + LIMIT), lekin har biriga mijoz
	// telefonlari qo'shiladi: 60 ta bir zumda, keyin soniyasiga 2 ta.
	historyLimiter *ratelimit.Limiter

	// supportLimiter — chat xabarlari uchun akkaunt bo'yicha chegara:
	// 10 ta bir zumda, keyin 2 soniyada bitta. Odam yozishi uchun yetarli,
	// o'g'irlangan token bilan admin kanalini xabarga ko'mib tashlash uchun emas.
	supportLimiter *ratelimit.Limiter

	// panelWebCache — RS-7 BFF: cookie bo'yicha access token keshi
	// (`panelweb_bff.go`). Deps'da EMAS — mutex nusxalanmasin.
	panelWebCache panelWebAccessCache
	// adminWebCache — admin web BFF keshi (alohida: cookie aralashmasin).
	adminWebCache panelWebAccessCache
}

func New(d Deps) *Server {
	s := &Server{
		Deps:           d,
		speedGate:      delivery.NewSpeedGate(),
		restDerived:    newRestaurantDerivedCache(),
		catL1:          newCatalogL1(),
		statsLimiter:   ratelimit.New(0.5, 30).Shared("statsLimiter"),
		historyLimiter: ratelimit.New(2, 60).Shared("historyLimiter"),
		supportLimiter: ratelimit.New(0.5, 10).Shared("supportLimiter"),
	}
	s.geohttpH = &geohttp.HTTP{Auth: s.auth, Cache: s.Cache, CatalogRepo: s.CatalogRepo, CourierRepo: s.CourierRepo, Directions: s.Directions, MapMode: s.MapMode, OndexMap: s.OndexMap, OndexMapBase: s.OndexMapBase, OrderRepo: s.OrderRepo, PanelWebOriginFn: s.panelWebOrigin}
	s.trackinghttpH = &trackinghttp.HTTP{Auth: s.auth, CatalogRepo: s.CatalogRepo, CourierRepo: s.CourierRepo, Geo: s.geohttpH, LiveRoutes: trackinghttp.NewLiveRouteCache(), OrderSvc: s.OrderSvc, RouteRepo: s.RouteRepo}
	// Buyurtma yakunlandi (yetkazildi / stolga olib borildi) — restoranning
	// yetkazish vaqti oralig'i o'zgaradi: hosilaviy kesh kaliti darhol
	// bekor qilinadi (`restaurant_derived.go`).
	if s.OrderSvc != nil {
		s.OrderSvc.OnStatusChanged(func(o *orders.Order, _ orders.Status) {
			if o.Status == orders.StatusDelivered || o.Status == orders.StatusServed {
				s.invalidateRestaurantDerived(o.RestaurantID)
			}
		})
	}

	// Admin oldin o'zgartirgan xarita rejimini tiklaydi (server qayta
	// ishga tushgan bo'lsa) — topilmasa `Deps.MapMode` standart qoladi.
	s.geohttpH.LoadMapModeOverride(context.Background())

	// 3D model holati o'zgarganda ikki ish qilinadi. Ikkalasi ham
	// SHART:
	//   * menyu keshi tozalanadi — aks holda mijoz ilovasi 30 soniya
	//     davomida eski (modelsiz) menyuni olib turardi;
	//   * restoran kanaliga xabar — panel tugmani "tayyorlanmoqda"
	//     dan "tayyor" ga o'zi almashtiradi, sahifani yangilash
	//     kerak bo'lmaydi.
	if s.Model3D != nil {
		s.Model3D.SetOnUpdate(func(p *catalog.Product) {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			if s.Cache != nil {
				s.dropMenuCache(ctx, p.RestaurantID)
			}
			s.sendPublicRestaurantEvent(p.RestaurantID, map[string]any{
				"type":       "model3d_updated",
				"product_id": p.ID,
				"status":     p.Model3DStatus,
				"model_url":  p.Model3DURL,
			})
		})
	}
	return s
}

// Routes — barcha endpointlarni ro'yxatga oladi va tayyor handler
// qaytaradi (Express'dagi `app.use(router)` zanjiriga mos).
//
// Har bir `register*` metodi alohida faylda — yangi modul qo'shilganda
// shu ro'yxatga BITTA qator qo'shiladi, mavjud fayllar tegilmaydi.
func (s *Server) Routes(allowedOrigins []string) http.Handler {
	mux := http.NewServeMux()

	health.Register(mux)
	wshttpH := &wshttp.HTTP{Auth: s.auth, Hub: s.Hub, VerifyBearer: s.verifyBearer, WsSubscriptionKeys: s.wsSubscriptionKeys, WsTickets: s.WsTickets}
	wshttpH.RegisterWsRoutes(mux)
	identityhttpH := &identityhttp.HTTP{Auth: s.auth, AdminIPAllowed: s.adminIPAllowed, AuthSvc: s.AuthSvc, Authz: s.Authz, Avatars: s.Avatars, CatalogRepo: s.CatalogRepo, DevMode: s.DevMode, EmailConfigured: s.EmailConfigured, EmailLoginEnabled: s.EmailLoginEnabled, Firebase: s.Firebase, Identity: s.Identity, ImageStore: s.ImageStore, MerchantAuth: s.MerchantAuth, OIDC: s.OIDC, QAKeyHash: s.QAKeyHash, QaAdminReadOnly: s.qaAdminReadOnly, Revoked: s.Revoked, Telegram: s.Telegram, TelegramBotToken: s.TelegramBotToken, UploadLimiter: s.UploadLimiter, UserRepo: s.UserRepo}
	identityhttpH.RegisterAuthRoutes(mux)
	identityhttpH.RegisterAuthV2Routes(mux)
	identityhttpH.RegisterMerchantAuthRoutes(mux)
	identityhttpH.RegisterQARoutes(mux)
	identityhttpH.RegisterOIDCRoutes(mux)
	identityhttpH.RegisterAccountRoutes(mux)
	identityhttpH.RegisterAdminV2Routes(mux)
	identityhttpH.RegisterAvatarRoutes(mux)
	identityhttpH.RegisterMerchantRoutes(mux)
	identityhttpH.RegisterMeRoutes(mux)
	(&notify.HTTP{Auth: s.auth, Notifications: s.Notifications, PushTokens: s.PushTokens}).RegisterNotifications(mux)
	cataloghttpH := &cataloghttp.HTTP{Auth: s.auth, BannerRepo: s.BannerRepo, Cache: s.Cache, CatalogRepo: s.CatalogRepo, DropMenuCache: s.dropMenuCache, DropRestaurantsCache: s.dropRestaurantsCache, InvalidateRestaurantDerived: s.invalidateRestaurantDerived, MC: s.MC, MenuJSON: s.menuJSON, OptionalAuth: s.optionalAuth, OrderRepo: s.OrderRepo, OrderSvc: s.OrderSvc, Payments: s.Payments, PromotionsRepo: s.PromotionsRepo, QaFilterRestaurants: s.qaFilterRestaurants, QaFilterSearch: s.qaFilterSearch, QaHiddenFrom: s.qaHiddenFrom, RatingsRepo: s.RatingsRepo, RestaurantOrderViews: s.restaurantOrderViews, RestaurantsList: s.restaurantsList, SceneViewMany: s.sceneViewMany, SceneViewOne: s.sceneViewOne, SendPublicRestaurantEvent: s.sendPublicRestaurantEvent, UserRepo: s.UserRepo, VisibleBanners: s.visibleBanners, VisibleRestaurants: s.visibleRestaurants}
	cataloghttpH.RegisterCatalogRoutes(mux)
	cataloghttpH.RegisterBannerRoutes(mux)
	(&favorites.HTTP{Auth: s.auth, CatalogRepo: s.CatalogRepo, FavoritesRepo: s.FavoritesRepo}).RegisterFavorites(mux)
	ordershttpH := &ordershttp.HTTP{Auth: s.auth, CatalogRepo: s.CatalogRepo, CatalogSvc: s.CatalogSvc, CheckPickupCode: s.checkPickupCode, CheckRestaurantServes: s.checkRestaurantServes, CourierRepo: s.CourierRepo, DispatchOrder: s.dispatchOrder, LaunchDispatch: s.launchDispatch, OrderRepo: s.OrderRepo, OrderSvc: s.OrderSvc, Payments: s.Payments, PickupCode: s.pickupCode, PickupCodeKey: s.PickupCodeKey, PublishDispatchState: s.publishDispatchState, QaOrderGuard: s.qaOrderGuard, StopDispatch: s.stopDispatch, TableSvc: s.TableSvc, UserRepo: s.UserRepo, WithCourierInfo: s.withCourierInfo}
	ordershttpH.RegisterOrderRoutes(mux)
	cataloghttpH.RegisterRatingRoutes(mux)
	s.trackinghttpH.RegisterTrackingRoutes(mux)
	voicehttpH := &voicehttp.HTTP{Auth: s.auth, OrderSvc: s.OrderSvc, RestaurantFor: s.trackinghttpH.RestaurantFor, Voice: s.Voice}
	voicehttpH.RegisterVoiceRoutes(mux)
	statshttpH := &statshttp.HTTP{Auth: s.auth, Cache: s.Cache, CatalogRepo: s.CatalogRepo, HistoryLimiter: s.historyLimiter, HistorySource: s.HistorySource, RestaurantOrderViews: s.restaurantOrderViews, StatsLimiter: s.statsLimiter, StatsSource: s.StatsSource, POSSource: s.posSource()}
	statshttpH.RegisterStatsRoutes(mux)
	financehttpH := &financehttp.HTTP{Auth: s.auth, Cache: s.Cache, CatalogRepo: s.CatalogRepo, DropRestaurantsCache: s.dropRestaurantsCache, MC: s.MC}
	financehttpH.RegisterFinanceRoutes(mux)
	cataloghttpH.RegisterRestaurantSettingsRoutes(mux)
	staffhttpH := &staffhttp.HTTP{Auth: s.auth, CatalogRepo: s.CatalogRepo, InvalidateRestaurantDerived: s.invalidateRestaurantDerived, StaffSvc: s.StaffSvc}
	staffhttpH.RegisterStaffRoutes(mux)
	(&alerts.HTTP{Auth: s.auth, AlertsSvc: s.AlertsSvc, CatalogRepo: s.CatalogRepo}).RegisterAlerts(mux)
	supporthttpH := &supporthttp.HTTP{Auth: s.auth, CatalogRepo: s.CatalogRepo, Hub: s.Hub, SupportLimiter: s.supportLimiter, SupportSvc: s.SupportSvc, UploadLimiter: s.UploadLimiter}
	supporthttpH.RegisterSupportRoutes(mux)
	tablesHTTP := &tables.HTTP{Auth: s.auth, CatalogRepo: s.CatalogRepo, CatalogSvc: s.CatalogSvc, Hub: s.Hub, OrderRepo: s.OrderRepo, OrderSvc: s.OrderSvc, TableOrders: s.TableOrders, TableSvc: s.TableSvc, Telegram: s.Telegram, UserRepo: s.UserRepo}
	tablesHTTP.RegisterTables(mux)
	reservationhttpH := &reservationhttp.HTTP{Auth: s.auth, BookableTablesCtx: s.bookableTablesCtx, CatalogRepo: s.CatalogRepo, CatalogSvc: s.CatalogSvc, InvalidateRestaurantDerived: s.invalidateRestaurantDerived, Payments: s.Payments, ReservationSvc: s.ReservationSvc, UserRepo: s.UserRepo, WalletSvc: s.WalletSvc}
	reservationhttpH.RegisterReservationRoutes(mux)
	flowhttpH := &flowhttp.HTTP{Auth: s.auth, AdminAction: s.adminAction, FlowSvc: s.FlowSvc}
	flowhttpH.RegisterFlowRoutes(mux)
	// Doim ro'yxatdan o'tadi: himoyalangan marshrut sozlamaga qarab
	// "yo'qolmasligi" kerak (authz matritsasi 401 ni tekshiradi);
	// xizmat ulanmagan bo'lsa kirishdan keyin 503.
	(&flagshttp.HTTP{Auth: s.auth, AdminAction: s.adminAction, Flags: s.FlagsSvc}).RegisterFlagRoutes(mux)
	(&listingshttp.HTTP{Auth: s.auth, AdminAction: s.adminAction, Flags: s.FlagsSvc, Svc: s.ListingsSvc}).Register(mux)
	(&kassahttp.HTTP{Auth: s.auth, Flags: s.FlagsSvc, Svc: s.KassaSvc, PublicURL: s.KassaPublicURL}).Register(mux)
	// newmodule:routes
	ordershttpH.RegisterPickupRoutes(mux)
	(&tablebill.HTTP{Auth: s.auth, OrderRepo: s.OrderRepo, Payments: s.Payments, TableBillSvc: s.TableBillSvc, TableSvc: s.TableSvc}).RegisterTablebill(mux)
	qurthttpH := &qurthttp.HTTP{Auth: s.auth, ActiveStoreAccount: s.activeStoreAccount, CourierRepo: s.CourierRepo, Hub: s.Hub, ImageStore: s.ImageStore, Notifier: s.Notifier, ProductLookup: s.ProductLookup, QurtOrderSvc: s.QurtOrderSvc, QurtRepo: s.QurtRepo, RecordDevice: s.recordDevice, Revoked: s.Revoked, ShopSvc: s.ShopSvc, StoreCategoryOf: s.storeCategoryOf, StoreNames: s.storeNames, UploadLimiter: s.UploadLimiter, UserRepo: s.UserRepo, VerifyBearer: s.verifyBearer, WithBusiness: s.withBusiness}
	qurthttpH.RegisterShopRoutes(mux)
	adminhttpH := &adminhttp.HTTP{Auth: s.auth, AdminAction: s.adminAction, Authz: s.Authz, BlockIfBusy: s.blockIfBusy, CatalogRepo: s.CatalogRepo, CourierRepo: s.CourierRepo, Devices: s.Devices, DropMenuCache: s.dropMenuCache, DropRestaurantsCache: s.dropRestaurantsCache, Hub: s.Hub, IsQARestaurant: s.isQARestaurant, OrderRepo: s.OrderRepo, PromotionsRepo: s.PromotionsRepo, QaRestaurantIDs: s.qaRestaurantIDs, QurtRepo: s.QurtRepo, ReservationSvc: s.ReservationSvc, Revoked: s.Revoked, TableBillSvc: s.TableBillSvc, UserRepo: s.UserRepo, WithoutQARestaurants: s.withoutQARestaurants}
	adminhttpH.RegisterAdminLiveRoutes(mux)
	(&books.HTTP{Auth: s.auth, BookRepo: s.BookRepo, CatalogRepo: s.CatalogRepo}).RegisterBooks(mux)
	tablesHTTP.RegisterWaiter(mux)
	couriershttpH := &couriershttp.HTTP{Auth: s.auth, CourierRepo: s.CourierRepo, Dispatcher: s.Dispatcher, Hub: s.Hub, OrderRepo: s.OrderRepo, PlatformCouriers: s.PlatformCouriers, Revoked: s.Revoked, SpeedGate: s.speedGate, UserRepo: s.UserRepo}
	couriershttpH.RegisterCourierRoutes(mux)
	cataloghttpH.RegisterPromotionRoutes(mux)
	(&paymentshttp.HTTP{Auth: s.auth, CatalogRepo: s.CatalogRepo, MC: s.MC, OctoClient: s.OctoClient, OrderRepo: s.OrderRepo, Payments: s.Payments}).RegisterPayments(mux)
	(&wallet.HTTP{Auth: s.auth, WalletSvc: s.WalletSvc}).RegisterWallet(mux)
	adminhttpH.RegisterAdminRoutes(mux)
	adminhttpH.RegisterAdminStoreRoutes(mux)
	qurthttpH.RegisterQurtRoutes(mux)
	qurthttpH.RegisterQurtOrderRoutes(mux)
	qurthttpH.RegisterQurtCourierRoutes(mux)
	adminhttpH.RegisterAdminUserRoutes(mux)
	s.geohttpH.RegisterGeoRoutes(mux)
	s.geohttpH.RegisterMapPickerRoutes(mux)
	s.geohttpH.RegisterDeliveryMapRoutes(mux)
	(&images.HTTP{Auth: s.auth, ImageStore: s.ImageStore, UploadLimiter: s.UploadLimiter}).RegisterUploads(mux)
	(&model3d.HTTP{Auth: s.auth, CatalogRepo: s.CatalogRepo, Model3D: s.Model3D, Model3DLimiter: s.Model3DLimiter}).RegisterModel3D(mux)
	featureshttpH := &featureshttp.HTTP{Auth: s.auth, AgentSvc: s.AgentSvc, Assistant: s.Assistant, FlowSvc: s.FlowSvc, Model3D: s.Model3D, Payments: s.Payments, ReservationSvc: s.ReservationSvc, ShopSvc: s.ShopSvc, SupportSvc: s.SupportSvc, TableBillSvc: s.TableBillSvc, TableSvc: s.TableSvc, Voice: s.Voice, WalletSvc: s.WalletSvc}
	featureshttpH.RegisterFeatureRoutes(mux)
	// Tashqi AI agentlar: sherik yuzasi (`/agent/v1/*`) va
	// foydalanuvchi nazorati (`/me/agent/*`) — ATAYLAB ikki alohida
	// ro'yxat, chunki ular butunlay boshqa autentifikatsiyaga
	// tayanadi (sherik kaliti + grant / oddiy foydalanuvchi JWT).
	agenthttpH := &agenthttp.HTTP{Auth: s.auth, AgentSvc: s.AgentSvc, CatalogRepo: s.CatalogRepo, CatalogSvc: s.CatalogSvc, CheckRestaurantServes: s.checkRestaurantServes, IsQARestaurant: s.isQARestaurant, Notifier: s.Notifier, OrderRepo: s.OrderRepo, OrderSvc: s.OrderSvc, QaOrderGuard: s.qaOrderGuard, UserRepo: s.UserRepo}
	agenthttpH.RegisterAgentRoutes(mux)
	agenthttpH.RegisterMeAgentRoutes(mux)
	// Ilova ichidagi AI yordamchi (chat + ovoz). Tashqi agent
	// yo'lidan MUSTAQIL: oddiy foydalanuvchi JWT'si bilan ishlaydi.
	(&assistant.HTTP{Auth: s.auth, Assistant: s.Assistant, AssistantLive: s.AssistantLive, UserRepo: s.UserRepo}).RegisterAssistant(mux)
	assistanthttpH := &assistanthttp.HTTP{Auth: s.auth, Assistant: s.Assistant, AssistantLive: s.AssistantLive, UserRepo: s.UserRepo, WsTickets: s.WsTickets}
	assistanthttpH.RegisterAssistantLiveRoutes(mux, allowedOrigins)
	(&assistant.HTTP{Auth: s.auth, UserRepo: s.UserRepo}).RegisterMeAiTools(mux)

	// RS-7: /r/api/* — merchant web panel BFF (cookie -> token), qolganlari
	// o'zgarishsiz (`panelweb_bff.go`).
	//
	// Metrika (ONDEXECOSY-481): `withMetrics` ENG TASHQIDA — preflight va
	// rad etilgan so'rovlar ham hisoblanadi; `captureRoute` mux'ning o'zini
	// o'raydi va u tanlagan pattern'ni yorliq qiladi (`metrics.go`).
	return withMetrics(withBodyLimit(withCORS(s.withPanelWebBFF(captureRoute(mux)), allowedOrigins, s.DevMode)))
}
