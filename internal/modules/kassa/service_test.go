package kassa

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"chustapp/internal/kit/secretstore"
	"chustapp/internal/modules/kassa/poster"
)

// testToken — o'ylab topilgan sinov tokeni (haqiqiy akkaunt emas).
const testToken = "777:0123456789abcdef0123456789abcdef"

type fakeMenu struct {
	mu   sync.Mutex
	next int
	byID map[string]CatalogProduct
	rest map[string]string
}

func newFakeMenu() *fakeMenu {
	return &fakeMenu{byID: map[string]CatalogProduct{}, rest: map[string]string{}}
}

func (m *fakeMenu) Product(_ context.Context, restaurantID, id string) (*CatalogProduct, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	p, ok := m.byID[id]
	if !ok || m.rest[id] != restaurantID {
		return nil, ErrNotFound
	}
	return &p, nil
}

func (m *fakeMenu) SaveProduct(_ context.Context, restaurantID string, p CatalogProduct) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if p.ID == "" {
		m.next++
		p.ID = "p" + strconv.Itoa(m.next)
	}
	m.byID[p.ID] = p
	m.rest[p.ID] = restaurantID
	return p.ID, nil
}

func (m *fakeMenu) FindByName(_ context.Context, restaurantID, name string) (*CatalogProduct, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	want := strings.ToLower(strings.TrimSpace(name))
	for id, p := range m.byID {
		if m.rest[id] == restaurantID && strings.ToLower(strings.TrimSpace(p.Name)) == want {
			return &p, nil
		}
	}
	return nil, ErrNotFound
}

type fakePoster struct {
	mu       sync.Mutex
	products []map[string]any
	down     bool
	// Onlayn buyurtmalar.
	incoming   []map[string]any
	created    []poster.IncomingOrderRequest
	createFail bool // so'rov qabul qilinadi-yu javob 502 (javobsiz yuborish)
	// hideAccepted — ro'yxat faqat yangi (0) buyurtmalarni qaytaradi.
	hideAccepted bool
	// Cheklar: transaction_id -> {status, processing_status}; stages - OnDex yozgan bosqichlar.
	tx      map[string][2]int
	stages  []string
	closed  []string         // "tx:naqd:karta" (so'mda)
	removed []string         // transactions.removeTransaction
	direct  []map[string]any // POST /api/orders (to'g'ridan-to'g'ri cheklar)
	// reservations — incomingOrders.createReservation (ONDEXECOSY-695).
	reservations []map[string]any
}

// accept — kassir onlayn buyurtmani qabul qildi: chek ochiladi (ochiq, 10).
func (f *fakePoster) accept(i int) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.tx == nil {
		f.tx = map[string][2]int{}
	}
	id := strconv.Itoa(9000 + i)
	f.incoming[i]["status"] = 1
	f.incoming[i]["transaction_id"] = id
	f.tx[id] = [2]int{1, 10}
	return id
}

// pending — haqiqiy Poster kabi: onlayn buyurtma hali "yangi" (0), lekin
// chek allaqachon ochilgan (prod #8/#9: transaction_id bor, status 0).
func (f *fakePoster) pending(i int) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.tx == nil {
		f.tx = map[string][2]int{}
	}
	id := strconv.Itoa(9500 + i)
	f.incoming[i]["transaction_id"] = id
	f.tx[id] = [2]int{1, 10}
	return id
}

func (f *fakePoster) setTx(id string, status, stage int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.tx[id] = [2]int{status, stage}
}

