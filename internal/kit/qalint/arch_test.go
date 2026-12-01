package qalint

import (
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"chustapp/internal/kit/repo"
)

// ┌─ MODULLI MONOLIT QOIDALARI (ADR-003, Plane 339/341/350) ──────────────┐
// Egasi qarori (2026-11-12): bitta Go ilova, ichi qat'iy modullarga
// bo'lingan. Bu test qoidalarni CI'da MAJBURLAYDI - "kelishuv" emas:
//
//  R1. internal/ ildizida faqat: modules (domen), kit (umumiy
//      infratuzilma), tools (dev vositalar) va tarkib qatlamlari httpapi
//      (HTTP yig'uvchi), storage (baza implementatsiyalari), e2e (testlar).
//      Yangi domen paketi ildizga QO'SHILMAYDI - modules/<modul>/ ga.
//  R2. kit hech qaysi modulni / httpapi / storage ni import qilmaydi.
//  R3. Modul (test bo'lmagan kod) httpapi, storage, e2e, tools ni import
//      qilmaydi - bog'liqlik faqat tashqaridan ichkariga.
//  R4. Boshqa modulning `internal/` paketini import qilish TAQIQ.
//  R5. cmd/ dan tashqari hech kim cmd/ ni import qilmaydi.
// └────────────────────────────────────────────────────────────────────────┘

var allowedTop = map[string]bool{
	"modules": true, "kit": true, "tools": true,
	"httpapi": true, "storage": true, "e2e": true,
}

type goFile struct {
	rel     string // repo ildiziga nisbatan, '/' bilan
	test    bool
	imports []string // "chustapp/" siz: internal/... yoki cmd/...
}

// moduleOf — "internal/modules/orders/delivery/x.go" -> "orders".
func moduleOf(path string) string {
	const p = "internal/modules/"
	if !strings.HasPrefix(path, p) {
		return ""
	}
	rest := path[len(p):]
	if j := strings.Index(rest, "/"); j >= 0 {
		return rest[:j]
	}
	return rest
}

// isModuleInternal — "internal/modules/<m>/.../internal/..." (modulning yopiq qismi).
func isModuleInternal(ip string) bool {
	m := moduleOf(ip)
	if m == "" {
		return false
	}
	rest := strings.TrimPrefix(ip, "internal/modules/"+m)
	return rest == "/internal" || strings.HasPrefix(rest, "/internal/") || strings.Contains(rest, "/internal/") || strings.HasSuffix(rest, "/internal")
}

func hasPrefixPkg(ip, pkg string) bool { return ip == pkg || strings.HasPrefix(ip, pkg+"/") }

// violations — qoidalar buzilishlari (sof funksiya - sun'iy ma'lumot bilan testlanadi).
func violations(topDirs []string, files []goFile) []string {
	var out []string
	for _, d := range topDirs {
		if !allowedTop[d] {
			out = append(out, "R1: internal/"+d+" - domen paketi internal/modules/<modul>/ ichida bo'lishi kerak")
		}
	}
	for _, f := range files {
		inKit := strings.HasPrefix(f.rel, "internal/kit/")
		srcMod := moduleOf(f.rel)
		for _, ip := range f.imports {
			if inKit && !f.test && (hasPrefixPkg(ip, "internal/modules") || hasPrefixPkg(ip, "internal/httpapi") || hasPrefixPkg(ip, "internal/storage")) {
				out = append(out, "R2: "+f.rel+" -> "+ip)
			}
			if srcMod != "" && !f.test {
				for _, bad := range []string{"internal/httpapi", "internal/storage", "internal/e2e", "internal/tools"} {
					if hasPrefixPkg(ip, bad) {
						out = append(out, "R3: "+f.rel+" -> "+ip)
					}
				}
			}
			if dst := moduleOf(ip); dst != "" && dst != srcMod && isModuleInternal(ip) {
				out = append(out, "R4: "+f.rel+" -> "+ip)
			}
			if strings.HasPrefix(ip, "cmd/") && !strings.HasPrefix(f.rel, "cmd/") {
				out = append(out, "R5: "+f.rel+" -> "+ip)
			}
		}
	}
	return out
}

