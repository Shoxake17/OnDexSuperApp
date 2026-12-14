package e2e

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"chustapp/internal/e2e/report"
	"chustapp/internal/httpapi"
	"chustapp/internal/kit/outbox"
	"chustapp/internal/kit/ratelimit"
	"chustapp/internal/kit/secretstore"
	"chustapp/internal/modules/catalog"
	"chustapp/internal/modules/catalog/catalogstore"
	"chustapp/internal/modules/couriers"
	"chustapp/internal/modules/couriers/couriersstore"
	"chustapp/internal/modules/flags"
	"chustapp/internal/modules/kassa"
	"chustapp/internal/modules/listings"
	// newmodule:imports
	"chustapp/internal/modules/flow"
	"chustapp/internal/modules/geo"
	"chustapp/internal/modules/identity"
	"chustapp/internal/modules/identity/authz"
	"chustapp/internal/modules/identity/identitystore"
	"chustapp/internal/modules/identity/mfa"
	"chustapp/internal/modules/identity/passkey"
	"chustapp/internal/modules/identity/revoke"
	"chustapp/internal/modules/identity/users"
	"chustapp/internal/modules/media/images"
	"chustapp/internal/modules/merchant/staff"
	"chustapp/internal/modules/merchant/staffstore"
	"chustapp/internal/modules/notify"
	"chustapp/internal/modules/notify/alerts"
	"chustapp/internal/modules/notify/notifystore"
	"chustapp/internal/modules/orders"
	"chustapp/internal/modules/orders/ordersstore"
	"chustapp/internal/modules/payments"
	"chustapp/internal/modules/payments/mcconnect"
	"chustapp/internal/modules/payments/multicardpay"
	"chustapp/internal/modules/payments/paymentsstore"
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

// Chust markazi — mijoz manzili va restoran joylashuvi (xizmat hududi ichida).
const (
	ChustLat = 41.0004
	ChustLng = 71.2394

	RestA = "e2e-rest-a"
	RestB = "e2e-rest-b"

	// ProdOsh — A restoranidagi taom: 35 000 so'm.
	ProdOsh      = "e2e-prod-osh"
	ProdOshPrice = int64(3_500_000)
	// ProdB — B restoranidagi taom (tenant izolyatsiyasi uchun).
	ProdB = "e2e-prod-b"

	encKey = "0f1e2d3c4b5a69788796a5b4c3d2e1f00f1e2d3c4b5a69788796a5b4c3d2e1f0"

	// Yagona kirish (SSO) test klienti.

	// OnDex OIDC (A4c) test klienti — Merchant web BFF.
	OIDCClientSecret = "e2e-oidc-bff-secret-e2e-oidc-bff-secret-0123456789"
	OIDCRedirectURI  = "https://merchant.ondex.uz/api/auth/oidc/callback"
)

// noGoogle — Google Distance Matrix o'rniga: har doim xato qaytaradi va
// dispatch to'g'ri chiziq (zaxira) ETA'siga o'tadi. Tashqi tarmoqsiz,
// deterministik.
type noGoogle struct{}

func (noGoogle) FetchETAs(context.Context, geo.LatLng, []geo.Candidate) ([]geo.Result, error) {
	return nil, errors.New("e2e: tashqi xarita xizmati o'chiq — zaxira ETA")
}

// smsLog — haqiqiy SMS o'rniga: yuborilgan deb hisoblaydi (kod dev rejimida
// javobda qaytadi).
type smsLog struct{}

func (smsLog) Send(string, string) error { return nil }

// offerLog — kuryerga yuborilgan takliflar (push/WS o'rniga) jurnali.
type offerLog struct {
	w    *World
	next couriers.OfferNotifier // haqiqiy kanal (WS + push)
}

func (o *offerLog) SendOffer(courierID string, info couriers.OfferInfo) {
	o.w.mu.Lock()
	o.w.offers = append(o.w.offers, courierID+":"+info.OrderID)
	o.w.mu.Unlock()
	if o.next != nil {
		o.next.SendOffer(courierID, info)
	}
}

func (o *offerLog) CancelOffer(courierID, orderID string) {
	if o.next != nil {
		o.next.CancelOffer(courierID, orderID)
	}
}

// OffersTo — shu kuryerga nechta taklif yuborilgani.
func (w *World) OffersTo(courierID string) int {
	w.mu.Lock()
	defer w.mu.Unlock()
	n := 0
	for _, o := range w.offers {
		if strings.HasPrefix(o, courierID+":") {
			n++
		}
	}
	return n
}

// Actor — tizimga kirgan ishtirokchi (token bilan).
type Actor struct {
	Name   string
	Token  string
	UserID string
	Phone  string
	Entity string // restoran/kuryer ID

	// Headers — qo'shimcha sarlavhalar (masalan POS serveri klient siri bilan,
	// Authorization'siz). Bo'sh bo'lishi mumkin.
	Headers map[string]string
}

