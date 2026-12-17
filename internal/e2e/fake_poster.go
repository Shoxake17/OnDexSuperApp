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
	"time"
)

// PosterToken — soxta Poster qabul qiladigan yagona token.
const PosterToken = "123456:0123456789abcdef0123456789abcdef"

// Soxta OnDex Poster ilovasi (OAuth + webhook, ONDEXECOSY-684).
const (
	PosterAppID     = "e2e-app"
	PosterAppSecret = "e2e-app-secret"
	// PosterOAuthCode — Poster callback'ga beradigan bir martalik kod.
	PosterOAuthCode = "e2ecode0123456789abcdef01234567"
)

// FakePoster — Poster API (v3) ning e2e uchun soxta nusxasi: haqiqiy
// javob tuzilishi (hujjatdagi misollar asosida), tashqi tarmoq yo'q.
type FakePoster struct {
	mu       sync.Mutex
	Products []map[string]any
	Calls    map[string]int
	// Incoming — Poster'ga tushgan onlayn buyurtmalar (so'rov tanasi + holat).
	Incoming []map[string]any
	// POSChecks — kassada urilgan yopiq cheklar (dash.getTransactions status=2).
	POSChecks []map[string]any
	// Categories — menyu kategoriyalari (ID = indeks + 1).
	Categories []string
	// ClientGroups / Clients — umumiy "OnDex" mijozi uchun (ONDEXECOSY-691).
	ClientGroups []map[string]any
	Clients      []map[string]any
	// Promos — clients.getPromotions javobiga qo'shimcha (params bilan, ONDEXECOSY-690).
	Promos []map[string]any
	// Writes — menyuga yozuvlar ("menu.createProduct Nom").
	Writes []string
	// Checks — POST /api/orders bilan to'g'ridan-to'g'ri ochilgan cheklar
	// (OnDex panelida qabul qilish rejimi).
	Checks []map[string]any
	// Leftovers — ombor qoldiqlari: "tur:ingredient_id" -> qoldiq (tur: 1 ingredient,
	// 2 tovar; ONDEXECOSY-687/693).
	Leftovers map[string]string
}

// SetLeftover — omborda tovar qoldig'i o'zgardi.
func (f *FakePoster) SetLeftover(ingredientID, left string) { f.setLeftover("2", ingredientID, left) }

// SetIngredientLeftover — omborda ingredient qoldig'i o'zgardi (ONDEXECOSY-693).
func (f *FakePoster) SetIngredientLeftover(ingredientID, left string) {
	f.setLeftover("1", ingredientID, left)
}

func (f *FakePoster) setLeftover(kind, ingredientID, left string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.Leftovers == nil {
		f.Leftovers = map[string]string{}
	}
	f.Leftovers[kind+":"+ingredientID] = left
}

// ProductByName — Poster menyusidagi taom (nusxa; yo'q bo'lsa nil).
func (f *FakePoster) ProductByName(name string) map[string]any {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, p := range f.Products {
		if p["product_name"] == name {
			cp := map[string]any{}
			for k, v := range p {
				cp[k] = v
			}
			return cp
		}
	}
	return nil
}

// SetPrice — Poster'da kimdir narxni o'zgartirdi (1-filial).
func (f *FakePoster) SetPrice(name string, tiyin int64) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, p := range f.Products {
		if p["product_name"] == name {
			p["spots"] = []map[string]any{{"spot_id": "1", "price": json.Number(itoa(tiyin)), "visible": "1"}}
		}
	}
}

// AddPOSCheck — kassada chek urildi va yopildi (pul tiyinda, hujjatdagidek).
func (f *FakePoster) AddPOSCheck(id, spot string, closed time.Time, cash, card int64, comment string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.POSChecks = append(f.POSChecks, map[string]any{
		"transaction_id": id, "spot_id": spot, "status": "2", "date_close": itoa(closed.UnixMilli()),
		"service_mode": "1", "payed_cash": itoa(cash), "payed_card": itoa(card), "payed_third_party": "0",
		"payed_bonus": "0", "transaction_comment": comment,
	})
}

