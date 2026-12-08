package e2e

import (
	"testing"

	"chustapp/internal/modules/listings"
)

// IshJoy poydevori (IJ-0, ONDEXECOSY-623): flag o'chiq — modul yo'q (404);
// faqat mijoz roli; flag yoqilgach bo'sh "mening e'lonlarim" va
// kategoriyalar; flag o'chirilsa modul darhol yana yo'qoladi.
// Keyingi vazifalar (IJ-3...) shu faylga oqim qadamlarini qo'shadi.
func TestModuleListings(t *testing.T) {
	w := NewWorld(t, "listings: IshJoy poydevori")
	mine := "/v2/listings/mine"

	w.Do(t, nil, "GET", mine, nil).Expect(t, 401)
	w.Do(t, w.Owner, "GET", mine, nil).Expect(t, 403)
	w.Do(t, w.Customer, "GET", mine, nil).Expect(t, 404)
	w.Do(t, w.Customer, "GET", "/v2/listings/categories", nil).Expect(t, 404)

	w.Do(t, w.Admin.WithReason("e2e: listings yoqish"), "PUT", "/admin/flags/"+listings.FlagKey,
		map[string]any{"enabled": true, "rollout_percent": 100}).Expect(t, 200)

	var got struct {
		Listings []listings.Listing `json:"listings"`
	}
	w.Do(t, w.Customer, "GET", mine, nil).Expect(t, 200).JSON(t, &got)
	if len(got.Listings) != 0 {
		t.Fatalf("bo'sh bo'lishi kerak: %+v", got.Listings)
	}
	var cats struct {
		Categories []string `json:"categories"`
	}
	w.Do(t, w.Customer, "GET", "/v2/listings/categories", nil).Expect(t, 200).JSON(t, &cats)
	if len(cats.Categories) != 2 || cats.Categories[0] != "job.vacancy" || cats.Categories[1] != "job.resume" {
		t.Fatalf("kategoriyalar: %v", cats.Categories)
	}

	w.Do(t, w.Admin.WithReason("e2e: listings o'chirish"), "PUT", "/admin/flags/"+listings.FlagKey,
		map[string]any{"enabled": false}).Expect(t, 200)
	w.Do(t, w.Customer, "GET", mine, nil).Expect(t, 404)
}
