package paymentshttp

import (

	//nolint:gosec // imzo algoritmini shlyuz belgilaydi

	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"chustapp/internal/modules/payments"
	"chustapp/internal/modules/payments/multicardpay"
)

// ┌─ "KEYINROQ URINIB KO'RING" FAQAT HAQIQATAN SHUNDAY BO'LSA ───────┐
// Jonli sinovda restoran kassasida IKPU yo'q edi; mijoz esa
// "to'lov tizimiga ulanib bo'lmadi, birozdan keyin urinib ko'ring"
// degan javobni oldi va besh marta qayta bosdi. Qayta urinish
// bunday xatoni hech qachon tuzatmaydi.
//
// Sozlama xatolari 5xx EMAS: shunda matn `httpError` tomonidan
// yashirilmaydi va mijoz NIMA QILISHNI biladi (naqdni tanlash).
// └───────────────────────────────────────────────────────────────────┘
func TestStartPaymentErrorsAreActionable(t *testing.T) {
	cases := []struct {
		name    string
		err     error
		want    int
		contain string
	}{
		{"ulanmagan", multicardpay.ErrNotConnected, http.StatusConflict, "naqd"},
		{"IKPU yo'q", multicardpay.ErrNoFiscalDefaults, http.StatusConflict, "naqd"},
		{"sozlanmagan", payments.ErrNotConfigured, http.StatusConflict, "naqd"},
		{"shlyuz rad etdi", &payments.ProviderError{Code: 400, Message: "xato"},
			http.StatusUnprocessableEntity, "rad etdi"},
		{"shlyuz yiqildi", &payments.ProviderError{Code: 502, Message: "xato"},
			http.StatusBadGateway, "keyinroq"},
		{"tarmoq", errors.New("dial tcp: i/o timeout"),
			http.StatusBadGateway, "keyinroq"},
	}
	for _, c := range cases {
		w := httptest.NewRecorder()
		writeStartPaymentError(w, c.err)
		if w.Code != c.want {
			t.Errorf("%s: %d kutildi, %d keldi", c.name, c.want, w.Code)
			continue
		}
		body := w.Body.String()
		// 5xx da matn yashiriladi — shuning uchun tekshiruv faqat
		// 4xx javoblar uchun.
		if c.want < 500 && !strings.Contains(body, c.contain) {
			t.Errorf("%s: javobda %q yo'q — %s", c.name, c.contain, body)
		}
	}
}
