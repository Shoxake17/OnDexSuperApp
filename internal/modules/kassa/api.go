// Package kassa — restoranning o'z kassa tizimi bilan integratsiyasi
// (Poster, keyin iiko).
//
// ADR-003 modul (ONDEXECOSY-215/232), Restoran xizmatiga tegishli: jadvallar
// o'z `kassa` sxemasida (migratsiya 0090_kassa.sql). Katalogga faqat Menu
// porti orqali yozadi - katalog ichki tuzilishini bilmaydi.
//
// ┌─ OQIM ──────────────────────────────────────────────────────────────┐
//  1. Restoran Merchant panelda Poster tokenini kiritadi -> Connect:
//     token Poster'da TEKSHIRILADI (access.getSpots), keyin shifrlanib
//     (secretstore, AES-256-GCM) saqlanadi. Token hech qachon qaytarilmaydi.
//  2. SyncMenu: Poster menyusi (menu.getProducts) OnDex katalogiga
//     ko'chiriladi. Poster - manba: narx, nom, turkum, ko'rinish undan.
//     Poster'da o'chirilgan taom OnDex'da o'chirilmaydi, "mavjud emas"
//     qilinadi (eski buyurtmalar va havolalar buzilmasin).
//  3. Avtomatik: SyncAll har AutoSyncInterval da hamma ulanishni o'tadi
//     (flag o'chiq biznes o'tkazib yuboriladi). Qo'lda tugma ham qoladi.
//  4. Rasmlar: Poster rasmi to'g'ridan-to'g'ri ko'rsatilmaydi (Poster CORS
//     faqat o'ziga ruxsat beradi, panel CSP ham begona hostni yopadi) -
//     Images porti orqali o'z omborimizga (cdn.ondex.uz) ko'chiriladi.
//
// └─────────────────────────────────────────────────────────────────────┘
//
// Modul flag ortida: `kassa.enabled` yoqilmaguncha endpointlari 404.
package kassa

import (
	"context"
	"errors"
	"time"
)

// FlagKey — modulni yoqadigan feature flag.
const FlagKey = "kassa.enabled"

// ProviderPoster — hozircha yagona provayder. iiko keyin qo'shiladi.
const ProviderPoster = "poster"

// Connection — restoranning kassa ulanishi (provayder bo'yicha bitta).
type Connection struct {
	RestaurantID string `json:"restaurant_id"`
	// BusinessID — flag tekshiruvi uchun (avtomatik sinxron biznes bo'yicha).
	BusinessID string `json:"-"`
	Provider   string `json:"provider"`
	// Account — Poster akkaunt raqami (tokenning ":" dan oldingi qismi). Sir emas.
	Account string `json:"account"`
	// TokenEnc — shifrlangan token. JSON'ga HECH QACHON chiqmaydi.
	TokenEnc string `json:"-"`
	// TokenMasked — oxirgi 4 belgi: restoran qaysi token saqlanganini taniydi.
	TokenMasked string    `json:"token_masked"`
	SpotID      string    `json:"spot_id"`
	SpotName    string    `json:"spot_name"`
	LastSyncAt  time.Time `json:"last_sync_at,omitzero"`
	LastError   string    `json:"last_error,omitempty"`
	// LastSync — oxirgi menyu importi natijasi.
	LastSync  SyncResult `json:"last_sync"`
	CreatedAt time.Time  `json:"created_at"`
	UpdatedAt time.Time  `json:"updated_at"`
	// OrdersFrom — buyurtmalarni Poster'ga yuborish shu vaqtdan boshlangan
	// (flag yoqilgan birinchi aylanish). Undan oldingi buyurtmalar yuborilmaydi.
	OrdersFrom time.Time `json:"-"`
	// MenuMaster — menyu qayerda boshqariladi: MenuMasterPoster (standart)
	// yoki MenuMasterOnDex. Faqat SetMenuMaster bilan o'zgaradi.
	MenuMaster string `json:"menu_master"`
	// StockSync (ONDEXECOSY-687) — tovar ombor qoldig'i tugasa taom OnDex'da
	// "mavjud emas". Faqat SetStockSync bilan o'zgaradi; standart o'chiq.
	StockSync bool `json:"stock_sync"`
	// StockTechCards (ONDEXECOSY-693) — tex.karta ingredienti tugasa taom ham
	// "mavjud emas". Faqat StockSync bilan birga; standart o'chiq (inventarizatsiya
	// yuritilmasa ingredient qoldig'i minusga ketadi va butun menyu yashirinadi).
	StockTechCards bool `json:"stock_tech_cards"`
	// CashByCashier (ONDEXECOSY-704) — naqd buyurtma cheki OnDex tomonidan
	// yopilmaydi: kassir terminalda yopadi va fiskal chek o'sha yerda
	// chiqadi. Faqat SetCashByCashier bilan o'zgaradi; standart o'chiq.
	CashByCashier bool `json:"cash_by_cashier"`
	// AcceptIn — buyurtma qayerda qabul qilinadi: AcceptInPoster (standart)
	// yoki AcceptInOnDex. Faqat SetAcceptIn bilan o'zgaradi (qayta ulash
	// tanlovni o'chirmaydi).
	AcceptIn string `json:"accept_in"`
	// AppLinked — ulanish OnDex Poster ilovasi orqali (OAuth): webhook'lar
	// keladi, o'zgarishlar darhol. false - shaxsiy token, faqat davriy.
	AppLinked bool `json:"app_linked"`
	// AccountLogin — Poster akkaunt logini (OAuth'da keladi). Sir emas.
	AccountLogin string `json:"account_login,omitempty"`
	// LastWebhookAt — oxirgi webhook voqeasi ishlangan vaqt.
	LastWebhookAt time.Time `json:"last_webhook_at,omitzero"`
	// Activity — Poster'dagi kassa faoliyati (ONDEXECOSY-696): tur -> oxirgi
	// webhook vaqti. Turlar: ActShift, ActFinance, ActSupply, ActPromotion.
	Activity map[string]time.Time `json:"activity,omitempty"`
}

