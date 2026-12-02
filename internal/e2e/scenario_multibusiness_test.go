package e2e

import (
	"context"
	"testing"
	"time"

	"chustapp/internal/modules/identity/users"
)

// ONDEXECOSY-507 (MP-1a): bitta egasi — bir nechta biznes.
//
// Restoran egasining raqamiga admin do'kon ochadi: yangi akkaunt OCHILMAYDI,
// do'kon o'sha egasiga biriktiriladi. Egasi Merchant panelda `X-Business-ID`
// bilan do'konga o'tadi; begona, xodim va yopilgan biznes rad etiladi;
// sarlavhasiz so'rov — avvalgidek restoran.
func TestMultiBusinessOwner(t *testing.T) {
	w := NewWorld(t, "Bitta egasi - bir nechta biznes (restoran + do'kon)")
	var storeID, bizID string

	w.Step(t, "restoran egasining raqamiga do'kon: biriktiriladi, 409 emas", func(t *testing.T) {
		r := w.Do(t, w.Admin, "POST", "/admin/stores", map[string]any{
			"name": "Book Market", "phone": w.Owner.Phone, "category": "store",
		}).Expect(t, 201).Map(t)
		if r["attached"] != true {
			t.Fatalf("mavjud egaga biriktirilishi kerak edi: %v", r)
		}
		st, _ := r["store"].(map[string]any)
		storeID, _ = st["id"].(string)
		bizID, _ = st["business_id"].(string)
		if storeID == "" || bizID == "" {
			t.Fatalf("do'kon/biznes ID'si yo'q: %v", r)
		}
		// Egasining akkaunti o'zgarmagan: hali ham restoran.
		u, err := w.Users.GetByID(context.Background(), w.Owner.UserID)
		if err != nil || u.Role != users.RoleRestaurant || u.EntityID != RestA {
			t.Fatalf("egasi akkaunti buzildi: %+v %v", u, err)
		}
		// Admin ro'yxatida egasi bilan.
		var list []map[string]any
		w.Do(t, w.Admin, "GET", "/admin/stores", nil).Expect(t, 200).JSON(t, &list)
		found := false
		for _, s := range list {
			if s["entity_id"] == storeID {
				found = s["owner_role"] == "restaurant" && s["phone"] == w.Owner.Phone && s["business_id"] == bizID
			}
		}
		if !found {
			t.Fatalf("ro'yxatda egasi bilan ko'rinmadi: %v", list)
		}
		w.ExpectDenied(t, w.Owner, "GET", "/admin/stores", nil)
	})

	w.Step(t, "egasi X-Business-ID bilan do'konni boshqaradi, sarlavhasiz — restoran", func(t *testing.T) {
		// Sarlavhasiz: eski xatti-harakat (restoran akkaunti do'kon API'siga kirmaydi).
		w.Do(t, w.Owner, "GET", "/merchant/shop/products", nil).Expect(t, 403)
		w.Do(t, w.Owner, "GET", "/restaurants/"+RestA+"/settings", nil).Expect(t, 200)

		inStore := w.Owner.WithBusiness(bizID)
		me := w.Do(t, inStore, "GET", "/merchant/shop/me", nil).Expect(t, 200).Map(t)
		if me["store_id"] != storeID || me["category"] != "store" {
			t.Fatalf("do'kon konteksti noto'g'ri: %v", me)
		}
		w.Do(t, inStore, "PUT", "/merchant/shop/products/4780009000017", map[string]any{
			"name": "Daftar", "category": "Kanselyariya", "price_tiyin": 500000, "quantity": 10,
		}).Expect(t, 200)
		var list []map[string]any
		w.Do(t, inStore, "GET", "/merchant/shop/products", nil).Expect(t, 200).JSON(t, &list)
		if len(list) != 1 {
			t.Fatalf("do'kon mahsulotlari: %v", list)
		}
		// Do'kon kontekstida restoran API'si yopiq (rol endi store).
		w.Do(t, inStore, "GET", "/restaurants/"+RestA+"/settings", nil).Expect(t, 403)
	})

	w.Step(t, "begona, mijoz va noma'lum biznes rad etiladi", func(t *testing.T) {
		w.Do(t, w.OwnerB.WithBusiness(bizID), "GET", "/merchant/shop/products", nil).Expect(t, 404)
		w.Do(t, w.Customer.WithBusiness(bizID), "GET", "/merchant/shop/products", nil).Expect(t, 403)
		w.Do(t, w.Owner.WithBusiness("yoq-biznes"), "GET", "/merchant/shop/products", nil).Expect(t, 404)
	})

	w.Step(t, "xodim raqamiga do'kon ochilmaydi", func(t *testing.T) {
		courier := &users.User{ID: "e2e-mb-courier", Phone: "+998900000777", Role: users.RoleCourier,
			EntityID: "c-mb", PhoneVerified: true, CreatedAt: time.Now()}
		if err := w.Users.Create(context.Background(), courier); err != nil {
			t.Fatal(err)
		}
		w.Do(t, w.Admin, "POST", "/admin/stores", map[string]any{
			"name": "X", "phone": courier.Phone, "category": "store",
		}).Expect(t, 409)
	})

	w.Step(t, "do'kon yopilsa: egasi akkaunti qoladi, do'kon konteksti yopiladi", func(t *testing.T) {
		w.Do(t, w.Admin.WithReason("e2e: yopish"), "DELETE", "/admin/stores/"+storeID, nil).Expect(t, 200)
		// Yopilgan biznes katalogda "yo'q" (404) — konteksti ochilmaydi.
		w.Do(t, w.Owner.WithBusiness(bizID), "GET", "/merchant/shop/products", nil).Expect(t, 404)
		w.Do(t, w.Owner, "GET", "/restaurants/"+RestA+"/settings", nil).Expect(t, 200)
		w.Do(t, w.Admin.WithReason("e2e: yopish"), "DELETE", "/admin/stores/"+storeID, nil).Expect(t, 404)
	})
}
