package e2e

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"chustapp/internal/modules/kassa"
	"chustapp/internal/modules/merchant/stats"
)

// kassa (ONDEXECOSY-232): Poster integratsiyasi.
//   - flag o'chiq: modul yo'q (404); mijoz 403; tokensiz 401;
//   - noto'g'ri format 400, Poster rad etgan token 422;
//   - ulash: token javobda YO'Q, faqat oxirgi 4 belgi;
//   - menyu importi: yangi taomlar katalogda, qayta import - o'zgarishsiz,
//     narx o'zgarsa yangilanadi, Poster'dan yo'qolgan taom "mavjud emas";
//   - B restoran A ning ulanishini ko'rmaydi; uzish - 204, keyin sync 409.
func TestModuleKassa(t *testing.T) {
	w := NewWorld(t, "kassa: Poster integratsiyasi")
	const base = "/v2/kassa/poster"

	w.Do(t, nil, "GET", base, nil).Expect(t, 401)
	w.Do(t, w.Customer, "GET", base, nil).Expect(t, 403)
	w.Do(t, w.Owner, "GET", base, nil).Expect(t, 404)
	w.Do(t, w.Owner, "POST", base+"/connect", map[string]any{"token": PosterToken}).Expect(t, 404)
	w.Do(t, w.Owner, "DELETE", base+"/connect", nil).Expect(t, 404)
	w.Do(t, w.Owner, "POST", base+"/sync", nil).Expect(t, 404)

	w.Do(t, w.Admin.WithReason("e2e: kassa A va B uchun"), "PUT", "/admin/flags/"+kassa.FlagKey,
		map[string]any{"enabled": true, "allow_businesses": []string{RestA, RestB}}).Expect(t, 200)

	var st struct {
		Available       bool              `json:"available"`
		Connected       bool              `json:"connected"`
		Connection      *kassa.Connection `json:"connection"`
		AutoSyncMinutes int               `json:"auto_sync_minutes"`
	}
	w.Do(t, w.Owner, "GET", base, nil).Expect(t, 200).JSON(t, &st)
	if !st.Available || st.Connected {
		t.Fatalf("boshlang'ich holat: %+v", st)
	}
	w.Do(t, w.Owner, "POST", base+"/sync", nil).Expect(t, 409)

	w.Do(t, w.Owner, "POST", base+"/connect", map[string]any{"token": "yaroqsiz"}).Expect(t, 400)
	w.Do(t, w.Owner, "POST", base+"/connect", map[string]any{"token": PosterToken, "hack": 1}).Expect(t, 400)
	w.Do(t, w.Owner, "POST", base+"/connect",
		map[string]any{"token": "123456:ffffffffffffffffffffffffffffffff"}).Expect(t, 422)
	w.Do(t, w.Owner, "POST", base+"/connect",
		map[string]any{"token": PosterToken, "spot_id": "99"}).Expect(t, 422)

	res := w.Do(t, w.Owner, "POST", base+"/connect", map[string]any{"token": PosterToken}).Expect(t, 200)
	if strings.Contains(string(res.Body), PosterToken[7:]) {
		t.Fatal("token javobda qaytdi")
	}
	w.Do(t, w.Owner, "GET", base, nil).Expect(t, 200).JSON(t, &st)
	if !st.Connected || st.Connection.SpotName != "Book Cafe" || st.Connection.Account != "123456" ||
		st.Connection.TokenMasked != "••••cdef" {
		t.Fatalf("ulanish holati: %+v", st.Connection)
	}
	w.Do(t, w.OwnerB, "GET", base, nil).Expect(t, 200).JSON(t, &st)
	if st.Connected {
		t.Fatal("B restoran A ning ulanishini ko'rdi")
	}

	w.Poster.SetProducts(
		PosterProduct("101", "Kapuchino", "Ichimliklar", 2500000, true),
		PosterProduct("102", "Cheesecake", "Desertlar", 3200000, true),
		PosterProduct("103", "Yashirin taom", "Desertlar", 1000000, false),
	)
	var sr kassa.SyncResult
	w.Do(t, w.Owner, "POST", base+"/sync", nil).Expect(t, 200).JSON(t, &sr)
	if sr.Created != 3 || sr.Updated != 0 {
		t.Fatalf("birinchi import: %+v", sr)
	}
	byName := map[string]map[string]any{}
	var menu []map[string]any
	w.Do(t, w.Owner, "GET", "/restaurants/"+RestA+"/products", nil).Expect(t, 200).JSON(t, &menu)
	for _, p := range menu {
		byName[p["name"].(string)] = p
	}
	if p := byName["Kapuchino"]; p == nil || p["price_tiyin"].(float64) != 2500000 || p["category"] != "Ichimliklar" ||
		p["available"] != true {
		t.Fatalf("Kapuchino katalogda noto'g'ri: %+v", byName["Kapuchino"])
	}
	if p := byName["Yashirin taom"]; p == nil || p["available"] != false {
		t.Fatalf("Poster'da yashirin taom mavjud bo'lmasligi kerak: %+v", p)
	}
	// Rasm Poster havolasi sifatida EMAS, o'z omborimizga ko'chirilgan
	// bo'lishi kerak (Poster CORS'i brauzerda rasmni bermaydi).
	if img, _ := byName["Kapuchino"]["image_url"].(string); img == "" || strings.Contains(img, "joinposter.com") {
		t.Fatalf("rasm o'z omborimizda bo'lishi kerak: %q", img)
	}
	if n := w.Poster.Calls["image"]; n != 3 {
		t.Fatalf("har taom rasmi bir marta yuklanishi kerak, yuklandi: %d", n)
	}

	w.Do(t, w.Owner, "POST", base+"/sync", nil).Expect(t, 200).JSON(t, &sr)
	if sr.Created != 0 || sr.Updated != 0 || sr.Unchanged != 3 {
		t.Fatalf("qayta import o'zgarishsiz bo'lishi kerak: %+v", sr)
	}
	if n := w.Poster.Calls["image"]; n != 3 {
		t.Fatalf("o'zgarmagan rasm qayta yuklanmasligi kerak, jami: %d", n)
	}
	// Panel avtomatik sinxron davrini ko'rsatadi.
	w.Do(t, w.Owner, "GET", base, nil).Expect(t, 200).JSON(t, &st)
	if st.AutoSyncMinutes != 5 {
		t.Fatalf("auto_sync_minutes: %d", st.AutoSyncMinutes)
	}

	kassaOrders(t, w, base, byName["Kapuchino"]["id"].(string))
	kassaAcceptInOnDex(t, w, base, byName["Kapuchino"]["id"].(string))

	w.Poster.SetProducts(PosterProduct("101", "Kapuchino", "Ichimliklar", 2700000, true))
	w.Do(t, w.Owner, "POST", base+"/sync", nil).Expect(t, 200).JSON(t, &sr)
	if sr.Updated != 1 || sr.Unavailable != 1 || sr.Created != 0 {
		t.Fatalf("narx o'zgarishi va yo'qolgan taom: %+v", sr)
	}

	kassaPOSSales(t, w)
	kassaDineIn(t, w, base, byName["Kapuchino"]["id"].(string))
	kassaMenuMaster(t, w, base)
	kassaPosterApp(t, w, base)
	kassaStock(t, w, base)
	kassaCashByCashier(t, w, base)
	kassaPromotionsAndStructure(t, w, base)
	kassaPromoApply(t, w, base)

	w.Do(t, w.Owner, "DELETE", base+"/connect", nil).Expect(t, 204)
	w.Do(t, w.Owner, "POST", base+"/sync", nil).Expect(t, 409)
	w.Do(t, w.Owner, "GET", base, nil).Expect(t, 200).JSON(t, &st)
	if st.Connected {
		t.Fatal("uzilgandan keyin ham ulangan")
	}
}