// World — butun tizimning jonli nusxasi: HAQIQIY HTTP serveri, xotira
// repolari, soxta to'lov shlyuzi. Production'dagi `cmd/api` ulanishiga
// iloji boricha o'xshash.
type World struct {
	Srv     *httptest.Server
	Gateway *Gateway
	// Poster — soxta Poster API (kassa moduli).
	Poster *FakePoster
	client *http.Client

	Users  *identitystore.MemoryUserRepo
	Orders *ordersstore.MemoryOrderRepo
	// Outbox — prod bilan bir xil (MM-2.2): pul ta'sirlari hodisa orqali.
	// Har HTTP so'rovdan keyin navbat bo'shatiladi (Drain) - deterministik.
	Outbox   *outbox.Dispatcher
	Couriers *couriersstore.MemoryCourierRepo
	Catalog  *catalogstore.MemoryCatalogRepo
	Payments *paymentsstore.MemoryPaymentRepo
	// Identity — markaziy sessiya xizmati (A2). Kirish oqimlari (A3) hali
	// yo'q, shuning uchun ssenariylar sessiyani shu orqali to'g'ridan-to'g'ri
	// ochadi (kimlik tekshirilgan deb), qolgan hammasi HTTP orqali.
	Identity *identity.Service
	// Authz — merchant ruxsatlari (xotira ombori, rol shablonlari yozilgan).
	Authz *authz.Authorizer
	// AuthSvc — kod/parol xizmati (merchant ssenariylari dev_code oladi).
	AuthSvc      *users.Service
	MerchantAuth *identity.MerchantAuth
	// LoginPrefs — parol bilan kirish sozlamasi (Plane 317; yozuv yo'q = o'chiq).
	LoginPrefs *identity.MemoryLoginPrefs
	// OIDC — OnDex OIDC provayderi (A4c), klient `merchant-web`.
	OIDC *identity.Provider

	Admin    *Actor
	Customer *Actor
	Owner    *Actor // A restoran egasi
	OwnerB   *Actor // B restoran egasi (begona)
	Other    *Actor // ikkinchi mijoz (begona)

	scenario string
	step     string
	stopped  bool

	Hub *ws.Hub
	api *httpapi.Server
	// Wallet — OnDex Wallet xizmati (balansni to'g'ridan-to'g'ri to'ldirish uchun).
	Wallet *wallet.Service
	// Rsv — bron moduli (SweepReservations uchun).
	Rsv   *reservation.Service
	skew  time.Duration    // Advance bilan oldinga siljitilgan soat
	rec   *report.Recorder // nil bo'lsa umumiy Rec (meta-testlar o'zinikini beradi)
	gated bool
	// polling — `Eventually` ichida: so'rovlar kutish uchun takrorlanadi.
	polling bool
	ctype   string // multipart so'rovlar uchun Content-Type

	mu      sync.Mutex
	offers  []string
	closers []io.Closer
}

// NewWorld — yangi, toza dunyo. Har ssenariy O'ZINING dunyosini oladi:
// bir ssenariyning yon ta'siri boshqasiga o'tmaydi.
func NewWorld(t *testing.T, scenario string) *World { return NewWorldWith(t, scenario, Options{}) }

// Options — dunyoning ixtiyoriy sozlamalari (bayroqlar).
// LiveMulticard - haqiqiy Multicard SANDBOX sozlamalari (soxta shlyuz o'rniga).
type LiveMulticard struct {
	BaseURL, AppID, Secret, StoreID string
	// NotifyURL - shlyuz callback yuboradigan HAMMA UCHUN ochiq https manzil
	// (tunnel). `payments.NewService` nisbiy yoki http manzilni rad etadi.
	NotifyURL string
}

type Options struct {
	// PlatformCouriers — OnDex platforma kuryerlari (o'zi ro'yxatdan o'tadigan) yoqilgan.
	PlatformCouriers bool
	// OfferTTL — kuryerga taklif muddati (standart 10 s).
	OfferTTL time.Duration

	// Live - soxta shlyuz O'RNIGA haqiqiy Multicard SANDBOX (qo'lda yoqiladigan
	// sinov: `sandbox_payment_test.go`). nil bo'lsa soxta shlyuz ishlatiladi.
	Live *LiveMulticard

	// QAPhones/QAKey — Shaddiy QA kod qutisi (ONDEXECOSY-509) yoqilgan.
	QAPhones []string
	QAKey    string
	// QARestaurants — QA sandbox restoranlari (faqat QA akkauntlariga).
	QARestaurants []string
}

// E2EAndroidApp / E2EAppleAppID — PK-1: native ilova passkey sinovi uchun
// (imzo — soxta, faqat test; assetlinks.json va Android origin shundan).
var (
	E2EAndroidApp = identity.AndroidApp{Package: "com.ondex.waiter", Fingerprint: e2eFingerprint()}
	E2EAppleAppID = "ABCDE12345.com.ondex.waiter"
)

func e2eFingerprint() []byte {
	s := sha256.Sum256([]byte("e2e-waiter-signing-cert"))
	return s[:]
}

// enableQA — `opts.QAPhones` bo'lsa QA kod qutisini yoqadi va kalit izini qaytaradi.
func (w *World) enableQA(t *testing.T, opts Options) []byte {
	t.Helper()
	if len(opts.QAPhones) == 0 {
		return nil
	}
	svc, err := w.AuthSvc.WithQALogin(opts.QAPhones)
	if err != nil {
		t.Fatal(err)
	}
	w.AuthSvc = svc
	sum := sha256.Sum256([]byte(opts.QAKey))
	return sum[:]
}

