package e2e

import "testing"

// ssenariy: GET /config/features — ilova o'chiq modul tugmasini yashirishi
// uchun serverdagi modullar holati (ONDEXECOSY-545). E2E dunyosida bron
// yoqilgan, 3D model (Tripo) esa sozlanmagan — xuddi prod'dagidek.
func TestConfigFeatures(t *testing.T) {
	w := NewWorld(t, "Funksiyalar holati (o'chiq tugmalarni yashirish)")

	w.Step(t, "kirgan foydalanuvchi modullar holatini ko'radi", func(t *testing.T) {
		f := w.Do(t, w.Owner, "GET", "/config/features", nil).Expect(t, 200).Map(t)
		if f["model3d"] != false {
			t.Fatalf("3D sozlanmagan — false bo'lishi kerak: %v", f)
		}
		if f["reservations"] != true || f["tables"] != true {
			t.Fatalf("yoqilgan modullar true bo'lishi kerak: %v", f)
		}
		for k, v := range f {
			if _, ok := v.(bool); !ok {
				t.Fatalf("faqat true/false qaytishi kerak (sir yoki matn emas): %s=%v", k, v)
			}
		}
		w.Do(t, w.Customer, "GET", "/config/features", nil).Expect(t, 200)
	})

	w.Step(t, "kirmagan foydalanuvchiga yopiq", func(t *testing.T) {
		w.Do(t, nil, "GET", "/config/features", nil).Expect(t, 401)
	})
}