// kassaOrders (ONDEXECOSY-655..657): OnDex buyurtmasi Poster kassasiga.
//   - kassa.orders flagi o'chiq: buyurtma yuborilmaydi, panel enabled=false;
//   - flag yoqilgach (boshlanish nuqtasidan keyingi) naqd buyurtma bir marta
//     tushadi: filial, Poster taom ID'si, soni, narxi, izohda raqam;
//   - kassir Poster'da qabul qilsa OnDex buyurtmasi "accepted";
//   - panel ro'yxati: holat "sent"; yuborilganini qayta yuborish 409;
//     boshqa restoran ro'yxatni ko'rmaydi, yo'q buyurtma 404.
func kassaOrders(t *testing.T, w *World, base, productID string) {
	t.Helper()
	ctx := context.Background()
	svc := w.api.KassaSvc

	var ol struct {
		Enabled bool              `json:"enabled"`
		Items   []kassa.OrderPush `json:"items"`
	}
	w.Do(t, w.Customer, "GET", base+"/orders", nil).Expect(t, 403)
	w.Do(t, w.Owner, "GET", base+"/orders", nil).Expect(t, 200).JSON(t, &ol)
	if ol.Enabled || len(ol.Items) != 0 {
		t.Fatalf("flag o'chiq: %+v", ol)
	}
	off := w.PlaceOrder(t, w.Customer, Cart(productID, 1), "cash", "e2e-kassa-off")
	svc.SyncOrdersAll(ctx)
	if n := len(w.Poster.IncomingOrders()); n != 0 {
		t.Fatalf("flag o'chiq - Poster'ga tushmasligi kerak: %d", n)
	}

	w.Do(t, w.Admin.WithReason("e2e: kassa buyurtmalari A"), "PUT", "/admin/flags/"+kassa.OrdersFlagKey,
		map[string]any{"enabled": true, "allow_businesses": []string{RestA}}).Expect(t, 200)
	svc.SyncOrdersAll(ctx) // boshlanish nuqtasi: flagdan oldingi buyurtma yuborilmaydi
	w.Advance(time.Second)

	o := w.PlaceOrder(t, w.Customer, Cart(productID, 2), "cash", "e2e-kassa-1")
	oid, _ := o["id"].(string)
	svc.SyncOrdersAll(ctx)
	svc.SyncOrdersAll(ctx)
	in := w.Poster.IncomingOrders()
	if len(in) != 1 {
		t.Fatalf("bitta buyurtma bir marta tushishi kerak: %d", len(in))
	}
	// ONDEXECOSY-691: mijoz ismi/telefoni Poster'ga yuborilmaydi.
	for _, k := range []string{"phone", "first_name", "last_name", "email"} {
		if v, ok := in[0][k]; ok {
			t.Fatalf("Poster'ga mijoz ma'lumoti ketdi: %s=%v", k, v)
		}
	}
	// Poster phone yoki client_id talab qiladi: umumiy "OnDex mijozi"
	// telefonsiz yaratiladi va 0% li guruhga tushadi.
	if fmt.Sprint(in[0]["client_id"]) != "77" {
		t.Fatalf("umumiy OnDex mijozi client_id kutilgan: %v", in[0]["client_id"])
	}
	if cls := w.Poster.Clients; len(cls) != 1 || cls[0]["phone"] != "" {
		t.Fatalf("bitta telefonsiz umumiy mijoz bo'lishi kerak: %v", cls)
	}
	if gs := w.Poster.ClientGroups; len(gs) != 1 || gs[0]["loyalty_type"] != "2" {
		t.Fatalf("0%% li chegirma guruhi kutilgan: %v", gs)
	}
	prods, _ := in[0]["products"].([]any)
	if in[0]["spot_id"] != "1" || len(prods) != 1 {
		t.Fatalf("Poster so'rovi: %+v", in[0])
	}
	line, _ := prods[0].(map[string]any)
	if line["product_id"] != "101" || line["count"] != float64(2) || line["price"] != float64(2500000) {
		t.Fatalf("qator: %+v", line)
	}
	if c, _ := in[0]["comment"].(string); !strings.Contains(c, "OnDex #"+o["order_number"].(string)) {
		t.Fatalf("izohda raqam yo'q: %q", c)
	}

	w.Do(t, w.Owner, "GET", base+"/orders", nil).Expect(t, 200).JSON(t, &ol)
	if !ol.Enabled || len(ol.Items) != 1 || ol.Items[0].OrderID != oid || ol.Items[0].State != kassa.PushSent {
		t.Fatalf("panel ro'yxati: %+v", ol)
	}
	for _, it := range ol.Items {
		if it.OrderID == off["id"] {
			t.Fatal("flagdan oldingi buyurtma yuborildi")
		}
	}
	w.Do(t, w.Owner, "POST", base+"/orders/"+oid+"/retry", nil).Expect(t, 409)
	w.Do(t, w.Owner, "POST", base+"/orders/yoq/retry", nil).Expect(t, 404)
	w.Do(t, w.OwnerB, "GET", base+"/orders", nil).Expect(t, 200).JSON(t, &ol)
	if len(ol.Items) != 0 {
		t.Fatal("B restoran A ning buyurtmalarini ko'rdi")
	}
	w.Do(t, w.OwnerB, "POST", base+"/orders/"+oid+"/retry", nil).Expect(t, 404)

	// Poster menyusida yo'q taom: yuborilmaydi (skipped), panelda sababi va
	// "qayta yuborish" (taom Poster'ga qo'shilgach) - 202.
	w.Advance(time.Second) // ro'yxat tartibi aniq bo'lsin
	sk := w.PlaceOrder(t, w.Customer, Cart(ProdOsh, 1), "cash", "e2e-kassa-skip")
	skID, _ := sk["id"].(string)
	svc.SyncOrdersAll(ctx)
	if n := len(w.Poster.IncomingOrders()); n != 1 {
		t.Fatalf("Poster'da yo'q taom yuborilmasligi kerak: %d", n)
	}
	w.Do(t, w.Owner, "GET", base+"/orders", nil).Expect(t, 200).JSON(t, &ol)
	if len(ol.Items) != 2 || ol.Items[0].OrderID != skID || ol.Items[0].State != kassa.PushSkipped || ol.Items[0].LastError == "" {
		t.Fatalf("o'tkazib yuborilgan: %+v", ol.Items)
	}
	w.Do(t, w.Owner, "POST", base+"/orders/"+skID+"/retry", nil).Expect(t, 202)

	w.Poster.SetIncomingStatus(0, 1)
	svc.SyncOrdersAll(ctx)
	got := w.Do(t, w.Owner, "GET", "/orders/"+oid, nil).Expect(t, 200).Map(t)
	if got["status"] != "accepted" {
		t.Fatalf("Poster'da qabul qilindi, OnDex'da: %v", got["status"])
	}

	// ONDEXECOSY-660: chek bosqichlari OnDex'ga - xodim faqat Poster'da ishlaydi.
	for _, step := range []struct {
		stage int
		want  string
	}{{20, "preparing"}, {30, "ready"}} {
		w.Poster.SetCheck(0, 1, step.stage)
		svc.SyncOrdersAll(ctx)
		got = w.Do(t, w.Owner, "GET", "/orders/"+oid, nil).Expect(t, 200).Map(t)
		if got["status"] != step.want {
			t.Fatalf("Poster bosqichi %d -> OnDex %q kutilgan, keldi %v", step.stage, step.want, got["status"])
		}
	}
	w.Do(t, w.Owner, "GET", base+"/orders", nil).Expect(t, 200).JSON(t, &ol)
	for _, it := range ol.Items {
		if it.OrderID == oid && it.PosterStage != 30 {
			t.Fatalf("panelda Poster bosqichi: %+v", it)
		}
	}
	kassaRejectAutoCancels(t, w, base, productID)
}