// AddProduct — Poster'da yangi taom qo'shildi.
func (f *FakePoster) AddProduct(p map[string]any) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.Products = append(f.Products, p)
}

// CreatedChecks — to'g'ridan-to'g'ri ochilgan cheklar nusxasi.
func (f *FakePoster) CreatedChecks() []map[string]any {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]map[string]any(nil), f.Checks...)
}

// all — chek qidirish uchun onlayn buyurtmalar va cheklar (qulf ostida).
func (f *FakePoster) all() []map[string]any {
	return append(append([]map[string]any(nil), f.Incoming...), f.Checks...)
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

// SetIncomingPending — haqiqiy Poster kabi: onlayn buyurtma hali "yangi" (0),
// lekin chek allaqachon ochilgan (prod #8/#9, ONDEXECOSY-706).
func (f *FakePoster) SetIncomingPending(i int) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	tx := itoa(int64(7500 + i))
	f.Incoming[i]["transaction_id"] = tx
	f.Incoming[i]["check_status"], f.Incoming[i]["stage"] = 1, 10
	return tx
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
		if method == "api/v2/auth/access_token" { // OAuth: code -> token (hujjat: start/authApi)
			if r.Method != http.MethodPost || r.ParseForm() != nil || r.PostForm.Get("application_id") != PosterAppID ||
				r.PostForm.Get("application_secret") != PosterAppSecret || r.PostForm.Get("grant_type") != "authorization_code" ||
				r.PostForm.Get("code") != PosterOAuthCode {
				_ = json.NewEncoder(rw).Encode(map[string]any{"code": 40, "error_type": "auth", "error_message": "invalid code"})
				return
			}
			_ = json.NewEncoder(rw).Encode(map[string]any{"access_token": PosterToken, "account_number": "123456"})
			return
		}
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
			if r.Method != http.MethodPost || json.NewDecoder(r.Body).Decode(&req) != nil || !validIncoming(req) {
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
			for _, io := range f.all() {
				if io["transaction_id"] != nil && io["transaction_id"] == r.URL.Query().Get("transaction_id") {
					_ = json.NewEncoder(rw).Encode(map[string]any{"response": []map[string]any{{
						"transaction_id": io["transaction_id"], "status": io["check_status"], "processing_status": io["stage"],
						"sum": itoa(checkSumTiyin(io))}}})
					return
				}
			}
			_ = json.NewEncoder(rw).Encode(map[string]any{"response": []any{}})
		case "access.getEmployees":
			_ = json.NewEncoder(rw).Encode(map[string]any{"response": []map[string]any{
				{"user_id": 4, "name": "Egasi", "role_name": "Владелец"}, {"user_id": 5, "name": "OnDex Kuryer", "role_name": "Kuryer"}}})
		case "spots.getTableHallTables":
			_ = json.NewEncoder(rw).Encode(map[string]any{"response": []map[string]any{
				{"table_id": "31", "table_num": "4", "table_title": "", "spot_id": "1", "is_deleted": "0"},
				{"table_id": "32", "table_num": "4", "table_title": "", "spot_id": "1", "is_deleted": "1"}}})
		case "access.getTablets":
			_ = json.NewEncoder(rw).Encode(map[string]any{"response": []map[string]any{{"tablet_id": "1", "spot_id": "1", "type": "default"}}})
		case "transactions.updateTransaction":
			if r.Method != http.MethodPost || r.ParseForm() != nil || r.PostForm.Get("spot_tablet_id") != "1" ||
				r.PostForm.Get("processing_status") == "" {
				_ = json.NewEncoder(rw).Encode(map[string]any{"error": 32, "message": "processing_status is undefined"})
				return
			}
			for _, io := range f.all() {
				if io["transaction_id"] == r.PostForm.Get("transaction_id") {
					n, _ := strconv.Atoi(r.PostForm.Get("processing_status"))
					io["pushed_stage"] = n
				}
			}
			_ = json.NewEncoder(rw).Encode(map[string]any{"response": map[string]any{"error_code": 0}})
		default:
			if !f.serveChecks(rw, r, method) && !f.serveMenu(rw, r, method) && !f.serveStorage(rw, r, method) &&
				!f.serveClients(rw, r, method) {
				rw.WriteHeader(http.StatusNotFound)
			}
		}
	}))
	t.Cleanup(srv.Close)
	return srv.URL
}

