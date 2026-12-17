package httpapi

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"chustapp/internal/kit/httpx"
	"chustapp/internal/kit/safego"
	"chustapp/internal/modules/catalog"
	"chustapp/internal/modules/kassa"
	"chustapp/internal/modules/media/images"
	"chustapp/internal/modules/merchant/stats"
	"chustapp/internal/modules/orders"
	"chustapp/internal/modules/tablebill"
)

// kassaMenu — kassa modulining Menu porti katalog ustida (kompozitsiya
// ildizi). Kassa katalog modelini bilmaydi: faqat nom, turkum, narx, rasm
// va mavjudlikni o'zgartiradi, qolgan maydonlar (tavsif, og'irlik, 3D
// model...) mavjud yozuvdan saqlanadi.
type kassaMenu struct{ s *Server }

// KassaMenu — kassa.Deps.Menu uchun.
func (s *Server) KassaMenu() kassa.Menu { return kassaMenu{s: s} }

func (m kassaMenu) Product(ctx context.Context, restaurantID, productID string) (*kassa.CatalogProduct, error) {
	list, err := m.s.CatalogRepo.GetProductsByIDs(ctx, []string{productID})
	if err != nil {
		return nil, err
	}
	if len(list) == 0 || list[0].RestaurantID != restaurantID {
		return nil, kassa.ErrNotFound
	}
	p := list[0]
	return &kassa.CatalogProduct{ID: p.ID, Name: p.Name, Category: p.Category, PriceTiyin: p.PriceTiyin,
		ImageURL: p.ImageURL, Available: p.Available, Modifiers: toKassaMods(p.Modifiers)}, nil
}

func (m kassaMenu) SaveProduct(ctx context.Context, restaurantID string, in kassa.CatalogProduct) (string, error) {
	var p *catalog.Product
	if in.ID != "" {
		list, err := m.s.CatalogRepo.GetProductsByIDs(ctx, []string{in.ID})
		if err != nil {
			return "", err
		}
		if len(list) == 0 || list[0].RestaurantID != restaurantID {
			return "", errors.New("kassa: taom bu restoranga tegishli emas")
		}
		p = list[0]
	} else {
		p = &catalog.Product{ID: httpx.NewID(), RestaurantID: restaurantID}
	}
	p.Name, p.Category, p.PriceTiyin, p.ImageURL, p.Available = in.Name, in.Category, in.PriceTiyin, in.ImageURL, in.Available
	if mods, err := catalog.NormalizeModifiers(fromKassaMods(in.Modifiers)); err == nil {
		p.Modifiers = mods
	} else {
		return "", err
	}
	if err := m.s.CatalogRepo.SaveProduct(ctx, p); err != nil {
		return "", err
	}
	m.s.dropMenuCache(ctx, restaurantID)
	m.s.sendPublicRestaurantEvent(restaurantID, map[string]any{"type": "menu_updated"})
	return p.ID, nil
}

func (m kassaMenu) List(ctx context.Context, restaurantID string) ([]kassa.CatalogProduct, error) {
	list, err := m.s.CatalogRepo.ListProducts(ctx, restaurantID)
	if err != nil {
		return nil, err
	}
	out := make([]kassa.CatalogProduct, 0, len(list))
	for _, p := range list {
		if p.RestaurantID == restaurantID {
			out = append(out, kassa.CatalogProduct{ID: p.ID, Name: p.Name, Category: p.Category, PriceTiyin: p.PriceTiyin,
				ImageURL: p.ImageURL, Available: p.Available, Modifiers: toKassaMods(p.Modifiers)})
		}
	}
	return out, nil
}

func (m kassaMenu) FindByName(ctx context.Context, restaurantID, name string) (*kassa.CatalogProduct, error) {
	list, err := m.s.CatalogRepo.ListProducts(ctx, restaurantID)
	if err != nil {
		return nil, err
	}
	want := strings.ToLower(strings.TrimSpace(name))
	for _, p := range list {
		if p.RestaurantID == restaurantID && strings.ToLower(strings.TrimSpace(p.Name)) == want {
			return &kassa.CatalogProduct{ID: p.ID, Name: p.Name, Category: p.Category, PriceTiyin: p.PriceTiyin,
				ImageURL: p.ImageURL, Available: p.Available, Modifiers: toKassaMods(p.Modifiers)}, nil
		}
	}
	return nil, kassa.ErrNotFound
}

// kassaOrders — kassa.Orders porti orders moduli ustida.
type kassaOrders struct{ s *Server }

// errNoOrders — buyurtmalar moduli ulanmagan.
var errNoOrders = errors.New("kassa: buyurtmalar moduli ulanmagan")