// kassaRejectAutoCancels (ONDEXECOSY-706): "Poster'da qabul qilish" rejimi.
// Mijoz buyurtmasi Poster'ga onlayn buyurtma bo'lib tushadi (Poster chek
// ham ochadi); restoran OnDex panelida rad etsa chek o'chiriladi, onlayn
// buyurtma "yangi" navbatdan chiqadi, panelda "qo'lda bekor" yo'q.
func kassaRejectAutoCancels(t *testing.T, w *World, base, productID string) {
	t.Helper()
	ctx := context.Background()
	svc := w.api.KassaSvc
	w.Advance(time.Second)
	rj := w.PlaceOrder(t, w.Customer, Cart(productID, 1), "cash", "e2e-kassa-706")
	rjID, _ := rj["id"].(string)
	svc.SyncOrdersAll(ctx)
	idx := -1
	for i, io := range w.Poster.IncomingOrders() {
		if c, _ := io["comment"].(string); strings.Contains(c, "OnDex #"+rj["order_number"].(string)) {
			idx = i
		}
	}
	if idx < 0 {
		t.Fatal("buyurtma Poster'ga onlayn buyurtma bo'lib tushmadi")
	}
	tx := w.Poster.SetIncomingPending(idx)
	w.Transition(t, w.Owner, rjID, "rejected")
	svc.SyncOrdersAll(ctx)
	io := w.Poster.IncomingOrders()[idx]
	if io["check_status"] != 3 || io["status"] != 1 {
		t.Fatalf("rad etilgan buyurtma cheki (%s) Poster'da o'chirilishi kerak: %+v", tx, io)
	}
	var ol struct {
		Items []kassa.OrderPush `json:"items"`
	}
	w.Do(t, w.Owner, "GET", base+"/orders", nil).Expect(t, 200).JSON(t, &ol)
	for _, it := range ol.Items {
		if it.OrderID == rjID && (strings.Contains(it.Warning, "qo'lda") || it.CheckStatus != 3) {
			t.Fatalf("panelda avtomatik bekor ko'rinishi kerak: %+v", it)
		}
	}
}

