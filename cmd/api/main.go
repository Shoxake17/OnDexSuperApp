// api/main.go
package main

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"chustapp/internal/httpapi"
	"chustapp/internal/kit/appenv"
	"chustapp/internal/kit/cache"
	"chustapp/internal/kit/outbox"
	"chustapp/internal/kit/ratelimit"
	"chustapp/internal/kit/ratelimit/redisbackend"
	"chustapp/internal/kit/runtimex"
	"chustapp/internal/kit/safego"
	"chustapp/internal/kit/secretstore"
	"chustapp/internal/kit/storage"
	"chustapp/internal/modules/assistant"
	"chustapp/internal/modules/assistant/voice"
	"chustapp/internal/modules/assistant/voicestore"
	"chustapp/internal/modules/catalog"
	"chustapp/internal/modules/catalog/banners"
	"chustapp/internal/modules/catalog/catalogstore"
	"chustapp/internal/modules/catalog/favorites"
	"chustapp/internal/modules/catalog/promotions"
	"chustapp/internal/modules/catalog/ratings"
	"chustapp/internal/modules/couriers"
	"chustapp/internal/modules/couriers/couriersstore"
	"chustapp/internal/modules/flags"
	"chustapp/internal/modules/kassa"
	"chustapp/internal/modules/listings"
	// newmodule:imports
	"chustapp/internal/modules/flow"
	"chustapp/internal/modules/geo"
	"chustapp/internal/modules/geo/mapprovider"
	"chustapp/internal/modules/geo/ondexmap"
	"chustapp/internal/modules/identity/firebaseauth"
	"chustapp/internal/modules/identity/identitystore"
	"chustapp/internal/modules/identity/revoke"
	"chustapp/internal/modules/identity/users"
	"chustapp/internal/modules/media/images"
	"chustapp/internal/modules/media/model3d"
	"chustapp/internal/modules/media/scenes"
	"chustapp/internal/modules/merchant/staff"
	"chustapp/internal/modules/merchant/staffstore"
	"chustapp/internal/modules/merchant/stats"
	"chustapp/internal/modules/notify"
	"chustapp/internal/modules/notify/alerts"
	"chustapp/internal/modules/notify/notifystore"
	"chustapp/internal/modules/notify/telegram"
	"chustapp/internal/modules/orders"
	"chustapp/internal/modules/orders/ordersstore"
	"chustapp/internal/modules/orders/tracking"
	"chustapp/internal/modules/partner/agentapi"
	"chustapp/internal/modules/partner/partnerstore"
	"chustapp/internal/modules/payments"
	"chustapp/internal/modules/payments/mcconnect"
	"chustapp/internal/modules/payments/multicard"
	"chustapp/internal/modules/payments/multicardpay"
	"chustapp/internal/modules/payments/octo"
	"chustapp/internal/modules/payments/paymentsstore"
	"chustapp/internal/modules/qurt"
	"chustapp/internal/modules/qurt/qurtorders"
	"chustapp/internal/modules/qurt/qurtstore"
	"chustapp/internal/modules/realtime/ws"
	"chustapp/internal/modules/reservation"
	"chustapp/internal/modules/shop"
	"chustapp/internal/modules/support"
	"chustapp/internal/modules/support/supportstore"
	"chustapp/internal/modules/tablebill"
	"chustapp/internal/modules/tables"
	"chustapp/internal/modules/tables/tablesstore"
	"chustapp/internal/modules/wallet"
	"chustapp/internal/modules/wallet/walletstore"
)

// devMode — SMS kodlarni HTTP javobda qaytarish va zaif sozlamalarga
// ruxsat berish kabi FAQAT ishlab chiqish uchun mo'ljallangan
// yengilliklar.
//
// XAVFSIZLIK (fail-closed): bu bayroq faqat ANIQ `APP_ENV=development`
// bo'lgandagina yoqiladi. Avval teskari edi — `APP_ENV != "production"`,
// ya'ni bo'sh qiymat, `"Production"` (katta harf bilan), `"prod"` yoki
// oddiy xato yozuv ham dev rejimni YOQIB YUBORARDI. U holda:
//   - haqiqiy OTP kod HTTP javobda qaytarilardi (istalgan raqamga kirish),
//   - bo'sh JWT_SECRET qabul qilinib, hammaga ma'lum standart kalit
//     ishlatilardi (admin tokenini soxta yasash mumkin).
//
// Endi noto'g'ri/yetishmayotgan konfiguratsiya XAVFSIZ tomonga
// (production) og'adi.
var devMode bool

// devEnvValue — dev rejimni yoqadigan YAGONA qiymat.
const devEnvValue = "development"

// listenAddr — server tinglaydigan manzil. Standart `:8080`; faqat benchmark
// uchun `go build -ldflags "-X main.listenAddr=:18081"` bilan almashtiriladi
// (muhit o'zgaruvchisi EMAS: u `appenv` reyestri va deploy compose'iga
// kirgan bo'lardi, bu esa production sozlamasini ortiqcha ochib qo'yardi).
var listenAddr = ":8080"

// entityCacheTTL — narxlash yo'lidagi restoran/taom/aksiya/xodimlar keshining
// eskirish chegarasi. Shu jarayonda yozish keshni darhol bekor qiladi, shuning
// uchun bu qiymat faqat BOSHQA jarayon (admin vositalari) yozganda ahamiyatli.
const entityCacheTTL = 2 * time.Second

// loadDotEnv — loyiha ildizidagi .env faylni o'qiydi (bor bo'lsa).
// Tizim muhitida allaqachon o'rnatilgan o'zgaruvchilar ustun turadi.
// Maxfiy qiymatlar (kalitlar, parollar) faqat shu faylda saqlanadi,
// kodga hech qachon yozilmaydi.
func loadDotEnv() {
	data, err := os.ReadFile(".env")
	if err != nil {
		return
	}
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		k = strings.TrimSpace(k)
		v = strings.Trim(strings.TrimSpace(v), `"'`)
		if os.Getenv(k) == "" {
			os.Setenv(k, v)
		}
	}
	slog.Info(".env yuklandi")
}

// firebaseServiceAccount — FCM xizmat akkaunti JSON'ini ikki
// manbadan biridan oladi.
//
// ┌─ NEGA IKKI YO'L ──────────────────────────────────────────────────┐
// `.env` parseri QATORMA-QATOR ishlaydi (`loadDotEnv`). Xizmat
// akkaunti JSON'i esa Google'dan CHIROYLI (ko'p qatorli) holda
// yuklab olinadi. Uni to'g'ridan-to'g'ri `.env` ga ko'chirsangiz
// faqat BIRINCHI QATOR o'qiladi va xato "kalit PEM formatida emas"
// bo'lib chiqadi — sababi esa umuman ko'rinmaydi.
//
// Shuning uchun FAYL YO'LI afzal: JSON o'z holicha qoladi, hech
// nimani bitta qatorga siqish shart emas.
//
//	FIREBASE_SERVICE_ACCOUNT_FILE=./secrets/fcm.json   (tavsiya)
// nosemgrep: generic.secrets.security.detected-google-gcm-service-account.detected-google-gcm-service-account -- izohdagi namuna, sir emas
//	FIREBASE_SERVICE_ACCOUNT_JSON={"type":"service_account",...}
//
// Ikkalasi ham berilsa INLINE ustun turadi (konteynerlarda odatda
// muhit o'zgaruvchisi ishlatiladi).
// └───────────────────────────────────────────────────────────────────┘

// parseEnvBool — env o'zgaruvchisini bool qilib o'qiydi.
// Qaytarilgan 2-qiymat (set) — bu o'zgaruvchi aniq belgilanganmi yoki yo'qmi
// (default dan farqlanish uchun). Qabul qilinadigan qiymatlar (case insensitive):
// true/1/yes/on → true; false/0/no/off → false.
func parseEnvBool(key string) (value, set bool) {
	raw := os.Getenv(key)
	if raw == "" {
		return false, false
	}
	v, err := strconv.ParseBool(strings.TrimSpace(strings.ToLower(raw)))
	if err != nil {
		slog.Warn("muhit o'zgaruvchisi bool emas — false deb qabul qilinadi",
			"nom", key, "qiymat", raw)
		return false, true
	}
	return v, true
}

func firebaseServiceAccount() string {
	if v := strings.TrimSpace(os.Getenv("FIREBASE_SERVICE_ACCOUNT_JSON")); v != "" {
		return v
	}
	path := strings.TrimSpace(os.Getenv("FIREBASE_SERVICE_ACCOUNT_FILE"))
	if path == "" {
		return ""
	}
	data, err := os.ReadFile(path) //nolint:gosec // yo'l operator .env da beradi (FIREBASE_SERVICE_ACCOUNT_FILE), foydalanuvchi kiritmasi emas
	if err != nil {
		// Yo'l berilgan, lekin o'qib bo'lmadi — bu ANIQ konfiguratsiya
		// xatosi, jimgina "push o'chirilgan" deb o'tib ketmaymiz.
		slog.Error("FIREBASE_SERVICE_ACCOUNT_FILE o'qib bo'lmadi — push o'chirilgan holda davom etiladi",
			"path", path, "err", err)
		return ""
	}
	return string(data)
}