// validIncoming — spot_id, hamda phone yoki client_id majburiy (Poster hujjati, ONDEXECOSY-691).
func validIncoming(req map[string]any) bool {
	return req["spot_id"] != nil && (req["client_id"] != nil || req["phone"] != nil)
}

// serveClients — umumiy "OnDex" mijozi uchun guruh/mijoz (ONDEXECOSY-691). Qulf ostida.
func (f *FakePoster) serveClients(rw http.ResponseWriter, r *http.Request, method string) bool {
	switch method {
	case "clients.getGroups":
		_ = json.NewEncoder(rw).Encode(map[string]any{"response": f.ClientGroups})
	case "clients.createGroup":
		_ = r.ParseForm()
		f.ClientGroups = append(f.ClientGroups, map[string]any{"client_groups_id": "9",
			"client_groups_name": r.PostForm.Get("client_groups_name"), "loyalty_type": r.PostForm.Get("loyalty_type"), "delete": "0"})
		_ = json.NewEncoder(rw).Encode(map[string]any{"response": 9})
	case "clients.getClients":
		_ = json.NewEncoder(rw).Encode(map[string]any{"response": f.Clients})
	case "clients.createClient":
		_ = r.ParseForm()
		f.Clients = append(f.Clients, map[string]any{"client_id": "77", "phone": r.PostForm.Get("phone"),
			"client_groups_id": r.PostForm.Get("client_groups_id_client"), "delete": "0"})
		_ = json.NewEncoder(rw).Encode(map[string]any{"response": 77})
	default:
		return false
	}
	return true
}

// serveChecks — to'g'ridan-to'g'ri cheklar (OnDex panelida qabul qilish rejimi). Qulf ostida.
func (f *FakePoster) serveChecks(rw http.ResponseWriter, r *http.Request, method string) bool {
	switch method {
	case "orders":
		// Hujjat misoli (createOrder): camelCase, pul so'mda, autoAccept.
		var req map[string]any
		if r.Method != http.MethodPost || json.NewDecoder(r.Body).Decode(&req) != nil || req["spotId"] == nil {
			_ = json.NewEncoder(rw).Encode(map[string]any{"error": 32, "message": "bad request"})
			return true
		}
		id := itoa(int64(9000 + len(f.Checks)))
		req["transaction_id"], req["check_status"], req["stage"] = id, 1, 10
		f.Checks = append(f.Checks, req)
		n, _ := strconv.Atoi(id)
		_ = json.NewEncoder(rw).Encode(map[string]any{"response": map[string]any{"id": n, "status": 1}})
	case "dash.getTransactions":
		out := []map[string]any{}
		if r.URL.Query().Get("status") == "2" { // yopilgan cheklar (kassa sotuvlari)
			out = append(out, f.POSChecks...)
			_ = json.NewEncoder(rw).Encode(map[string]any{"response": out})
			return true
		}
		for _, c := range f.Checks {
			out = append(out, map[string]any{"transaction_id": c["transaction_id"], "status": itoa(int64(c["check_status"].(int))),
				"processing_status": itoa(int64(c["stage"].(int))), "transaction_comment": c["comment"]})
		}
		_ = json.NewEncoder(rw).Encode(map[string]any{"response": out})
	case "transactions.closeTransaction":
		// Hujjat: summalar hisob valyutasida (so'm, kasr bilan).
		if r.Method != http.MethodPost || r.ParseForm() != nil || r.PostForm.Get("spot_tablet_id") != "1" ||
			r.PostForm.Get("spot_id") != "1" {
			_ = json.NewEncoder(rw).Encode(map[string]any{"error": 32, "message": "bad request"})
			return true
		}
		for _, c := range f.all() {
			if c["transaction_id"] == r.PostForm.Get("transaction_id") && c["check_status"] == 1 {
				c["check_status"], c["stage"] = 2, 60
				c["payed_cash"], c["payed_card"] = r.PostForm.Get("payed_cash"), r.PostForm.Get("payed_card")
			}
		}
		_ = json.NewEncoder(rw).Encode(map[string]any{"response": map[string]any{"err_code": 0}})
	case "transactions.removeTransaction":
		if r.Method != http.MethodPost || r.ParseForm() != nil || r.PostForm.Get("spot_tablet_id") != "1" {
			_ = json.NewEncoder(rw).Encode(map[string]any{"error": 32, "message": "bad request"})
			return true
		}
		for _, c := range f.all() {
			if c["transaction_id"] == r.PostForm.Get("transaction_id") {
				c["check_status"], c["stage"] = 3, 70
				// Prod tajriba (2026-12-17): qabul qilinmagan onlayn buyurtma
				// cheki o'chirilsa u "yangi" navbatdan chiqadi (0 -> 1).
				if c["status"] == 0 {
					c["status"] = 1
				}
			}
		}
		_ = json.NewEncoder(rw).Encode(map[string]any{"response": map[string]any{"err_code": 0}})
	default:
		return false
	}
	return true
}