// kassaAcceptInOnDex (ONDEXECOSY-673): "OnDex panelida qabul qilish" rejimi.
//   - noto'g'ri qiymat 400, ulanmagan restoran 409, A uchun 204 va holatda ko'rinadi;
//   - yaratilganda Poster'ga hech narsa tushmaydi (onlayn buyurtma ham, chek ham);
//   - OnDex'da qabul qilingach Poster'da BITTA qabul qilingan chek ochiladi:
//     filial, taom, soni, narx SO'MDA, izohda raqam;
//   - OnDex'da rad etilgan buyurtma Poster'ga umuman tushmaydi;
//   - qabul qilingandan keyin OnDex'da bekor bo'lsa chek o'chiriladi.
func kassaAcceptInOnDex(t *testing.T, w *World, base, productID string) {
	t.Helper()
	ctx := context.Background()
	svc := w.api.KassaSvc

	w.Do(t, w.Owner, "PUT", base+"/accept-in", map[string]any{"accept_in": "kassir"}).Expect(t, 400)
	w.Do(t, w.Owner, "PUT", base+"/accept-in", map[string]any{"accept_in": "ondex", "x": 1}).Expect(t, 400)
	w.Do(t, w.OwnerB, "PUT", base+"/accept-in", map[string]any{"accept_in": "ondex"}).Expect(t, 409)
	w.Do(t, w.Customer, "PUT", base+"/accept-in", map[string]any{"accept_in": "ondex"}).Expect(t, 403)
	w.Do(t, w.Owner, "PUT", base+"/accept-in", map[string]any{"accept_in": "ondex"}).Expect(t, 204)
	var st struct {
		Connection *kassa.Connection `json:"connection"`
	}
	w.Do(t, w.Owner, "GET", base, nil).Expect(t, 200).JSON(t, &st)
	if st.Connection == nil || st.Connection.AcceptIn != kassa.AcceptInOnDex {
		t.Fatalf("accept_in holatda: %+v", st.Connection)
	}
	incoming := len(w.Poster.IncomingOrders())

	w.Advance(time.Second)
	o := w.PlaceOrder(t, w.Customer, Cart(productID, 3), "cash", "e2e-kassa-ondex-1")
	oid, _ := o["id"].(string)
	svc.SyncOrdersAll(ctx)
	if n, c := len(w.Poster.IncomingOrders()), len(w.Poster.CreatedChecks()); n != incoming || c != 0 {
		t.Fatalf("qabul qilinmagan buyurtma Poster'ga tushmasligi kerak: onlayn %d, chek %d", n-incoming, c)
	}
	w.Accept(t, oid)
	svc.SyncOrdersAll(ctx)
	svc.SyncOrdersAll(ctx)
	checks := w.Poster.CreatedChecks()
	if len(checks) != 1 || len(w.Poster.IncomingOrders()) != incoming {
		t.Fatalf("qabul qilingach bitta chek ochilishi kerak: chek %d, onlayn +%d", len(checks), len(w.Poster.IncomingOrders())-incoming)
	}
	ch := checks[0]
	if cl, ok := ch["client"].(map[string]any); ok && (cl["phone"] != nil || cl["firstName"] != nil) {
		t.Fatalf("chekka mijoz ma'lumoti ketdi: %v", cl)
	}
	prods, _ := ch["products"].([]any)
	if ch["spotId"] != "1" || ch["autoAccept"] != true || len(prods) != 1 {
		t.Fatalf("chek so'rovi: %+v", ch)
	}
	// ONDEXECOSY-674: kuryersiz chekka Poster 40/50 yozdirmaydi.
	if d, _ := ch["delivery"].(map[string]any); d == nil || d["courierId"] != float64(5) {
		t.Fatalf("chekka Poster kuryeri biriktirilishi kerak: %+v", ch["delivery"])
	}
	line, _ := prods[0].(map[string]any)
	if line["id"] != "101" || line["count"] != float64(3) || line["price"] != float64(25000) {
		t.Fatalf("chek qatori (narx so'mda): %+v", line)
	}
	if c, _ := ch["comment"].(string); !strings.Contains(c, "OnDex #"+o["order_number"].(string)) {
		t.Fatalf("izohda raqam yo'q: %q", c)
	}
	var ol struct {
		Items []kassa.OrderPush `json:"items"`
	}
	w.Do(t, w.Owner, "GET", base+"/orders", nil).Expect(t, 200).JSON(t, &ol)
	if len(ol.Items) == 0 || ol.Items[0].OrderID != oid || ol.Items[0].State != kassa.PushSent || ol.Items[0].PosterStatus != 1 {
		t.Fatalf("panelda qabul qilingan chek: %+v", ol.Items)
	}

	// Rad etilgan buyurtma Poster'ga tushmaydi.
	w.Advance(time.Second)
	rj := w.PlaceOrder(t, w.Customer, Cart(productID, 1), "cash", "e2e-kassa-ondex-rej")
	rjID, _ := rj["id"].(string)
	w.Transition(t, w.Owner, rjID, "rejected")
	svc.SyncOrdersAll(ctx)
	if c := len(w.Poster.CreatedChecks()); c != 1 {
		t.Fatalf("rad etilgan buyurtma chek bo'lmasligi kerak: %d", c)
	}

	// Qabul qilingandan keyin bekor - chek o'chiriladi.
	// Qabul qilingan buyurtmani restoran bekor qila olmaydi - admin (qo'llab-quvvatlash).
	w.Do(t, w.Admin.WithReason("e2e: kassa chekini bekor"), "POST", "/orders/"+oid+"/transition",
		map[string]any{"to": "cancelled"}).Expect(t, 200)
	svc.SyncOrdersAll(ctx)
	if c := w.Poster.CreatedChecks()[0]; c["check_status"] != 3 {
		t.Fatalf("OnDex'da bekor bo'lgan buyurtma cheki o'chirilishi kerak: %+v", c)
	}

	// ONDEXECOSY-677: yetkazilgan naqd buyurtma - chek 40 -> 50 -> naqd bilan yopiladi.
	courier, _ := addCourier(t, w, "+998901110677", "")
	w.ShiftOn(t, courier)
	w.Advance(time.Second)
	dl := w.PlaceOrder(t, w.Customer, Cart(productID, 2), "cash", "e2e-kassa-ondex-close")
	dlID, _ := dl["id"].(string)
	w.Accept(t, dlID)
	svc.SyncOrdersAll(ctx)
	w.AcceptOffer(t, courier, dlID)
	w.Deliver(t, courier, dlID)
	for range 4 {
		svc.SyncOrdersAll(ctx)
	}
	cks := w.Poster.CreatedChecks()
	dc := cks[len(cks)-1]
	total := int64(dl["total_tiyin"].(float64))
	if dc["pushed_stage"] != 50 || dc["check_status"] != 2 {
		t.Fatalf("yetkazilgan buyurtma cheki 50 va yopilgan bo'lishi kerak: %+v", dc)
	}
	if want := fmt.Sprintf("%d.%02d", total/100, total%100); dc["payed_cash"] != want || dc["payed_card"] != "0.00" {
		t.Fatalf("chek naqd %s bilan yopilishi kerak: naqd %v, karta %v", want, dc["payed_cash"], dc["payed_card"])
	}
	if got := checkSumTiyin(dc); got != total {
		t.Fatalf("Poster chek summasi %d, OnDex jami %d", got, total)
	}
	w.Do(t, w.Owner, "GET", base+"/orders", nil).Expect(t, 200).JSON(t, &ol)
	for _, it := range ol.Items {
		if it.OrderID == dlID && (!it.Done || it.CheckStatus != 2 || it.Warning != "") {
			t.Fatalf("panelda yopilgan chek: %+v", it)
		}
	}
	w.Do(t, w.Owner, "PUT", base+"/accept-in", map[string]any{"accept_in": "poster"}).Expect(t, 204)
}

