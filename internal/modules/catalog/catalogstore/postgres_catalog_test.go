package catalogstore

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"testing"
	"time"

	"chustapp/internal/kit/storage/storagetest"
	"chustapp/internal/modules/catalog"
	"chustapp/internal/modules/catalog/promotions"
)

func uniq(prefix string) string { return fmt.Sprintf("%s-%d", prefix, time.Now().UnixNano()) }

// Restoranning HAMMA maydoni Postgres'dan qaytadi (refleksiya - yangi maydon
// qo'shilsa test o'zi qamrab oladi). Ayniqsa `json:"-"` maydonlar (Multicard
// kalitlari): ular JSON'ga tushmaydi, ustun sifatida saqlanishi shart.
func TestPgRestaurantRoundTripKeepsEveryField(t *testing.T) {
	repo := NewPgCatalogRepo(storagetest.Pool(t))
	ctx := context.Background()
	want := fillRestaurant(t)
	want.ID = uniq("r-rt")
	want.Kind = catalog.RestaurantKind("cafe")
	if err := repo.SaveRestaurant(ctx, &want); err != nil {
		t.Fatal(err)
	}
	got, err := repo.GetRestaurant(ctx, want.ID)
	if err != nil {
		t.Fatal(err)
	}
	wv, gv := reflect.ValueOf(want), reflect.ValueOf(*got)
	for i := range wv.Type().NumField() {
		name := wv.Type().Field(i).Name
		if computedFields[name] {
			continue
		}
		if w, g := wv.Field(i).Interface(), gv.Field(i).Interface(); !reflect.DeepEqual(w, g) {
			t.Errorf("%s: Postgres'dan qaytmadi - saqlangan %v, qaytgan %v (postgres_catalog.go ustunlari)", name, w, g)
		}
	}
	// Bo'shatilgan maydon bo'sh yoziladi (eski qiymat qolmaydi).
	want.Description, want.Pickup = "", nil
	if err := repo.SaveRestaurant(ctx, &want); err != nil {
		t.Fatal(err)
	}
	got, _ = repo.GetRestaurant(ctx, want.ID)
	if got.Description != "" || got.Pickup != nil {
		t.Fatalf("bo'shatilgan maydon eski qiymatda qoldi: %q %+v", got.Description, got.Pickup)
	}
	if _, err := repo.GetRestaurant(ctx, "yoq-"+want.ID); !errors.Is(err, catalog.ErrNotFound) {
		t.Fatalf("ErrNotFound kutilgan: %v", err)
	}
}

func TestPgProductsSearchAndDelete(t *testing.T) {
	repo := NewPgCatalogRepo(storagetest.Pool(t))
	ctx := context.Background()
	rid := uniq("r-ps")
	if err := repo.SaveRestaurant(ctx, &catalog.Restaurant{ID: rid, Name: "Test Kafe", Open: true}); err != nil {
		t.Fatal(err)
	}
	tag := uniq("zq") // boshqa testlar ma'lumoti bilan aralashmasin
	prods := []catalog.Product{
		{ID: rid + "-1", RestaurantID: rid, Name: "Coca Cola " + tag, Category: "Ichimlik", PriceTiyin: 900000,
			WholesalePriceTiyin: 500000, Available: true},
		{ID: rid + "-2", RestaurantID: rid, Name: "Lavash", Category: "Fast Food " + tag, PriceTiyin: 2500000, Available: true},
		{ID: rid + "-3", RestaurantID: rid, Name: "Coca Cola " + tag + " eski", Available: false},
	}
	for i := range prods {
		if err := repo.SaveProduct(ctx, &prods[i]); err != nil {
			t.Fatal(err)
		}
	}
	list, err := repo.ListProducts(ctx, rid)
	if err != nil || len(list) != 3 {
		t.Fatalf("ListProducts: %d %v", len(list), err)
	}

	// "coca-cola<tag>" -> tinish belgilari va bo'shliq e'tiborsiz (Mongo bilan bir xil).
	res, err := repo.SearchProducts(ctx, "coca-cola "+tag)
	if err != nil {
		t.Fatal(err)
	}
	if len(res) != 1 || res[0].ID != rid+"-1" {
		t.Fatalf("qidiruv: faqat mavjud Coca Cola kutilgan, keldi %d", len(res))
	}
	if res[0].WholesalePriceTiyin != 0 {
		t.Fatal("ulgurji narx ochiq qidiruvda sizib chiqdi")
	}
	if res[0].RestaurantName != "Test Kafe" {
		t.Fatalf("restoran ma'lumoti qo'shilmadi: %q", res[0].RestaurantName)
	}
	// Turkum bo'yicha.
	if res, _ := repo.SearchProducts(ctx, "fastfood"+tag); len(res) != 1 || res[0].ID != rid+"-2" {
		t.Fatalf("turkum bo'yicha qidiruv: %d", len(res))
	}

	if err := repo.DeleteProduct(ctx, rid+"-3"); err != nil {
		t.Fatal(err)
	}
	if err := repo.DeleteProduct(ctx, rid+"-3"); !errors.Is(err, catalog.ErrNotFound) {
		t.Fatalf("ikkinchi o'chirish ErrNotFound bo'lishi kerak: %v", err)
	}
	// Restoran o'chsa menyusi ham (bitta tranzaksiyada).
	if err := repo.DeleteRestaurant(ctx, rid); err != nil {
		t.Fatal(err)
	}
	if got, _ := repo.GetProductsByIDs(ctx, []string{rid + "-1", rid + "-2"}); len(got) != 0 {
		t.Fatalf("restoran o'chdi, taomlar qoldi: %d", len(got))
	}
	if err := repo.DeleteRestaurant(ctx, rid); !errors.Is(err, catalog.ErrNotFound) {
		t.Fatalf("ErrNotFound kutilgan: %v", err)
	}
}