func (f *fakePoster) server(t *testing.T) string {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		if f.down {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		if r.URL.Query().Get("token") != testToken {
			_ = json.NewEncoder(w).Encode(map[string]any{"error": map[string]any{"code": 10, "message": "Invalid token"}})
			return
		}
		switch r.URL.Path {
		case "/access.getSpots":
			_ = json.NewEncoder(w).Encode(map[string]any{"response": []map[string]any{
				{"spot_id": "1", "spot_name": "Markaz"}, {"spot_id": "2", "spot_name": "Chilonzor"}}})
		case "/menu.getProducts":
			_ = json.NewEncoder(w).Encode(map[string]any{"response": f.products})
		case "/incomingOrders.getTablesForReservation":
			// 11-stol (raqami 4) band, 12 (VIP) bo'sh.
			_ = json.NewEncoder(w).Encode(map[string]any{"response": map[string]any{"freeTables": []map[string]any{
				{"table_id": "12", "table_num": "5", "spot_id": "1"}}}})
		case "/incomingOrders.createReservation":
			var req map[string]any
			if r.Method != http.MethodPost || json.NewDecoder(r.Body).Decode(&req) != nil || req["client_id"] == nil {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			f.reservations = append(f.reservations, req)
			_ = json.NewEncoder(w).Encode(map[string]any{"response": map[string]any{"incoming_order_id": "77", "type": "2"}})
		case "/clients.getGroups", "/clients.getClients":
			_ = json.NewEncoder(w).Encode(map[string]any{"response": []any{}})
		case "/clients.createGroup":
			_ = json.NewEncoder(w).Encode(map[string]any{"response": 7})
		case "/clients.createClient":
			_ = json.NewEncoder(w).Encode(map[string]any{"response": 42})
		case "/incomingOrders.createIncomingOrder":
			var req poster.IncomingOrderRequest
			// Poster: phone yoki client_id majburiy (ONDEXECOSY-691).
			if r.Method != http.MethodPost || json.NewDecoder(r.Body).Decode(&req) != nil || (req.ClientID == 0 && req.Phone == "") {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			f.created = append(f.created, req)
			id := strconv.Itoa(100 + len(f.incoming))
			f.incoming = append(f.incoming, map[string]any{"incoming_order_id": id, "status": 0, "comment": req.Comment})
			if f.createFail {
				w.WriteHeader(http.StatusBadGateway)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"response": map[string]any{"incoming_order_id": id, "status": 0}})
		case "/incomingOrders.getIncomingOrders":
			out := []map[string]any{}
			for _, io := range f.incoming {
				if !f.hideAccepted || io["status"] == 0 {
					out = append(out, io)
				}
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"response": out})
		case "/dash.getTransaction":
			v, ok := f.tx[r.URL.Query().Get("transaction_id")]
			if !ok {
				_ = json.NewEncoder(w).Encode(map[string]any{"response": []any{}})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"response": []map[string]any{{
				"transaction_id": r.URL.Query().Get("transaction_id"), "status": strconv.Itoa(v[0]), "processing_status": strconv.Itoa(v[1])}}})
		case "/access.getTablets":
			_ = json.NewEncoder(w).Encode(map[string]any{"response": []map[string]any{
				{"tablet_id": "5", "spot_id": "2"}, {"tablet_id": "3", "spot_id": "1"}}})
		case "/transactions.updateTransaction":
			// Haqiqiy Poster kabi: faqat forma tanani o'qiydi.
			if r.ParseForm() != nil || r.PostForm.Get("processing_status") == "" {
				_ = json.NewEncoder(w).Encode(map[string]any{"error": 32, "message": "processing_status is undefined"})
				return
			}
			if r.PostForm.Get("spot_tablet_id") != "3" || r.PostForm.Get("spot_id") != "1" {
				_ = json.NewEncoder(w).Encode(map[string]any{"error": 32, "message": "bad tablet"})
				return
			}
			f.stages = append(f.stages, r.PostForm.Get("transaction_id")+":"+r.PostForm.Get("processing_status"))
			_ = json.NewEncoder(w).Encode(map[string]any{"response": map[string]any{"error_code": 0}})
		case "/orders":
			var req map[string]any
			if r.Method != http.MethodPost || json.NewDecoder(r.Body).Decode(&req) != nil {
				_ = json.NewEncoder(w).Encode(map[string]any{"error": 32, "message": "bad request"})
				return
			}
			id := strconv.Itoa(7000 + len(f.direct))
			f.direct = append(f.direct, req)
			if f.tx == nil {
				f.tx = map[string][2]int{}
			}
			f.tx[id] = [2]int{1, 10}
			n, _ := strconv.Atoi(id)
			_ = json.NewEncoder(w).Encode(map[string]any{"response": map[string]any{"id": n}})
		case "/spots.getTableHallTables":
			_ = json.NewEncoder(w).Encode(map[string]any{"response": []map[string]any{
				{"table_id": "11", "table_num": "4", "table_title": "", "is_deleted": "0"},
				{"table_id": "12", "table_num": "5", "table_title": "VIP", "is_deleted": "0"}}})
		case "/transactions.closeTransaction":
			if r.ParseForm() != nil || r.PostForm.Get("spot_tablet_id") != "3" || r.PostForm.Get("spot_id") != "1" {
				_ = json.NewEncoder(w).Encode(map[string]any{"error": 32, "message": "bad close"})
				return
			}
			id := r.PostForm.Get("transaction_id")
			f.closed = append(f.closed, id+":"+r.PostForm.Get("payed_cash")+":"+r.PostForm.Get("payed_card"))
			if v, ok := f.tx[id]; ok {
				f.tx[id] = [2]int{2, v[1]}
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"response": map[string]any{"err_code": 0}})
		case "/transactions.removeTransaction":
			if r.ParseForm() != nil || r.PostForm.Get("spot_tablet_id") != "3" {
				_ = json.NewEncoder(w).Encode(map[string]any{"error": 32, "message": "bad remove"})
				return
			}
			id := r.PostForm.Get("transaction_id")
			f.removed = append(f.removed, id)
			if v, ok := f.tx[id]; ok {
				f.tx[id] = [2]int{3, v[1]}
			}
			// Prod (2026-12-17, ONDEXECOSY-706): qabul qilinmagan onlayn
			// buyurtmaning cheki o'chirilsa u "yangi" navbatdan chiqadi (0 -> 1).
			for _, io := range f.incoming {
				if io["transaction_id"] == id && io["status"] == 0 {
					io["status"] = 1
				}
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"response": map[string]any{"err_code": 0}})
		case "/incomingOrders.getIncomingOrder":
			for _, io := range f.incoming {
				if io["incoming_order_id"] == r.URL.Query().Get("incoming_order_id") {
					_ = json.NewEncoder(w).Encode(map[string]any{"response": io})
					return
				}
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"error": 404, "message": "not found"})
		}
	}))
	t.Cleanup(srv.Close)
	return srv.URL
}