// apiLogWriter — log chiqishi: doim stdout, `API_LOG_FILE` berilgan bo'lsa
// shu faylga ham (oxiriga qo'shib yoziladi).
//
// `ondex run` dev'da `logs\api.log` ni beradi — konsol oynasi yopilsa ham
// log tahlil va o'lchov uchun qoladi (masalan Google Directions so'rovlari
// soni). Prod'da o'rnatilmaydi: Docker loglari stdout'dan olinadi.
// Fayl ochilmasa server TO'XTAMAYDI — faqat stdout qoladi.
func apiLogWriter() io.Writer {
	path := strings.TrimSpace(os.Getenv("API_LOG_FILE"))
	if path == "" {
		return os.Stdout
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil { //nolint:gosec // G703: yo'l operator sozlamasidan (env), so'rovdan emas
		_, _ = os.Stdout.WriteString("API_LOG_FILE papkasi yaratilmadi: " + err.Error() + "\n")
		return os.Stdout
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600) //nolint:gosec // G304: yo'l operator sozlamasidan (env), so'rovdan emas
	if err != nil {
		_, _ = os.Stdout.WriteString("API_LOG_FILE ochilmadi: " + err.Error() + "\n")
		return os.Stdout
	}
	return io.MultiWriter(os.Stdout, f)
}

func main() {
	// `/api -healthcheck` — Docker HEALTHCHECK uchun (FF-20). Image
	// distroless: shell, curl, wget yo'q, shuning uchun tekshiruvni
	// binarning o'zi bajaradi. Hech narsa yuklamaydi, faqat o'z portiga
	// GET /healthz qiladi va 0/1 bilan chiqadi.
	if len(os.Args) > 1 && os.Args[1] == "-healthcheck" {
		os.Exit(selfHealthcheck())
	}
	// Vertikal masshtab: xotira chegarasi konteynerdan (GOMEMLIMIT), CPU
	// soni log'da; pool va outbox ishchilari shu CPU soniga moslashadi.
	runtimex.Apply()
	slog.SetDefault(slog.New(slog.NewTextHandler(apiLogWriter(), nil)))
	loadDotEnv()
	appEnv := strings.TrimSpace(strings.ToLower(os.Getenv("APP_ENV")))
	devMode = appEnv == devEnvValue
	if devMode {
		slog.Warn("DEV REJIM yoqilgan (APP_ENV=development) — OTP kodlar javobda qaytariladi, zaif sozlamalarga ruxsat beriladi")
	} else {
		slog.Info("production rejim", "app_env", appEnv)
	}

	// ┌─ MUHIT INVENTARIZATSIYASI (bug.md 42, 99-bandlar) ─────────────┐
	// Yo'q o'zgaruvchilarni ULAR NIMANI O'CHIRISHI bilan birga logga
	// chiqaradi. Sabab: bu loyihada bir xil xato to'rt marta
	// takrorlangan — kod o'zgaruvchini o'qiydi, prod compose'ida esa
	// u sanab chiqilmagan, va funksiya JIMGINA o'chadi (karta to'lovi,
	// AI, ovoz, email login — beshtasi bir vaqtda o'lik turgan edi).
	//
	// Ro'yxatning o'zi `internal/appenv` da va u ikki tomondan
	// test bilan qulflangan (manba kodi + prod compose).
	// └────────────────────────────────────────────────────────────────┘
	appenv.Report(devMode)

	var orderRepo orders.Repository
	// MM-2.2: modullararo hodisalar navbati (Postgres yoki xotira).
	var outboxStore outbox.Store
	// Statistika manbai — buyurtmalar ombori bilan AYNAN bir obyekt
	// (Postgres yoki xotira), faqat boshqa interfeys orqali.
	var statsSource stats.Source
	var historySource stats.HistorySource
	var tableOrders tables.OrdersSource
	var courierRepo couriers.Repository
	var userRepo users.Repository
	var codeStore users.CodeStore
	var catalogRepo catalog.Repository
	var bookRepo catalog.BookRepository
	var promotionsRepo promotions.Repository
	// Qurt do'konlari mahsulotlari: Postgres rejimida Postgres'da, aks holda xotirada.
	var qurtRepo qurt.Repository = qurtstore.NewMemoryQurtRepo()
	var qurtOrderRepo qurtorders.Repository = qurtstore.NewMemoryQurtOrderRepo()
	var favoritesRepo favorites.Repository
	var pgPool *pgxpool.Pool

	// ---------- Buyurtmalar, foydalanuvchilar, kuryerlar: PostgreSQL ----------
	if dbURL := os.Getenv("DATABASE_URL"); dbURL != "" {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		pool, err := storage.NewPool(ctx, dbURL)
		if err != nil {
			slog.Error("PostgreSQL konfiguratsiya xatosi", "err", err)
			os.Exit(1)
		}
		if err := pool.Ping(ctx); err != nil {
			slog.Error("PostgreSQL'ga ulanib bo'lmadi (docker compose up -d qilinganmi?)", "err", err)
			os.Exit(1)
		}
		if err := storage.Migrate(ctx, pool); err != nil {
			slog.Error("migratsiya xatosi", "err", err)
			os.Exit(1)
		}
		// ┌─ DEMO AKKAUNTLAR FAQAT DEV'DA ────────────────────────────┐
		// Avval bu ikki seed `DATABASE_URL` bor bo'lsa HAR DOIM,
		// ya'ni PRODUCTION'da ham ishlardi va jonli bazaga
		// `+998900000099` raqamli ADMIN hamda demo restoran/kuryer
		// akkauntlarini qo'yardi.
		//
		// NEGA XAVFLI: kirish uchun parol kerak emas — OTP yetarli.
		// Kod esa Telegram orqali keladi. Ya'ni o'sha raqam operator
		// tomonidan kimgadir berilsa yoki kimdir uni Telegramda
		// ro'yxatdan o'tkazsa, o'sha odam SUPERADMIN huquqini qo'lga
		// kiritardi. Demo ma'lumot production bazasida turishining
		// o'zi ham noto'g'ri.
		//
		// ESLATMA: bu o'zgarish MAVJUD qatorlarni O'CHIRMAYDI — u
		// faqat yangi qo'shilishini to'xtatadi. Allaqachon tushib
		// qolgan demo akkauntlar qo'lda o'chirilishi kerak.
		// └────────────────────────────────────────────────────────────┘
		if devMode {
			if err := couriersstore.SeedDemoCouriers(ctx, pool); err != nil {
				slog.Error("seed xatosi", "err", err)
				os.Exit(1)
			}
			if err := identitystore.SeedDemoUsers(ctx, pool); err != nil {
				slog.Error("users seed xatosi", "err", err)
				os.Exit(1)
			}
		}

		// ┌─ SUPERADMIN TAYINLASH ────────────────────────────────────┐
		// Admin roli hech qanday endpoint orqali BERILMAYDI — bu
		// ataylab: aks holda u huquqni ko'tarish (privilege
		// escalation) yuzasi bo'lardi. Yagona yo'l — server
		// sozlamasi, ya'ni serverga kira oladigan odam.
		//
		// FAQAT MAVJUD foydalanuvchini ko'taradi. Yangi akkaunt
		// yaratmaydi: raqam egasi avval odatdagi OTP oqimi bilan
		// ro'yxatdan o'tsin, shunda raqamga egalik allaqachon
		// tasdiqlangan bo'ladi.
		//
		// Har ishga tushishda qayta qo'llanadi (idempotent), shuning
		// uchun rol tasodifan o'zgarib qolsa ham tiklanadi.
		// └────────────────────────────────────────────────────────────┘
		if raw := strings.TrimSpace(os.Getenv("BOOTSTRAP_ADMIN_PHONE")); raw != "" {
			phone, err := users.NormalizePhone(raw)
			if err != nil {
				slog.Error("BOOTSTRAP_ADMIN_PHONE noto'g'ri formatda", "err", err)
				os.Exit(1)
			}
			promoted, err := identitystore.PromoteToAdmin(ctx, pool, phone)
			switch {
			case err != nil:
				// TO'XTATILMAYDI (2026-11-21): bu yerdagi baza xatosi butun
				// API'ni yiqitib, ~5 daqiqa 502 berdi. Admin roli bazada
				// allaqachon turadi — xizmat ishlashda davom etadi, xato
				// esa ERROR sifatida ogohlantirishga tushadi.
				slog.Error("BOOTSTRAP_ADMIN_PHONE qo'llanmadi — admin roli o'zgartirilmadi, API ishlayveradi", "err", err)
			case promoted:
				// WARN darajasi ataylab: huquq berish hodisasi
				// oddiy loglar orasida ko'zdan qochmasligi kerak.
				slog.Warn("BOOTSTRAP_ADMIN_PHONE: foydalanuvchi ADMIN roliga ko'tarildi",
					"phone", phone)
			default:
				slog.Error("BOOTSTRAP_ADMIN_PHONE: bu raqamli foydalanuvchi topilmadi — "+
					"avval shu raqam bilan ilovadan ro'yxatdan o'ting, keyin serverni qayta ishga tushiring",
					"phone", phone)
			}
		}
		pgPool = pool
		pgOrders := ordersstore.NewPgOrderRepo(pool)
		orderRepo = pgOrders
		outboxStore = outbox.NewPgStore(pool)
		statsSource = pgOrders
		historySource = pgOrders
		tableOrders = pgOrders
		courierRepo = couriersstore.NewPgCourierRepo(pool)
		userRepo = identitystore.NewPgUserRepo(pool)
		codeStore = identitystore.NewPgCodeStore(pool)
		favoritesRepo = catalogstore.NewPgFavoritesRepo(pool)
		slog.Info("rejim: PostgreSQL (buyurtmalar, foydalanuvchilar, kuryerlar)")
	} else {
		courierRepo = couriersstore.NewMemoryCourierRepo(
			couriers.Courier{ID: "c1", Name: "Aziz", Lat: 41.0056, Lng: 71.2378, Available: true, Approved: true, VehicleType: couriers.VehicleMoped, Rating: 5.0},
			couriers.Courier{ID: "c2", Name: "Bekzod", Lat: 41.0010, Lng: 71.2400, Available: true, Approved: true, VehicleType: couriers.VehicleBike, Rating: 5.0},
			couriers.Courier{ID: "c3", Name: "Doniyor", Lat: 40.9980, Lng: 71.2330, Available: true, Approved: true, VehicleType: couriers.VehicleFoot, Rating: 5.0},
		)
		memOutbox := outbox.NewMemoryStore()
		memOrders := ordersstore.NewMemoryOrderRepo().WithOutbox(memOutbox)
		orderRepo = memOrders
		outboxStore = memOutbox
		statsSource = memOrders
		historySource = memOrders
		tableOrders = memOrders
		userRepo = identitystore.NewMemoryUserRepo(identitystore.DemoUsers()...).WithOutbox(memOutbox)
		codeStore = identitystore.NewMemoryCodeStore()
		favoritesRepo = catalogstore.NewMemoryFavoritesRepo()
		slog.Warn("rejim: in-memory (DATABASE_URL berilmagan — ma'lumotlar server o'chsa yo'qoladi)")
	}

	// ---------- Katalog va qurt: PostgreSQL (DB-1) ----------
	// Egasi qarori (2026-12-04): ekotizimda BITTA baza. Katalog (restoran, menyu,
	// aksiya, kafe kitoblari) va qurt (mahsulot, buyurtma) `catalog` va `qurt`
	// sxemalarida. Avval MongoDB'da edi; 2026-12 da bir martalik ko'chirish
	// (`catalog.import_log`) bilan Postgres'ga o'tkazildi va Mongo olib tashlandi.
	//
	// Postgres yo'q va dev -> xotira (ogohlantirish bilan). Postgres yo'q va
	// production -> DARHOL TO'XTASH: katalogsiz "ishlayotgan, lekin bo'sh
	// do'kon" jimgina ko'tarilmasin.
	switch {
	case pgPool != nil:
		if devMode {
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			if err := catalogstore.SeedDemoCatalogPg(ctx, pgPool); err != nil {
				slog.Error("catalog seed xatosi", "err", err)
				os.Exit(1)
			}
			cancel()
		}
		pgCatalog := catalogstore.NewPgCatalogRepo(pgPool)
		catalogRepo = pgCatalog
		bookRepo = pgCatalog
		promotionsRepo = catalogstore.NewPgPromotionsRepo(pgPool)
		qurtRepo = qurtstore.NewPgQurtRepo(pgPool, httpapi.NewID)
		qurtOrderRepo = qurtstore.NewPgQurtOrderRepo(pgPool)
		slog.Info("rejim: PostgreSQL (katalog, qurt)")
		setupMeiliSearch(pgCatalog)
	case devMode:
		catalogRepo = catalogstore.NewMemoryCatalogRepo(catalogstore.DemoRestaurants(), catalogstore.DemoProducts())
		promotionsRepo = catalogstore.NewMemoryPromotionsRepo()
		slog.Warn("rejim: in-memory (katalog) - DATABASE_URL berilmagan; " +
			"ma'lumot server o'chsa YO'QOLADI, faqat tez sinov uchun")
	default:
		slog.Error("DATABASE_URL berilmagan - katalog manbai yo'q. Production'da bu MAJBURIY.")
		os.Exit(1)
	}

	// ---------- Narxlash yo'lidagi takroriy o'qishlar uchun QISQA kesh ----------
	//
	// Restoran, taom va aksiya har `/quote` va buyurtmada bazadan qayta
	// o'qilardi (yuklama sinovida aynan shular to'yinishga olib keldi).
	// Dekoratorlar yozishda kalitni DARHOL bekor qiladi, shuning uchun
	// o'zgarish shu jarayonda lahzada ko'rinadi (`storage/ttlcache.go`).
	catalogRepo = catalogstore.NewCachedCatalog(catalogRepo, entityCacheTTL)
	promotionsRepo = catalogstore.NewCachedPromotions(promotionsRepo, entityCacheTTL)

	// ---------- Mahsulot rasmlari: Cloudflare R2 yoki lokal disk ----------
	var imageStore images.Store
	// 3D maket havolalarini imzolovchi va rasm/maket uchun ommaviy
	// baza manzil (`scene_access.go` da kalit ajratish uchun).
	var sceneSigner *scenes.Signer
	var scenesUnavailable bool
	var mediaPublicBaseURL string
	if r2Bucket := os.Getenv("R2_BUCKET"); r2Bucket != "" {
		accountID := os.Getenv("R2_ACCOUNT_ID")
		accessKey := os.Getenv("R2_ACCESS_KEY_ID")
		secretKey := os.Getenv("R2_SECRET_ACCESS_KEY")
		publicURL := os.Getenv("R2_PUBLIC_URL")
		if accountID == "" || accessKey == "" || secretKey == "" || publicURL == "" {
			slog.Error("R2_BUCKET berilgan, lekin R2_ACCOUNT_ID/R2_ACCESS_KEY_ID/R2_SECRET_ACCESS_KEY/R2_PUBLIC_URL to'liq emas")
			os.Exit(1)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		r2, err := images.NewR2Store(ctx, accountID, accessKey, secretKey, r2Bucket, publicURL)
		cancel()
		if err != nil {
			slog.Error("R2 konfiguratsiya xatosi", "err", err)
			os.Exit(1)
		}
		imageStore = r2
		mediaPublicBaseURL = publicURL
		slog.Info("rejim: Cloudflare R2 (rasm saqlash)")

		// ┌─ 3D MAKETLAR UCHUN ALOHIDA, YOPIQ BUCKET ──────────────────┐
		// Maket rasm emas: u ~100-220 MB va ichida bajariladigan kod
		// bor. Rasmlar bucket'i OMMAVIY, R2 da esa ommaviylik butun
		// bucket uchun yoqiladi — ya'ni bir joyda saqlansa maket ham
		// ommaviy bo'lib qolardi.
		//
		// Sozlanmagan bo'lsa xato EMAS: maket havolasi avvalgidek
		// qaytadi, lekin baribir faqat kirgan foydalanuvchiga
		// (`internal/httpapi/scene_access.go`).
		// └────────────────────────────────────────────────────────────┘
		if sceneBucket := strings.TrimSpace(os.Getenv("R2_SCENES_BUCKET")); sceneBucket != "" {
			// ┌─ ALOHIDA, FAQAT-O'QISH TOKENI (tavsiya etiladi) ───────┐
			// Rasmlar tokeni YOZISH huquqiga ega — usiz panel rasm
			// yuklay olmaydi. Maketga esa faqat O'QISH kerak: fayl
			// R2 paneli orqali qo'lda qo'yiladi.
			//
			// Shuning uchun maketlar uchun alohida, faqat shu
			// bucket'ga va faqat o'qishga ruxsat berilgan token
			// ishlatish mumkin. Berilmasa — rasmlar tokeni
			// ishlatiladi va hammasi avvalgidek ishlaydi.
			//
			// Foydasi: bu token FAQAT imzolash uchun serverda turadi.
			// U oshkor bo'lsa ham u bilan hech narsa YOZIB yoki
			// O'CHIRIB bo'lmaydi.
			// └────────────────────────────────────────────────────────┘
			sceneKey := strings.TrimSpace(os.Getenv("R2_SCENES_ACCESS_KEY_ID"))
			sceneSecret := os.Getenv("R2_SCENES_SECRET_ACCESS_KEY")
			if sceneKey == "" || sceneSecret == "" {
				sceneKey, sceneSecret = accessKey, secretKey
				slog.Info("3D maket uchun alohida token berilmagan — rasmlar tokeni ishlatiladi " +
					"(ishlaydi, lekin u YOZISH huquqiga ham ega)")
			}
			sctx, scancel := context.WithTimeout(context.Background(), 10*time.Second)
			sg, err := scenes.New(sctx, accountID, sceneKey, sceneSecret, sceneBucket, scenes.DefaultTTL)
			scancel()
			if err != nil {
				// ┌─ NEGA TO'XTAMAYMIZ ────────────────────────────────┐
				// 3D maket — IXTIYORIY funksiya. Uning bucket'i
				// noto'g'ri sozlangani butun buyurtma tizimini
				// to'xtatmasligi kerak (MongoDB yoki rasm bucket'idan
				// farqi shunda).
				//
				// Lekin taklif ham KO'RSATILMAYDI: manzil endi yopiq
				// bucket'ga ishora qiladi va uni ochiq berish mijozni
				// 404 ga olib borardi. "Yarim ishlaydigan" holat yo'q.
				// └────────────────────────────────────────────────────┘
				slog.Error("3D maket bucket'iga kirib bo'lmadi — MAKET TAKLIFI O'CHIRILDI "+
					"(qolgan hamma narsa ishlaydi). R2 tokenida shu bucket uchun ruxsat bormi?",
					"bucket", sceneBucket, "err", err)
				scenesUnavailable = true
			} else {
				sceneSigner = sg
				slog.Info("rejim: 3D maketlar YOPIQ bucket'da (muddatli havola)",
					"bucket", sceneBucket, "muddat", scenes.DefaultTTL)
			}
		} else {
			slog.Warn("R2_SCENES_BUCKET yo'q — 3D maket ommaviy bucket'dan beriladi; " +
				"havola faqat kirgan foydalanuvchiga ko'rsatiladi, lekin MUDDATSIZ")
		}
		// Brauzer 3D modelni (GLB) `fetch` orqali oladi va bu boshqa
		// domendan CORS sarlavhasini TALAB qiladi. Rasmlar `<img>`
		// bilan ko'rsatilgani uchun bu ilgari kerak bo'lmagan.
		// Mavjud qoida bo'lsa tegilmaydi (`EnsurePublicReadCORS`).
		//
		// ALOHIDA kontekst: yuqoridagi `ctx` R2 klientini qurish uchun
		// edi va `cancel()` allaqachon chaqirilgan.
		corsCtx, corsCancel := context.WithTimeout(context.Background(), 10*time.Second)
		if err := r2.EnsurePublicReadCORS(corsCtx); err != nil {
			// Odatiy sabab: R2 tokenida bucket SOZLAMALARI huquqi yo'q
			// (faqat obyekt o'qish/yozish) — bu to'g'ri, eng kam huquq.
			// Mobil ilova baribir ishlaydi (`model_3d_view.dart` sahifa
			// origin'ini model domeniga qo'yadi), lekin VEB/Mini App
			// uchun qoida Cloudflare panelidan qo'lda qo'yilishi kerak:
			// R2 → bucket → Settings → CORS Policy → GET/HEAD, origin *.
			// Ilgari bu har ishga tushishda YOLG'ON ogohlantirish berardi (qoida
			// panelda qo'yilgan edi). Endi CDN'ning o'zidan haqiqiy preflight bilan
			// tekshiriladi va faqat CORS rostdan yo'q bo'lsa ogohlantiriladi.
			if publicCORSWorks(corsCtx, publicURL) {
				slog.Info("R2 CORS: token bucket sozlamasini o'zgartira olmaydi (eng kam huquq), " +
					"qoida Cloudflare panelida qo'yilgan va ishlayapti")
			} else {
				slog.Warn("R2 CORS qoidasi YO'Q — veb/Mini App'da 3D model yuklanmaydi "+
					"(Cloudflare panelidan qo'ying: R2 → bucket → Settings → CORS Policy → GET/HEAD)",
					"err", err)
			}
		}
		corsCancel()
	} else if devMode {
		imageStore = images.NewLocalStore("uploads")
		slog.Warn("rejim: lokal disk (media saqlash) — R2_BUCKET berilmagan. " +
			"FAQAT dev uchun: fayllar server diskida qoladi va deploy'da yo'qoladi")
	} else {
		// ┌─ FAIL-CLOSED: PRODUCTION'DA FAQAT R2 ─────────────────────┐
		// Barcha media (taom rasmlari, 3D modellar, kelajakdagi video
		// va hujjatlar) obyekt omborida turishi SHART.
		//
		// Lokal disk production'da jimgina ma'lumot yo'qotadi:
		// konteyner qayta yaratilganda (har deploy) `uploads/` papkasi
		// bo'shab qoladi — restoranlar menyusidagi rasmlar va 3D
		// modellar birdaniga yo'qoladi, xato esa hech qayerda
		// ko'rinmaydi. Bu MongoDB'siz ishga tushish bilan bir xil
		// toifadagi xato, shuning uchun javob ham bir xil: to'xtash.
		// └───────────────────────────────────────────────────────────┘
		slog.Error("R2_BUCKET berilmagan — media ombori yo'q. " +
			"Production'da bu MAJBURIY: rasm, 3D model va boshqa fayllar " +
			"faqat Cloudflare R2 da saqlanadi (lokal disk deploy'da yo'qoladi).")
		os.Exit(1)
	}

	// ---------- 3D model generatsiyasi (ixtiyoriy) ----------
	// TRIPO_API_KEY berilmasa xizmat O'CHIQ bo'ladi: tegishli
	// endpointlar 503 qaytaradi, qolgan hamma narsa normal ishlaydi.
	// Bu — R2/Redis/Telegram bilan bir xil falsafa: ixtiyoriy
	// komponent hech qachon ilovani to'xtatmaydi.
	//
	// KALIT FAQAT SHU YERDA O'QILADI va hech qachon mijozga
	// yuborilmaydi (`internal/httpapi/routes_model3d.go` izohiga
	// qarang).
	var model3DSvc *model3d.Service
	var model3DLimiter *ratelimit.Limiter
	if tripoKey := strings.TrimSpace(os.Getenv("TRIPO_API_KEY")); tripoKey != "" {
		gen := model3d.NewTripoClient(
			tripoKey,
			os.Getenv("TRIPO_BASE_URL"),      // bo'sh = rasmiy manzil
			os.Getenv("TRIPO_MODEL_VERSION"), // bo'sh = provayder standarti
		)
		// Kuzatuvchi (`SetOnUpdate`) `httpapi.New` ichida ulanadi.
		model3DSvc = model3d.NewService(gen, imageStore, catalogRepo, model3d.DefaultConfig(), nil)
		// Restoran uchun: soatiga ~20 ta generatsiya, qisqa muddatda
		// 5 tagacha ketma-ket. Har biri tashqi xizmatda pul sarflaydi.
		model3DLimiter = ratelimit.New(20.0/3600.0, 5).Shared("model3DLimiter")
		slog.Info("3D model generatsiyasi yoqilgan", "provayder", gen.Name())
	} else {
		slog.Info("3D model generatsiyasi o'chiq — TRIPO_API_KEY berilmagan")
	}

	// ---------- Redis: kesh + OTP kodlar (ixtiyoriy) ----------
	// Redis bo'lmasa (REDIS_ADDR berilmagan yoki ulanib bo'lmasa) — kesh
	// butunlay o'chirilgan holda ishlaydi (har so'rov to'g'ridan-to'g'ri
	// bazaga tushadi, faqat sekinroq) va OTP kodlar yuqorida tanlangan
	// asosiy bazada (Postgres yoki xotira) qolaveradi — Mongo/R2 kabi boshqa
	// ixtiyoriy komponentlar bilan bir xil falsafa: Redis hech qachon
	// ilovani to'xtatmaydi, faqat mavjud bo'lganda tezlashtiradi.
	redisClient := cache.Connect(os.Getenv("REDIS_ADDR"))
	redisCache := cache.New(redisClient)
	if redisClient != nil {
		codeStore = identitystore.NewRedisCodeStore(redisClient)
		// SSO-Redis: nomlangan rate limiterlar barcha API nusxalarida umumiy
		// (Redis xato bersa har biri o'z xotirasidagi cheklovga o'tadi).
		ratelimit.UseBackend(redisbackend.NewRedisRateBackend(redisClient))
		slog.Info("rejim: Redis (OTP kodlar, rate limit, urinishlar hisobi)")
	} else if !devMode {
		slog.Warn("XAVFSIZLIK: Redis yo'q — rate limit va urinishlar hisobi faqat jarayon xotirasida (bir nechta nusxada bo'linmaydi)")
	}

	// JWT_SECRET — production'da MAJBURIY va yetarlicha uzun bo'lishi
	// shart. Avval faqat bo'sh-emaslik tekshirilardi, ya'ni bir belgili
	// kalit ham o'tib ketardi (HS256 uchun bu amalda brute-force
	// qilinadigan darajada zaif).
	const minSecretLen = 32
	jwtSecret := os.Getenv("JWT_SECRET")
	if !devMode {
		if jwtSecret == "" {
			slog.Error("JWT_SECRET majburiy (production rejim)")
			os.Exit(1)
		}
		if len(jwtSecret) < minSecretLen {
			slog.Error("JWT_SECRET juda qisqa",
				"uzunligi", len(jwtSecret), "kamida", minSecretLen)
			os.Exit(1)
		}
	} else if jwtSecret == "" {
		jwtSecret = "dev-secret-almashtiring" //nolint:gosec // faqat dev rejimida; production'da JWT_SECRET majburiy
		slog.Warn("JWT_SECRET berilmagan — FAQAT dev uchun mo'ljallangan standart kalit ishlatilyapti")
	}
	// JWT_SECRET endi KIRISH TOKENI uchun ishlatilmaydi (eski HS256 butunlay
	// olib tashlandi, ONDEXECOSY-483) — faqat undan olinadigan yordamchi
	// kalitlar: OTP pepper (`users.NewService`), AI tarixi imzosi va h.k.
	//
	// revoked — foydalanuvchi darajasida bekor qilish (chiqish, parol
	// almashtirish, akkaunt o'chirilishi, kuryer tasdig'i olinishi). Yozuv
	// ENG UZUN markaziy sessiya (mijoz: 180 kun mutlaq) yashaguncha turishi
	// SHART: aks holda undan oldin ochilgan sessiya yozuv o'chgach tirilardi.
	const revokeTTL = 180 * 24 * time.Hour
	revokedSessions := revoke.New(redisClient, revokeTTL)
	// Tezlik cheklovi mijoz IP'siga tayanadi. `X-Forwarded-For` FAQAT
	// shu ro'yxatdagi manbalardan qabul qilinadi — aks holda istalgan
	// mijoz sarlavhani o'zi yozib, barcha IP cheklovlarini (SMS, login,
	// pullik geokodlash) chetlab o'tardi. Bo'sh bo'lsa sarlavha umuman
	// o'qilmaydi; reverse-proxy orqasiga qo'yilganda sozlash SHART.
	httpapi.SetTrustedProxies(strings.Split(os.Getenv("TRUSTED_PROXIES"), ","))

	allowedOrigins := strings.Split(os.Getenv("ALLOWED_ORIGINS"), ",")
	hub := ws.NewHub(allowedOrigins)
	wsTickets := ws.NewTicketStore()
	// ---------- Bildirishnoma qatlami ----------
	//
	// Tartib: DB'ga yozish -> WebSocket -> (ilova yopiq bo'lsa) push.
	// Yuborish HTTP so'rov yo'lini BLOKLAMAYDI (`notify.Service`).
	var notifStore notify.Store
	var tokenStore notify.TokenStore
	if pgPool != nil {
		notifStore = notifystore.NewPgNotificationStore(pgPool)
		pgTokens := notifystore.NewPgTokenStore(pgPool)
		tokenStore = pgTokens
		// Eskirgan push manzillari (ONDEXECOSY-566): ilova 60 kun
		// ochilmagan qurilmalar - FCM bir oyda "eskirgan" deydi, Android
		// 270 kunda o'chiradi. 60 kun - order paytida ilova baribir
		// ochiladi, ya'ni faol foydalanuvchi yo'qolmaydi.
		safego.Go("push.pruneStale", func() {
			for {
				ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
				if n, err := pgTokens.PruneStale(ctx, 60*24*time.Hour); err != nil {
					slog.Warn("push: eskirgan manzillar tozalanmadi", "err", err)
				} else if n > 0 {
					slog.Info("push: eskirgan manzillar o'chirildi", "soni", n)
				}
				cancel()
				time.Sleep(24 * time.Hour)
			}
		})
	} else {
		// Postgres yo'q (dev/test) — xotirada. Server qayta ishga
		// tushganda tarix yo'qoladi, lekin oqim bir xil ishlaydi.
		notifStore = notifystore.NewMemoryNotificationStore()
		tokenStore = notifystore.NewMemoryTokenStore()
		slog.Warn("bildirishnomalar XOTIRADA saqlanadi (DATABASE_URL yo'q) — restartda yo'qoladi")
	}
	notifSvc := notify.NewService(notifStore, hub, httpapi.NewID)

	// ---------- Qaysi ilovadan kirgani (superadmin paneli) ----------
	//
	// Har bir autentifikatsiyalangan so'rovdagi `X-Ondex-Client`
	// sarlavhasidan to'ldiriladi (`internal/httpapi/devices.go`).
	var deviceStore users.DeviceStore
	if pgPool != nil {
		deviceStore = identitystore.NewPgDeviceStore(pgPool)
	} else {
		deviceStore = identitystore.NewMemoryDeviceStore()
	}

	// FCM push — `FIREBASE_SERVICE_ACCOUNT_JSON` bo'lmasa o'chirilgan
	// holda davom etadi (SMTP/Eskiz bilan bir xil naqsh).
	if fcm, err := notify.NewFCM(firebaseServiceAccount()); err != nil {
		slog.Error("FCM sozlamasi noto'g'ri — push o'chirilgan holda davom etiladi", "err", err)
	} else if fcm != nil {
		notifSvc = notifSvc.WithPush(fcm, tokenStore)
		slog.Info("rejim: FCM push yoqilgan")
	} else {
		slog.Warn("FIREBASE_SERVICE_ACCOUNT_JSON yo'q — push yuborilmaydi (ilova yopiq bo'lsa xabar yetmaydi)")
	}

	notifier := notify.NewLive(notifSvc).
		// Kuryer taklifi ilova YOPIQ bo'lsa push bilan boradi — push
		// tokenlari kuryerning AKKAUNTIGA bog'langan.
		WithCourierUserLookup(func(ctx context.Context, courierID string) (string, error) {
			u, err := userRepo.GetByRoleEntity(ctx, users.RoleCourier, courierID)
			if err != nil {
				return "", err
			}
			return u.ID, nil
		}).
		// Stol buyurtmasi tayyor bo'lganda push kimga ketishini
		// shu funksiya hal qiladi. `notify` paketi `users` ga
		// bog'lanmasligi uchun bog'liqlik shu yerda, `main` da
		// ulanadi (`Verifier.ContactHook` bilan bir xil naqsh).
		WithWaiterLookup(func(ctx context.Context, restaurantID string) ([]string, error) {
			all, err := userRepo.ListByRole(ctx, users.RoleWaiter)
			if err != nil {
				return nil, err
			}
			ids := make([]string, 0, 4)
			for _, u := range all {
				if u.EntityID == restaurantID {
					ids = append(ids, u.ID)
				}
			}
			return ids, nil
		})
	// Email yuborish — SMS bilan bir xil naqsh: `.env` da SMTP_HOST
	// bo'lsa haqiqiy yuborish, bo'lmasa dev log. Sozlanmagan bo'lsa
	// email oqimlari ANIQ xato bilan rad etiladi (`users` paketidagi
	// `ErrEmailSendUnavailable`) — jimgina "yuborildi" deyilmaydi.
	// ── Restoran "Bildirishnomalar" markazi (`internal/alerts`) ──
	//
	// Buyurtma, to'lov, xodim va kuryer hodisalari AVVAL bazaga yoziladi,
	// keyin restoran rahbariyati kanaliga jonli yuboriladi.
	var alertStore alerts.Store
	if pgPool != nil {
		alertStore = notifystore.NewPgAlertStore(pgPool)
	} else {
		alertStore = notifystore.NewMemoryAlertStore()
		slog.Warn("rejim: in-memory (restoran bildirishnomalari) — server qayta ishga tushganda yo'qoladi")
	}
	alertsSvc := alerts.NewService(alertStore, hub, httpapi.NewID).WithOrders(orderRepo.GetByID)

	// ── Qo'llab-quvvatlash: aloqa ma'lumotlari va restoran ↔ admin chati ──
	var supportStore support.Store
	if pgPool != nil {
		supportStore = supportstore.NewPgSupportStore(pgPool)
	} else {
		supportStore = supportstore.NewMemorySupportStore()
		slog.Warn("rejim: in-memory (qo'llab-quvvatlash chati) — server qayta ishga tushganda yo'qoladi")
	}
	supportSvc := support.NewService(supportStore, hub, httpapi.NewID)

	emailSender, emailConfigured := notify.NewEmailSender()
	if emailConfigured {
		slog.Info("rejim: SMTP (email tasdiqlash yoqilgan)", "host", os.Getenv("SMTP_HOST"))
	} else if devMode {
		slog.Warn("SMTP sozlanmagan — email kodlar faqat logga yoziladi (dev)")
	} else {
		slog.Warn("SMTP sozlanmagan — email orqali ro'yxatdan o'tish/tiklash ISHLAMAYDI")
	}

	// Firebase Phone Auth — SMS kodni FIREBASE yuboradi va tekshiradi;
	// biz faqat natijadagi ID tokenni tekshiramiz. Maxfiy kalit KERAK
	// EMAS: tekshiruv Google'ning ochiq sertifikatlari bilan bajariladi,
	// shuning uchun `.env` da faqat loyiha ID'si turadi.
	firebaseVerifier := firebaseauth.New(strings.TrimSpace(os.Getenv("FIREBASE_PROJECT_ID")))
	if firebaseVerifier.ProjectID() != "" {
		slog.Info("rejim: Firebase Phone Auth yoqilgan", "project", firebaseVerifier.ProjectID())
	} else {
		slog.Warn("FIREBASE_PROJECT_ID yo'q — /auth/firebase o'chirilgan")
	}

	// ---------- OTP yetkazish zanjiri ----------
	//
	// Uchta pog'ona, har biri MUSTAQIL sozlanadi va biri yo'q bo'lsa
	// ilova keyingisiga o'tadi:
	//
	//   1. Telegram bot   — bepul; foydalanuvchi botni ochishi kerak
	//   2. Firebase       — ilova tomonida (client SDK), pullik SMS
	//   3. Eskiz.uz       — mahalliy SMS provayderi, so'mda
	//
	// Uchalasi ham OXIRIDA BIR XIL yo'lga tushadi: kod `CodeStore` ga
	// yoziladi va `POST /auth/verify` bilan tekshiriladi (Firebase
	// bundan mustasno — u o'z tokenini beradi). Shu sabab yangi
	// tasdiqlash mantiqi yozilmadi.
	eskizEnabled, eskizEnabledSet := parseEnvBool("ESKIZ_ENABLED")

	// ┌─ "O'CHIRILGAN" NIMANI ANGLATADI ───────────────────────────────┐
	// `ESKIZ_ENABLED=false` SMS kanalini o'chiradi. Lekin standart
	// qiymat `LogSms` va u ikki ish qiladi: kodni logga OCHIQ yozadi
	// va `nil` qaytaradi. Ya'ni oddiygina "o'chirdim" deb qo'yish
	// production'da 47-banddagi teshikni QAYTA OCHADI — logga kira
	// olgan har kim istalgan raqamga kirish oqimini boshlab, kodni
	// logdan o'qib, akkauntni parolsiz egallaydi.
	//
	// Shuning uchun o'chirish production'da `DisabledSms` ga tushadi:
	// kod hech qayerga yozilmaydi va SMS yo'li ANIQ xato qaytaradi
	// (jimgina "yuborildi" bo'lmaydi). Dev'da esa `LogSms` qoladi —
	// u yerda kod aynan logdan olinadi va provayder bo'lmaydi.
	// └────────────────────────────────────────────────────────────────┘
	smsDisabled := false
	smsOff := func(sabab string) users.SmsSender {
		if devMode {
			slog.Warn("SMS o'chirildi — dev rejim: kodlar LOGGA yoziladi", "sabab", sabab)
			return notify.LogSms{}
		}
		smsDisabled = true
		slog.Warn("rejim: SMS O'CHIQ — kod FAQAT Telegram bot / Firebase orqali yetkaziladi; "+
			"/auth/request-code va SMS'ga tayanadigan oqimlar xato qaytaradi", "sabab", sabab)
		return notify.DisabledSms{}
	}

	var smsSender users.SmsSender = notify.LogSms{}
	if eskiz, ok := notify.NewEskizFromEnv(); ok {
		if eskizEnabledSet && !eskizEnabled {
			smsSender = smsOff("ESKIZ_ENABLED=false")
		} else {
			smsSender = eskiz
			slog.Info("rejim: Eskiz.uz (SMS)")
		}
	} else if eskizEnabledSet && !eskizEnabled {
		smsSender = smsOff("ESKIZ_ENABLED=false va ESKIZ_* sozlanmagan")
	} else if devMode {
		slog.Warn("Eskiz sozlanmagan — SMS kodlar faqat logga yoziladi (FAQAT dev)")
	} else {
		slog.Error("ESKIZ_EMAIL/ESKIZ_PASSWORD berilmagan — SMS yuborilmaydi. " +
			"Agar SMS kerak bo'lmasa (faqat Telegram/Firebase bilan kifoyalasangiz), " +
			".env ga `ESKIZ_ENABLED=false` qo'shib, serverni qayta ishga tushiring.")
		os.Exit(1)
	}

	authSvc := users.NewService(userRepo, codeStore, smsSender, jwtSecret, httpapi.NewID)
	if smsDisabled {
		// `/auth/request-code` endi kod yaratmasdan ANIQ xato beradi
		// ("Telegram bot orqali davom eting") — 500 emas. Izoh:
		// `users.WithoutSms`.
		authSvc = authSvc.WithoutSms()
	}
	// Test akkauntlari (TEST_OTP=true): do'kon sharhlovchilari (Google Play
	// "App access") sobit 666666 kodi bilan kiradi: OnDexGO - +998888888888
	// (faqat kuryer), OnDexPro - +998999999999 (faqat affitsiant). Standart -
	// O'CHIQ. Mijoz, restoran va admin akkaunti hech qachon ochilmaydi
	// (xavfsizlik chegaralari: internal/users/test_login.go).
	if testOTP, _ := parseEnvBool("TEST_OTP"); testOTP {
		// Audit 480: kod ochiq repoda edi (users.TestLoginCode) — istalgan
		// odam prod'da haqiqiy restoranning ofitsianti/kuryeri bo'lib kira
		// olardi. Production'da kod FAQAT maxfiy TEST_OTP_CODE dan olinadi
		// va ommaviy standart qiymat qabul qilinmaydi.
		code, err := testLoginCode(devMode, os.Getenv("TEST_OTP_CODE"))
		if err != nil {
			slog.Error("TEST_OTP: test akkauntlari YOQILMADI", "err", err)
		} else {
			withTest, err := authSvc.WithTestLogin(users.TestLogins, code)
			if err != nil {
				slog.Error("TEST_OTP: test akkauntlarini yoqib bo'lmadi", "err", err)
				os.Exit(1)
			}
			authSvc = withTest
			for _, l := range users.TestLogins {
				slog.Warn("rejim: TEST_OTP YOQIQ - test raqami maxfiy sobit kod bilan kiradi "+
					"(sharhdan keyin o'chiring)", "raqam", l.Phone, "rol", l.Role)
			}
		}
	}
	// Shaddiy QA agenti (ONDEXECOSY-509): QA_PHONES raqamlarining kodi
	// Telegram o'rniga QA qutisiga, u GET /v2/qa/otp dan QA_KEY_SHA256 ga
	// mos kalit bilan olinadi. Ikkalasi ham bo'lsagina yoqiladi.
	qaKeyHash, err := httpapi.ParseQAKeyHash(os.Getenv("QA_KEY_SHA256"))
	if err != nil {
		slog.Error("QA: kalit izi yaroqsiz", "err", err)
		os.Exit(1)
	}
	if qaPhones := splitCSV(os.Getenv("QA_PHONES")); len(qaPhones) > 0 && qaKeyHash != nil {
		withQA, err := authSvc.WithQALogin(qaPhones)
		if err != nil {
			slog.Error("QA: raqamlarni yoqib bo'lmadi", "err", err)
			os.Exit(1)
		}
		authSvc = withQA
		slog.Warn("rejim: QA YOQIQ - QA raqamlarining kodi QA qutisiga tushadi", "soni", len(qaPhones))
	} else {
		qaKeyHash = nil
	}
	// QA sandbox: Shaddiy test restoranlari faqat QA akkauntlariga ko'rinadi
	// (httpapi/qa_sandbox.go). QA_PHONES'siz ma'nosiz - unda o'chiq.
	var qaRestaurants map[string]bool
	if ids := splitCSV(os.Getenv("QA_RESTAURANTS")); len(ids) > 0 && qaKeyHash != nil {
		qaRestaurants = make(map[string]bool, len(ids))
		for _, id := range ids {
			qaRestaurants[id] = true
		}
		slog.Warn("rejim: QA sandbox YOQIQ - test restoranlari faqat QA akkauntlariga", "soni", len(ids))
		authSvc = authSvc.WithQABusinesses(ids)
	}
	if qaKeyHash != nil {
		promoteQAAdmin(pgPool, authSvc, os.Getenv("QA_ADMIN_PHONE"))
	}
	// Dev rejimda SMTP bo'lmasa ham email oqimini SINASH mumkin bo'lsin:
	// kod logga chiqadi va `dev_code` javobda qaytadi. Production'da
	// esa haqiqiy SMTP shart.
	authSvc = authSvc.WithEmail(emailSender, emailConfigured || devMode)

	// Telegram bot — birinchi pog'ona.
	//
	// Kod bot tomonida YARATILMAYDI: raqam tasdiqlangach `IssueCode`
	// chaqiriladi va kod odatdagi do'konga tushadi. Ya'ni bot faqat
	// YETKAZISH kanali, tasdiqlash mantiqi bitta joyda qoladi.
	//
	// `RequestCode` EMAS, aynan `IssueCode`: bot kodni chatning o'zida
	// yetkazadi, SMS kerak emas. `RequestCode` bo'lsa Eskiz nosozligi
	// Telegram orqali kirishni ham o'ldirardi (`IssueCode` izohiga
	// qarang).
	tgClient := telegram.NewClient(os.Getenv("TELEGRAM_BOT_TOKEN"))
	var tgVerifier *telegram.Verifier
	if tgClient.Configured() {
		tgVerifier = telegram.NewVerifier(tgClient,
			func(ctx context.Context, phone string) (string, error) {
				_, code, err := authSvc.IssueCode(ctx, phone)
				return code, err
			},
			users.NormalizePhone,
			5, // kod amal qilish muddati (daqiqa) — users.codeTTL bilan bir xil
		// Kutilayotgan kirish sessiyalari Redis'da ham saqlanadi:
		// busiz HAR DEPLOY o'sha daqiqada Telegram orqali kirayotgan
		// foydalanuvchilarni "havola eskirgan" holatiga tushirardi.
		// Redis yo'q bo'lsa avvalgidek faqat xotirada ishlaydi.
		).WithRedis(redisClient)
		// PUBLIC_BASE_URL — "OnDex'ga qaytish" tugmasi ishora qiladigan
		// manzil. TELEFON BRAUZERI unga chiqa olishi SHART.
		//
		// Dev'da `adb reverse tcp:8080 tcp:8080` bo'lsa `http://localhost:8080`
		// ishlaydi (telefondagi localhost kompyuterga tunnellanadi).
		// Wi-Fi orqali ishlansa LAN IP yozilishi kerak, production'da esa
		// haqiqiy domen.
		publicURL := strings.TrimSpace(os.Getenv("PUBLIC_BASE_URL"))
		// WEB_PUBLIC_BASE_URL — `apps/web`ning o'zi (masalan
		// `https://ondex.uz`), `PUBLIC_BASE_URL` (Go API domeni,
		// `api.ondex.uz`) bilan ADASHTIRMASLIK KERAK. Faqat oddiy
		// brauzerdan "Telegram bilan kirish" uchun (`StartLoginWeb`,
		// `Pending.Web`) — bo'sh bo'lsa o'sha yo'l botning "qaytish"
		// tugmasisiz qoladi (ilova yo'liga ta'sir qilmaydi).
		webPublicURL := strings.TrimSpace(os.Getenv("WEB_PUBLIC_BASE_URL"))
		// ┌─ KALIT QACHON MAJBURIY ────────────────────────────────┐
		// Avval shart `!devMode` edi, ya'ni dev'da fishing teshigi
		// HAR DOIM ochiq turardi. Aslida kalitni tushirib qoldirish
		// uchun yagona uzrli sabab bor edi: uni YETKAZIB bo'lmasligi
		// (kalit faqat "OnDex'ga qaytish" tugmasi orqali boradi,
		// tugma esa ommaviy domensiz umuman yuborilmaydi).
		//
		// Lokal Cloudflare tunnel (scripts/dev_tunnel.ps1) dev'da ham
		// haqiqiy HTTPS domen beradi. Shuning uchun shart endi
		// muhitga emas, YETKAZISH IMKONIYATIGA bog'landi: domen
		// bo'lsa — kalit majburiy, muhitidan qat'i nazar.
		//
		// Production o'zgarishsiz: u yerda `PUBLIC_BASE_URL` doim
		// bor, bo'lmasa ham `!devMode` fail-closed ushlab qoladi.
		// └────────────────────────────────────────────────────────┘
		tgVerifier = tgVerifier.
			WithPublicURL(publicURL).
			WithWebPublicURL(webPublicURL).
			WithConfirmSecretRequired(!devMode || publicURL != "").
			// ┌─ MINI APP BOG'LANISHI ────────────────────────────────┐
			// Kontakt ulashilganda telegram_id ↔ telefon saqlanadi
			// (migration 0031). Busiz Mini App foydalanuvchi kimligini
			// aniqlay olmaydi: `initData` da telefon YO'Q.
			//
			// Hook orqali ulanadi, chunki `internal/telegram` paketi
			// `internal/users` ni import qilmaydi (`WithContactHook`
			// izohiga qarang).
			// └───────────────────────────────────────────────────────┘
			WithContactHook(func(ctx context.Context, tgID int64, phone string) error {
				u, err := authSvc.LinkTelegramPhone(ctx, tgID, phone)
				if err != nil {
					return err
				}
				slog.Info("telegram: raqam bog'landi",
					"telegram_id", tgID, "user_id", u.ID)
				return nil
			})
		// Log HISOBLANGAN qiymatni yozadi, muhitni emas. Avval ikkalasi
		// ham `!devMode` ga qarardi va shart `publicURL` ni hisobga
		// oladigan bo'lgach log YOLG'ON gapira boshlagan edi: dev'da
		// kalit majburiy bo'lsa ham "talab qilinmaydi" deb yozardi.
		secretRequired := !devMode || publicURL != ""
		if !secretRequired {
			slog.Warn("Telegram bilan kirish: tasdiq kaliti TALAB QILINMAYDI " +
				"(dev, PUBLIC_BASE_URL yo'q). Bu fishingga ochiq — havolani " +
				"qurbonga yuborgan odam uning akkauntiga kira oladi. Kalitni " +
				"yoqish uchun PUBLIC_BASE_URL ga OMMAVIY domen bering " +
				"(Telegram localhost'ni rad etadi) — masalan lokal tunnel: " +
				"scripts/dev_tunnel.ps1")
		} else if publicURL == "" {
			slog.Error("PUBLIC_BASE_URL yo'q — \"Telegram bilan kirish\" " +
				"YAKUNLANMAYDI (qaytish tugmasi yuborib bo'lmaydi)")
		}
		// Ilova yo'lidan MUSTAQIL: apps/web'dagi login sahifasi (`/login`)
		// SMS ulanmagan paytda ham ishlashi uchun yagona kanal shu.
		if secretRequired && webPublicURL == "" {
			slog.Error("WEB_PUBLIC_BASE_URL yo'q — brauzerdan \"Telegram bilan " +
				"kirish\" YAKUNLANMAYDI (qaytish tugmasi yuborib bo'lmaydi)")
		}
		// `safego` — recover bilan (bug.md 44-band). Bot polling
		// sikli soatlab ishlaydi va tashqi (Telegram) ma'lumot bilan
		// oziqlanadi: u yerdagi panic butun API'ni yiqitardi.
		safego.Go("telegram.verifier", func() { tgVerifier.Run(context.Background()) })
		slog.Info("rejim: Telegram bot (OTP yetkazish) yoqilgan",
			"qaytish_manzili", publicURL, "web_qaytish_manzili", webPublicURL,
			"kalit_majburiy", secretRequired)
	} else {
		slog.Warn("TELEGRAM_BOT_TOKEN yo'q — /auth/telegram/start o'chirilgan")
	}
	orderSvc := orders.NewService(orderRepo, alertsSvc.WrapOrders(notifier), httpapi.NewID, promotionsRepo)
	// MM-2.2: holat o'zgarishining pul ta'sirlari (to'lov, wallet, keshbek)
	// holat bilan bir tranzaksiyada outbox'ga yoziladi va qayta urinish bilan bajariladi.
	outboxDisp := outbox.NewDispatcher(outboxStore, outboxConfigFromEnv())
	orderSvc.WithOutbox(outboxDisp)
	orderSvc.RegisterOutbox(outboxDisp)
	// Akkaunt o'chirildi -> catalog o'z sevimlilarini o'zi tozalaydi.
	favorites.RegisterOutbox(outboxDisp, favoritesRepo)
	catalogSvc := catalog.NewService(catalogRepo)
	// Aksiya sovg'asi savatga o'zi qo'shiladi (ONDEXECOSY-690).
	orderSvc.WithGifts(catalogSvc)

	// ── Multicard (Rahmat) — restoran Moliya bo'limi ──
	//
	// Kalitlar bo'lmasa klient `nil` bo'lib qoladi va Moliya sahifasi
	// "shlyuz sozlanmagan" holatini ko'rsatadi. Bu Octo'ga UMUMAN
	// ta'sir qilmaydi: ikkala provayder bir-biridan mustaqil.
	multicardBaseURL := os.Getenv("MULTICARD_BASE_URL")
	var multicardClient *multicard.Client
	if mc, err := multicard.New(multicard.Config{
		BaseURL:       multicardBaseURL,
		ApplicationID: os.Getenv("MULTICARD_APPLICATION_ID"),
		Secret:        os.Getenv("MULTICARD_SECRET"),
	}); err == nil {
		multicardClient = mc
		slog.Info("rejim: Multicard (Rahmat) platforma kalitlari ulandi",
			"manzil", multicardBaseURL, "sinov", multicard.IsSandbox(multicardBaseURL))
	} else {
		slog.Warn("MULTICARD_APPLICATION_ID/SECRET yo'q — OnDex shartnomasi ostidagi " +
			"restoranlar uchun Moliya bo'limi o'chiq (o'z kalitlari bilan ulanish ishlayveradi)")
	}

	// ── Sirlarni shifrlash (restoranning O'Z to'lov kalitlari) ──
	//
	// Kalit bo'lmasa imkoniyat O'CHIQ bo'ladi: `secret` ni bazaga ochiq
	// matnda yozishdan ko'ra, ulash tugmasini umuman bermaslik to'g'ri.
	var secrets *secretstore.Box
	if b, err := secretstore.New(secretsEncKey()); err == nil {
		secrets = b
	} else if errors.Is(err, secretstore.ErrNoKey) {
		slog.Warn("SECRETS_ENC_KEY yo'q — restoran o'z to'lov kalitlarini ulay olmaydi")
	} else {
		// Kalit BERILGAN, lekin yaroqsiz — bu jimgina o'tib ketmasligi
		// kerak: deploy paytida yozuv xato ketgan.
		slog.Error("SECRETS_ENC_KEY yaroqsiz — imkoniyat o'chirildi", "err", err)
	}

	// Restoran bo'yicha shlyuz ulanishi: Moliya bo'limi ham, karta
	// orqali to'lov ham SHU reyestrdan klient oladi — ikkisi bir xil
	// kalit bilan ishlashi uchun (`internal/payments/mcconnect`).
	mcRegistry := mcconnect.NewRegistry(
		func(ctx context.Context, restaurantID string) (mcconnect.Credentials, error) {
			rest, err := catalogRepo.GetRestaurant(ctx, restaurantID)
			if err != nil {
				return mcconnect.Credentials{}, err
			}
			return mcconnect.Credentials{
				AppID:          rest.MulticardAppID,
				SecretEnc:      rest.MulticardSecretEnc,
				StoreID:        rest.MulticardStoreID,
				TaxMXIK:        rest.MulticardTaxMXIK,
				TaxPackageCode: rest.MulticardTaxPackageCode,
			}, nil
		},
		secrets, multicardBaseURL, multicardClient)

	// ── OnDex Wallet (keshbek + hamyondan to'lash) ──
	//
	// Tashqi provayder EMAS (Octo'dan farqli) — faqat ichki ledger,
	// shuning uchun ATAYLAB shartsiz yoqilgan (Postgres bo'lmasa
	// xotirada, server qayta ishga tushganda yo'qoladi — xuddi boshqa
	// modullar kabi). Reja: F:\ChustApp\ondexwallet.md.
	var walletRepo wallet.Repository
	if pgPool != nil {
		walletRepo = walletstore.NewPostgresWalletRepo(pgPool)
	} else {
		walletRepo = walletstore.NewMemoryWalletRepo()
		slog.Warn("rejim: in-memory (OnDex Wallet) — server qayta ishga tushganda yo'qoladi")
	}
	walletSvc := wallet.NewService(walletRepo, httpapi.NewID)

	// Markaziy sessiya va token xizmati (A2): Ed25519 + JWKS + refresh rotatsiyasi.
	// CC-0.2: admin faqat ruxsat etilgan tarmoqlardan (ixtiyoriy). Noto'g'ri qiymat —
	// server ishga TUSHMAYDI: cheklov jimgina "hammaga ochiq" bo'lib qolmasin.
	adminNets, err := httpapi.ParseAdminNets(os.Getenv("ADMIN_ALLOWED_CIDRS"))
	if err != nil {
		slog.Error("admin IP cheklovi noto'g'ri — server to'xtatildi", "err", err)
		os.Exit(1)
	}
	if len(adminNets) > 0 {
		slog.Info("rejim: admin faqat ruxsat etilgan tarmoqlardan", "tarmoqlar", len(adminNets))
	}
	identitySvc := buildIdentity(devMode, pgPool, userRepo)
	// ONDEXECOSY-483: markaziy sessiya — YAGONA kirish yo'li (eski HS256 yo'q).
	// Usiz hech kim kira olmaydi: production'da jim ishlab turish o'rniga
	// darhol to'xtaymiz (sabab yuqoridagi ERROR'da).
	if identitySvc == nil && !devMode {
		slog.Error("markaziy sessiya xizmati qurilmadi — kirish imkonsiz, server to'xtatildi")
		os.Exit(1)
	}
	// Yangi qurilmadan kirish — egasining Telegram'iga xabar (135).
	wireNewDeviceAlerts(identitySvc, tgClient, userRepo, os.Getenv("AUTH_ISSUER"))
	// Merchant ruxsatlari (A3): rol shablonlari koddan bazaga yoziladi.
	authzCtx, authzCancel := context.WithTimeout(context.Background(), 15*time.Second)
	authzSvc := buildAuthz(authzCtx, pgPool)
	authzCancel()
	// Merchant kirishi (A3b): parol/kod + egasi uchun majburiy TOTP.
	merchantAuth := buildMerchantAuth(devMode, identitySvc, authzSvc, pgPool, secrets, authSvc, userRepo, redisClient)
	wireInviteAlerts(merchantAuth, tgClient, userRepo)
	// OnDex OIDC provayderi (A4c): Merchant web (ShoxPos BFF) shu orqali kiradi.
	oidcProvider := buildOIDC(identitySvc, pgPool)
	// Akkaunt rasmi (0073): markazlashgan, R2'da; ilovalar OIDC `picture` dan oladi.
	var avatarStore httpapi.AvatarStore = identitystore.NewMemoryAvatarStore()
	if pgPool != nil {
		avatarStore = identitystore.NewPgAvatarStore(pgPool)
	}
	orderSvc.WithWallet(walletSvc)

	// ── Stollar (QR kod orqali buyurtma) ──
	//
	// Katalog Mongo'da bo'lishi mumkin, lekin stollar ATAYLAB
	// Postgres/xotirada: ular buyurtmalar bilan bir xil hayot
	// siklida (`orders.table_id`) va bitta ombor ichida turgani
	// ma'qul.
	var tableRepo tables.Repository
	if pgPool != nil {
		tableRepo = tablesstore.NewPgTableRepo(pgPool)
	} else {
		tableRepo = tablesstore.NewMemoryTableRepo()
		slog.Warn("rejim: in-memory (stollar) — QR kodlar server qayta ishga tushganda yo'qoladi")
	}
	tableSvc := tables.NewService(tableRepo)

	// ── Xodimlar ("Xodimlar" bo'limi) ──
	//
	// Ofitsiantning ilovaga kirishi `users` jadvalidagi akkaunt bilan
	// bog'liq, shuning uchun xodimlar ham o'sha omborda (Postgres/xotira).
	// Yetkazish yo'li (A→B) buyurtmaga biriktirilib saqlanadi — mijoz
	// buyurtmani olgach ham kuzatuv xaritasi ko'rinib turadi.
	var routeRepo tracking.Repository
	if pgPool != nil {
		routeRepo = ordersstore.NewPgRouteRepo(pgPool)
	} else {
		routeRepo = ordersstore.NewMemoryRouteRepo()
	}

	// Ovozli yo'l ko'rsatish: restoran nomi bor "yetib keldingiz" iborasi
	// Gemini TTS'da BIR MARTA yasalib bazada saqlanadi. Burilish iboralari
	// esa ilovaga joylangan (`cmd/voicegen`).
	var voiceSvc *voice.Service
	if key := strings.TrimSpace(os.Getenv("GEMINI_API_KEY")); key != "" {
		var clips voice.ClipStore
		if pgPool != nil {
			clips = voicestore.NewPgClipStore(pgPool)
		} else {
			clips = voicestore.NewMemoryClipStore()
		}
		voiceSvc = voice.NewService(
			voice.NewGemini(key, os.Getenv("GEMINI_TTS_MODEL"), os.Getenv("GEMINI_TTS_VOICE")), clips)
	} else {
		slog.Warn("GEMINI_API_KEY yo'q — kuryerga restoran nomi bilan 'yetib keldingiz' aytilmaydi (umumiy ibora)")
	}

	var staffRepo staff.Repository
	if pgPool != nil {
		staffRepo = staffstore.NewPgStaffRepo(pgPool)
	} else {
		staffRepo = staffstore.NewMemoryStaffRepo()
		slog.Warn("rejim: in-memory (xodimlar) — xodimlar ro'yxati server qayta ishga tushganda yo'qoladi")
	}

	// Reklama/aksiya bannerlari (`internal/banners`, admin panelidan
	// boshqariladi). Staff bilan bir xil naqsh: Postgres bo'lsa doimiy,
	// bo'lmasa xotirada (server qayta ishga tushganda yo'qoladi).
	var bannerRepo banners.Repository
	if pgPool != nil {
		bannerRepo = catalogstore.NewPgBannerRepo(pgPool)
	} else {
		bannerRepo = catalogstore.NewMemoryBannerRepo()
		slog.Warn("rejim: in-memory (bannerlar) — reklama bannerlari server qayta ishga tushganda yo'qoladi")
	}
	// Mijoz buyurtmadan keyin qo'ygan baho (`internal/ratings`) —
	// restoran `Rating`/`RatingCount` shundan hisoblanadi
	// (`scene_access.go`, `withRating`), admin/restoran qo'lda
	// kiritmaydi.
	var ratingsRepo ratings.Repository
	if pgPool != nil {
		ratingsRepo = catalogstore.NewPgRatingRepo(pgPool)
	} else {
		ratingsRepo = catalogstore.NewMemoryRatingRepo()
		slog.Warn("rejim: in-memory (reytinglar) — mijoz baholari server qayta ishga tushganda yo'qoladi")
	}
	// Yetkazish haqi har narxlashda xodimlar ro'yxatini o'qiydi; yozishda kesh
	// darhol bekor qilinadi (pul: eski haq ko'rinmasligi kerak).
	staffRepo = staffstore.NewCachedStaff(staffRepo, entityCacheTTL)
	staffSvc := staff.NewService(staffRepo, &staff.UserAccounts{
		Users: userRepo, Couriers: courierRepo, Revoked: revokedSessions, NewID: httpapi.NewID,
		// Yetkazma o'rtasidagi kuryerning kirishi yopilmaydi — buyurtma
		// "yetkazdim" deb bosadigan odamsiz qolardi.
		CourierBusy: func(ctx context.Context, courierID string) (bool, error) {
			_, err := orderRepo.GetActiveByCourier(ctx, courierID)
			if errors.Is(err, orders.ErrNotFound) {
				return false, nil
			}
			return err == nil, err
		},
	}).WithObserver(alertsSvc.StaffEvents)

	// Yetkazib berish haqi — yetkazib beruvchining MAOSH USULIDAN kelib
	// chiqadi (`staff.DeliveryFee`): "buyurtmadan maosh" bo'lsa shu summa
	// mijozga qo'shiladi, oylik maosh bo'lsa yetkazish bepul. Restoran
	// uni alohida kiritmaydi.
	//
	// Ulanmasa haq umuman hisoblanmaydi, ya'ni buni unutib qoldirish
	// jimgina "hamma yerda bepul" degani bo'lardi.
	orderSvc.WithDelivery(httpapi.NewDeliveryPricer(staffRepo))

	// ── Tashqi AI agentlar (integratsiya sheriklari) ──
	//
	// ┌─ NEGA XOTIRA REJIMIDA O'CHIQ ────────────────────────────────┐
	// Grantlar — foydalanuvchi bergan, PUL sarflashga ruxsat
	// beruvchi yozuvlar. Ular server qayta ishga tushganda
	// yo'qolsa, sherik "token yaroqsiz" xatosini olib qoladi va
	// foydalanuvchi sababini tushunmaydi. Bundan ko'ra funksiyani
	// butunlay o'chirib, ANIQ 503 qaytargan halolroq.
	//
	// Stollar/bildirishnomalardan farqi shu: ular yo'qolsa ish
	// davom etaveradi, bu esa yarim buzilgan holat yaratardi.
	// └───────────────────────────────────────────────────────────────┘
	var agentSvc *agentapi.Service
	if pgPool != nil {
		agentSvc = agentapi.NewService(
			partnerstore.NewPgAgentRepo(pgPool), catalogSvc, orderSvc)
		slog.Info("rejim: AI agent integratsiyasi yoqilgan (/agent/v1)")
	} else {
		slog.Warn("AI agent integratsiyasi O'CHIQ (DATABASE_URL yo'q) — /agent/v1 503 qaytaradi")
	}

	// ── Ilova ichidagi AI yordamchi (chat + ovoz) ──
	//
	// ┌─ TASHQI AGENTDAN FARQI ───────────────────────────────────────┐
	// Yuqoridagi `agentSvc` — BOSHQA server (Shaddiy ilovasi)
	// foydalanuvchi nomidan ish qilishi uchun. Bu esa OnDex
	// ilovasining O'Z chat oynasi: Shaddiy bu yerda faqat TIL
	// MODELI, tool'larni OnDex o'zi bajaradi va yordamchi buyurtma
	// YARATA OLMAYDI — u savat taklifini qaytaradi, tugmani odam
	// bosadi.
	//
	// Bazaga bog'liq EMAS (holat mijozda saqlanadi), shuning uchun
	// dev rejimda ham ishlaydi.
	// └───────────────────────────────────────────────────────────────┘
	var assistantSvc *assistant.Service
	if shaddiy, ok := assistant.NewShaddiyFromEnv(); ok {
		assistantSvc = assistant.NewService(
			shaddiy, catalogRepo, catalogSvc, orderSvc, orderRepo, orderSvc)
		// bug.md 41: javoblar imzolanadi — mijoz soxta "assistant" tarixini
		// yubora olmaydi. Kalit JWT siridan ALOHIDA maqsad bilan hosil qilinadi.
		assistantSvc.WithHistoryKey(deriveKey(jwtSecret, "ondex-assistant-history-v1"))
		slog.Info("rejim: ilova ichidagi AI yordamchi yoqilgan (/ai/chat)")
	} else {
		slog.Warn("AI yordamchi O'CHIQ (SHADDIY_AI_URL/SHADDIY_API_KEY yo'q) — /ai/* 503 qaytaradi")
	}

	// ┌─ OVOZLI REJIM (Gemini Live) ───────────────────────────────────┐
	// Matnli chatdan MUSTAQIL yoqiladi. Sabab: qurilmadagi nutq
	// tanish/sintez o'zbek tilini QO'LLAMAYDI (telefonda o'lchandi:
	// tanish `ru-RU` ga tushardi, javob esa o'zbek matnini rus ovozi
	// bilan o'qirdi). Gemini Live esa o'zbekcha tabiiy ovoz beradi.
	//
	// MAXFIYLIK: bu rejimda mikrofon oqimi serverga va u yerdan
	// Google'ga ketadi — ilova buni foydalanuvchiga aytadi va
	// roziligini so'raydi. Matnli chatda audio YO'Q.
	//
	// Yordamchining o'zi bo'lmasa ovoz ham yoqilmaydi: ovozli rejim
	// AYNAN o'sha tool'lar ustida ishlaydi.
	// └────────────────────────────────────────────────────────────────┘
	var assistantLive *assistant.LiveConfig
	if assistantSvc != nil {
		if cfg, ok := assistant.LiveConfigFromEnv(); ok {
			assistantLive = &cfg
			slog.Info("rejim: ovozli yordamchi yoqilgan (/ai/live)", "model", cfg.Model)
		} else {
			slog.Warn("Ovozli rejim O'CHIQ (GEMINI_API_KEY yo'q) — ilova mikrofon tugmasini ko'rsatmaydi")
		}
	}

	// ── Karta orqali to'lov (Octo) ──
	//
	// ┌─ SOZLANMAGAN BO'LSA TIZIM NORMAL ISHLAYDI ────────────────────┐
	// Kalitlar bo'lmasa `octoClient`/`paymentSvc` nil qoladi:
	// buyurtmalar faqat NAQD bo'ladi, to'lov endpointlari 503
	// qaytaradi, qolgan hamma narsa avvalgidek. Ya'ni to'lovni
	// bosqichma-bosqich yoqish mumkin.
	// └───────────────────────────────────────────────────────────────┘
	// ┌─ QAYSI PROVAYDER ──────────────────────────────────────────────┐
	// Multicard (Rahmat) — ASOSIY: shartnoma tuzilgan va pul
	// to'g'ridan-to'g'ri restoran hisobiga tushadi. Octo bilan
	// shartnoma tuzilmadi; kodi kelajak uchun qoldirilgan, lekin
	// Multicard sozlangan bo'lsa u ISHLATILMAYDI.
	//
	// Ikkalasining farqi oqimda ham bor: Octo ikki bosqichli (pul
	// bloklanadi, restoran qabul qilgach yechiladi), Multicard esa bir
	// bosqichli (pul darhol tushadi, rad etilsa QAYTARILADI). Buyurtma
	// kodi ikkalasini ham bir xil ko'radi (`payments.Service`).
	// └────────────────────────────────────────────────────────────────┘
	var octoClient *octo.Client
	var paymentSvc *payments.Service
	var payProvider payments.Provider
	var payCallbackPath, payProviderName string
	if mcRegistry.BaseURL() != "" {
		payProvider = multicardpay.New(mcRegistry)
		payCallbackPath, payProviderName = "/payments/multicard/callback", "Multicard (Rahmat)"

		// ┌─ SINOV / JONLI MUHIT MOSLIGI ──────────────────────────────┐
		// Multicard'da `OCTO_TEST` kabi bayroq yo'q — farq faqat
		// MANZILDA. Xato yozilsa ikki tomonlama zarar, va ikkalasi
		// ham JIMGINA sodir bo'ladi (bug.md 43-band bilan bir xil
		// toifa). Shuning uchun nomuvofiqlik `slog.Error` bilan
		// aytiladi: u monitoringga tushadi.
		//
		// `os.Exit(1)` EMAS — ataylab: integratsiya aynan sinov
		// stendida boshlanadi va serverni to'xtatish o'sha ishni
		// imkonsiz qilardi.
		// └────────────────────────────────────────────────────────────┘
		sandbox := multicard.IsSandbox(mcRegistry.BaseURL())
		switch {
		case !devMode && sandbox:
			slog.Error("DIQQAT: muhit PRODUCTION, lekin to'lov shlyuzi SINOV manzilida. " +
				"Pul YECHILMAYDI, buyurtma esa \"to'langan\" bo'lib restoranga ketadi. " +
				"`.env` da MULTICARD_BASE_URL=https://" + multicard.ProdHost + " bo'lishi kerak.")
		case devMode && !sandbox:
			slog.Error("DIQQAT: muhit DEV, lekin to'lov shlyuzi JONLI manzilda — " +
				"sinov to'lovlarida HAQIQIY pul yechiladi. Sinov uchun " +
				"MULTICARD_BASE_URL=https://" + multicard.SandboxHost)
		}
	}

	if payProvider == nil {
		if shopID := strings.TrimSpace(os.Getenv("OCTO_SHOP_ID")); shopID != "" {
			id, err := strconv.ParseInt(shopID, 10, 64)
			if err != nil {
				slog.Error("OCTO_SHOP_ID raqam bo'lishi kerak", "qiymat", shopID, "err", err)
				os.Exit(1)
			}
			octoClient, err = octo.New(octo.Config{
				ShopID: id,
				Secret: os.Getenv("OCTO_SECRET"),
				// Imzo kaliti (`unique_key`) Octo texnik jamoasidan
				// alohida olinadi. Bo'sh bo'lsa imzo tekshirilmaydi va
				// to'lov FAQAT provayder API'si orqali tasdiqlanadi.
				SignatureKey: os.Getenv("OCTO_SIGNATURE_KEY"),
				// Standart holda TEST rejimi: `.env` da ataylab
				// `OCTO_TEST=false` yozilmaguncha haqiqiy pul
				// harakatlanmaydi.
				Test: !strings.EqualFold(strings.TrimSpace(os.Getenv("OCTO_TEST")), "false"),
			})
			if err != nil {
				// Kalit berilgan-u, noto'g'ri bo'lsa — JIMGINA o'chirib
				// qo'yilmaydi: aks holda karta to'lovi ishlamayotganini
				// hech kim sezmasdi.
				slog.Error("Octo sozlanmadi", "err", err)
				os.Exit(1)
			}
			payProvider = octoClient
			payCallbackPath, payProviderName = "/payments/octo/callback", "Octo"

			// ┌─ TUZATILGAN NOSOZLIK (bug.md 43-band) ─────────────────┐
			// `OCTO_TEST` ning standarti — `true`. Fail-safe tanlov
			// mantiqiy: tasodifan haqiqiy pul olinmasin. LEKIN
			// production'da bu holat hech qanday ogohlantirish
			// bermasdi: sinov rejimida pul YECHILMAYDI, buyurtma esa
			// "to'langan" bo'lib restoranga ketaveradi.
			//
			// `os.Exit(1)` EMAS — ataylab: integratsiya aynan sinov
			// rejimida boshlanadi. `slog.Error` monitoringga tushadi.
			// └────────────────────────────────────────────────────────┘
			if !devMode && octoClient.TestMode() {
				slog.Error("DIQQAT: karta to'lovi SINOV rejimida, lekin muhit PRODUCTION. " +
					"Pul YECHILMAYDI, buyurtma esa \"to'langan\" bo'lib restoranga ketadi. " +
					"Haqiqiy pul uchun `.env` da ANIQ `OCTO_TEST=false` yozing.")
			}
		}
	}

	if payProvider != nil {
		var paymentRepo payments.Repository
		if pgPool != nil {
			paymentRepo = paymentsstore.NewPostgresPaymentRepo(pgPool)
		} else {
			memPay := paymentsstore.NewMemoryPaymentRepo()
			if ms, ok := outboxStore.(*outbox.MemoryStore); ok {
				memPay.WithOutbox(ms)
			}
			paymentRepo = memPay
			slog.Warn("rejim: in-memory (to'lovlar) — server qayta ishga tushganda yo'qoladi")
		}

		notifyURL := strings.TrimRight(strings.TrimSpace(os.Getenv("PUBLIC_API_URL")), "/") +
			payCallbackPath
		// To'lovdan keyin mijoz qaytariladigan manzil. Nomi
		// provayderdan MUSTAQIL (`PAYMENT_RETURN_URL`); eski
		// `OCTO_RETURN_URL` moslik uchun qoldirilgan, chunki u
		// jonli serverlarning `.env` fayllarida allaqachon bor.
		returnURL := strings.TrimSpace(os.Getenv("PAYMENT_RETURN_URL"))
		if returnURL == "" {
			returnURL = strings.TrimSpace(os.Getenv("OCTO_RETURN_URL"))
		}
		var err error
		paymentSvc, err = payments.NewService(paymentRepo, payProvider, orderSvc,
			httpapi.NewID, payments.Options{
				ReturnURL:  returnURL,
				NotifyURL:  notifyURL,
				TTLMinutes: 30,
				// Dalilsiz callback'ga ishonish — FAQAT dev.
				// `payments.NewService` uni production'da rad etadi.
				TrustCallbackWithoutProof: devMode && strings.EqualFold(
					strings.TrimSpace(os.Getenv("OCTO_TRUST_CALLBACK_DEV")), "true"),
				Production: !devMode,
			})
		if err != nil {
			slog.Error("to'lov xizmati sozlanmadi", "err", err)
			os.Exit(1)
		}
		// Buyurtma qabul qilinganda pulni yechish / rad etilganda
		// bo'shatish (Multicard'da — QAYTARISH) shu bog'lanish orqali.
		orderSvc.WithPayments(paymentSvc)
		// MM-2.2: to'lov yakuniy holati -> buyurtma/zaklad/ulush xabari outbox orqali.
		paymentSvc.WithOutbox(outboxDisp)
		paymentSvc.RegisterOutbox(outboxDisp)
		// Pul haqiqatan yechilganda — restoranga "To'lov qabul qilindi".
		paymentSvc.OnPaid(func(p payments.Payment) {
			if p.ReservationID != "" || p.BillShareID != "" {
				return // zaklad / stol hisobi: modulning o'zi jonli xabar beradi
			}
			alertsSvc.PaymentReceived(p.RestaurantID, p.ID, p.OrderID, p.AmountTiyin)
		})
		slog.Info("rejim: karta orqali to'lov yoqilgan",
			"provayder", payProviderName, "callback", notifyURL)
	} else {
		slog.Warn("to'lov provayderi sozlanmagan — karta orqali to'lov O'CHIQ, " +
			"buyurtmalar faqat naqd (MULTICARD_BASE_URL yoki OCTO_SHOP_ID kerak)")
	}

	// Dispatch matching engine — Google Distance Matrix orqali HAQIQIY ETA.
	// MUHIM: bu ham xuddi geokodlash kabi SERVER-SERVER chaqiruv, shuning
	// uchun veb (HTTP referrer bilan cheklangan) yoki Android (paket+SHA-1
	// bilan cheklangan) kaliti ISHLAMAYDI — ikkalasi ham to'g'ridan-to'g'ri
	// Go serveridan kelgan so'rovni rad etadi. Shu sabab mavjud
	// GOOGLE_GEOCODING_API_KEY (allaqachon server-server uchun, cheklovsiz/
	// IP-cheklangan) qayta ishlatiladi — Cloud Console'da shu KALITGA
	// "Distance Matrix API"ni ham qo'shib yoqish kifoya, uchinchi kalit
	// yaratish shart emas.
	distanceMatrixKey := os.Getenv("GOOGLE_GEOCODING_API_KEY")
	if distanceMatrixKey == "" {
		slog.Warn("GOOGLE_GEOCODING_API_KEY berilmagan — dispatch har doim zaxira (to'g'ri chiziq masofa) ETA'ga tushadi")
	}
	geoClient := geo.NewClient(distanceMatrixKey)
	// Taklif faqat YETIB BORADIGAN kuryerlarga: ilova ochiq yoki push bilan
	// uyg'otsa bo'ladi (`couriers/reach.go`).
	dispatcher := couriers.NewDispatcher(courierRepo, notifier, geoClient, 20*time.Second).
		WithReachability(notifier)

	// ┌─ NEGA BU YERDA TEKSHIRILADI ──────────────────────────────────┐
	// Yuqoridagi kalitdan FARQLI o'laroq (u brauzer kaliti, referrer
	// bilan cheklangan) bu faqat `/config/maps` da o'qiladi. Ya'ni
	// yo'qligi server ishga tushganda umuman bilinmasdi — nosozlik
	// kimdir admin panelda xaritani ochganda, "config/maps -> 503"
	// degan tushunarsiz xabar bo'lib chiqardi.
	//
	// Aynan shu holat jonli uchradi: kalit VPS `.env` da bor edi-yu,
	// `docker-compose.prod.yml` uni konteynerga UZATMASDI. Startup
	// logida bitta qator bo'lganida sabab bir daqiqada topilardi.
	//
	// Fatal EMAS: xaritasiz ham platformaning qolgan hammasi ishlaydi,
	// server ko'tarilmay qolishi bundan ancha yomon bo'lardi.
	// └───────────────────────────────────────────────────────────────┘
	if os.Getenv("GOOGLE_MAPS_API_KEY") == "" {
		slog.Warn("GOOGLE_MAPS_API_KEY berilmagan — /config/maps 503 qaytaradi, " +
			"admin/restoran panelida xarita ochilmaydi " +
			"(tekshiring: .env da bormi VA docker-compose.prod.yml environment ro'yxatida bormi)")
	}

	// ── Bildirishnomalar fon vazifalari: qabul qilinmagan buyurtma
	// eslatmasi, kunlik hisobot, 90 kunlik saqlash muddati ──
	alertsSvc.RunJobs(context.Background(), alerts.JobDeps{
		RecentOrders: func(ctx context.Context) ([]*orders.Order, error) {
			return orderRepo.ListRecent(ctx, 1000)
		},
		Restaurants: func(ctx context.Context) ([]string, error) {
			list, err := catalogRepo.ListRestaurants(ctx)
			if err != nil {
				return nil, err
			}
			ids := make([]string, 0, len(list))
			for _, r := range list {
				ids = append(ids, r.ID)
			}
			return ids, nil
		},
		DaySummary: func(ctx context.Context, restaurantID string, from, to time.Time) (alerts.DaySummary, error) {
			if historySource == nil {
				return alerts.DaySummary{}, errors.New("buyurtmalar tarixi manbai ulanmagan")
			}
			l, err := historySource.Lifetime(ctx, restaurantID, stats.Period{From: from, To: to})
			if err != nil {
				return alerts.DaySummary{}, err
			}
			return alerts.DaySummary{Orders: l.Orders, Completed: l.Completed, Cancelled: l.Cancelled,
				RevenueTiyin: l.RevenueTiyin}, nil
		},
	})

	// ---------- HTTP qatlami ----------
	// Barcha endpointlar `internal/httpapi` da (routes_*.go). Bu yerda
	// faqat bog'liqliklar yig'iladi — Express'dagi `app.js` kabi.
	// GOOGLE_MAP bayrog'i: true (standart) — Google, false — OnDexMap (Google zaxira).
	// Mijoz har doim yaratiladi: "OnDex Xarita" ekrani rejimdan qat'i nazar unga tayanadi.
	mapMode := mapprovider.FromValue(os.Getenv("GOOGLE_MAP"))
	ondexMapClient := ondexmap.New(os.Getenv("ONDEXMAP_API_URL"))
	slog.Info("xarita manbasi", "rejim", string(mapMode), "ondexmap", ondexMapClient.Base())

	qurtOrderSvc := &qurtorders.Service{
		Repo: qurtOrderRepo, Products: qurtRepo, NewID: httpapi.NewID,
		Schedule: qurtDeliverySchedule,
		OnEvent:  qurtPOSNotify(),
	}
	api := httpapi.New(httpapi.Deps{
		MapMode:            mapMode,
		OndexMap:           ondexMapClient,
		OndexMapBase:       ondexMapClient.Base(),
		OrderRepo:          orderRepo,
		StatsSource:        statsSource,
		HistorySource:      historySource,
		CourierRepo:        courierRepo,
		UserRepo:           userRepo,
		CatalogRepo:        catalogRepo,
		BookRepo:           bookRepo,
		PromotionsRepo:     promotionsRepo,
		FavoritesRepo:      favoritesRepo,
		BannerRepo:         bannerRepo,
		RatingsRepo:        ratingsRepo,
		RouteRepo:          routeRepo,
		Voice:              voiceSvc,
		Cache:              redisCache,
		Revoked:            revokedSessions,
		Hub:                hub,
		WsTickets:          wsTickets,
		ImageStore:         imageStore,
		Scenes:             sceneSigner,
		MediaPublicBaseURL: mediaPublicBaseURL,
		ScenesUnavailable:  scenesUnavailable,
		AuthSvc:            authSvc,
		OrderSvc:           orderSvc,
		CatalogSvc:         catalogSvc,
		TableSvc:           tableSvc,
		StaffSvc:           staffSvc,
		AlertsSvc:          alertsSvc,
		SupportSvc:         supportSvc,
		TableOrders:        tableOrders,
		Payments:           paymentSvc,
		OctoClient:         octoClient,
		MC:                 mcRegistry,
		WalletSvc:          walletSvc,
		Identity:           identitySvc,
		AdminAllowedNets:   adminNets,
		Authz:              authzSvc,
		MerchantAuth:       merchantAuth,
		OIDC:               oidcProvider,
		Avatars:            avatarStore,
		QurtRepo:           qurtRepo,
		QurtOrderSvc:       qurtOrderSvc,
		Dispatcher:         dispatcher,
		DevMode:            devMode,
		QAKeyHash:          qaKeyHash,
		QARestaurants:      qaRestaurants,
		// RS-7 web panel BFF: CSRF uchun panel manbasi (bo'sh — merchant.ondex.uz).
		PanelWebOrigin:   os.Getenv("PANEL_WEB_ORIGIN"),
		AdminWebOrigin:   os.Getenv("ADMIN_WEB_ORIGIN"),
		OndexMapAdminURL: os.Getenv("ONDEXMAP_ADMIN_URL"),
		// SMTP ulangan bo'lsa email kodi javobda QAYTARILMAYDI —
		// u haqiqatan pochtaga boradi (`Deps.EmailConfigured` izohi).
		EmailConfigured: emailConfigured,
		// Email orqali KIRISH — standart holda O'CHIQ. Mijoz ilovasida
		// bu yo'l olib tashlangan (ROADMAP 62-band), SMTP esa
		// chek/bildirishnoma uchun ishlashda davom etadi.
		EmailLoginEnabled: strings.EqualFold(
			strings.TrimSpace(os.Getenv("EMAIL_LOGIN_ENABLED")), "true"),
		Firebase: firebaseVerifier,
		Telegram: tgVerifier,
		// Mini App `initData` imzosini tekshirish uchun (server.go izohi).
		TelegramBotToken: strings.TrimSpace(os.Getenv("TELEGRAM_BOT_TOKEN")),
		Notifications:    notifStore,
		PushTokens:       tokenStore,
		Notifier:         notifSvc,
		AgentSvc:         agentSvc,
		Assistant:        assistantSvc,
		AssistantLive:    assistantLive,
		Devices:          deviceStore,
		Model3D:          model3DSvc,
		Model3DLimiter:   model3DLimiter,
		// Yuklash: xodim uchun daqiqasiga ~6 ta, qisqa muddatda 12
		// tagacha ketma-ket. Menyuni to'ldirish (bir necha o'nlab rasm)
		// bemalol sig'adi, 25 MB li PDF larni ketma-ket haydash esa
		// yo'q — R2 da joy ham, PDF tahlili ham pul turadi.
		UploadLimiter: ratelimit.New(6.0/60.0, 12).Shared("UploadLimiter"),
	})

	// Tugallanmagan 3D vazifalarni davom ettiramiz. Server qayta ishga
	// tushganda kuzatuvchi gorutinalar yo'qoladi va mahsulot abadiy
	// "tayyorlanmoqda" holatida qolardi (`ResumePending` izohiga
	// qarang). Fon rejimida — ishga tushishni sekinlashtirmasin.
	if model3DSvc != nil {
		safego.Go("model3d.resumePending", func() {
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
			defer cancel()
			model3DSvc.ResumePending(ctx)
		})
	}

	{
		// ┌─ KURYER QIDIRUVI NAZORATCHISI ────────────────────────────┐
		// Pastdagi bir martalik tiklash ENDI ISHLATILMAYDI: u faqat
		// `accepted` holatini ko'rardi va tayyorlanayotgan/tayyor
		// buyurtmalar restartdan keyin abadiy "Kuryer qidirilmoqda"
		// bo'lib qolardi. Tiklash, "kuryer topilmadi" va avtomatik
		// bekor qilish endi bitta doimiy nazoratchida, bazadagi holatga
		// tayanib (`httpapi/dispatch_watchdog.go`).
		// └───────────────────────────────────────────────────────────┘
		queue, ok := orderRepo.(httpapi.AwaitingCourierLister)
		if !ok {
			slog.Error("buyurtmalar ombori ListAwaitingCourier ni qo'llamaydi — kuryer qidiruvi nazoratchisi ishga tushmaydi")
			os.Exit(1)
		}
		api.RunDispatchWatchdog(context.Background(), queue)
		// Olib ketish (Plane 473): 30 daq eslatma, 2 soatda "olib ketilmadi".
		if pickups, ok := orderRepo.(httpapi.ReadyPickupLister); ok {
			api.RunPickupWatchdog(context.Background(), pickups)
		} else {
			slog.Error("buyurtmalar ombori ListReadyPickups ni qo'llamaydi — olib ketish nazoratchisi o'chiq")
		}
	}

	// Do'kon javob bermagan `new` buyurtmalar muddatidan keyin bekor qilinadi, band qoldiq qaytadi
	// (aks holda mahsulot "qolmagandek" ko'rinib, mijoz abadiy kutardi). Hodisa odatdagidek
	// mijozga va do'kon paneliga jonli yetkaziladi.
	safego.Go("qurtorders.expire", func() { runQurtExpiry(context.Background(), qurtOrderSvc) })

	// To'lov muddati (audit 480): muddati o'tgan urinishlar va to'lovi
	// boshlanmagan karta buyurtmalari yopiladi (payment_expiry.go).
	if paymentSvc != nil {
		unpaid, _ := orderRepo.(abandonedUnpaidLister)
		safego.Go("payments.expire", func() { runPaymentExpiry(context.Background(), paymentSvc, unpaid) })
	}

	// ── Feature flag'lar (AS-1.2, modul: internal/modules/flags) ──
	// Yangi funksiya prod'ga O'CHIQ holda chiqadi; muammo bo'lsa flag
	// o'chiriladi — deploy'siz, soniyalarda ishlagan holatga qaytish.
	{
		var flagStore flags.Store
		if pgPool != nil {
			flagStore = flags.NewPGStore(pgPool)
		} else {
			flagStore = flags.NewMemStore()
		}
		api.FlagsSvc = flags.New(flagStore)
	}
	// ── E'lonlar: IshJoy (keyin uy-joy, avto) (ONDEXECOSY-623, modul: internal/modules/listings) ──
	{
		var st listings.Store
		if pgPool != nil {
			st = listings.NewPGStore(pgPool)
		} else {
			st = listings.NewMemStore()
		}
		phones, notifier := api.ListingsPorts()
		api.ListingsSvc = listings.New(listings.Deps{Store: st, Phones: phones, Notifier: notifier, NewID: httpapi.NewID})
		// Muddati (30 kun) o'tgan e'lonlar avto-arxiv. Flag o'chiq bo'lsa ham
		// ishlaydi: bu holatni tozalash, ommaga hech narsa ochmaydi.
		lsSvc := api.ListingsSvc
		safego.Go("listings.sweep", func() {
			t := time.NewTicker(time.Hour)
			defer t.Stop()
			for ; ; <-t.C {
				ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
				if n, err := lsSvc.Sweep(ctx); err != nil {
					slog.Warn("listings sweep", "err", err)
				} else if n > 0 {
					slog.Info("listings: muddati o'tgan e'lonlar arxivlandi", "n", n)
				}
				cancel()
			}
		})
	}
	// ── Kassa integratsiyalari: Poster va iiko (ONDEXECOSY-232, modul: internal/modules/kassa) ──
	{
		var st kassa.Store
		if pgPool != nil {
			st = kassa.NewPGStore(pgPool)
		} else {
			st = kassa.NewMemStore()
		}
		deps := kassa.Deps{Store: st, Menu: api.KassaMenu(), Images: api.KassaImages(nil), Orders: api.KassaOrders(), Promotions: promotionsRepo}
		// OnDex Poster ilovasi (OAuth + webhook, ONDEXECOSY-684). Ikkalasi
		// berilmasa o'chiq: restoran shaxsiy token bilan ulanadi (davriy sinxron).
		publicAPI := strings.TrimRight(strings.TrimSpace(os.Getenv("PUBLIC_API_URL")), "/")
		api.KassaPublicURL = publicAPI
		if id, sec := strings.TrimSpace(os.Getenv("POSTER_APP_ID")), strings.TrimSpace(os.Getenv("POSTER_APP_SECRET")); id != "" && sec != "" && publicAPI != "" {
			deps.App = &kassa.PosterApp{ID: id, Secret: sec, RedirectURI: publicAPI + "/v2/kassa/poster/oauth/callback"}
		}
		if secrets != nil { // nil *Box interfeysga tushsa nil emas bo'lib qoladi
			deps.Secrets = secrets
		}
		if fs := api.FlagsSvc; fs != nil {
			deps.Allowed = func(ctx context.Context, businessID string) bool {
				return fs.Enabled(ctx, kassa.FlagKey, flags.Subject{BusinessID: businessID})
			}
			deps.OrdersAllowed = func(ctx context.Context, businessID string) bool {
				return fs.Enabled(ctx, kassa.OrdersFlagKey, flags.Subject{BusinessID: businessID})
			}
		}
		kassaSvc := kassa.New(deps)
		api.KassaSvc = kassaSvc
		// Avtomatik menyu sinxroni (Poster webhook bermaydi). Bitta API nusxasi
		// ishlaydi; bir restoranda parallel import ichki qulf bilan to'silgan.
		safego.Go("kassa.autosync", func() {
			time.Sleep(time.Minute) // ishga tushish yuklamasi bilan to'qnashmasin
			t := time.NewTicker(kassa.AutoSyncInterval)
			defer t.Stop()
			for ; ; <-t.C {
				ctx, cancel := context.WithTimeout(context.Background(), kassa.AutoSyncInterval-30*time.Second)
				kassaSvc.SyncAll(ctx)
				cancel()
			}
		})
		// Poster webhook voqealari ishlovchisi (ilova sozlanmagan bo'lsa navbat bo'sh).
		safego.Go("kassa.webhooks", func() { kassaSvc.RunWebhooks(context.Background()) })
		// Buyurtmalar -> Poster va Poster holatlari (flag kassa.orders bilan).
		safego.Go("kassa.orders", func() {
			time.Sleep(time.Minute)
			t := time.NewTicker(kassa.OrderSyncInterval)
			defer t.Stop()
			for ; ; <-t.C {
				ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
				kassaSvc.SyncOrdersAll(ctx)
				cancel()
			}
		})
	}
	// newmodule:services

	// ── OnDexFlow (o'z OTA yangilanishi, modul: internal/modules/flow) ──
	{
		var flowStore flow.Store
		if pgPool != nil {
			flowStore = flow.NewPGStore(pgPool)
		} else {
			flowStore = flow.NewMemStore()
		}
		flowSvc, err := flow.New(flow.Deps{Store: flowStore, Blobs: httpapi.FlowBlobs(imageStore), NewID: httpapi.NewID})
		if err != nil {
			slog.Error("OnDexFlow sozlanmadi", "err", err)
			os.Exit(1)
		}
		api.FlowSvc = flowSvc
	}
	// Olib ketish kodi kaliti — JWT siridan HOSIL QILINGAN alohida kalit.
	api.PickupCodeKey = httpapi.DerivePickupCodeKey(jwtSecret)
	// ── Stol broni + zaklad (RS-3, modul: internal/modules/reservation) ──
	{
		var rsvStore reservation.Store
		if pgPool != nil {
			rsvStore = reservation.NewPGStore(pgPool)
		} else {
			rsvStore = reservation.NewMemStore()
			slog.Warn("rejim: in-memory (stol bronlari) — server qayta ishga tushganda yo'qoladi")
		}
		tbl, hours, pay, wal, note := api.ReservationDeps()
		rsvSvc, err := reservation.New(reservation.Deps{Store: rsvStore, Tables: tbl, Hours: hours,
			Payments: pay, Wallet: wal, Notifier: note, Kassa: api.ReservationKassa(), NewID: httpapi.NewID})
		if err != nil {
			slog.Error("bron moduli sozlanmadi", "err", err)
			os.Exit(1)
		}
		api.ReservationSvc = rsvSvc
		if paymentSvc != nil {
			paymentSvc.SetDepositSink(rsvSvc)
		}
		// ── Stolda hisobni bo'lish (RS-5, modul: internal/modules/tablebill) ──
		var tbStore tablebill.Store
		if pgPool != nil {
			tbStore = tablebill.NewPGStore(pgPool)
		} else {
			tbStore = tablebill.NewMemStore()
		}
		tbOrders, tbDeposits, tbPay, tbNote := api.TableBillDeps()
		tbSvc, err := tablebill.New(tablebill.Deps{Store: tbStore, Orders: tbOrders, Deposits: tbDeposits,
			Payments: tbPay, Notifier: tbNote, NewID: httpapi.NewID})
		if err != nil {
			slog.Error("stol hisobi moduli sozlanmadi", "err", err)
			os.Exit(1)
		}
		api.TableBillSvc = tbSvc
		if paymentSvc != nil {
			paymentSvc.SetBillSink(tbSvc)
		}
		// Muddati o'tgan zaklad, kelmaganlar, eslatmalar — 30 soniyada bir.
		safego.Go("reservation.sweep", func() {
			t := time.NewTicker(30 * time.Second)
			defer t.Stop()
			for range t.C {
				ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
				rsvSvc.Sweep(ctx)
				cancel()
			}
		})
	}

	// ── OnDex POS: do'kon/qurt/dorixona (POS-1, modul: internal/modules/shop) ──
	// ShoxPos (Node+Mongo) o'rnida. Qurt mahsulotlari mijoz katalogiga
	// jarayon ichida o'tadi (eski HTTP qurtSync va umumiy klient siri yo'q).
	{
		var shopRepo shop.Repo
		if pgPool != nil {
			shopRepo = shop.NewPGRepo(pgPool)
		} else {
			shopRepo = shop.NewMemRepo()
		}
		tz, err := time.LoadLocation("Asia/Tashkent")
		if err != nil {
			tz = time.FixedZone("UZT", 5*3600)
		}
		shopSvc := shop.NewService(shopRepo, httpapi.NewID, tz)
		qs := &httpapi.ShopQurtSync{Repo: qurtRepo, Shop: shopSvc, Stores: api.ShopQurtStoreIDs}
		shopSvc.OnQurtChange = qs.Push
		api.ShopSvc = shopSvc
		// Tasdiqlangan qurt buyurtmasi bekor qilinsa — ombordan ayirilgan qoldiq bir marta qaytadi.
		prevQurtEvent := qurtOrderSvc.OnEvent
		qurtOrderSvc.OnEvent = func(ctx context.Context, event string, o *qurtorders.Order) {
			if event == string(qurtorders.StatusCancelled) {
				if _, err := shopSvc.RestoreForOrder(ctx, o.ID); err != nil {
					slog.Error("qurt: bekor qilingan buyurtma qoldig'i qaytmadi", "order", o.ID, "err", err)
				}
			}
			if prevQurtEvent != nil {
				prevQurtEvent(ctx, event, o)
			}
		}
		safego.Go("shop.qurtsync", func() {
			time.Sleep(5 * time.Second)
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
			qs.ResyncAll(ctx)
			cancel()
			t := time.NewTicker(2 * time.Minute)
			defer t.Stop()
			for range t.C {
				ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
				qs.Retry(ctx)
				cancel()
			}
		})
		// "Sotilganlar" qatorlari 30 kundan keyin o'chadi (ShoxPos TTL bilan 1:1).
		if pg, ok := shopRepo.(*shop.PGRepo); ok {
			safego.Go("shop.purge", func() {
				t := time.NewTicker(6 * time.Hour)
				defer t.Stop()
				for ; ; <-t.C {
					ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
					if n, err := pg.PurgeSaleLines(ctx, time.Now().Add(-shop.SaleLineRetention)); err != nil {
						slog.Warn("shop purge", "err", err)
					} else if n > 0 {
						slog.Info("shop: eski sotuv qatorlari o'chirildi", "n", n)
					}
					cancel()
				}
			})
		}
	}

	startPprof(pgPool)
	startMetrics(pgPool)
	if os.Getenv("METRICS_ADDR") != "" {
		registerOutboxMetrics(outboxDisp)
	}
	stopOutbox := startOutbox(outboxDisp)

	addr := listenAddr
	// ANIQ timeout'lar — `http.ListenAndServe` nol-qiymatli serverdan
	// foydalanadi, ya'ni o'qish/yozish CHEKSIZ kutadi. Bir necha o'nlab
	// sekin (baytma-bayt yozadigan) ulanish barcha goroutine'larni band
	// qilib, serverni arzimas kuch bilan to'xtatishi mumkin (Slowloris).
	srv := &http.Server{
		Addr:              addr,
		Handler:           api.Routes(allowedOrigins),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		// Yozish uchun kengroq: rasm yuklash (5MB) sekin tarmoqda
		// uzoqroq davom etishi mumkin.
		WriteTimeout: 60 * time.Second,
		IdleTimeout:  60 * time.Second,
	}

	// Graceful shutdown — SIGTERM/SIGINT kelganda ishlab turgan
	// so'rovlar tugatiladi, DB pool'lari yopiladi (avval jarayon
	// darhol o'lardi va so'rovlar yarim yo'lda uzilardi).
	shutdownDone := make(chan struct{})
	go func() {
		// `close(shutdownDone)` ATAYLAB `defer` da va `safego.Run` dan
		// TASHQARIDA (bug.md 44-band): shu goroutine'da panic bo'lsa
		// ham `main` `<-shutdownDone` da abadiy osilib qolmasligi
		// kerak — aks holda konteyner SIGKILL kutgan bo'lardi.
		defer close(shutdownDone)
		safego.Run("api.shutdown", func() {
			sigCh := make(chan os.Signal, 1)
			signal.Notify(sigCh, os.Interrupt, syscall.SIGTERM)
			<-sigCh
			slog.Info("to'xtatish signali qabul qilindi — so'rovlar yakunlanmoqda")
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			if err := srv.Shutdown(ctx); err != nil {
				slog.Error("graceful shutdown xatosi", "err", err)
			}
			// So'rovlar tugadi - endi outbox: boshlangan handlerlar yakunlansin.
			stopOutbox(15 * time.Second)
		})
	}()

	slog.Info("ChustApp API ishga tushdi", "addr", addr, "dev_mode", devMode)
	if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		slog.Error("server to'xtadi", "err", err)
		os.Exit(1)
	}
	<-shutdownDone
	slog.Info("server to'xtadi")
}

// qurtDeliverySchedule — qurt reys jadvali. Sozlama o'zgaruvchilari (ixtiyoriy):
//
//	QURT_DELIVERY_DAYS      — reys kunlari, vergul bilan (0=yakshanba ... 6=shanba), standart "2,5"
//	QURT_ORDER_CUTOFF_HOUR  — reysdan bir kun oldin shu soatgacha (Toshkent), standart 18
//
// Noto'g'ri qiymat e'tiborsiz qoladi (standart ishlatiladi) — buyurtma qabul qilish to'xtamasin.
func qurtDeliverySchedule() qurtorders.Schedule {
	s := qurtorders.DefaultSchedule()
	if v := strings.TrimSpace(os.Getenv("QURT_DELIVERY_DAYS")); v != "" {
		var days []time.Weekday
		for _, p := range strings.Split(v, ",") {
			n, err := strconv.Atoi(strings.TrimSpace(p))
			if err != nil || n < 0 || n > 6 {
				days = nil
				break
			}
			days = append(days, time.Weekday(n))
		}
		if len(days) > 0 {
			s.Weekdays = days
		}
	}
	if v := strings.TrimSpace(os.Getenv("QURT_ORDER_CUTOFF_HOUR")); v != "" {
		if h, err := strconv.Atoi(v); err == nil && h >= 0 && h <= 23 {
			s.CutoffHour = h
		}
	}
	return s
}

// runQurtExpiry — do'kon qabul qilmagan (`new`) buyurtmalarni muddati o'tgach bekor qilib turadi.
//
//	QURT_NEW_ORDER_TTL_HOURS — necha soatdan keyin bekor qilinadi (1..168), standart 24
//
// Bir nechta server nusxasi parallel ishlasa ham xavfsiz: holat o'tishi versiya bo'yicha yoziladi,
// ikkinchisi ErrConflict olib o'tkazib yuboradi (band ikki marta qaytmaydi).
func runQurtExpiry(ctx context.Context, svc *qurtorders.Service) {
	ttl := 24 * time.Hour
	if v := strings.TrimSpace(os.Getenv("QURT_NEW_ORDER_TTL_HOURS")); v != "" {
		if h, err := strconv.Atoi(v); err == nil && h >= 1 && h <= 168 {
			ttl = time.Duration(h) * time.Hour
		}
	}
	tick := time.NewTicker(5 * time.Minute)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			c, cancel := context.WithTimeout(ctx, time.Minute)
			n, err := svc.ExpireNew(c, ttl)
			cancel()
			if err != nil {
				slog.Error("qurt: muddati o'tgan buyurtmalarni tekshirib bo'lmadi", "err", err)
			} else if n > 0 {
				slog.Info("qurt: javobsiz buyurtmalar bekor qilindi", "count", n)
			}
		}
	}
}

