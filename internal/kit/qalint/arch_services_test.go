package qalint

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"chustapp/internal/kit/repo"
)

// ┌─ XIZMAT CHEGARALARI (ARX-1, Plane ONDEXECOSY-647/648) ────────────────┐
// Egasi qarori (2026-12-12): OnDex - ajratiladigan modulli monolit. Bugun
// bitta binar va bitta baza; ertaga har xizmat bitta buyruq bilan o'z
// serveri va bazasiga ko'chadi. Buning sharti - xizmatlar bir-biriga faqat
// ruxsat etilgan yo'nalishda va faqat ochiq API orqali murojaat qiladi:
//
//  R7. Yo'nalish: biznes xizmat -> Logistika -> Core. Core hech qaysi
//      xizmatni, Logistika hech qaysi biznes xizmatni import qilmaydi.
//      Biznes xizmatlar bir-birini import qilmaydi (Restoran <-> Market
//      YO'Q). Platforma (admin) - yig'uvchi, hammani ko'ra oladi.
//  R8. Boshqa modulga faqat uning ILDIZ paketi orqali murojaat qilinadi
//      ("internal/modules/identity"), ichki paketlari orqali emas
//      ("internal/modules/identity/users"). Ildiz paket - modul shartnomasi.
//
// Bugungi buzilishlar services_debt.txt da. Ro'yxat FAQAT kamayadi:
//   - ro'yxatda yo'q yangi buzilish -> test yiqiladi;
//   - tuzatilgan buzilish ro'yxatda qolsa -> test yiqiladi (o'chiring).
// Ro'yxatni qayta yozish (faqat kamaytirganda): QALINT_UPDATE=1 go test ./internal/kit/qalint/
// └────────────────────────────────────────────────────────────────────────┘

const (
	svcCore      = "core"
	svcLogistika = "logistika"
	svcRestoran  = "restoran"
	svcMarket    = "market"
	svcElonlar   = "elonlar"
	svcPlatforma = "platforma"
)

// serviceOf - modul qaysi xizmatga tegishli. Yangi modul shu yerga
// qo'shilmasa test yiqiladi: har modulning egasi aniq bo'lishi SHART.
var serviceOf = map[string]string{
	"identity": svcCore, "merchant": svcCore, "payments": svcCore, "wallet": svcCore,
	"notify": svcCore, "realtime": svcCore, "media": svcCore, "geo": svcCore,
	"flags": svcCore, "support": svcCore, "assistant": svcCore, "orders": svcCore,

	"couriers": svcLogistika,

	"catalog": svcRestoran, "tables": svcRestoran, "tablebill": svcRestoran,
	"reservation": svcRestoran, "books": svcRestoran,

	"kassa": svcRestoran,

	"shop": svcMarket, "qurt": svcMarket,

	"listings": svcElonlar,

	"platform": svcPlatforma, "partner": svcPlatforma, "features": svcPlatforma, "flow": svcPlatforma,
}

// mayUse - src xizmat dst xizmatni import qila oladimi.
func mayUse(src, dst string) bool {
	if src == dst {
		return true
	}
	switch src {
	case svcPlatforma:
		return true
	case svcCore:
		return false
	case svcLogistika:
		return dst == svcCore
	default: // biznes xizmatlar
		return dst == svcCore || dst == svcLogistika
	}
}