func prod(id, name string, spot1, spot2 int64, visible2 string) map[string]any {
	return map[string]any{
		"product_id": id, "product_name": name, "category_name": "", "hidden": "0", "photo": "/upload/x.jpg",
		"spots": []map[string]any{
			{"spot_id": "1", "price": strconv.FormatInt(spot1, 10), "visible": "1"},
			{"spot_id": 2, "price": spot2, "visible": visible2}, // Poster raqamni ba'zan string, ba'zan son beradi
		},
	}
}

// fakeImages — Images porti: ko'chirishlarni sanaydi, kerak bo'lsa xato beradi.
type fakeImages struct {
	mu    sync.Mutex
	calls []string
	fail  bool
}

func (f *fakeImages) Mirror(_ context.Context, _, src string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, src)
	if f.fail {
		return "", errors.New("tarmoq")
	}
	return "https://cdn.ondex.uz/products/m" + strconv.Itoa(len(f.calls)) + ".webp", nil
}

func newSvc(t *testing.T) (*Service, *fakeMenu, *fakePoster) {
	t.Helper()
	s, menu, fp, _ := newSvcImg(t, nil)
	return s, menu, fp
}

func newSvcImg(t *testing.T, allowed func(context.Context, string) bool) (*Service, *fakeMenu, *fakePoster, *fakeImages) {
	t.Helper()
	box, err := secretstore.New(strings.Repeat("ab", 32))
	if err != nil {
		t.Fatal(err)
	}
	fp := &fakePoster{}
	menu := newFakeMenu()
	img := &fakeImages{}
	s := New(Deps{Store: NewMemStore(), Menu: menu, Secrets: box, PosterBaseURL: fp.server(t), Images: img,
		Allowed: allowed, Now: func() time.Time { return time.Date(2026, 12, 12, 10, 0, 0, 0, time.UTC) }})
	return s, menu, fp, img
}

