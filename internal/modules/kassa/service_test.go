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

type fakePoster struct {
	mu       sync.Mutex
	products []map[string]any
	down     bool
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

func newSvc(t *testing.T) (*Service, *fakeMenu, *fakePoster) {
	t.Helper()
	box, err := secretstore.New(strings.Repeat("ab", 32))
	if err != nil {
		t.Fatal(err)
	}
	fp := &fakePoster{}
	menu := newFakeMenu()
	s := New(Deps{Store: NewMemStore(), Menu: menu, Secrets: box, PosterBaseURL: fp.server(t),
		Now: func() time.Time { return time.Date(2026, 12, 12, 10, 0, 0, 0, time.UTC) }})
	return s, menu, fp
}

func TestConnectValidatesAndHidesToken(t *testing.T) {
	s, _, _ := newSvc(t)
	ctx := context.Background()
	if _, _, err := s.Connect(ctx, "r1", "abc", ""); !errors.Is(err, ErrInvalid) {
		t.Fatalf("format: %v", err)
	}
	if _, _, err := s.Connect(ctx, "r1", "777:ffffffffffffffffffffffffffffffff", ""); !errors.Is(err, ErrBadToken) {
		t.Fatalf("rad etilgan token: %v", err)
	}
	if _, _, err := s.Connect(ctx, "r1", testToken, "9"); !errors.Is(err, ErrSpot) {
		t.Fatalf("yo'q filial: %v", err)
	}
	c, spots, err := s.Connect(ctx, "r1", testToken, "2")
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
	if got, _ := s.Status(ctx, "r2"); got != nil {
		t.Fatal("boshqa restoran ulanishni ko'rdi")
	}
}

func TestUnavailableWithoutKey(t *testing.T) {
	s := New(Deps{Store: NewMemStore(), Menu: newFakeMenu()})
	if s.Available() {
		t.Fatal("kalitsiz Available bo'lmasligi kerak")
	}
	if _, _, err := s.Connect(context.Background(), "r1", testToken, ""); !errors.Is(err, ErrUnavailable) {
		t.Fatal(err)
	}
}

func TestSyncMenuUsesSpotPriceAndIsIdempotent(t *testing.T) {
	s, menu, fp := newSvc(t)
	ctx := context.Background()
	if _, err := s.SyncMenu(ctx, "r1"); !errors.Is(err, ErrNotConnected) {
		t.Fatalf("ulanmasdan: %v", err)
	}
	if _, _, err := s.Connect(ctx, "r1", testToken, "2"); err != nil {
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
	if osh.PriceTiyin != 3500000 || osh.Category != "Boshqa" || !osh.Available || osh.ImageURL != poster.PhotoBaseURL+"/upload/x.jpg" {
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
	c, _ := s.Status(ctx, "r1")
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