// serviceViolations - R7/R8 buzilishlari, modul (yoki paket) darajasida
// birlashtirilgan: fayl ko'chsa ro'yxat o'zgarmaydi.
func serviceViolations(files []goFile) (out []string, unknown []string) {
	seen := map[string]bool{}
	add := func(s string) {
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	unk := map[string]bool{}
	for _, f := range files {
		src := moduleOf(f.rel)
		if src == "" || f.test {
			continue
		}
		if _, ok := serviceOf[src]; !ok {
			unk[src] = true
			continue
		}
		for _, ip := range f.imports {
			dst := moduleOf(ip)
			if dst == "" || dst == src {
				continue
			}
			ds, ok := serviceOf[dst]
			if !ok {
				unk[dst] = true
				continue
			}
			if ss := serviceOf[src]; !mayUse(ss, ds) {
				add("R7: " + src + " (" + ss + ") -> " + dst + " (" + ds + ")")
			}
			if ip != "internal/modules/"+dst {
				add("R8: " + src + " -> " + strings.TrimPrefix(ip, "internal/modules/"))
			}
		}
	}
	for m := range unk {
		unknown = append(unknown, m)
	}
	sort.Strings(out)
	sort.Strings(unknown)
	return out, unknown
}

func readDebt(t *testing.T, path string) map[string]bool {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	m := map[string]bool{}
	for _, l := range strings.Split(string(b), "\n") {
		l = strings.TrimSpace(l)
		if l != "" && !strings.HasPrefix(l, "#") {
			m[l] = true
		}
	}
	return m
}

func TestServiceBoundaries(t *testing.T) {
	_, files := collect(t)
	got, unknown := serviceViolations(files)
	for _, m := range unknown {
		t.Errorf("modul %q hech qaysi xizmatga biriktirilmagan - arch_services_test.go serviceOf ga qo'shing", m)
	}
	root, err := repo.Root()
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, "internal", "kit", "qalint", "services_debt.txt")
	if os.Getenv("QALINT_UPDATE") == "1" {
		head := "# Xizmat chegaralari qarzi (ARX-1). Faqat KAMAYADI - qo'lda qo'shmang.\n" +
			"# R7 = taqiqlangan yo'nalish, R8 = boshqa modulning ichki paketi.\n"
		if err := os.WriteFile(path, []byte(head+strings.Join(got, "\n")+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		t.Logf("services_debt.txt yozildi: %d ta", len(got))
		return
	}
	debt := readDebt(t, path)
	cur := map[string]bool{}
	for _, v := range got {
		cur[v] = true
		if !debt[v] {
			t.Errorf("YANGI chegara buzilishi: %s\n  -> Core/Logistika ildiz paketidagi shartnomadan foydalaning yoki hodisa (outbox) yuboring", v)
		}
	}
	for v := range debt {
		if !cur[v] {
			t.Errorf("tuzatilgan, qarz ro'yxatidan o'chiring: %s", v)
		}
	}
}

func TestServiceRulesCatchViolations(t *testing.T) {
	files := []goFile{
		{rel: "internal/modules/identity/a.go", imports: []string{"internal/modules/catalog"}},       // R7 core -> restoran
		{rel: "internal/modules/couriers/a.go", imports: []string{"internal/modules/shop"}},          // R7 logistika -> market
		{rel: "internal/modules/catalog/a.go", imports: []string{"internal/modules/qurt"}},           // R7 restoran -> market
		{rel: "internal/modules/catalog/b.go", imports: []string{"internal/modules/identity/users"}}, // R8
		{rel: "internal/modules/catalog/c.go", imports: []string{"internal/modules/identity", "internal/modules/couriers", "internal/modules/catalog/promotions"}},
		{rel: "internal/modules/platform/a.go", imports: []string{"internal/modules/catalog", "internal/modules/shop"}},
		{rel: "internal/modules/catalog/a_test.go", test: true, imports: []string{"internal/modules/qurt/x"}},
	}
	got, unknown := serviceViolations(files)
	want := []string{
		"R7: catalog (restoran) -> qurt (market)",
		"R7: couriers (logistika) -> shop (market)",
		"R7: identity (core) -> catalog (restoran)",
		"R8: catalog -> identity/users",
	}
	if strings.Join(got, "|") != strings.Join(want, "|") || len(unknown) != 0 {
		t.Fatalf("kutilgan %v, keldi %v (noma'lum %v)", want, got, unknown)
	}
	if _, u := serviceViolations([]goFile{{rel: "internal/modules/yangi/a.go"}}); len(u) != 1 {
		t.Fatal("biriktirilmagan modul ushlanmadi")
	}
}