func TestConnectValidatesAndHidesToken(t *testing.T) {
	s, _, _ := newSvc(t)
	ctx := context.Background()
	if _, _, err := s.Connect(ctx, "r1", "b1", "abc", ""); !errors.Is(err, ErrInvalid) {
		t.Fatalf("format: %v", err)
	}
	if _, _, err := s.Connect(ctx, "r1", "b1", "777:ffffffffffffffffffffffffffffffff", ""); !errors.Is(err, ErrBadToken) {
		t.Fatalf("rad etilgan token: %v", err)
	}
	if _, _, err := s.Connect(ctx, "r1", "b1", testToken, "9"); !errors.Is(err, ErrSpot) {
		t.Fatalf("yo'q filial: %v", err)
	}
	c, spots, err := s.Connect(ctx, "r1", "b1", testToken, "2")
	if err != nil {
		t.Fatal(err)
	}
	if len(spots) != 2 || c.SpotName != "Chilonzor" || c.Account != "777" || c.TokenEnc == "" || c.TokenEnc == testToken {
		t.Fatalf("ulanish: %+v", c)
	}
	b, _ := json.Marshal(c)
	if strings.Contains(string(b), testToken[4:]) || strings.Contains(string(b), c.TokenEnc) {
		t.Fatalf("token JSON'ga chiqdi: %s", b)
	}
	if got, _ := s.Status(ctx, "r2", ""); got != nil {
		t.Fatal("boshqa restoran ulanishni ko'rdi")
	}
}

func TestUnavailableWithoutKey(t *testing.T) {
	s := New(Deps{Store: NewMemStore(), Menu: newFakeMenu()})
	if s.Available() {
		t.Fatal("kalitsiz Available bo'lmasligi kerak")
	}
	if _, _, err := s.Connect(context.Background(), "r1", "b1", testToken, ""); !errors.Is(err, ErrUnavailable) {
		t.Fatal(err)
	}
}

func TestSyncMenuUsesSpotPriceAndIsIdempotent(t *testing.T) {
	s, menu, fp := newSvc(t)
	ctx := context.Background()
	if _, err := s.SyncMenu(ctx, "r1"); !errors.Is(err, ErrNotConnected) {
		t.Fatalf("ulanmasdan: %v", err)
	}
	if _, _, err := s.Connect(ctx, "r1", "b1", testToken, "2"); err != nil {
		t.Fatal(err)
	}
	fp.products = []map[string]any{
		prod("1", "Osh", 3000000, 3500000, "1"),
		prod("2", "Somsa", 800000, 900000, "0"),
		{"product_id": "3", "product_name": "Narxsiz", "spots": []map[string]any{}},
	}
	res, err := s.SyncMenu(ctx, "r1")
	if err != nil {
		t.Fatal(err)
	}
	if res.Created != 2 || res.Skipped != 1 {
		t.Fatalf("natija: %+v", res)
	}
	var osh, somsa CatalogProduct
	for _, p := range menu.byID {
		switch p.Name {
		case "Osh":
			osh = p
		case "Somsa":
			somsa = p
		}
	}
	if osh.PriceTiyin != 3500000 || osh.Category != "Boshqa" || !osh.Available || !strings.HasPrefix(osh.ImageURL, "https://cdn.ondex.uz/products/") {
		t.Fatalf("2-filial narxi olinishi kerak: %+v", osh)
	}
	if somsa.Available {
		t.Fatal("filialda ko'rinmas taom mavjud bo'lmasligi kerak")
	}

	res, _ = s.SyncMenu(ctx, "r1")
	if res.Created != 0 || res.Unchanged != 2 {
		t.Fatalf("qayta import: %+v", res)
	}

	// Restoran o'z rasmini qo'ydi - Poster uni bosib yozmaydi.
	osh.ImageURL = "https://cdn.ondex.uz/osh.jpg"
	_, _ = menu.SaveProduct(ctx, "r1", osh)
	fp.products = []map[string]any{prod("1", "Osh", 3000000, 3600000, "1")}
	res, _ = s.SyncMenu(ctx, "r1")
	// Somsa Poster'dan yo'qoldi, lekin u allaqachon "mavjud emas" edi - qayta sanalmaydi.
	if res.Updated != 1 || res.Unavailable != 0 {
		t.Fatalf("yangilash: %+v", res)
	}
	got, _ := menu.Product(ctx, "r1", osh.ID)
	if got.PriceTiyin != 3600000 || got.ImageURL != "https://cdn.ondex.uz/osh.jpg" {
		t.Fatalf("narx yangilanishi, rasm saqlanishi kerak: %+v", got)
	}

	fp.down = true
	if _, err := s.SyncMenu(ctx, "r1"); !errors.Is(err, ErrUpstream) {
		t.Fatalf("Poster ishlamasa: %v", err)
	}
	c, _ := s.Status(ctx, "r1", "")
	if c.LastError == "" || c.LastSync.Updated != 1 {
		t.Fatalf("xato yozilishi, oxirgi muvaffaqiyatli natija saqlanishi kerak: %+v", c)
	}
}

