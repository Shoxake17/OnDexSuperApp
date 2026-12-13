package e2e

import (
	"bytes"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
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

// posterImageClient — Poster rasm serverining (joinposter.com/upload/...)
// soxtasi: tarmoqqa chiqmaydi, har so'rovga kichik PNG qaytaradi va
// Calls["image"] ni sanaydi. Faqat transport soxta - host tekshiruvi
// (SSRF himoyasi) haqiqiy kod bilan o'tadi.
func (w *World) posterImageClient() *http.Client {
	img := image.NewRGBA(image.Rect(0, 0, 64, 48))
	for x := range 64 {
		for y := range 48 {
			img.Set(x, y, color.RGBA{R: uint8(x * 4), G: 120, B: uint8(y * 5), A: 255})
		}
	}
	var buf bytes.Buffer
	_ = png.Encode(&buf, img)
	body := buf.Bytes()
	return &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if w.Poster != nil {
			w.Poster.mu.Lock()
			w.Poster.Calls["image"]++
			w.Poster.mu.Unlock()
		}
		status, b := http.StatusOK, body
		if r.URL.Host != "joinposter.com" || !strings.HasPrefix(r.URL.Path, "/upload/") {
			status, b = http.StatusNotFound, nil
		}
		return &http.Response{StatusCode: status, Header: http.Header{"Content-Type": {"image/png"}},
			Body: io.NopCloser(bytes.NewReader(b)), Request: r}, nil
	})}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