func TestPgPromotions(t *testing.T) {
	repo := NewPgPromotionsRepo(storagetest.Pool(t))
	ctx := context.Background()
	rid := uniq("r-pr")
	start := time.Now().UTC().Truncate(time.Microsecond)
	p := &promotions.Promotion{ID: rid + "-p1", RestaurantID: rid, Name: "Chegirma", Type: "discount",
		DiscountUnit: "percent", DiscountValue: 10, StartAt: start, EndAt: start.Add(time.Hour), Active: true,
		AppliesToProducts: true, TargetProductIDs: []string{"a", "b"}, CreatedAt: start}
	if err := repo.Save(ctx, p); err != nil {
		t.Fatal(err)
	}
	if err := repo.IncrementUsage(ctx, p.ID, 5000); err != nil {
		t.Fatal(err)
	}
	if err := repo.IncrementUsage(ctx, p.ID, 7000); err != nil {
		t.Fatal(err)
	}
	got, err := repo.GetByID(ctx, p.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.UsageCount != 2 || got.SalesTotalTiyin != 12000 || !reflect.DeepEqual(got.TargetProductIDs, []string{"a", "b"}) ||
		!got.StartAt.Equal(start) || got.DiscountUnit != "percent" {
		t.Fatalf("aksiya noto'g'ri qaytdi: %+v", got)
	}
	if list, _ := repo.ListByRestaurant(ctx, rid); len(list) != 1 {
		t.Fatalf("ro'yxat: %d", len(list))
	}
	if n, err := repo.DeleteByRestaurant(ctx, rid); err != nil || n != 1 {
		t.Fatalf("DeleteByRestaurant: %d %v", n, err)
	}
	if _, err := repo.GetByID(ctx, p.ID); !errors.Is(err, promotions.ErrNotFound) {
		t.Fatalf("ErrNotFound kutilgan: %v", err)
	}
	if err := repo.IncrementUsage(ctx, p.ID, 1); !errors.Is(err, promotions.ErrNotFound) {
		t.Fatalf("yo'q aksiya: ErrNotFound kutilgan: %v", err)
	}
}

func TestPgBooks(t *testing.T) {
	repo := NewPgCatalogRepo(storagetest.Pool(t))
	ctx := context.Background()
	rid := uniq("r-bk")
	b := &catalog.Book{ID: rid + "-b1", RestaurantID: rid, Title: "Kitob", Author: "Muallif", Text: "uzun matn",
		Pages: []string{"p1.webp", "p2.webp"}, Active: true, CreatedAt: time.Unix(1_700_000_000, 0)}
	if err := repo.SaveBook(ctx, b); err != nil {
		t.Fatal(err)
	}
	list, err := repo.ListBooks(ctx, rid, false)
	if err != nil || len(list) != 1 {
		t.Fatalf("ListBooks: %d %v", len(list), err)
	}
	if list[0].Text != "" || len(list[0].Pages) != 2 {
		t.Fatalf("ro'yxatda matn bo'lmasligi, sahifalar bo'lishi kerak: %+v", list[0])
	}
	got, err := repo.GetBook(ctx, b.ID)
	if err != nil || got.Text != "uzun matn" || !got.CreatedAt.Equal(b.CreatedAt) {
		t.Fatalf("GetBook: %+v %v", got, err)
	}
	if err := repo.DeleteBook(ctx, b.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.GetBook(ctx, b.ID); !errors.Is(err, catalog.ErrNotFound) {
		t.Fatalf("ErrNotFound kutilgan: %v", err)
	}
}

// To'lov usullariga YANGI maydon qo'shilsa, u bazaga ham yozilishi shart
// (`pgPaymentMethods`). `OnDexWallet` bundan mustasno - u saqlanmaydi.
func TestPgPaymentMethodsCoverEveryField(t *testing.T) {
	var p catalog.PaymentMethods
	v := reflect.ValueOf(&p).Elem()
	for i := range v.NumField() {
		if v.Type().Field(i).Name != "OnDexWallet" {
			v.Field(i).SetBool(true)
		}
	}
	got := toPgPayment(&p).toDomain()
	if !reflect.DeepEqual(*got, p) {
		t.Fatalf("to'lov usuli bazaga yozilmaydi: kutilgan %+v, qaytgan %+v - pgPaymentMethods'ga qo'shing", p, *got)
	}
}

// computedFields â€” ATAYLAB saqlanmaydigan maydonlar
// (`Restaurant.WithOpenState` har so'rovda qaytadan hisoblaydi).
var computedFields = map[string]bool{
	"OpenNow": true, "ClosedReason": true, "OpenChangesAt": true,
	// Mijozga ko'rinadigan to'lov usullari (`WithPaymentOptions`).
	"PaymentOptions": true,
	// Yetkazish narxi â€” `staff.DeliveryFee` dan, `internal/httpapi/
	// scene_access.go` da har so'rovda qaytadan hisoblanadi
	// (`catalog.go` dagi "YETKAZIB BERISH NARXI BU YERDA EMAS" izohi).
	"DeliveryFeeTiyin": true,
	// Stol broni belgisi â€” bron sozlamasi + stollardan (estaurant_derived.go).
	"Reservable": true,
}

// fillRestaurant â€” har bir maydonga NOLDAN FARQLI qiymat qo'yadi.
//
// Nol qiymat yaramaydi: maydon tushib qolsa ham natija nol bo'lardi va
// test o'tib ketardi.
func fillRestaurant(t *testing.T) catalog.Restaurant {
	t.Helper()
	var r catalog.Restaurant
	v := reflect.ValueOf(&r).Elem()
	typ := v.Type()

	for i := range typ.NumField() {
		f := typ.Field(i)
		if computedFields[f.Name] || !v.Field(i).CanSet() {
			continue
		}
		fv := v.Field(i)
		switch fv.Kind() {
		case reflect.String:
			fv.SetString("qiymat-" + f.Name)
		case reflect.Bool:
			fv.SetBool(true)
		case reflect.Int, reflect.Int32, reflect.Int64:
			fv.SetInt(int64(1000 + i))
		case reflect.Float64, reflect.Float32:
			fv.SetFloat(float64(i) + 0.5)
		case reflect.Pointer:
			// Ma'lum ikkita ko'rsatkich maydon â€” qo'lda.
			switch f.Name {
			case "WorkingHours":
				fv.Set(reflect.ValueOf(&catalog.WorkingHours{
					Days: []catalog.DayHours{{Day: 1, Enabled: true, Open: "09:00", Close: "23:00"}},
				}))
			case "PaymentMethods":
				// Har bir bayroq YOQILGAN: yangi usul (Payme/Click/Uzum)
				// bazaga yozilmay qolsa, nol qiymat bilan qaytib, test
				// buni ko'rmay o'tib ketmasligi uchun.
				fv.Set(reflect.ValueOf(&catalog.PaymentMethods{
					Cash: true, CardTerminal: true, CardOnline: true,
					Payme: true, Click: true, Uzum: true,
				}))
			case "Pickup":
				fv.Set(reflect.ValueOf(&catalog.PickupSettings{
					Enabled: true, PrepMinutes: 25, DiscountPercent: 10, Note: "Kassa 1-qavatda",
				}))
			default:
				t.Fatalf("YANGI ko'rsatkich maydon %q â€” bu testni kengaytiring "+
					"va `restaurantDoc`/`toDomain` da ham hisobga oling", f.Name)
			}
		default:
			t.Fatalf("YANGI turdagi maydon %q (%s) â€” bu testni kengaytiring "+
				"va `restaurantDoc`/`toDomain` da ham hisobga oling", f.Name, fv.Kind())
		}
	}
	return r
}