// NewWorldWith — NewWorld, sozlamalar bilan.
func NewWorldWith(t *testing.T, scenario string, opts Options) *World {
	t.Helper()
	ctx := context.Background()
	w := &World{scenario: scenario, client: &http.Client{Timeout: 15 * time.Second}}
	// Paket darajasidagi limiterlar (verifyIPLimiter va h.k.) butun e2e
	// paketida BITTA IP'ni ko'radi: oldingi ssenariy budjetni tugatib,
	// keyingisi tasodifiy 429 olardi. Har dunyo toza hisob bilan boshlanadi.
	ratelimit.ResetAll()

	t.Cleanup(func() {
		w.mu.Lock()
		defer w.mu.Unlock()
		for _, c := range w.closers {
			_ = c.Close()
		}
	})
	w.Users = identitystore.NewMemoryUserRepo()
	revoked := revoke.New(nil, time.Hour)

	w.Gateway = NewGateway()
	t.Cleanup(w.Gateway.Close)

	box, err := secretstore.New(encKey)
	if err != nil {
		t.Fatal(err)
	}
	// Soxta shlyuz (standart) yoki haqiqiy sandbox (`opts.Live`).
	mcApp, mcStore, mcBase, mcNotify, mcSecret := GatewayAppID, GatewayStore, w.Gateway.Srv.URL,
		"https://api.example/payments/multicard/callback", GatewaySecret
	if opts.Live != nil {
		mcApp, mcStore, mcBase, mcNotify, mcSecret = opts.Live.AppID, opts.Live.StoreID,
			opts.Live.BaseURL, opts.Live.NotifyURL, opts.Live.Secret
	}
	enc, err := box.Seal(mcSecret)
	if err != nil {
		t.Fatal(err)
	}

	w.Catalog = catalogstore.NewMemoryCatalogRepo(
		[]catalog.Restaurant{
			{
				ID: RestA, Name: "E2E Cafe", Kind: catalog.KindCafe, Address: "M. Fayozov ko'chasi",
				Lat: ChustLat, Lng: ChustLng, Open: true,
				MulticardAppID: mcApp, MulticardSecretEnc: enc, MulticardStoreID: mcStore,
				MulticardTaxMXIK: "10204001001000000", MulticardTaxPackageCode: "1500169",
			},
			{ID: RestB, Name: "E2E Boshqa", Kind: catalog.KindCafe, Lat: ChustLat, Lng: ChustLng, Open: true},
		},
		[]catalog.Product{
			{ID: ProdOsh, RestaurantID: RestA, Name: "Osh", Category: "Asosiy", PriceTiyin: ProdOshPrice, Available: true},
			{ID: ProdB, RestaurantID: RestB, Name: "Somsa", Category: "Asosiy", PriceTiyin: 1_000_000, Available: true},
		})
	w.Couriers = couriersstore.NewMemoryCourierRepo()
	var obStore *outbox.MemoryStore
	obStore, w.Outbox = newWorldOutbox(t)
	w.Orders = ordersstore.NewMemoryOrderRepo().WithOutbox(obStore)
	w.Payments = paymentsstore.NewMemoryPaymentRepo().WithOutbox(obStore)
	// Production bilan bir xil: narxlash yo'lidagi qisqa keshlar (storage/cached_*.go).
	// E2E ssenariylari butun oqimni AYNAN shu keshlar orqali o'tkazadi: yozishda
	// bekor qilish buzilsa (restoran yopildi, narx/haq o'zgardi) ssenariy yiqiladi.
	const cacheTTL = 2 * time.Second
	promo := catalogstore.NewCachedPromotions(catalogstore.NewMemoryPromotionsRepo(), cacheTTL)
	staffRepo := staffstore.NewCachedStaff(staffstore.NewMemoryStaffRepo(), cacheTTL)
	cachedCatalog := catalogstore.NewCachedCatalog(w.Catalog, cacheTTL)

	staffSvc := staff.NewService(staffRepo, &staff.UserAccounts{
		Users: w.Users, Couriers: w.Couriers, Revoked: revoked, NewID: httpapi.NewID,
		CourierBusy: func(ctx context.Context, courierID string) (bool, error) {
			_, err := w.Orders.GetActiveByCourier(ctx, courierID)
			if err != nil {
				// Faol buyurtma yo'q (topilmadi): kuryer band emas, bu xato emas.
				return false, nil //nolint:nilerr // topilmadi = band emas
			}
			return true, nil
		},
	})

	hub := ws.NewHub(nil)
	w.Hub = hub
	alertsSvc := alerts.NewService(notifystore.NewMemoryAlertStore(), hub, httpapi.NewID).WithOrders(w.Orders.GetByID)
	staffSvc.WithObserver(alertsSvc.StaffEvents)
	walletSvc := wallet.NewService(walletstore.NewMemoryWalletRepo(), httpapi.NewID)
	w.Wallet = walletSvc

	notifStore := notifystore.NewMemoryNotificationStore()
	tokenStore := notifystore.NewMemoryTokenStore()
	notifSvc := notify.NewService(notifStore, hub, httpapi.NewID)
	notifier := notify.NewLive(notifSvc).
		WithCourierUserLookup(func(ctx context.Context, courierID string) (string, error) {
			u, err := w.Users.GetByRoleEntity(ctx, users.RoleCourier, courierID)
			if err != nil {
				return "", err
			}
			return u.ID, nil
		}).
		WithWaiterLookup(func(ctx context.Context, restaurantID string) ([]string, error) {
			all, err := w.Users.ListByRole(ctx, users.RoleWaiter)
			if err != nil {
				return nil, err
			}
			var ids []string
			for _, u := range all {
				if u.EntityID == restaurantID {
					ids = append(ids, u.ID)
				}
			}
			return ids, nil
		})

	orderSvc := orders.NewService(w.Orders, alertsSvc.WrapOrders(notifier), httpapi.NewID, promo).WithClock(w.now)
	orderSvc.WithDelivery(httpapi.NewDeliveryPricer(staffRepo))
	orderSvc.WithGifts(catalog.NewService(cachedCatalog))
	orderSvc.WithWallet(walletSvc)
	orderSvc.WithOutbox(w.Outbox)
	orderSvc.RegisterOutbox(w.Outbox)

	reg := mcconnect.NewRegistry(
		func(ctx context.Context, id string) (mcconnect.Credentials, error) {
			rest, err := w.Catalog.GetRestaurant(ctx, id)
			if err != nil {
				return mcconnect.Credentials{}, err
			}
			return mcconnect.Credentials{
				AppID: rest.MulticardAppID, SecretEnc: rest.MulticardSecretEnc,
				StoreID: rest.MulticardStoreID, TaxMXIK: rest.MulticardTaxMXIK,
				TaxPackageCode: rest.MulticardTaxPackageCode,
			}, nil
		}, box, mcBase, nil)
	paySvc, err := payments.NewService(w.Payments, multicardpay.New(reg), orderSvc, httpapi.NewID,
		payments.Options{NotifyURL: mcNotify})
	if err != nil {
		t.Fatal(err)
	}
	orderSvc.WithPayments(paySvc)
	paySvc.WithOutbox(w.Outbox)
	paySvc.RegisterOutbox(w.Outbox)

	offerTTL := opts.OfferTTL
	if offerTTL == 0 {
		offerTTL = 10 * time.Second
	}
	dispatcher := couriers.NewDispatcher(w.Couriers, &offerLog{w: w, next: notifier}, noGoogle{}, offerTTL)

	type pendingActor struct {
		a *Actor
		u *users.User
	}
	var pending []pendingActor
	mk := func(name, id string, role users.Role, entity, phone string, addr users.AddressDetails) *Actor {
		u := &users.User{ID: id, Phone: phone, Role: role, EntityID: entity,
			PhoneVerified: true, CreatedAt: time.Now(), Address: addr}
		if err := w.Users.Create(ctx, u); err != nil {
			t.Fatal(err)
		}
		// Token identity qurilgach beriladi (pastda `pending`) — eski HS256 yo'q.
		a := &Actor{Name: name, UserID: id, Phone: phone, Entity: entity}
		pending = append(pending, pendingActor{a, u})
		return a
	}
	home := users.AddressDetails{Lat: ChustLat + 0.002, Lng: ChustLng + 0.002, Text: "Chust, Navoiy ko'chasi 5"}
	w.Admin = mk("admin", "e2e-admin", users.RoleAdmin, "", "+998900000001", users.AddressDetails{})
	w.Customer = mk("mijoz", "e2e-cust", users.RoleCustomer, "", "+998900000002", home)
	w.Other = mk("begona-mijoz", "e2e-cust-2", users.RoleCustomer, "", "+998900000003", home)
	w.Owner = mk("restoran-A", "e2e-owner-a", users.RoleRestaurant, RestA, "+998900000004", users.AddressDetails{})
	w.OwnerB = mk("restoran-B", "e2e-owner-b", users.RoleRestaurant, RestB, "+998900000005", users.AddressDetails{})

	idKey, err := identity.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	idKeys, _ := identity.NewKeySet(idKey)
	idIssuer, err := identity.NewIssuer(idKeys, "https://api.e2e.ondex", "ondex-api")
	if err != nil {
		t.Fatal(err)
	}
	// A6: admin tokenlari alohida kalit bilan (production'dagi kabi).
	platKey, err := identity.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	platKeys, _ := identity.NewKeySet(platKey)
	idIssuer.WithPlatformKeys(platKeys)
	w.Identity, err = identity.NewService(identity.NewMemoryStore(), idIssuer, w.Users,
		identity.NopAuditor{}, httpapi.NewID, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range pending {
		p.a.Token = w.SessionToken(t, p.u)
	}

	authzStore := authz.NewMemStore()
	if err := authz.EnsureTemplates(context.Background(), authzStore); err != nil {
		t.Fatal(err)
	}
	w.Authz = authz.New(authzStore)
	w.AuthSvc = users.NewService(w.Users, identitystore.NewMemoryCodeStore(), smsLog{}, "e2e-secret", httpapi.NewID)
	qaKeyHash := w.enableQA(t, opts)
	w.LoginPrefs = identity.NewMemoryLoginPrefs()
	mfaBox, err := secretstore.New(strings.Repeat("ab", 32))
	if err != nil {
		t.Fatal(err)
	}
	w.MerchantAuth, err = identity.NewMerchantAuth(w.Identity, identity.MerchantDeps{Users: w.AuthSvc, Repo: w.Users,
		Authz: w.Authz, MFA: mfa.NewMemStore(), Box: mfaBox, Passkeys: passkey.NewMemStore(), Prefs: w.LoginPrefs,
		Passkey: identity.PasskeyConfig{AndroidApps: []identity.AndroidApp{E2EAndroidApp}, AppleAppIDs: []string{E2EAppleAppID}}})
	if err != nil {
		t.Fatal(err)
	}

	w.OIDC, err = identity.NewProvider(w.Identity, identity.NewMemoryCodeStore(), []identity.OIDCClient{{
		ID: "merchant-web", Name: "OnDex Merchant (web)", SecretHash: identity.HashClientSecret(OIDCClientSecret),
		RedirectURIs: []string{OIDCRedirectURI}, PostLogoutRedirectURIs: []string{"https://merchant.ondex.uz/"},
	}})
	if err != nil {
		t.Fatal(err)
	}

	qurtProducts := qurtstore.NewMemoryQurtRepo()
	api := httpapi.New(httpapi.Deps{
		Identity:     w.Identity,
		Authz:        w.Authz,
		MerchantAuth: w.MerchantAuth,
		OIDC:         w.OIDC,
		Avatars:      identitystore.NewMemoryAvatarStore(),
		QurtRepo:     qurtProducts,
		QurtOrderSvc: &qurtorders.Service{Repo: qurtstore.NewMemoryQurtOrderRepo(), Products: qurtProducts, NewID: httpapi.NewID},
		UserRepo:     w.Users, OrderRepo: w.Orders, CourierRepo: w.Couriers,
		CatalogRepo: cachedCatalog, CatalogSvc: catalog.NewService(cachedCatalog),
		PromotionsRepo: promo, FavoritesRepo: catalogstore.NewMemoryFavoritesRepo(),
		BannerRepo: catalogstore.NewMemoryBannerRepo(), RatingsRepo: catalogstore.NewMemoryRatingRepo(),
		Devices: identitystore.NewMemoryDeviceStore(),
		Revoked: revoked, Hub: hub, WsTickets: ws.NewTicketStore(),
		StatsSource: w.Orders, HistorySource: w.Orders, TableOrders: w.Orders,
		AlertsSvc:     alertsSvc,
		Notifications: notifStore, PushTokens: tokenStore, Notifier: notifSvc,
		SupportSvc: support.NewService(supportstore.NewMemorySupportStore(), hub, httpapi.NewID),
		WalletSvc:  walletSvc,
		AuthSvc:    w.AuthSvc,
		OrderSvc:   orderSvc, Dispatcher: dispatcher,
		StaffSvc: staffSvc, TableSvc: tables.NewService(tablesstore.NewMemoryTableRepo()),
		Payments: paySvc, MC: reg,
		ImageStore:       images.NewLocalStore(t.TempDir()),
		DevMode:          true,
		QAKeyHash:        qaKeyHash,
		QARestaurants:    qaSet(opts.QARestaurants),
		PlatformCouriers: opts.PlatformCouriers,
	})
	// Stol broni (RS-3): xotira ombori, xizmat soati w.now (Advance ishlaydi).
	tbl, hours, pay, wal, note := api.ReservationDeps()
	w.Rsv, err = reservation.New(reservation.Deps{Store: reservation.NewMemStore(), Tables: tbl, Hours: hours,
		Payments: pay, Wallet: wal, Notifier: note, Kassa: api.ReservationKassa(), NewID: httpapi.NewID, Now: w.now})
	if err != nil {
		t.Fatal(err)
	}
	api.ReservationSvc = w.Rsv
	paySvc.SetDepositSink(w.Rsv)
	// Stol hisobi (RS-5).
	tbo, tbd, tbp, tbn := api.TableBillDeps()
	tbSvc, err := tablebill.New(tablebill.Deps{Store: tablebill.NewMemStore(), Orders: tbo, Deposits: tbd,
		Payments: tbp, Notifier: tbn, NewID: httpapi.NewID, Now: w.now})
	if err != nil {
		t.Fatal(err)
	}
	api.TableBillSvc = tbSvc
	paySvc.SetBillSink(tbSvc)
	// OnDex POS (POS-1): xotira ombori, global bazada bitta mahsulot; qurt
	// o'zgarishlari xuddi prod'dagidek jarayon ichida mijoz katalogiga o'tadi.
	shopSvc := shop.NewService(shop.NewMemRepo(shop.BaseProduct{Barcode: "4600000000017", Name: "Global choy", Category: "Choy", PriceTiyin: 1200000}),
		httpapi.NewID, tashkent).WithClock(w.now)
	shopSync := &httpapi.ShopQurtSync{Repo: qurtProducts, Shop: shopSvc, Stores: api.ShopQurtStoreIDs}
	shopSvc.OnQurtChange = shopSync.Push
	api.ShopSvc = shopSvc
	qurtOrderSvc := api.QurtOrderSvc
	prevQurtEvent := qurtOrderSvc.OnEvent
	qurtOrderSvc.OnEvent = func(ctx context.Context, event string, o *qurtorders.Order) {
		if event == string(qurtorders.StatusCancelled) {
			_, _ = shopSvc.RestoreForOrder(ctx, o.ID)
		}
		if prevQurtEvent != nil {
			prevQurtEvent(ctx, event, o)
		}
	}
	api.ProductLookup = func(_ context.Context, bc string) (string, error) {
		if bc == "5449000000996" {
			return "Coca-Cola 0.33L", nil
		}
		return "", nil
	}
	// OnDexFlow (o'z OTA yangilanishi): xotira ombori, fayllar vaqtinchalik papkada.
	flowSvc, err := flow.New(flow.Deps{Store: flow.NewMemStore(), Blobs: httpapi.FlowBlobs(images.NewLocalStore(t.TempDir())), NewID: httpapi.NewID})
	if err != nil {
		t.Fatal(err)
	}
	api.FlowSvc = flowSvc
	// Feature flag'lar (AS-1.2): xotira ombori.
	api.FlagsSvc = flags.New(flags.NewMemStore())
	lsPhones, lsNotifier := api.ListingsPorts()
	api.ListingsSvc = listings.New(listings.Deps{Store: listings.NewMemStore(), Phones: lsPhones, Notifier: lsNotifier, NewID: httpapi.NewID, Now: w.now})
	posterBase := w.posterURL(t)
	api.KassaSvc = kassa.New(kassa.Deps{Store: kassa.NewMemStore(), Menu: api.KassaMenu(), Secrets: mfaBox, PosterBaseURL: posterBase,
		App: &kassa.PosterApp{ID: PosterAppID, Secret: PosterAppSecret, RedirectURI: "https://api.e2e/v2/kassa/poster/oauth/callback",
			AuthBase: posterBase, AuthorizeURL: posterBase + "/auth"},
		Images: api.KassaImages(w.posterImageClient()), Now: w.now, Orders: api.KassaOrders(), Promotions: promo,
		OrdersAllowed: func(ctx context.Context, businessID string) bool {
			return api.FlagsSvc.Enabled(ctx, kassa.OrdersFlagKey, flags.Subject{BusinessID: businessID})
		}})
	// newmodule:world
	api.PickupCodeKey = httpapi.DerivePickupCodeKey("e2e-pickup")
	w.api = api
	routes := api.Routes(nil)
	w.Srv = httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		routes.ServeHTTP(rw, r)
		w.Outbox.Drain(context.WithoutCancel(r.Context()))
	}))
	t.Cleanup(w.Srv.Close)
	return w
}