func TestValidToken(t *testing.T) {
	for tok, want := range map[string]bool{
		testToken: true, "42:aaaabbbbccccdddd": true,
		"": false, "abc:0123456789abcdef": false, "1:short": false, "1:0123456789abcdeg": false,
	} {
		if poster.ValidToken(tok) != want {
			t.Errorf("ValidToken(%q) != %v", tok, want)
		}
	}
}

func TestPhotoMirroring(t *testing.T) {
	s, menu, fp, img := newSvcImg(t, nil)
	ctx := context.Background()
	if _, _, err := s.Connect(ctx, "r1", "b1", testToken, "1"); err != nil {
		t.Fatal(err)
	}
	fp.products = []map[string]any{prod("1", "Osh", 3000000, 0, "1")}
	if _, err := s.SyncMenu(ctx, "r1"); err != nil {
		t.Fatal(err)
	}
	if len(img.calls) != 1 || img.calls[0] != poster.PhotoBaseURL+"/upload/x.jpg" {
		t.Fatalf("rasm bir marta Poster manzilidan ko'chirilishi kerak: %v", img.calls)
	}
	var id string
	for k := range menu.byID {
		id = k
	}
	// O'zgarmagan rasm qayta yuklanmaydi (har 5 daqiqada CDN'ni to'ldirmaslik).
	res, _ := s.SyncMenu(ctx, "r1")
	if len(img.calls) != 1 || res.Unchanged != 1 {
		t.Fatalf("qayta yuklandi: %v %+v", img.calls, res)
	}
	// Poster'da rasm almashdi - yangisi ko'chiriladi.
	p := prod("1", "Osh", 3000000, 0, "1")
	p["photo"] = "/upload/y.jpg"
	fp.products = []map[string]any{p}
	_, _ = s.SyncMenu(ctx, "r1")
	got, _ := menu.Product(ctx, "r1", id)
	if len(img.calls) != 2 || got.ImageURL != "https://cdn.ondex.uz/products/m2.webp" {
		t.Fatalf("yangi rasm: %v %+v", img.calls, got)
	}
	// Restoran o'z rasmini qo'ydi - Poster rasmi o'zgarsa ham tegilmaydi.
	got.ImageURL = "https://cdn.ondex.uz/products/own.webp"
	_, _ = menu.SaveProduct(ctx, "r1", *got)
	p["photo"] = "/upload/z.jpg"
	_, _ = s.SyncMenu(ctx, "r1")
	got, _ = menu.Product(ctx, "r1", id)
	if len(img.calls) != 2 || got.ImageURL != "https://cdn.ondex.uz/products/own.webp" {
		t.Fatalf("restoran rasmi bosib yozildi: %v %+v", img.calls, got)
	}
}