// qurtPOSNotify — yangi/bekor qilingan qurt buyurtmasini do'kon POS serveriga (ShoxPos)
// imzolab yuboradi (jonli signal). Sozlama o'zgaruvchilari (ikkalasi ham kerak, aks holda o'chiq):
//
//	QURT_POS_WEBHOOK_URL    — to'liq manzil (https; faqat localhost uchun http)
//	QURT_POS_WEBHOOK_SECRET — imzo siri (>= 32 belgi; ShoxPos'dagi QURT_WEBHOOK_SECRET bilan BIR XIL)
//
// Noto'g'ri sozlama serverni to'xtatmaydi: signal o'chadi, panel davriy so'rab o'zi ko'radi.
func qurtPOSNotify() func(context.Context, string, *qurtorders.Order) {
	u := strings.TrimSpace(os.Getenv("QURT_POS_WEBHOOK_URL"))
	s := os.Getenv("QURT_POS_WEBHOOK_SECRET")
	if u == "" && s == "" {
		return nil
	}
	n, err := qurtorders.NewPOSNotifier(u, s)
	if err != nil {
		slog.Error("qurt POS signali o'chirildi", "err", err)
		return nil
	}
	slog.Info("qurt: do'kon POS serveriga jonli signal yoqilgan")
	return n.Notify
}