// ─── So'rovlar ─────────────────────────────────────────────────────────

// tashkent — prod'dagi do'kon kuni zonasi (cmd/api `tz`, httpapi
// parseShopRange). O'zbekistonda yozgi vaqt yo'q, +5 doimiy. Avval e2e
// do'konni UTC'da yuritardi va test "bugun"ni runner zonasida olardi:
// UTC 19:00-24:00 da (Toshkentda ertangi kun) CI yiqilardi.
var tashkent = time.FixedZone("Asia/Tashkent", 5*60*60)

// now — xizmat soati: haqiqiy vaqt + Advance siljishi.
func (w *World) now() time.Time {
	w.mu.Lock()
	defer w.mu.Unlock()
	return time.Now().Add(w.skew)
}

// Advance — xizmat soatini oldinga suradi (kutmasdan 10 daqiqalik muddatlarni sinash).
func (w *World) Advance(d time.Duration) {
	w.mu.Lock()
	w.skew += d
	w.mu.Unlock()
}

// SweepReservations — bron nazoratchisining bitta tsikli (muddati o'tgan
// zaklad, kelmaganlar, eslatmalar).
func (w *World) SweepReservations() int { return w.Rsv.Sweep(context.Background()) }

// SweepListings — e'lonlar avto-arxivining bitta tsikli (prod'da har soat).
// Muddatni sinash: w.Advance(listings.PublishTTL) keyin shu.
func (w *World) SweepListings(t *testing.T) int {
	t.Helper()
	n, err := w.api.ListingsSvc.Sweep(context.Background())
	if err != nil {
		t.Fatalf("listings sweep: %v", err)
	}
	return n
}

