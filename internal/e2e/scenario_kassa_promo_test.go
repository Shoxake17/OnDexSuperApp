package e2e

import (
	"context"
	"testing"

	"chustapp/internal/modules/kassa"
)

// kassaPromotionsAndStructure (ONDEXECOSY-688/689):
//   - aksiyalar faqat o'qiladi: muddatsiz - faol, tugagani - nofaol;
//     boshqa rol 403;
//   - ulangan filial Poster'da o'chirilsa (spot webhook) panelda aniq xato;
//     boshqa filial voqeasi ta'sir qilmaydi.
func kassaPromotionsAndStructure(t *testing.T, w *World, base string) {
	t.Helper()
	w.Do(t, w.Customer, "GET", base+"/promotions", nil).Expect(t, 403)
	var pr struct {
		Items []kassa.Promotion `json:"items"`
	}
	w.Do(t, w.Owner, "GET", base+"/promotions", nil).Expect(t, 200).JSON(t, &pr)
	if len(pr.Items) != 2 || !pr.Items[0].Active || pr.Items[0].Name != "1 + 1" || pr.Items[1].Active ||
		!pr.Items[1].AutoApply || pr.Items[1].DateEnd != "2019-01-01" {
		t.Fatalf("aksiyalar: %+v", pr.Items)
	}

	ts := w.now().Unix() + 100
	var st struct {
		Connection *kassa.Connection `json:"connection"`
	}
	w.Do(t, nil, "POST", base+"/webhook", posterWebhook("spot", "2", "removed", ts, PosterAppSecret)).Expect(t, 200)
	w.Do(t, nil, "POST", base+"/webhook", posterWebhook("register", "1", "changed", ts, PosterAppSecret)).Expect(t, 200)
	w.api.KassaSvc.ProcessWebhooks(context.Background())
	w.Do(t, w.Owner, "GET", base, nil).Expect(t, 200).JSON(t, &st)
	if st.Connection.LastError == kassa.ErrSpotRemoved.Error() {
		t.Fatal("boshqa filial o'chirilishi ulanishga ta'sir qilmasligi kerak")
	}
	// ONDEXECOSY-696: kassa smenasi va aksiya voqealari panelda faoliyat bo'lib ko'rinadi.
	if len(st.Connection.Activity) != 0 {
		t.Fatalf("faoliyat hali yo'q: %v", st.Connection.Activity)
	}
	w.Do(t, nil, "POST", base+"/webhook", posterWebhook("cash_shift_transaction", "31", "added", ts+2, PosterAppSecret)).Expect(t, 200)
	w.Do(t, nil, "POST", base+"/webhook", posterWebhook("promotion", "8", "changed", ts+2, PosterAppSecret)).Expect(t, 200)
	w.api.KassaSvc.ProcessWebhooks(context.Background())
	w.Do(t, w.Owner, "GET", base, nil).Expect(t, 200).JSON(t, &st)
	if a := st.Connection.Activity; a[kassa.ActShift].IsZero() || a[kassa.ActPromotion].IsZero() || !a[kassa.ActFinance].IsZero() {
		t.Fatalf("faoliyat: smena va aksiya kutilgan: %v", a)
	}
	w.Do(t, nil, "POST", base+"/webhook", posterWebhook("spot", "1", "removed", ts+1, PosterAppSecret)).Expect(t, 200)
	w.api.KassaSvc.ProcessWebhooks(context.Background())
	w.Do(t, w.Owner, "GET", base, nil).Expect(t, 200).JSON(t, &st)
	if st.Connection.LastError != kassa.ErrSpotRemoved.Error() {
		t.Fatalf("ulangan filial o'chirilgani panelda ko'rinishi kerak: %q", st.Connection.LastError)
	}
}
