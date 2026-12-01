package e2e

import (
	"context"
	"testing"
	"time"

	"chustapp/internal/modules/identity/users"
)

// ONDEXECOSY-509: Shaddiy QA agenti kod qutisi.
//
// QA raqamining kodi Telegram'ga emas, QA qutisiga tushadi; agent uni
// `GET /v2/qa/otp` dan maxfiy kalit bilan BIR MARTA oladi. Kalitsiz yoki
// noto'g'ri kalit bilan — 401; QA ro'yxatidagi admin raqami ochilmaydi.
func TestQALoginInbox(t *testing.T) {
	const courier, admin, key = "+998770000011", "+998770000012", "shaddiy-e2e-kalit"
	w := NewWorldWith(t, "Shaddiy QA kod qutisi (509)", Options{QAPhones: []string{courier, admin}, QAKey: key})
	ctx := context.Background()
	for _, u := range []*users.User{
		{ID: "qa-courier", Phone: courier, Role: users.RoleCourier, PhoneVerified: true, CreatedAt: time.Now()},
		{ID: "qa-admin", Phone: admin, Role: users.RoleAdmin, PhoneVerified: true, CreatedAt: time.Now()},
	} {
		if err := w.Users.Create(ctx, u); err != nil {
			t.Fatal(err)
		}
	}
	shaddiy := &Actor{Name: "shaddiy", Headers: map[string]string{"Authorization": "QA " + key}}
	begona := &Actor{Name: "begona", Headers: map[string]string{"Authorization": "QA noto'g'ri"}}

	w.Step(t, "kod qutiga tushadi va bir marta olinadi; noto'g'ri kalit 401", func(t *testing.T) {
		w.Do(t, nil, "POST", "/auth/request-code", map[string]any{"phone": courier}).Expect(t, 200)
		w.Do(t, begona, "GET", "/v2/qa/otp?phone=%2B998770000011", nil).Expect(t, 401)
		w.Do(t, nil, "GET", "/v2/qa/otp?phone=%2B998770000011", nil).Expect(t, 401)
		r := w.Do(t, shaddiy, "GET", "/v2/qa/otp?phone=%2B998770000011", nil).Expect(t, 200).Map(t)
		code, _ := r["code"].(string)
		if len(code) != 6 {
			t.Fatalf("kod yo'q: %v", r)
		}
		w.Do(t, shaddiy, "GET", "/v2/qa/otp?phone=%2B998770000011", nil).Expect(t, 404)
		v := w.Do(t, nil, "POST", "/auth/verify", map[string]any{"phone": courier, "code": code}).Expect(t, 200).Map(t)
		if v["token"] == nil && v["access_token"] == nil {
			t.Fatalf("kirish tokeni yo'q: %v", v)
		}
	})
	w.Step(t, "QA admin: kod qutidan (birinchi omil), keyin FAQAT O'QIYDI", func(t *testing.T) {
		w.Do(t, nil, "POST", "/auth/request-code", map[string]any{"phone": admin}).Expect(t, 200)
		r := w.Do(t, shaddiy, "GET", "/v2/qa/otp?phone=%2B998770000012", nil).Expect(t, 200).Map(t)
		if c, _ := r["code"].(string); len(c) != 6 {
			t.Fatalf("admin kodi yo'q: %v", r)
		}
		u, err := w.Users.GetByID(ctx, "qa-admin")
		if err != nil {
			t.Fatal(err)
		}
		qaAdmin := &Actor{Name: "qa-admin", Token: w.SessionToken(t, u), UserID: u.ID, Phone: admin}
		w.Do(t, qaAdmin, "GET", "/admin/stats", nil).Expect(t, 200)
		w.Do(t, qaAdmin, "GET", "/v2/admin/organizations", nil).Expect(t, 200)
		w.Do(t, qaAdmin, "POST", "/admin/stores", map[string]any{"name": "X", "phone": "+998770000099", "category": "store"}).Expect(t, 403)
		w.Do(t, qaAdmin, "POST", "/v2/admin/organizations/org-x/verify", map[string]any{}).Expect(t, 403)
		// Oddiy admin yozuvchi so'rovi to'silmaydi (QA ro'yxatida emas).
		w.Do(t, w.Admin, "POST", "/admin/stores", map[string]any{"name": "Y", "phone": "+998770000098", "category": "store"}).Expect(t, 201)
	})
}