// Sweep — kuryer qidiruvi NAZORATCHISINING bitta tsiklini ishga tushiradi
// (production'da har 15 soniyada; birinchi tsikl darhol ishlaydi).
func (w *World) Sweep(t *testing.T) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	w.api.RunDispatchWatchdog(ctx, w.Orders)
	time.Sleep(150 * time.Millisecond)
	cancel()
}

// SweepPickups — olib ketish nazoratchisining bitta tsikli (eslatma, 2 soatlik yakun).
func (w *World) SweepPickups(t *testing.T) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	w.api.RunPickupWatchdog(ctx, w.Orders)
	time.Sleep(150 * time.Millisecond)
	cancel()
}

// R — natijalar yig'uvchisi (odatda umumiy Rec).
func (w *World) R() *report.Recorder {
	if w.rec != nil {
		return w.rec
	}
	return Rec
}

// Resp — bitta javob.
type Resp struct {
	Status int
	Body   []byte
	Ms     float64
	Header http.Header
}

// Do — so'rov yuboradi, vaqtini o'lchaydi, hisobotga yozadi va HAR
// javobga umumiy invariantlarni qo'llaydi (5xx yo'q, sir sizmaydi).
func (w *World) Do(t *testing.T, a *Actor, method, path string, body any) *Resp {
	t.Helper()
	var rd io.Reader
	switch b := body.(type) {
	case nil:
	case string:
		rd = strings.NewReader(b)
	case []byte:
		rd = bytes.NewReader(b)
	default:
		raw, err := json.Marshal(b)
		if err != nil {
			t.Fatalf("so'rov tanasi: %v", err)
		}
		rd = bytes.NewReader(raw)
	}
	req, err := http.NewRequest(method, w.Srv.URL+path, rd)
	if err != nil {
		t.Fatal(err)
	}
	if rd != nil {
		ct := "application/json"
		if w.ctype != "" {
			ct = w.ctype
		}
		req.Header.Set("Content-Type", ct)
	}
	actor := "anonim"
	if a != nil {
		actor = a.Name
		if a.Token != "" {
			req.Header.Set("Authorization", "Bearer "+a.Token)
		}
		for k, v := range a.Headers {
			req.Header.Set(k, v)
		}
	}
	start := time.Now()
	res, err := w.client.Do(req)
	if err != nil {
		t.Fatalf("%s %s: %v", method, path, err)
	}
	raw, _ := io.ReadAll(res.Body)
	res.Body.Close()
	ms := float64(time.Since(start).Microseconds()) / 1000

	pathOnly, _, _ := strings.Cut(path, "?")
	Rec.AddCall(report.Call{
		Scenario: w.scenario, Step: w.step, Method: method, Path: pathOnly,
		Route: MatchRoute(Routes, method, pathOnly), Status: res.StatusCode, Ms: ms, Actor: actor,
		Poll: w.polling, Gated: w.gated,
	})
	r := &Resp{Status: res.StatusCode, Body: raw, Ms: ms, Header: res.Header}
	w.checkGeneric(t, method, path, r)

	// Kirgan foydalanuvchi javobi umumiy (CDN) keshga tushmasligi shart.
	if a != nil && a.Token != "" {
		w.R().Checked(InvNoPublicCacheAuthed)
		if cc := res.Header.Get("Cache-Control"); strings.Contains(strings.ToLower(cc), "public") {
			w.Violate(t, InvNoPublicCacheAuthed, "%s %s: tokenli so'rov javobida Cache-Control=%q", method, path, cc)
		}
	}
	return r
}