// KassaOrders — kassa.Deps.Orders uchun. Server maydonlari chaqiruv paytida
// o'qiladi (kompozitsiya tartibiga bog'liq emas).
func (s *Server) KassaOrders() kassa.Orders { return kassaOrders{s: s} }

func (k kassaOrders) Recent(ctx context.Context, restaurantID string, since time.Time) ([]kassa.OrderInfo, error) {
	if k.s.OrderRepo == nil {
		return nil, errNoOrders
	}
	list, err := k.s.OrderRepo.ListByRestaurant(ctx, restaurantID, 50)
	if err != nil {
		return nil, err
	}
	var out []kassa.OrderInfo
	for _, o := range list {
		if !o.CreatedAt.After(since) { // chegara qat'iy: boshlanish nuqtasidagi buyurtma yuborilmaydi
			continue
		}
		info := kassa.OrderInfo{
			ID: o.ID, Number: o.OrderNumber, Status: string(o.Status), Type: string(o.Type),
			AddressText: o.DeliveryAddress.Text, AddressComment: o.DeliveryAddress.Comment,
			AddressExtra: addressExtra(o.DeliveryAddress),
			Lat:          o.DeliveryLat, Lng: o.DeliveryLng,
			DeliveryFeeTiyin: o.DeliveryFeeTiyin, DiscountTiyin: o.DiscountTiyin, TotalTiyin: o.TotalTiyin, Promotion: o.PromotionName,
			Prepaid: (o.PaymentMethod == orders.PaymentCard || o.PaymentMethod == orders.PaymentWallet) &&
				(o.PaymentState == orders.PaymentHeld || o.PaymentState == orders.PaymentPaid),
			CreatedAt:  o.CreatedAt,
			TableLabel: o.TableLabel,
		}
		online := o.PaymentMethod == orders.PaymentCard || o.PaymentMethod == orders.PaymentWallet
		info.AwaitingPayment = online && !info.Prepaid
		if info.Type == "" {
			info.Type = string(orders.TypeDelivery)
		}
		// ONDEXECOSY-705: qator chegirmalari saqlangan (yig'indisi buyurtma
		// chegirmasiga teng) - Poster'ga to'liq narx + aynan shu qator chegirmasi.
		var lineSum int64
		for _, it := range o.Items {
			lineSum += it.LineDiscountTiyin
		}
		info.LineDiscounts = o.DiscountTiyin > 0 && lineSum == o.DiscountTiyin
		for _, it := range o.Items {
			price, disc := it.PriceTiyin, int64(0)
			switch {
			case info.LineDiscounts:
				disc = it.LineDiscountTiyin
			case it.DiscountPriceTiyin > 0 && it.DiscountPriceTiyin < price:
				price = it.DiscountPriceTiyin
			}
			info.Lines = append(info.Lines, kassa.OrderLine{ProductID: it.ProductID, Name: it.Name, Qty: it.Qty, PriceTiyin: price,
				DiscountTiyin: disc, Mods: toLineMods(it.Modifiers)})
		}
		// Mijoz ismi/telefoni Poster'ga YUBORILMAYDI (egasi qarori,
		// ONDEXECOSY-691): shaxsiy ma'lumot OnDex'da qoladi, Poster bonusi
		// va mijozlar bazasi OnDex mijozlarini olmaydi.
		out = append(out, info)
	}
	return out, nil
}

func addressExtra(a orders.Address) string {
	var parts []string
	for _, kv := range [][2]string{{"podyezd", a.Entrance}, {"qavat", a.Floor}, {"kv.", a.Apartment}, {"domofon", a.Intercom}} {
		if v := strings.TrimSpace(kv[1]); v != "" {
			parts = append(parts, kv[0]+" "+v)
		}
	}
	return strings.Join(parts, ", ")
}

// Accept — Poster'da qabul qilindi: OnDex buyurtmasi hali "created" bo'lsa
// restoran nomidan "accepted" ga o'tadi (mijozga odatiy bildirishnoma ketadi).
func (k kassaOrders) Accept(ctx context.Context, orderID string) error {
	if k.s.OrderSvc == nil {
		return errNoOrders
	}
	o, err := k.s.OrderSvc.Get(ctx, orderID)
	if err != nil {
		return err
	}
	if o.Status != orders.StatusCreated {
		return nil
	}
	o, err = k.s.OrderSvc.ChangeStatus(ctx, orderID, orders.StatusAccepted, orders.ActorRestaurant)
	if err != nil {
		return err
	}
	// Panel "qabul qilish" tugmasi bilan bir xil yon ta'sirlar: tayyorlash
	// vaqti va (yetkazishda) kuryer qidiruvi. Busiz buyurtma "accepted"
	// holatida kuryersiz osilib qolardi.
	if updated, perr := k.s.OrderSvc.SetPreparationTime(ctx, orderID, kassaPrepMinutes); perr == nil {
		o = updated
	}
	if o.NeedsCourier() {
		oID, rID := o.ID, o.RestaurantID
		safego.Go("dispatch:"+oID, func() { k.s.dispatchOrder(oID, rID, kassaPrepMinutes) })
	}
	return nil
}