func collect(t *testing.T) ([]string, []goFile) {
	t.Helper()
	root, err := repo.Root()
	if err != nil {
		t.Fatal(err)
	}
	ents, err := os.ReadDir(filepath.Join(root, "internal"))
	if err != nil {
		t.Fatal(err)
	}
	var tops []string
	for _, e := range ents {
		if e.IsDir() {
			tops = append(tops, e.Name())
		}
	}
	var files []goFile
	fset := token.NewFileSet()
	for _, top := range []string{"internal", "cmd"} {
		err := filepath.Walk(filepath.Join(root, top), func(p string, info os.FileInfo, err error) error {
			if err != nil || info.IsDir() || !strings.HasSuffix(p, ".go") {
				return err
			}
			f, err := parser.ParseFile(fset, p, nil, parser.ImportsOnly)
			if err != nil {
				return err
			}
			rel, _ := filepath.Rel(root, p)
			g := goFile{rel: filepath.ToSlash(rel), test: strings.HasSuffix(p, "_test.go")}
			for _, im := range f.Imports {
				v, _ := strconv.Unquote(im.Path.Value)
				if strings.HasPrefix(v, "chustapp/") {
					g.imports = append(g.imports, strings.TrimPrefix(v, "chustapp/"))
				}
			}
			files = append(files, g)
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	return tops, files
}

func TestModularMonolithRules(t *testing.T) {
	tops, files := collect(t)
	if len(files) < 500 {
		t.Fatalf("faqat %d fayl topildi - skaner noto'g'ri papkada", len(files))
	}
	for _, v := range violations(tops, files) {
		t.Error(v)
	}
}

// Qoidalar haqiqatan buzilishni USHLAYDI (bo'sh tekshiruv soxta yashil bermasin).
func TestModularMonolithRulesCatchViolations(t *testing.T) {
	bad := []goFile{
		{rel: "internal/kit/x/a.go", imports: []string{"internal/modules/orders"}},                     // R2
		{rel: "internal/modules/orders/a.go", imports: []string{"internal/storage"}},                   // R3
		{rel: "internal/modules/orders/a.go", imports: []string{"internal/modules/users/internal/pg"}}, // R4
		{rel: "internal/httpapi/a.go", imports: []string{"cmd/api"}},                                   // R5
	}
	ok := []goFile{
		{rel: "internal/modules/orders/a.go", imports: []string{"internal/modules/payments", "internal/kit/safego", "internal/modules/orders/internal/pg"}},
		{rel: "internal/modules/orders/a_test.go", test: true, imports: []string{"internal/storage"}},
		{rel: "internal/httpapi/a.go", imports: []string{"internal/modules/orders"}},
	}
	got := violations([]string{"modules", "kit", "orders"}, append(bad, ok...))
	want := []string{"R1", "R2", "R3", "R4", "R5"}
	if len(got) != len(want) {
		t.Fatalf("%d ta buzilish kutilgan, topildi %d: %v", len(want), len(got), got)
	}
	for i, w := range want {
		if !strings.HasPrefix(got[i], w) {
			t.Errorf("%d: %q kutilgan, keldi %q", i, w, got[i])
		}
	}
}

func TestModuleOf(t *testing.T) {
	cases := map[string]string{
		"internal/modules/orders/delivery/area.go": "orders",
		"internal/modules/identity":                "identity",
		"internal/kit/safego/safego.go":            "",
		"internal/httpapi/server.go":               "",
	}
	for in, want := range cases {
		if got := moduleOf(in); got != want {
			t.Errorf("moduleOf(%q) = %q, kutilgan %q", in, got, want)
		}
	}
}