// Gated — TASHQI XIZMATGA bog'liq endpoint (Google xaritasi, Telegram,
// Firebase, Gemini, Mongo kitoblari...). E2E dunyosida bu xizmatlar
// ATAYLAB ulanmagan, va endpoint "fail closed" qilishi shart: 503 (yoki
// aytilgan boshqa kod) qaytaradi, panika yoki 500 emas, sir sizdirmaydi.
//
// Hisobotda alohida ko'rinadi: bu "ishlaydi" emas, "xavfsiz yopiq" degani.
// Haqiqiy ishlashi jonli (live) sinovda tekshiriladi.
func (w *World) Gated(t *testing.T, a *Actor, method, path string, body any, allowed ...int) *Resp {
	t.Helper()
	if len(allowed) == 0 {
		allowed = []int{http.StatusServiceUnavailable}
	}
	w.gated = true
	defer func() { w.gated = false }()
	r := w.Do(t, a, method, path, body)
	w.R().Checked(InvGatedContract)
	for _, s := range allowed {
		if r.Status == s {
			return r
		}
	}
	w.Violate(t, InvGatedContract, "%s %s -> %d, %v kutilgan: %s", method, path, r.Status, allowed, truncate(string(r.Body), 120))
	return r
}

// JSON — javobni ochadi.
func (r *Resp) JSON(t *testing.T, into any) {
	t.Helper()
	if err := json.Unmarshal(r.Body, into); err != nil {
		t.Fatalf("javob JSON emas: %v — %s", err, r.Body)
	}
}

