package e2e

import (
	"strings"
	"testing"

	"chustapp/internal/modules/kassa"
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

	w.Poster.SetProducts(PosterProduct("101", "Kapuchino", "Ichimliklar", 2700000, true))
	w.Do(t, w.Owner, "POST", base+"/sync", nil).Expect(t, 200).JSON(t, &sr)
	if sr.Updated != 1 || sr.Unavailable != 1 || sr.Created != 0 {
		t.Fatalf("narx o'zgarishi va yo'qolgan taom: %+v", sr)
	}

	w.Do(t, w.Owner, "DELETE", base+"/connect", nil).Expect(t, 204)
	w.Do(t, w.Owner, "POST", base+"/sync", nil).Expect(t, 409)
	w.Do(t, w.Owner, "GET", base, nil).Expect(t, 200).JSON(t, &st)
	if st.Connected {
		t.Fatal("uzilgandan keyin ham ulangan")
	}
}