// serveMenu — menyuni yozish (OnDex asosiy rejimi). Qulf ostida.
func (f *FakePoster) serveMenu(rw http.ResponseWriter, r *http.Request, method string) bool {
	enc := json.NewEncoder(rw)
	switch method {
	case "menu.getCategories":
		out := []map[string]any{}
		for i, c := range f.Categories {
			out = append(out, map[string]any{"category_id": itoa(int64(i + 1)), "category_name": c})
		}
		_ = enc.Encode(map[string]any{"response": out})
	case "menu.createCategory":
		if r.ParseForm() != nil || r.PostForm.Get("category_name") == "" {
			_ = enc.Encode(map[string]any{"error": 32, "message": "category_name is empty"})
			return true
		}
		// Haqiqiy Poster (prod, 2026-12-15): ota kategoriyasiz rad etadi.
		if _, ok := r.PostForm["parent_category"]; !ok {
			_ = enc.Encode(map[string]any{"error": 34, "message": "parent_category is empty"})
			return true
		}
		f.Categories = append(f.Categories, r.PostForm.Get("category_name"))
		_ = enc.Encode(map[string]any{"response": len(f.Categories)})
	case "menu.getWorkshops":
		_ = enc.Encode(map[string]any{"response": []map[string]any{{"workshop_id": "1", "workshop_name": "Oshxona", "delete": "0"}}})
	case "menu.createProduct", "menu.updateProduct":
		if r.ParseForm() != nil || r.PostForm.Get("product_name") == "" || r.PostForm.Get("workshop") == "" ||
			r.PostForm.Get("different_spots_prices") != "1" || r.PostForm.Get("price[1]") == "" {
			_ = enc.Encode(map[string]any{"error": 32, "message": "bad product"})
			return true
		}
		// Haqiqiy Poster (prod, 2026-12-15): yaratishda tannarxsiz rad etadi.
		// Yangilashda tannarx YUBORILMASLIGI kerak - Poster'dagi qiymat
		// har sinxronda 0 ga qaytmasin.
		_, hasCost := r.PostForm["cost"]
		if method == "menu.createProduct" && !hasCost {
			_ = enc.Encode(map[string]any{"error": 34, "message": "cost is empty"})
			return true
		}
		if method == "menu.updateProduct" && hasCost {
			_ = enc.Encode(map[string]any{"error": 32, "message": "update tannarxni o'zgartirmasin"})
			return true
		}
		cat := ""
		if n, _ := strconv.Atoi(r.PostForm.Get("menu_category_id")); n > 0 && n <= len(f.Categories) {
			cat = f.Categories[n-1]
		}
		p := map[string]any{
			"product_name": r.PostForm.Get("product_name"), "category_name": cat, "hidden": "0", "type": "2",
			"workshop": r.PostForm.Get("workshop"),
			"spots":    []map[string]any{{"spot_id": "1", "price": json.Number(r.PostForm.Get("price[1]")), "visible": r.PostForm.Get("visible[1]")}},
		}
		f.Writes = append(f.Writes, method+" "+r.PostForm.Get("product_name"))
		if method == "menu.createProduct" {
			id := itoa(int64(200 + len(f.Products)))
			p["product_id"] = id
			f.Products = append(f.Products, p)
			n, _ := strconv.Atoi(id)
			_ = enc.Encode(map[string]any{"response": n})
			return true
		}
		for i, old := range f.Products {
			if old["product_id"] == r.PostForm.Get("id") {
				p["product_id"] = old["product_id"]
				f.Products[i] = p
			}
		}
		_ = enc.Encode(map[string]any{"response": map[string]any{"err_code": 0}})
	default:
		return false
	}
	return true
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

// checkSumTiyin — chek summasi tiyinda: to'g'ridan-to'g'ri chek (POST
// /api/orders) - narxlar so'mda; onlayn buyurtma - tiyinda.
func checkSumTiyin(c map[string]any) int64 {
	num := func(v any) float64 {
		switch x := v.(type) {
		case float64:
			return x
		case int64:
			return float64(x)
		case int:
			return float64(x)
		case json.Number:
			f, _ := x.Float64()
			return f
		}
		return 0
	}
	_, isCheck := c["spotId"]
	var sum float64
	prods, _ := c["products"].([]any)
	for _, p := range prods {
		m, _ := p.(map[string]any)
		sum += num(m["price"]) * num(m["count"])
	}
	if isCheck {
		if d, _ := c["delivery"].(map[string]any); d != nil {
			sum += num(d["deliveryPrice"])
		}
		return int64(sum*100 + 0.5)
	}
	return int64(sum+0.5) + int64(num(c["delivery_price"]))
}

// serveStorage — ombor qoldiqlari (ONDEXECOSY-687). Qulf ostida.
func (f *FakePoster) serveStorage(rw http.ResponseWriter, r *http.Request, method string) bool {
	if method == "clients.getPromotions" { // ONDEXECOSY-688 (hujjat misoli tuzilishida)
		_ = json.NewEncoder(rw).Encode(map[string]any{"response": append([]map[string]any{
			{"promotion_id": "8", "name": "1 + 1", "date_start": "2018-04-29 00:00:00", "date_end": "0000-00-00 00:00:00", "auto_apply": "0"},
			{"promotion_id": "9", "name": "Eski aksiya", "date_start": "2018-04-30 00:00:00", "date_end": "2019-01-01 00:00:00", "auto_apply": "1"},
		}, f.Promos...)})
		return true
	}
	if method != "storage.getStorageLeftovers" {
		return false
	}
	// Hujjat: type=1 faqat ingredientlar, 2 faqat tovarlar - OnDex ikkalasini so'raydi.
	if r.URL.Query().Has("type") || r.URL.Query().Get("zero_leftovers") != "true" {
		_ = json.NewEncoder(rw).Encode(map[string]any{"error": 32, "message": "e2e: faqat tovarlar, nol qoldiqlar bilan"})
		return true
	}
	out := []map[string]any{}
	for k, left := range f.Leftovers {
		kind, id, _ := strings.Cut(k, ":")
		out = append(out, map[string]any{"ingredient_id": id, "ingredient_left": left, "ingredients_type": kind})
	}
	_ = json.NewEncoder(rw).Encode(map[string]any{"response": out})
	return true
}