// Status — buyurtmaning joriy holati.
func (k kassaOrders) Status(ctx context.Context, orderID string) (string, error) {
	if k.s.OrderSvc == nil {
		return "", errNoOrders
	}
	o, err := k.s.OrderSvc.Get(ctx, orderID)
	if err != nil {
		return "", err
	}
	return string(o.Status), nil
}

// Advance — Poster'dagi bosqich: restoran nomidan "preparing"/"ready" gacha.
// Yangi buyurtma avval Accept bilan (tayyorlash vaqti + kuryer qidiruvi).
func (k kassaOrders) Advance(ctx context.Context, orderID, to string) error {
	if k.s.OrderSvc == nil {
		return errNoOrders
	}
	steps := []orders.Status{orders.StatusAccepted, orders.StatusPreparing, orders.StatusReady}
	target := orders.Status(to)
	for range steps {
		o, err := k.s.OrderSvc.Get(ctx, orderID)
		if err != nil {
			return err
		}
		if o.Status == target {
			return nil
		}
		var next orders.Status
		switch o.Status {
		case orders.StatusCreated:
			if err := k.Accept(ctx, orderID); err != nil {
				return err
			}
			continue
		case orders.StatusAccepted:
			next = orders.StatusPreparing
		case orders.StatusPreparing:
			next = orders.StatusReady
		default:
			return nil // allaqachon oldinda yoki yakunlangan - orqaga yurmaymiz
		}
		if _, err := k.s.OrderSvc.ChangeStatus(ctx, orderID, next, orders.ActorRestaurant); err != nil {
			return err
		}
		if next == target {
			return nil
		}
	}
	return nil
}

// Reject — Poster'da bekor qilindi: yangi buyurtma restoran nomidan rad
// etiladi (to'lov servis ichida qaytariladi). Qabul qilinganini OnDex
// qoidasi restoranga bekor qildirmaydi.
// kassaPOS — statistika uchun kassa sotuvlari (ONDEXECOSY-680).
type kassaPOS struct{ svc *kassa.Service }

func (s *Server) posSource() stats.POSSource {
	if s.KassaSvc == nil {
		return nil
	}
	return kassaPOS{svc: s.KassaSvc}
}

func (k kassaPOS) POSStats(ctx context.Context, restaurantID string, from, to time.Time) (*stats.POS, error) {
	p, err := k.svc.POSStatsFor(ctx, restaurantID, from, to)
	if err != nil || p == nil {
		return nil, err
	}
	out := &stats.POS{Provider: p.Provider, Checks: p.Checks, RevenueTiyin: p.RevenueTiyin, CashTiyin: p.CashTiyin,
		CardTiyin: p.CardTiyin, OtherTiyin: p.OtherTiyin, Days: make([]stats.POSDay, 0, len(p.Days))}
	for _, d := range p.Days {
		out.Days = append(out.Days, stats.POSDay{Date: d.Date, Checks: d.Checks, RevenueTiyin: d.RevenueTiyin})
	}
	return out, nil
}

func (k kassaOrders) DineInPayment(ctx context.Context, orderID string) (kassa.DineInPayment, error) {
	if k.s.TableBillSvc == nil {
		return kassa.DineInPayment{}, nil
	}
	st, err := k.s.TableBillSvc.SettlementOf(ctx, orderID)
	if errors.Is(err, tablebill.ErrNotFound) {
		return kassa.DineInPayment{}, nil // hali hisobga bog'lanmagan
	}
	if err != nil {
		return kassa.DineInPayment{}, err
	}
	return kassa.DineInPayment{Paid: st.Paid, CashTiyin: st.CashTiyin, CashlessTiyin: st.CashlessTiyin}, nil
}

func (k kassaOrders) Reject(ctx context.Context, orderID string) error {
	if k.s.OrderSvc == nil {
		return errNoOrders
	}
	o, err := k.s.OrderSvc.Get(ctx, orderID)
	if err != nil {
		return err
	}
	if o.Status != orders.StatusCreated {
		return kassa.ErrNotAllowed
	}
	_, err = k.s.OrderSvc.ChangeStatus(ctx, orderID, orders.StatusRejected, orders.ActorRestaurant)
	return err
}

// kassaPrepMinutes — Poster'da qabul qilingan buyurtmaning taxminiy
// tayyorlash vaqti (Poster bu ma'lumotni bermaydi).
const kassaPrepMinutes = 20