// Kassa faoliyati turlari (panelda ko'rinadi).
const (
	ActShift     = "shift"     // cash_shift_transaction - kassa smenasi amallari
	ActFinance   = "finance"   // book_transaction - moliyaviy tranzaksiyalar
	ActSupply    = "supply"    // supply - ta'minot (omborga kirim)
	ActPromotion = "promotion" // promotion - aksiya o'zgardi
	ActWaste     = "waste"     // waste - hisobdan chiqarish (ombordan)
)

// Menyu manbai (ONDEXECOSY-675).
const (
	// MenuMasterPoster — Poster asosiy: menyu Poster'dan OnDex'ga ko'chadi
	// (nom, narx, kategoriya, mavjudlik, rasm).
	MenuMasterPoster = "poster"
	// MenuMasterOnDex — OnDex asosiy: OnDex taomlari Poster'da yaratiladi va
	// yangilanadi; Poster'dagi tahrir qaytariladi. Poster'da yangi qo'shilgan
	// taom OnDex'ga BIR MARTA import qilinadi, keyin uni ham OnDex boshqaradi.
	MenuMasterOnDex = "ondex"
)

// Buyurtma qabul qilinadigan joy (ONDEXECOSY-673).
const (
	// AcceptInPoster — onlayn buyurtma bo'lib tushadi, kassir Poster'da
	// qabul qiladi, OnDex ergashadi.
	AcceptInPoster = "poster"
	// AcceptInOnDex — restoran OnDex panelida qabul qilganda Poster'da
	// darhol qabul qilingan chek yaratiladi (POST /api/orders).
	AcceptInOnDex = "ondex"
)

// SyncResult — menyu importi natijasi (panelga ko'rsatiladi).
type SyncResult struct {
	Created     int `json:"created"`
	Updated     int `json:"updated"`
	Unchanged   int `json:"unchanged"`
	Unavailable int `json:"unavailable"`
	Skipped     int `json:"skipped"`
	// ImageErrors — rasmi ko'chirilmagan taomlar (keyingi sinxronda qayta urinadi).
	ImageErrors int `json:"image_errors,omitempty"`
	// OutOfStock — omborda tugagani uchun "mavjud emas" qilingan tovarlar (ONDEXECOSY-687).
	OutOfStock int `json:"out_of_stock,omitempty"`
	// OnDex asosiy rejimi: Poster'da yaratilgan / yangilangan taomlar va
	// yozib bo'lmaganlari (sababi LastError emas - log va keyingi aylanish).
	PosterCreated int `json:"poster_created,omitempty"`
	PosterUpdated int `json:"poster_updated,omitempty"`
	PosterErrors  int `json:"poster_errors,omitempty"`
	// Duplicates — OnDex'da bir xil nomli ikkinchi taom (Poster'ga yuborilmaydi).
	Duplicates int `json:"duplicates,omitempty"`
	// Unlinked — OnDex'da sotuvda turgan, lekin Poster'ga bog'lanmagan taomlar
	// (ONDEXECOSY-682): ularning buyurtmasi Poster chekiga tushmaydi.
	// UnlinkedNames - ko'pi bilan 20 ta nom.
	Unlinked      int      `json:"unlinked,omitempty"`
	UnlinkedNames []string `json:"unlinked_names,omitempty"`
}

