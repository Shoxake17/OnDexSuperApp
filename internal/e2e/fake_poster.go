package e2e

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
)

// PosterToken — soxta Poster qabul qiladigan yagona token.
const PosterToken = "123456:0123456789abcdef0123456789abcdef"

// FakePoster — Poster API (v3) ning e2e uchun soxta nusxasi: haqiqiy
// javob tuzilishi (hujjatdagi misollar asosida), tashqi tarmoq yo'q.
type FakePoster struct {
	mu       sync.Mutex
	Products []map[string]any
	Calls    map[string]int
}

func (f *FakePoster) SetProducts(p ...map[string]any) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.Products = p
}

// PosterProduct — menu.getProducts elementi (1-filial narxi bilan).
func PosterProduct(id, name, category string, priceTiyin int64, visible bool) map[string]any {
	v := "1"
	if !visible {
		v = "0"
	}
	return map[string]any{
		"product_id": id, "product_name": name, "category_name": category, "hidden": "0",
		"photo": "/upload/e2e/" + id + ".jpg", "type": "2",
		"spots": []map[string]any{{"spot_id": "1", "price": json.Number(itoa(priceTiyin)), "visible": v}},
	}
}

func itoa(n int64) string { b, _ := json.Marshal(n); return string(b) }

func (w *World) posterURL(t *testing.T) string {
	t.Helper()
	w.Poster = &FakePoster{Calls: map[string]int{}}
	srv := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		f := w.Poster
		f.mu.Lock()
		defer f.mu.Unlock()
		method := r.URL.Path[1:]
		f.Calls[method]++
		rw.Header().Set("Content-Type", "application/json")
		if r.URL.Query().Get("token") != PosterToken {
			_ = json.NewEncoder(rw).Encode(map[string]any{"error": 10, "message": "Invalid token"})
			return
		}
		switch method {
		case "access.getSpots":
			_ = json.NewEncoder(rw).Encode(map[string]any{"response": []map[string]any{
				{"spot_id": "1", "spot_name": "Book Cafe", "spot_adress": ""}}})
		case "menu.getProducts":
			_ = json.NewEncoder(rw).Encode(map[string]any{"response": f.Products})
		default:
			rw.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)
	return srv.URL
}