// Expect — kutilgan holat kodi; aks holda javob matni bilan yiqiladi.
func (r *Resp) Expect(t *testing.T, want int) *Resp {
	t.Helper()
	if r.Status != want {
		t.Fatalf("holat %d, %d kutilgan — %s", r.Status, want, truncate(string(r.Body), 400))
	}
	return r
}

// Map — javobni obyekt sifatida.
func (r *Resp) Map(t *testing.T) map[string]any {
	t.Helper()
	var m map[string]any
	r.JSON(t, &m)
	return m
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}

// ─── Qadamlar ──────────────────────────────────────────────────────────

// Step — ssenariy qadami (subtest). Qadam yiqilsa keyingilari o'tkazib
// yuboriladi: oldingi holatga tayangan qadamlar shovqinli yolg'on xato
// bermasin. Har qadam vaqti, so'rovlar soni va natijasi hisobotga tushadi.
func (w *World) Step(t *testing.T, name string, fn func(t *testing.T)) {
	t.Helper()
	if w.stopped {
		Rec.AddStep(report.Step{Scenario: w.scenario, Name: name, Skipped: true})
		t.Run(name, func(t *testing.T) { t.Skip("oldingi qadam yiqilgan") })
		return
	}
	w.step = name
	before := Rec.CallCount()
	start := time.Now()
	ok := t.Run(name, fn)
	st := report.Step{
		Scenario: w.scenario, Name: name, Passed: ok,
		Ms:    float64(time.Since(start).Microseconds()) / 1000,
		Calls: Rec.CallCount() - before,
	}
	if !ok {
		st.Error = "qadam yiqildi (tafsilot go test chiqishida)"
		w.stopped = true
	}
	Rec.AddStep(st)
	w.step = ""
}