// MenuItem — kassadan kelgan bitta taom (provayderdan mustaqil).
type MenuItem struct {
	ExternalID string
	Name       string
	Category   string
	PriceTiyin int64
	ImageURL   string
	Visible    bool
	// StockID — tovarning Poster ombor kaliti (tex.kartada bo'sh).
	StockID string
	// TechStock — tex.karta ingredientlarining ombor kalitlari (ONDEXECOSY-693).
	TechStock []string
	// Modifiers — Poster qo'shimchalari guruhlari (ID "pg-"/"pm-" bilan).
	Modifiers []ModGroup
}

// ModGroup/ModOption — taom qo'shimchalari (katalog modelining kassa nusxasi).
type ModGroup struct {
	ID, Name string
	Min, Max int
	Options  []ModOption
}

type ModOption struct {
	ID, Name   string
	PriceTiyin int64
	Available  bool
}

// Poster qo'shimchalari ID prefikslari.
const (
	PosterModGroupPrefix  = "pg-"
	PosterModOptionPrefix = "pm-"
)

// CatalogProduct — katalogdagi taomning integratsiyaga kerakli qismi.
type CatalogProduct struct {
	ID         string
	Name       string
	Category   string
	PriceTiyin int64
	ImageURL   string
	Available  bool
	Modifiers  []ModGroup
}

// Menu — katalog porti. Kompozitsiya ildizi (httpapi) catalog.Repository
// ustida amalga oshiradi: kassa katalog modelini import qilmaydi.
type Menu interface {
	// Product — taom (yo'q bo'lsa ErrNotFound). Begona restoranniki ham ErrNotFound.
	Product(ctx context.Context, restaurantID, productID string) (*CatalogProduct, error)
	// SaveProduct — yangi (ID bo'sh) yoki mavjud taomni saqlaydi, ID qaytaradi.
	SaveProduct(ctx context.Context, restaurantID string, p CatalogProduct) (string, error)
	// List — restoranning barcha taomlari (OnDex asosiy rejimi uchun).
	List(ctx context.Context, restaurantID string) ([]CatalogProduct, error)
	// FindByName — restoranning shu nomli taomi (katta-kichik harf va chetdagi
	// bo'shliqlar farqsiz). Yo'q bo'lsa ErrNotFound. Birinchi importda
	// mavjud taomni dublikat qilmasdan bog'lash uchun.
	FindByName(ctx context.Context, restaurantID, name string) (*CatalogProduct, error)
}

// Photo — tashqi rasmning OnDex'dagi nusxasi: Src o'zgarsa qayta ko'chiriladi,
// katalogdagi rasm URL'ga teng bo'lsa - rasm bizniki (restoran o'zinikini
// qo'ymagan), almashtirish mumkin.
type Photo struct {
	Src string
	URL string
}

// Images — tashqi rasmni o'z omborimizga ko'chiradi va ochiq URL qaytaradi.
// Kompozitsiya ildizi media/images ustida amalga oshiradi.
type Images interface {
	Mirror(ctx context.Context, restaurantID, srcURL string) (string, error)
}

// Sealer — sirlarni shifrlash (secretstore.Box).
type Sealer interface {
	Seal(plain string) (string, error)
	Open(enc string) (string, error)
}