// kassaMenuMaster (ONDEXECOSY-675): "menyu OnDex'da boshqariladi".
//   - noto'g'ri qiymat 400, ulanmagan 409, mijoz 403, A 204 va holatda ko'rinadi;
//   - OnDex'dagi mavjud, Poster'da yo'q taomlar Poster'da yaratiladi (narx,
//     kategoriya, stansiya); qayta sinxron - takror yaratmaydi;
//   - Poster'da narx o'zgartirilsa OnDex narxi qaytarib yoziladi, OnDex o'zgarmaydi;
//   - Poster'da yangi qo'shilgan taom OnDex'ga bir marta import qilinadi,
//     keyingi Poster tahriri OnDex'ga o'tmaydi;
//   - "poster" ga qaytarilsa avvalgidek Poster asosiy.
func kassaMenuMaster(t *testing.T, w *World, base string) {
	t.Helper()
	// ONDEXECOSY-682: Poster asosiy rejimida Poster'da yo'q OnDex taomlari sanaladi.
	var pre kassa.SyncResult
	w.Do(t, w.Owner, "POST", base+"/sync", nil).Expect(t, 200).JSON(t, &pre)
	if pre.Unlinked == 0 || len(pre.UnlinkedNames) == 0 {
		t.Fatalf("bog'lanmagan OnDex taomlari ko'rsatilishi kerak: %+v", pre)
	}
	w.Do(t, w.Owner, "PUT", base+"/menu-master", map[string]any{"menu_master": "kassa"}).Expect(t, 400)
	w.Do(t, w.OwnerB, "PUT", base+"/menu-master", map[string]any{"menu_master": "ondex"}).Expect(t, 409)
	w.Do(t, w.Customer, "PUT", base+"/menu-master", map[string]any{"menu_master": "ondex"}).Expect(t, 403)
	w.Do(t, w.Owner, "PUT", base+"/menu-master", map[string]any{"menu_master": "ondex"}).Expect(t, 204)
	var st struct {
		Connection *kassa.Connection `json:"connection"`
	}
	w.Do(t, w.Owner, "GET", base, nil).Expect(t, 200).JSON(t, &st)
	if st.Connection == nil || st.Connection.MenuMaster != kassa.MenuMasterOnDex {
		t.Fatalf("menu_master holatda: %+v", st.Connection)
	}

	menu := func() map[string]map[string]any {
		var list []map[string]any
		w.Do(t, w.Owner, "GET", "/restaurants/"+RestA+"/products", nil).Expect(t, 200).JSON(t, &list)
		out := map[string]map[string]any{}
		for _, p := range list {
			out[p["name"].(string)] = p
		}
		return out
	}
	before := menu()
	var sr kassa.SyncResult
	sr = kassa.SyncResult{} // omitempty maydonlar eski qiymatda qolmasin
	w.Do(t, w.Owner, "POST", base+"/sync", nil).Expect(t, 200).JSON(t, &sr)
	if sr.PosterCreated == 0 || sr.PosterErrors != 0 || sr.Unlinked != 0 {
		t.Fatalf("OnDex taomlari Poster'da yaratilishi kerak (bog'lanmagani qolmasin): %+v", sr)
	}
	// Har mavjud OnDex taomi Poster'da shu narx bilan bor.
	for name, p := range before {
		if p["available"] != true {
			continue
		}
		pp := w.Poster.ProductByName(name)
		if pp == nil {
			t.Fatalf("%q Poster'da yaratilmadi", name)
		}
		spots, _ := pp["spots"].([]map[string]any)
		if len(spots) != 1 || spots[0]["price"] != json.Number(itoa(int64(p["price_tiyin"].(float64)))) || spots[0]["visible"] != "1" {
			t.Fatalf("%q Poster narxi/ko'rinishi: %+v, OnDex %v", name, spots, p["price_tiyin"])
		}
		// Stansiya faqat OnDex yaratgan/yozgan taomda (Poster'niki o'zgarmagan bo'lsa tegilmaydi).
		if pp["category_name"] != p["category"] || (pp["workshop"] != nil && pp["workshop"] != "1") {
			t.Fatalf("%q kategoriya/stansiya: %+v", name, pp)
		}
	}
	sr = kassa.SyncResult{} // omitempty maydonlar eski qiymatda qolmasin
	w.Do(t, w.Owner, "POST", base+"/sync", nil).Expect(t, 200).JSON(t, &sr)
	if sr.PosterCreated != 0 || sr.PosterUpdated != 0 || sr.PosterErrors != 0 {
		t.Fatalf("qayta sinxron hech narsa yozmasligi kerak: %+v %v", sr, w.Poster.Writes)
	}

	// Poster'da narx o'zgartirildi - OnDex narxi qaytariladi.
	w.Poster.SetPrice("Kapuchino", 9900000)
	sr = kassa.SyncResult{} // omitempty maydonlar eski qiymatda qolmasin
	w.Do(t, w.Owner, "POST", base+"/sync", nil).Expect(t, 200).JSON(t, &sr)
	if sr.PosterUpdated != 1 {
		t.Fatalf("Poster tahriri qaytarilishi kerak: %+v", sr)
	}
	if got := menu()["Kapuchino"]["price_tiyin"]; got != before["Kapuchino"]["price_tiyin"] {
		t.Fatalf("OnDex narxi Poster'dan o'zgarmasligi kerak: %v", got)
	}
	spots, _ := w.Poster.ProductByName("Kapuchino")["spots"].([]map[string]any)
	if spots[0]["price"] != json.Number(itoa(int64(before["Kapuchino"]["price_tiyin"].(float64)))) {
		t.Fatalf("Poster narxi OnDex'ga qaytmadi: %+v", spots)
	}

	// Poster'da yangi taom - OnDex'ga bir marta import.
	w.Poster.AddProduct(PosterProduct("150", "Lag'mon", "Taomlar", 3000000, true))
	sr = kassa.SyncResult{} // omitempty maydonlar eski qiymatda qolmasin
	w.Do(t, w.Owner, "POST", base+"/sync", nil).Expect(t, 200).JSON(t, &sr)
	if sr.Created != 1 {
		t.Fatalf("Poster'dagi yangi taom import qilinishi kerak: %+v", sr)
	}
	if p := menu()["Lag'mon"]; p == nil || p["price_tiyin"].(float64) != 3000000 {
		t.Fatalf("import: %+v", p)
	}
	w.Poster.SetPrice("Lag'mon", 3500000)
	sr = kassa.SyncResult{} // omitempty maydonlar eski qiymatda qolmasin
	w.Do(t, w.Owner, "POST", base+"/sync", nil).Expect(t, 200).JSON(t, &sr)
	if p := menu()["Lag'mon"]; p["price_tiyin"].(float64) != 3000000 || sr.PosterUpdated != 1 {
		t.Fatalf("import qilingan taomni ham OnDex boshqaradi: %+v %+v", p, sr)
	}

	w.Do(t, w.Owner, "PUT", base+"/menu-master", map[string]any{"menu_master": "poster"}).Expect(t, 204)
}

