package e2e

import (
	"strings"
	"testing"
)

// ssenariy: FISKAL CHEK KODLARI (ONDEXECOSY-701) — taomga o'z MXIK/qadoq
// kodi kiritiladi, tekshiriladi, tahrirda yo'qolmaydi, mijozga
// ko'rsatilmaydi va karta to'lovida chek satriga aynan o'sha kod tushadi.

const (
	fiscalProdMXIK = "10202001001000001"
	fiscalProdPkg  = "1501146"
	gatewayMXIK    = "10204001001000000" // kassa standarti (gateway.go)
)

func TestFiscalCodesFlow(t *testing.T) {
	w := NewWorld(t, "Fiskal kodlar: taom MXIK -> chek satri")
	var prodID string

	w.Step(t, "kassa fiskal standartlari: sozlamada va Moliya'da 'tayyor'", func(t *testing.T) {
		s := w.Do(t, w.Owner, "GET", "/restaurants/"+RestA+"/settings", nil).Expect(t, 200).Map(t)
		if s["fiscal_ready"] != true {
			t.Fatalf("settings fiscal_ready: %v", s["fiscal_ready"])
		}
		f := w.Do(t, w.Owner, "GET", "/restaurants/"+RestA+"/finance", nil).Expect(t, 200).Map(t)
		if f["fiscal_ready"] != true || f["fiscal_mxik"] != gatewayMXIK {
			t.Fatalf("finance fiskal: %v %v", f["fiscal_ready"], f["fiscal_mxik"])
		}
	})

	w.Step(t, "taomga kod kiritiladi, noto'g'risi rad etiladi", func(t *testing.T) {
		for _, bad := range []map[string]any{
			{"mxik": "123", "package_code": fiscalProdPkg},               // 17 raqam emas
			{"mxik": fiscalProdMXIK, "package_code": ""},                 // juft emas
			{"mxik": "1020200100100000A", "package_code": fiscalProdPkg}, // raqam emas
		} {
			body := map[string]any{"name": "Kodli", "price_tiyin": 1_500_000, "available": true}
			for k, v := range bad {
				body[k] = v
			}
			w.Do(t, w.Owner, "POST", "/restaurants/"+RestA+"/products", body).Expect(t, 400)
		}
		p := w.Do(t, w.Owner, "POST", "/restaurants/"+RestA+"/products", map[string]any{
			"name": "Mastava", "category": "Asosiy", "price_tiyin": 1_500_000, "available": true,
			"mxik": " " + fiscalProdMXIK + " ", "package_code": fiscalProdPkg,
		}).Expect(t, 201).Map(t)
		prodID, _ = p["id"].(string)
		if p["mxik"] != fiscalProdMXIK || p["package_code"] != fiscalProdPkg {
			t.Fatalf("kodlar saqlanmadi: %v", p)
		}
	})

	w.Step(t, "kodsiz tahrir (eski panel) kodlarni o'chirmaydi", func(t *testing.T) {
		w.Do(t, w.Owner, "POST", "/restaurants/"+RestA+"/products", map[string]any{
			"id": prodID, "name": "Mastava (katta)", "category": "Asosiy", "price_tiyin": 1_600_000, "available": true,
		}).Expect(t, 201)
		list := w.Do(t, w.Owner, "GET", "/restaurants/"+RestA+"/products", nil).Expect(t, 200)
		if !contains(list.Body, fiscalProdMXIK) {
			t.Fatal("tahrirdan keyin MXIK yo'qoldi")
		}
	})

	w.Step(t, "mijoz menyusida kod ko'rinmaydi", func(t *testing.T) {
		menu := w.Do(t, w.Customer, "GET", "/restaurants/"+RestA+"/menu", nil).Expect(t, 200)
		if contains(menu.Body, fiscalProdMXIK) {
			t.Fatal("fiskal kod ochiq menyuga chiqdi")
		}
	})

	w.Step(t, "karta to'lovi: taom satrida o'z kodi, qolganida kassa standarti", func(t *testing.T) {
		o := w.Do(t, w.Customer, "POST", "/orders", map[string]any{
			"items":          []map[string]any{{"product_id": prodID, "qty": 1}, {"product_id": ProdOsh, "qty": 1}},
			"payment_method": "card", "idempotency_key": "e2e-fiscal-1",
		}).Expect(t, 201).Map(t)
		id, _ := o["id"].(string)
		w.PayCard(t, w.Customer, id)
		invoice, _ := w.Gateway.Last()
		w.CheckGatewayPayment(t, invoice, num(o, "total_tiyin"))
		items, _ := invoice["ofd"].([]any)
		var own, other bool
		for _, it := range items {
			m, _ := it.(map[string]any)
			name, _ := m["name"].(string)
			switch {
			case strings.HasPrefix(name, "Mastava"):
				own = m["mxik"] == fiscalProdMXIK && m["package_code"] == fiscalProdPkg
			default:
				if m["mxik"] != gatewayMXIK {
					t.Fatalf("kodsiz satr kassa standartini olmadi: %v", m)
				}
				other = true
			}
		}
		if !own || !other {
			t.Fatalf("chek satrlari: %v", items)
		}

		// ONDEXECOSY-702: to'lovdan keyin fiskal chek havolasi mijozga beriladi,
		// begona mijozga esa yo'q.
		pay := w.Do(t, w.Customer, "GET", "/orders/"+id+"/payment", nil).Expect(t, 200).Map(t)
		if r, _ := pay["receipt_url"].(string); !strings.HasPrefix(r, "https://dev-checkout.multicard.uz/check/") {
			t.Fatalf("chek havolasi: %v", pay["receipt_url"])
		}
		w.ExpectDenied(t, w.Other, "GET", "/orders/"+id+"/payment", nil)
	})
}