// Store — ombor porti (PGStore / MemStore).
type Store interface {
	GetConnection(ctx context.Context, restaurantID, provider string) (*Connection, error)
	SaveConnection(ctx context.Context, c Connection) error
	DeleteConnection(ctx context.Context, restaurantID, provider string) error
	// ProductMap — tashqi ID -> OnDex taom ID (shu restoran va provayder).
	ProductMap(ctx context.Context, restaurantID, provider string) (map[string]string, error)
	SaveProductMap(ctx context.Context, restaurantID, provider, externalID, productID string) error
	// Photos — tashqi ID -> rasm nusxasi holati.
	Photos(ctx context.Context, restaurantID, provider string) (map[string]Photo, error)
	SavePhoto(ctx context.Context, restaurantID, provider, externalID string, p Photo) error
	// Connections — provayderning barcha ulanishlari (avtomatik sinxron uchun).
	Connections(ctx context.Context, provider string) ([]Connection, error)
	// SetAcceptIn — buyurtma qabul qilinadigan joy (ulanish yo'q bo'lsa ErrNotFound).
	SetAcceptIn(ctx context.Context, restaurantID, provider, acceptIn string) error
	// SavePOSSales — kassa sotuvlarini yozadi (takror - yangilanadi).
	SavePOSSales(ctx context.Context, sales []POSSale) error
	// POSSales — restoranning [from, to) da yopilgan kassa sotuvlari.
	POSSales(ctx context.Context, restaurantID, provider string, from, to time.Time) ([]POSSale, error)
	// LatestPOSSale — oxirgi import qilingan sotuv vaqti (yo'q - nol vaqt).
	LatestPOSSale(ctx context.Context, restaurantID, provider string) (time.Time, error)
	// SetMenuMaster — menyu manbai (ulanish yo'q bo'lsa ErrNotFound).
	SetMenuMaster(ctx context.Context, restaurantID, provider, menuMaster string) error
	// SetStockSync — ombor qoldig'i bo'yicha mavjudlik (ulanish yo'q bo'lsa ErrNotFound).
	SetStockSync(ctx context.Context, restaurantID, provider string, on, techCards bool) error
	// SetCashByCashier — naqd chekni kassir yopadi (ulanish yo'q bo'lsa ErrNotFound).
	SetCashByCashier(ctx context.Context, restaurantID, provider string, on bool) error

	// ClaimOrderPush — yangi yuborish yozuvini qo'shadi; allaqachon bo'lsa
	// false (ikki aylanish bitta buyurtmani ikki marta yubormasin).
	ClaimOrderPush(ctx context.Context, p OrderPush) (bool, error)
	GetOrderPush(ctx context.Context, provider, orderID string) (*OrderPush, error)
	SaveOrderPush(ctx context.Context, p OrderPush) error
	// OrderPushes — restoranning oxirgi yuborishlari (yangisi birinchi).
	OrderPushes(ctx context.Context, restaurantID, provider string, limit int) ([]OrderPush, error)
	// OpenOrderPushes — yuborilgan, lekin Poster'da hali yakunlanmagan
	// (yangi/noma'lum holatdagi) buyurtmalar, since dan keyin yaratilgan.
	OpenOrderPushes(ctx context.Context, restaurantID, provider string, since time.Time) ([]OrderPush, error)

	// SaveWebhookEvent — voqeani navbatga yozadi; takror bo'lsa false.
	SaveWebhookEvent(ctx context.Context, ev WebhookEvent) (bool, error)
	// PendingWebhookEvents — hali ishlanmagan voqealar (eskisi birinchi).
	PendingWebhookEvents(ctx context.Context, limit int) ([]WebhookEvent, error)
	MarkWebhookEvents(ctx context.Context, ids []int64, at time.Time) error
	// PruneWebhookEvents — before dan oldin ishlangan voqealarni o'chiradi.
	PruneWebhookEvents(ctx context.Context, before time.Time) error
	// TouchWebhook — ulanishning oxirgi webhook vaqti va (ONDEXECOSY-696)
	// [kinds] faoliyat turlarining oxirgi vaqti.
	TouchWebhook(ctx context.Context, restaurantID, provider string, at time.Time, kinds []string) error
}

var (
	ErrInvalid      = errors.New("ma'lumot noto'g'ri")
	ErrNotFound     = errors.New("topilmadi")
	ErrNotConnected = errors.New("kassa ulanmagan")
	// ErrUnavailable — shifrlash kaliti (SECRETS_ENC_KEY) sozlanmagan.
	ErrUnavailable = errors.New("kassa integratsiyasi OnDex tomonida hali sozlanmagan")
	// ErrBadToken — Poster tokenni rad etdi.
	ErrBadToken = errors.New("Poster tokeni noto'g'ri yoki bekor qilingan")
	// ErrUpstream — Poster javob bermadi yoki xato berdi.
	ErrUpstream = errors.New("Poster bilan bog'lanib bo'lmadi - keyinroq urinib ko'ring")
	// ErrSpot — tanlangan filial Poster akkauntida yo'q.
	ErrSpot = errors.New("bu filial Poster akkauntida topilmadi")
)

// POSSale (ONDEXECOSY-680) — kassada (Poster'da) to'g'ridan-to'g'ri urilgan
// va yopilgan chek. OnDex buyurtmasidan ochilgan cheklar kirmaydi (ular
// OnDex statistikasida bor - ikki marta sanalmasin).
type POSSale struct {
	RestaurantID  string
	Provider      string
	TransactionID string
	ClosedAt      time.Time
	ServiceMode   int
	CashTiyin     int64
	CardTiyin     int64
	OtherTiyin    int64
}
