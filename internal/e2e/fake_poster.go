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
	"strconv"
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
	// Incoming — Poster'ga tushgan onlayn buyurtmalar (so'rov tanasi + holat).
	Incoming []map[string]any
}

// IncomingOrders — tushgan buyurtmalar nusxasi.
func (f *FakePoster) IncomingOrders() []map[string]any {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]map[string]any(nil), f.Incoming...)
}

// SetIncomingStatus — kassir buyurtmani qabul qildi (1) yoki bekor qildi (7).
// Qabul qilinganda chek ochiladi (transaction_id, bosqich 10).
func (f *FakePoster) SetIncomingStatus(i, status int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.Incoming[i]["status"] = status
	if status == 1 {
		f.Incoming[i]["transaction_id"] = itoa(int64(7000 + i))
		f.Incoming[i]["check_status"], f.Incoming[i]["stage"] = 1, 10
	}
}

// SetCheck — chek holati (1 ochiq, 2 yopildi, 3 o'chirildi) va bosqichi (20, 30, ...).
func (f *FakePoster) SetCheck(i, status, stage int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.Incoming[i]["check_status"], f.Incoming[i]["stage"] = status, stage
}

// Stage — OnDex Poster chekiga yozgan oxirgi bosqich (40/50; 0 - yozmagan).
func (f *FakePoster) Stage(i int) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n, _ := f.Incoming[i]["pushed_stage"].(int)
	return n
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
		case "incomingOrders.createIncomingOrder":
			var req map[string]any
			if r.Method != http.MethodPost || json.NewDecoder(r.Body).Decode(&req) != nil || req["spot_id"] == nil {
				_ = json.NewEncoder(rw).Encode(map[string]any{"error": 32, "message": "bad request"})
				return
			}
			id := itoa(int64(500 + len(f.Incoming)))
			req["incoming_order_id"], req["status"] = id, 0
			f.Incoming = append(f.Incoming, req)
			_ = json.NewEncoder(rw).Encode(map[string]any{"response": map[string]any{"incoming_order_id": id, "status": 0}})
		case "incomingOrders.getIncomingOrders":
			out := make([]map[string]any, 0, len(f.Incoming))
			for _, io := range f.Incoming {
				out = append(out, map[string]any{"incoming_order_id": io["incoming_order_id"], "status": io["status"],
					"comment": io["comment"], "transaction_id": io["transaction_id"]})
			}
			_ = json.NewEncoder(rw).Encode(map[string]any{"response": out})
		case "dash.getTransaction":
			for _, io := range f.Incoming {
				if io["transaction_id"] != nil && io["transaction_id"] == r.URL.Query().Get("transaction_id") {
					_ = json.NewEncoder(rw).Encode(map[string]any{"response": []map[string]any{{
						"transaction_id": io["transaction_id"], "status": io["check_status"], "processing_status": io["stage"]}}})
					return
				}
			}
			_ = json.NewEncoder(rw).Encode(map[string]any{"response": []any{}})
		case "access.getTablets":
			_ = json.NewEncoder(rw).Encode(map[string]any{"response": []map[string]any{{"tablet_id": "1", "spot_id": "1", "type": "default"}}})
		case "transactions.updateTransaction":
			if r.Method != http.MethodPost || r.ParseForm() != nil || r.PostForm.Get("spot_tablet_id") != "1" ||
				r.PostForm.Get("processing_status") == "" {
				_ = json.NewEncoder(rw).Encode(map[string]any{"error": 32, "message": "processing_status is undefined"})
				return
			}
			for _, io := range f.Incoming {
				if io["transaction_id"] == r.PostForm.Get("transaction_id") {
					n, _ := strconv.Atoi(r.PostForm.Get("processing_status"))
					io["pushed_stage"] = n
				}
			}
			_ = json.NewEncoder(rw).Encode(map[string]any{"response": map[string]any{"error_code": 0}})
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