// Violate — invariant buzilishini hisobotga yozadi va testni yiqitadi.
func (w *World) Violate(t *testing.T, invariant, format string, args ...any) {
	t.Helper()
	detail := fmt.Sprintf(format, args...)
	w.R().AddViolation(report.Violation{Scenario: w.scenario, Step: w.step, Invariant: invariant, Detail: detail})
	t.Errorf("INVARIANT %s buzildi: %s", invariant, detail)
}

// Eventually — shart bajarilguncha (fon jarayonlari: dispatch) kutadi.
func (w *World) Eventually(t *testing.T, what string, timeout time.Duration, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	w.polling = true
	defer func() { w.polling = false }()
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Fatalf("%s: %v ichida bajarilmadi", what, timeout)
}

// WithReason — xavfli admin amali uchun sabab sarlavhasi bilan aktyor
// nusxasi (CC-0.4: o'chirish va hamkor yaratish sababsiz 428).
func (a *Actor) WithReason(reason string) *Actor {
	c := *a
	c.Headers = map[string]string{"X-OnDex-Reason": url.QueryEscape(reason)}
	for k, v := range a.Headers {
		if _, ok := c.Headers[k]; !ok {
			c.Headers[k] = v
		}
	}
	return &c
}

// WithBusiness — Merchant panelda tanlangan biznes (X-Business-ID) bilan
// aktyor nusxasi (ONDEXECOSY-507).
func (a *Actor) WithBusiness(id string) *Actor {
	c := *a
	c.Headers = map[string]string{"X-Business-ID": id}
	for k, v := range a.Headers {
		if _, ok := c.Headers[k]; !ok {
			c.Headers[k] = v
		}
	}
	return &c
}

// LoginAs —telefon bo'yicha mavjud akkaunt uchun token (xodim akkauntlari).
func (w *World) LoginAs(t *testing.T, name, phone string) *Actor {
	t.Helper()
	u, err := w.Users.GetByPhone(context.Background(), phone)
	if err != nil {
		t.Fatalf("%s akkaunti topilmadi (%s): %v", name, phone, err)
	}
	return &Actor{Name: name, Token: w.SessionToken(t, u), UserID: u.ID, Phone: phone, Entity: u.EntityID}
}

// SessionToken — akkaunt uchun MARKAZIY sessiya (ONDEXECOSY-483: eski HS256
// yo'q). Kimlik tekshirilgan deb olinadi; mijoz -> ondex-customer, xodim ->
// ondex-pro, admin -> admin-web (kuchli ikkinchi omil bilan, A6).
func (w *World) SessionToken(t *testing.T, u *users.User) string {
	t.Helper()
	client, amr := identity.CustomerClientID, []string{users.AMRPassword}
	switch users.RealmForRole(u.Role) {
	case users.RealmMerchant:
		client, amr = "ondex-pro", []string{users.AMROTP}
	case users.RealmPlatform:
		client, amr = "admin-web", []string{users.AMRPassword, "totp"}
	}
	tok, err := w.Identity.Create(context.Background(), identity.CreateInput{UserID: u.ID, ClientID: client, AMR: amr})
	if err != nil {
		t.Fatalf("%s sessiyasi ochilmadi: %v", u.ID, err)
	}
	return tok.AccessToken
}

// qaSet — ro'yxatni to'plamga (bo'sh -> nil, sandbox o'chiq).
func qaSet(ids []string) map[string]bool {
	if len(ids) == 0 {
		return nil
	}
	m := make(map[string]bool, len(ids))
	for _, id := range ids {
		m[id] = true
	}
	return m
}

// newWorldOutbox — prod bilan bir xil outbox (MM-2.2). Invariant: ssenariy
// oxirida hech bir hodisa osilib (xato bilan qayta urinishda) yoki o'lik
// qolmagan - pul ta'siri bajarilmay qolmagan.
func newWorldOutbox(t *testing.T) (*outbox.MemoryStore, *outbox.Dispatcher) {
	t.Helper()
	st := outbox.NewMemoryStore()
	t.Cleanup(func() {
		if s, _ := st.Stats(context.Background()); s.Pending != 0 || s.Dead != 0 {
			t.Errorf("outbox invarianti: %d kutayotgan, %d o'lik hodisa qoldi", s.Pending, s.Dead)
		}
	})
	return st, outbox.NewDispatcher(st, outbox.Config{MaxAttempts: 3})
}