// kassaImages — kassa.Images porti media/images ustida: Poster rasmini
// yuklab oladi, odatiy taom rasmi kabi qayta ishlaydi (kvadrat WebP) va o'z
// omborimizga (R2/cdn.ondex.uz) joylaydi.
//
// ┌─ XAVFSIZLIK (SSRF) ───────────────────────────────────────────────────┐
// URL Poster API javobidan keladi - unga ko'r-ko'rona ishonilmaydi: faqat
// https va faqat ruxsat etilgan hostlar (joinposter.com va uning
// subdomenlari). Qayta yo'naltirish ham shu qoidadan o'tadi. Hajm 5 MB,
// vaqt 20 soniya bilan cheklangan; rasm "decompression bomb" tekshiruvidan
// o'tadi (ProcessProductImage).
// └───────────────────────────────────────────────────────────────────────┘
type kassaImages struct {
	store  images.Store
	client *http.Client
	hosts  []string
}

// kassaImageMaxBytes — Poster rasmi uchun hajm chegarasi.
const kassaImageMaxBytes = 5 << 20

// KassaImages — kassa.Deps.Images uchun. client nil = standart (testlarda
// soxta server transporti beriladi). ImageStore yo'q bo'lsa nil.
func (s *Server) KassaImages(client *http.Client, hosts ...string) kassa.Images {
	if s.ImageStore == nil {
		return nil
	}
	if len(hosts) == 0 {
		hosts = []string{"joinposter.com"}
	}
	if client == nil {
		client = &http.Client{Timeout: 20 * time.Second}
	}
	c := *client
	allowed := hosts
	c.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if len(via) >= 3 || !allowedImageURL(req.URL, allowed) {
			return errors.New("kassa: rasm yo'naltirishi rad etildi")
		}
		return nil
	}
	return kassaImages{store: s.ImageStore, client: &c, hosts: hosts}
}

func allowedImageURL(u *url.URL, hosts []string) bool {
	if u == nil || u.Scheme != "https" || u.User != nil {
		return false
	}
	h := strings.ToLower(u.Hostname())
	for _, a := range hosts {
		if h == a || strings.HasSuffix(h, "."+a) {
			return true
		}
	}
	return false
}

func (k kassaImages) Mirror(ctx context.Context, restaurantID, src string) (string, error) {
	u, err := url.Parse(src)
	if err != nil || !allowedImageURL(u, k.hosts) {
		return "", errors.New("kassa: rasm manzili ruxsat etilmagan")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return "", err
	}
	resp, err := k.client.Do(req)
	if err != nil {
		return "", fmt.Errorf("kassa: rasm yuklanmadi: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("kassa: rasm yuklanmadi: HTTP %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, kassaImageMaxBytes+1))
	if err != nil {
		return "", fmt.Errorf("kassa: rasm o'qilmadi: %w", err)
	}
	if len(body) > kassaImageMaxBytes {
		return "", errors.New("kassa: rasm juda katta (5 MB dan ortiq)")
	}
	webp, err := images.ProcessProductImage(bytes.NewReader(body))
	if err != nil {
		return "", fmt.Errorf("kassa: rasm yaroqsiz: %w", err)
	}
	key := "products/" + httpx.NewID() + ".webp"
	return images.UploadImmutable(ctx, k.store, key, webp, "image/webp")
}

// ── Qo'shimchalar: katalog <-> kassa (ONDEXECOSY-683) ──────────────────

func toKassaMods(gs []catalog.ModifierGroup) []kassa.ModGroup {
	if len(gs) == 0 {
		return nil
	}
	out := make([]kassa.ModGroup, 0, len(gs))
	for _, g := range gs {
		kg := kassa.ModGroup{ID: g.ID, Name: g.Name, Min: g.Min, Max: g.Max}
		for _, o := range g.Options {
			kg.Options = append(kg.Options, kassa.ModOption{ID: o.ID, Name: o.Name, PriceTiyin: o.PriceTiyin, Available: o.Available})
		}
		out = append(out, kg)
	}
	return out
}

func fromKassaMods(gs []kassa.ModGroup) []catalog.ModifierGroup {
	out := make([]catalog.ModifierGroup, 0, len(gs))
	for _, g := range gs {
		cg := catalog.ModifierGroup{ID: g.ID, Name: g.Name, Min: g.Min, Max: g.Max}
		for _, o := range g.Options {
			cg.Options = append(cg.Options, catalog.ModifierOption{ID: o.ID, Name: o.Name, PriceTiyin: o.PriceTiyin, Available: o.Available})
		}
		out = append(out, cg)
	}
	return out
}

func toLineMods(ms []orders.ItemModifier) []kassa.LineMod {
	var out []kassa.LineMod
	for _, m := range ms {
		out = append(out, kassa.LineMod{OptionID: m.OptionID, Name: m.Name, PriceTiyin: m.PriceTiyin})
	}
	return out
}
