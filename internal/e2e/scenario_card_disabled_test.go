package e2e

import (
	"testing"
	"time"

	"chustapp/internal/modules/reservation"
)

// ssenariy: restoran "Onlayn karta" ni o'chirgan — bron zakladi va hisob
// ulushi ham karta bilan TO'LANMAYDI (ONDEXECOSY-543).
//
// 2026-11-30 prod: Book Cafe'da card_online=false edi, lekin hisobni bo'lish
// va bron zakladi Octo'ga 7 marta to'lov ochdi — hammasi "failed". Buyurtma
// yo'lida bu tekshiruv bor edi, bu ikki yo'lda yo'q edi.
func TestCardDisabledBlocksDepositAndBillShare(t *testing.T) {
	w := NewWorld(t, "Karta o'chiq: zaklad va hisob ulushi")
	now := time.Now().In(reservation.Tashkent)
	tomorrow := time.Date(now.Year(), now.Month(), now.Day(), 19, 0, 0, 0, reservation.Tashkent).Add(24 * time.Hour)
	at := func(d time.Duration) string { return tomorrow.Add(d).UTC().Format(time.RFC3339) }
	settingsURL := "/restaurants/" + RestA + "/reservation-settings"
	var heldID, billID string

	w.Step(t, "karta yoqiq: zaklad bilan bron va stol hisobi", func(t *testing.T) {
		w.Do(t, w.Owner, "POST", "/restaurants/"+RestA+"/tables", map[string]any{"label": "1", "capacity": 4}).Expect(t, 201)
		w.Do(t, w.Owner, "PUT", settingsURL, map[string]any{"enabled": true, "deposit_per_person_tiyin": 5_000_000,
			"slot_minutes": 120, "min_advance_minutes": 60, "max_days_ahead": 30}).Expect(t, 200)
		r := w.Do(t, w.Customer, "POST", "/restaurants/"+RestA+"/reservations", map[string]any{
			"starts_at": at(0), "party_size": 2, "method": "card"}).Expect(t, 201).Map(t)
		heldID = r["reservation"].(map[string]any)["id"].(string)

		tb := w.Do(t, w.Owner, "POST", "/restaurants/"+RestA+"/tables",
			map[string]any{"label": "8", "zone": "Zal", "kind": "table", "capacity": 4}).Expect(t, 201).Map(t)
		token, _ := tb["qr_token"].(string)
		w.Do(t, w.Customer, "POST", "/orders", map[string]any{
			"items": []map[string]any{{"product_id": ProdOsh, "qty": 2}}, "table_token": token,
			"party_size": 2, "payment_method": "cash", "idempotency_key": "e2e-card-off-bill",
		}).Expect(t, 201)
		v := w.Do(t, w.Customer, "GET", "/tables/bill?token="+token, nil).Expect(t, 200).Map(t)
		billID = v["bill"].(map[string]any)["id"].(string)
	})

	w.Step(t, "restoran onlayn kartani o'chiradi", func(t *testing.T) {
		w.Do(t, w.Owner, "PATCH", "/restaurants/"+RestA+"/settings", payBody(map[string]any{
			"cash": true, "card_terminal": true, "card_online": false})).Expect(t, 200)
	})

	w.Step(t, "karta bilan yangi bron — 422, ochilgan bron zakladi — 422", func(t *testing.T) {
		r := w.Do(t, w.Other, "POST", "/restaurants/"+RestA+"/reservations", map[string]any{
			"starts_at": at(2 * time.Hour), "party_size": 2, "method": "card"})
		r.Expect(t, 422)
		if !contains(r.Body, "joyida") {
			t.Fatalf("mijozga sabab aytilishi kerak: %s", r.Body)
		}
		w.Do(t, w.Customer, "POST", "/me/reservations/"+heldID+"/pay", nil).Expect(t, 422)
	})

	w.Step(t, "hisob ulushi karta bilan — 422 (mehmon joyida to'laydi)", func(t *testing.T) {
		w.Do(t, w.Customer, "POST", "/bills/"+billID+"/shares", map[string]any{"kind": "equal", "parts": 2}).Expect(t, 422)
	})
}