// kassaDineIn (ONDEXECOSY-679): QR stol buyurtmasi qabul qilingach Poster'da
// shu raqamli stolga chek (serviceMode 1) ochiladi; berilgach ham stol
// hisobi to'lanmaguncha ochiq; ofitsiant naqd yopgach chek naqd yopiladi.
func kassaDineIn(t *testing.T, w *World, base, productID string) {
	t.Helper()
	ctx := context.Background()
	svc := w.api.KassaSvc
	tb := w.Do(t, w.Owner, "POST", "/restaurants/"+RestA+"/tables",
		map[string]any{"label": "4", "zone": "Zal", "kind": "table", "capacity": 4}).Expect(t, 201).Map(t)
	token, _ := tb["qr_token"].(string)
	before := len(w.Poster.CreatedChecks())
	w.Advance(time.Second)
	o := w.Do(t, w.Customer, "POST", "/orders", map[string]any{
		"items": []map[string]any{{"product_id": productID, "qty": 2}}, "table_token": token,
		"party_size": 2, "payment_method": "cash", "idempotency_key": "e2e-kassa-dinein",
	}).Expect(t, 201).Map(t)
	oid, _ := o["id"].(string)
	svc.SyncOrdersAll(ctx)
	if c := len(w.Poster.CreatedChecks()); c != before {
		t.Fatalf("qabul qilinmagan stol buyurtmasi chek bo'lmasligi kerak: %d", c-before)
	}
	w.Accept(t, oid)
	svc.SyncOrdersAll(ctx)
	cks := w.Poster.CreatedChecks()
	if len(cks) != before+1 {
		t.Fatalf("stol buyurtmasi chek bo'lishi kerak: %d", len(cks)-before)
	}
	ch := cks[len(cks)-1]
	if ch["serviceMode"] != float64(1) || ch["tableId"] != float64(31) || ch["delivery"] != nil {
		t.Fatalf("stol cheki: %+v", ch)
	}
	for _, to := range []string{"preparing", "ready", "served"} {
		w.Transition(t, w.Owner, oid, to)
	}
	svc.SyncOrdersAll(ctx)
	if c := w.Poster.CreatedChecks()[len(cks)-1]; c["check_status"] != 1 {
		t.Fatalf("hisob to'lanmaguncha stol cheki ochiq qolishi kerak: %+v", c)
	}
	v := w.Do(t, w.Customer, "GET", "/tables/bill?token="+token, nil).Expect(t, 200).Map(t)
	billID := v["bill"].(map[string]any)["id"].(string)
	w.Do(t, w.Owner, "POST", "/bills/"+billID+"/close", map[string]any{"method": "cash"}).Expect(t, 200)
	svc.SyncOrdersAll(ctx)
	c := w.Poster.CreatedChecks()[len(cks)-1]
	sum := checkSumTiyin(c)
	if want := fmt.Sprintf("%d.%02d", sum/100, sum%100); c["check_status"] != 2 || c["payed_cash"] != want || c["payed_card"] != "0.00" {
		t.Fatalf("stol cheki naqd %s bilan yopilishi kerak: %+v", want, c)
	}
	if total := int64(o["total_tiyin"].(float64)); sum != total {
		t.Fatalf("stol cheki summasi %d, OnDex %d", sum, total)
	}
}

