package e2e

import (
	"testing"

	"chustapp/internal/modules/flags"
)

// Feature flag'lar (AS-1.2, ONDEXECOSY-607): admin flag yaratadi (sabab
// majburiy) -> ilova /config/flags da ko'radi -> admin O'CHIRADI -> ilova
// darhol o'chiq ko'radi (deploy'siz qaytish) -> tarixda oldin/keyin bor.
// Server flag'lari ilovaga chiqmaydi; himoya: mehmon 401, mijoz 403.
func TestFeatureFlags(t *testing.T) {
	w := NewWorld(t, "Feature flag: yoqish, o'chirish, audit")

	// ── Admin endpointlari himoyalangan
	w.Do(t, nil, "GET", "/admin/flags", nil).Expect(t, 401)
	w.Do(t, w.Customer, "GET", "/admin/flags", nil).Expect(t, 403)
	w.Do(t, w.Customer, "PUT", "/admin/flags/club.booking", map[string]any{"enabled": true}).Expect(t, 403)
	w.Do(t, w.Customer, "GET", "/admin/flags/audit", nil).Expect(t, 403)

	// ── Noma'lum flag ilovada yo'q (xavfsiz standart)
	var cfg map[string]bool
	w.Do(t, w.Customer, "GET", "/config/flags", nil).Expect(t, 200).JSON(t, &cfg)
	if len(cfg) != 0 {
		t.Fatalf("boshida flag bo'lmasligi kerak: %v", cfg)
	}

	// ── Sababsiz o'zgartirish rad (428), noto'g'ri kalit va maydon 400
	on := map[string]any{"description": "Klub broni", "enabled": true, "rollout_percent": 100, "public": true}
	w.Do(t, w.Admin, "PUT", "/admin/flags/club.booking", on).Expect(t, 428)
	w.Do(t, w.Admin.WithReason("e2e: noto'g'ri kalit"), "PUT", "/admin/flags/Club!", on).Expect(t, 400)
	w.Do(t, w.Admin.WithReason("e2e: noto'g'ri foiz"), "PUT", "/admin/flags/club.booking",
		map[string]any{"enabled": true, "rollout_percent": 150}).Expect(t, 400)
	w.Do(t, w.Admin.WithReason("e2e: noma'lum maydon"), "PUT", "/admin/flags/club.booking",
		map[string]any{"enabled": true, "hack": 1}).Expect(t, 400)

	// ── Yoqish: ilova ko'radi; server flag'i ko'rinmaydi
	w.Do(t, w.Admin.WithReason("e2e: yoqish"), "PUT", "/admin/flags/club.booking", on).Expect(t, 200)
	w.Do(t, w.Admin.WithReason("e2e: server flag"), "PUT", "/admin/flags/srv.internal",
		map[string]any{"enabled": true, "rollout_percent": 100}).Expect(t, 200)
	cfg = nil
	w.Do(t, w.Customer, "GET", "/config/flags", nil).Expect(t, 200).JSON(t, &cfg)
	if !cfg["club.booking"] {
		t.Fatalf("yoqilgan public flag ko'rinishi kerak: %v", cfg)
	}
	if _, leaked := cfg["srv.internal"]; leaked {
		t.Fatal("server flag'i ilovaga chiqmasligi kerak")
	}

	// ── O'chirish: darhol (deploy'siz) o'chadi
	w.Do(t, w.Admin.WithReason("e2e: muammo - o'chirish"), "PUT", "/admin/flags/club.booking",
		map[string]any{"enabled": false, "rollout_percent": 100, "public": true}).Expect(t, 200)
	cfg = nil
	w.Do(t, w.Customer, "GET", "/config/flags", nil).Expect(t, 200).JSON(t, &cfg)
	if cfg["club.booking"] {
		t.Fatal("o'chirilgan flag darhol o'chiq bo'lishi kerak")
	}

	// ── Ro'yxat va tarix
	var list struct {
		Flags []flags.Flag `json:"flags"`
	}
	w.Do(t, w.Admin, "GET", "/admin/flags", nil).Expect(t, 200).JSON(t, &list)
	if len(list.Flags) != 2 {
		t.Fatalf("2 ta flag kutilgan: %+v", list.Flags)
	}
	var audit struct {
		Audit []flags.AuditEntry `json:"audit"`
	}
	w.Do(t, w.Admin, "GET", "/admin/flags/audit?key=club.booking", nil).Expect(t, 200).JSON(t, &audit)
	if len(audit.Audit) != 2 || audit.Audit[0].Before == nil || !audit.Audit[0].Before.Enabled ||
		audit.Audit[0].After.Enabled || audit.Audit[0].Reason != "e2e: muammo - o'chirish" {
		t.Fatalf("tarix noto'g'ri: %+v", audit.Audit)
	}
}