func TestPhotoHotlinkReplacedAndErrorsCounted(t *testing.T) {
	s, menu, fp, img := newSvcImg(t, nil)
	ctx := context.Background()
	if _, _, err := s.Connect(ctx, "r1", "b1", testToken, "1"); err != nil {
		t.Fatal(err)
	}
	fp.products = []map[string]any{prod("1", "Osh", 3000000, 0, "1")}
	img.fail = true
	res, err := s.SyncMenu(ctx, "r1")
	if err != nil || res.Created != 1 || res.ImageErrors != 1 {
		t.Fatalf("rasm xatosi importni to'xtatmasligi kerak: %v %+v", err, res)
	}
	var id string
	for k, p := range menu.byID {
		id = k
		if p.ImageURL != "" {
			t.Fatalf("ko'chirilmagan rasm o'rniga Poster havolasi qo'yilmasligi kerak: %q", p.ImageURL)
		}
	}
	// P1 dan qolgan Poster havolasi (brauzerda ko'rinmaydi) - almashtiriladi.
	p, _ := menu.Product(ctx, "r1", id)
	p.ImageURL = poster.PhotoBaseURL + "/upload/x.jpg"
	_, _ = menu.SaveProduct(ctx, "r1", *p)
	img.fail = false
	if _, err := s.SyncMenu(ctx, "r1"); err != nil {
		t.Fatal(err)
	}
	p, _ = menu.Product(ctx, "r1", id)
	if !strings.HasPrefix(p.ImageURL, "https://cdn.ondex.uz/products/") {
		t.Fatalf("eski havola almashtirilmadi: %q", p.ImageURL)
	}
}

func TestSyncAllRespectsFlagAndBusiness(t *testing.T) {
	allowed := map[string]bool{"b1": true}
	s, _, fp, _ := newSvcImg(t, func(_ context.Context, biz string) bool { return allowed[biz] })
	ctx := context.Background()
	fp.products = []map[string]any{prod("1", "Osh", 3000000, 0, "1")}
	for rid, biz := range map[string]string{"r1": "b1", "r2": "b2", "r3": ""} {
		if _, _, err := s.Connect(ctx, rid, biz, testToken, "1"); err != nil {
			t.Fatal(err)
		}
	}
	// r1: flag yoqiq; r2: flag o'chiq; r3: business_id hali yo'q.
	if n := s.SyncAll(ctx); n != 1 {
		t.Fatalf("faqat r1 sinxronlanishi kerak, bo'ldi: %d", n)
	}
	for rid, want := range map[string]bool{"r1": true, "r2": false, "r3": false} {
		c, _ := s.Status(ctx, rid, "")
		if got := !c.LastSyncAt.IsZero(); got != want {
			t.Errorf("%s sinxron: %v, kutilgan %v", rid, got, want)
		}
	}
	// Panel ochilganda business_id yoziladi - keyingi aylanishda r3 ham.
	allowed["b3"] = true
	if _, err := s.Status(ctx, "r3", "b3"); err != nil {
		t.Fatal(err)
	}
	if n := s.SyncAll(ctx); n != 2 {
		t.Fatalf("r1 va r3: %d", n)
	}
	// Token rad etilgan ulanish darhol qayta so'ralmaydi.
	fp.mu.Lock()
	fp.down = false
	fp.mu.Unlock()
	c, _ := s.Status(ctx, "r1", "")
	c.LastError = ErrBadToken.Error()
	c.UpdatedAt = time.Date(2026, 12, 12, 9, 30, 0, 0, time.UTC)
	_ = s.d.Store.SaveConnection(ctx, *c)
	if n := s.SyncAll(ctx); n != 1 {
		t.Fatalf("rad etilgan token o'tkazib yuborilishi kerak: %d", n)
	}
}

func (m *fakeMenu) List(_ context.Context, restaurantID string) ([]CatalogProduct, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []CatalogProduct
	for id, p := range m.byID {
		if m.rest[id] == restaurantID {
			out = append(out, p)
		}
	}
	return out, nil
}