// kassaPOSSales (ONDEXECOSY-680): kassada urilgan yopiq cheklar restoran
// statistikasida "pos" bo'limida; OnDex buyurtmasidan ochilgan chek va
// boshqa filial cheki kirmaydi; takror import ikki marta sanamaydi; OnDex
// buyurtmalari ko'rsatkichlariga qo'shilmaydi.
func kassaPOSSales(t *testing.T, w *World) {
	t.Helper()
	ctx := context.Background()
	now := w.now()
	w.Poster.AddPOSCheck("501", "1", now.Add(-time.Hour), 5000000, 0, "")
	w.Poster.AddPOSCheck("502", "1", now.Add(-30*time.Minute), 0, 3250000, "stol 3")
	w.Poster.AddPOSCheck("503", "1", now.Add(-20*time.Minute), 1000000, 0, "OnDex #1 | OnDex'da qabul qilingan")
	w.Poster.AddPOSCheck("504", "2", now.Add(-10*time.Minute), 7000000, 0, "")
	for range 2 {
		if _, err := w.api.KassaSvc.ImportPOS(ctx, RestA); err != nil {
			t.Fatalf("kassa sotuvlari: %v", err)
		}
	}
	// Davr eng eski chekning kunidan bugungacha: Toshkentda yarim tundan
	// keyingi birinchi soatda "1 soat oldin" KECHAGI kunga tushadi va
	// faqat bugunni so'rash cheklarni yo'qotardi (CI 00:23 da yiqilgan).
	dayOf := func(d time.Duration) string { return now.Add(d).In(stats.Location).Format("2006-01-02") }
	from, day := dayOf(-time.Hour), dayOf(0)
	wantDays := map[string]bool{dayOf(-time.Hour): true, dayOf(-30 * time.Minute): true}
	var res stats.Result
	w.Do(t, w.Owner, "GET", "/restaurants/"+RestA+"/stats?from="+from+"&to="+day, nil).Expect(t, 200).JSON(t, &res)
	if res.POS == nil || res.POS.Checks != 2 || res.POS.RevenueTiyin != 8250000 || res.POS.CashTiyin != 5000000 ||
		res.POS.CardTiyin != 3250000 || len(res.POS.Days) != len(wantDays) {
		t.Fatalf("statistikada kassa sotuvlari: %+v", res.POS)
	}
	for _, d := range res.POS.Days {
		if !wantDays[d.Date] {
			t.Fatalf("kassa sotuvi kutilmagan kunda: %s (%+v)", d.Date, res.POS.Days)
		}
	}
	var b stats.Result
	w.Do(t, w.OwnerB, "GET", "/restaurants/"+RestB+"/stats?from="+from+"&to="+day, nil).Expect(t, 200).JSON(t, &b)
	if b.POS != nil && b.POS.Checks != 0 {
		t.Fatalf("B restoraniga A ning kassa sotuvlari tushmasligi kerak: %+v", b.POS)
	}
}
