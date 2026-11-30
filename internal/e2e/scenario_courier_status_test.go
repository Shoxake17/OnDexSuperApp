package e2e

import (
	"testing"
	"time"
)

// ssenariy: kuryerning liniya holati serverda o'zgarsa (boshqa qurilma, admin,
// avtomatik) — kuryerning O'Z ilovasi jonli kanalda biladi.
//
// 2026-11-30 (Shaddiy zanjir -telefon): `courier_status` faqat admin kanaliga
// ketardi — ochiq OnDexGO "Liniyada" ko'rsatib turaverdi, server esa kuryerni
// bo'sh deb bilmasdi, taklif kelmasdi.
func TestCourierStatusReachesCourierApp(t *testing.T) {
	w := NewWorld(t, "Kuryer holati ilovaga jonli")
	var courier *Actor
	var feed *Feed

	w.Step(t, "kuryer qo'shiladi va jonli kanalga ulanadi", func(t *testing.T) {
		courier, _ = addCourier(t, w, "+998901110041", "")
		feed = w.Listen(t, courier, "")
		w.ShiftOn(t, courier)
	})

	w.Step(t, "liniyadan chiqish ilovaga jonli keladi", func(t *testing.T) {
		w.Do(t, courier, "POST", "/couriers/"+courier.Entity+"/available",
			map[string]any{"available": false}).Expect(t, 200)
		feed.Wait(t, "courier_status=false", 3*time.Second, func(m map[string]any) bool {
			return m["type"] == "courier_status" && m["available"] == false && m["courier_id"] == courier.Entity
		})
	})
}
