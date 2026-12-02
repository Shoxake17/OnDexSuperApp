package qalint

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"testing"

	"chustapp/internal/kit/repo"
	"chustapp/internal/kit/storage"
)

// ┌─ R6: MODUL BOSHQA MODUL JADVALIGA SQL YOZMAYDI (ADR-003, MM-2.2) ─────┐
// Har jadvalning egasi - 0084 dagi modul sxemasi. Modul kodidagi SQL
// satrlari faqat O'Z sxemasidagi jadvallarga murojaat qiladi. Boshqa modul
// ma'lumoti kerak bo'lsa - uning ochiq API'si (Go interfeys) yoki outbox
// hodisasi (masalan `identity.user_deleted` -> catalog sevimlilarni o'zi
// tozalaydi). Yig'uvchi joylar (cmd/ vositalari) bu qoidadan tashqarida.
// └────────────────────────────────────────────────────────────────────────┘

var sqlTableRef = regexp.MustCompile(`(?i)\b(?:FROM|JOIN|INTO|UPDATE|TABLE)\s+(?:(\w+)\.)?(\w+)\b`)

// tableOwners — 0084 migratsiyasidan: jadval -> egasi (modul sxemasi).
func tableOwners(t *testing.T) map[string]string {
	t.Helper()
	raw, err := storage.MigrationSQL("0084_module_schemas.sql")
	if err != nil {
		t.Fatal(err)
	}
	own := map[string]string{}
	for _, m := range regexp.MustCompile(`\('(\w+)', '(\w+)'\)`).FindAllStringSubmatch(string(raw), -1) {
		own[m[2]] = m[1]
	}
	if len(own) < 40 {
		t.Fatalf("0084 dan faqat %d jadval o'qildi", len(own))
	}
	return own
}

// sqlViolations — `src` modulining SQL satrlari boshqa modul jadvaliga
// tegadimi (sof funksiya).
func sqlViolations(file, srcMod string, literals []string, own map[string]string) []string {
	var out []string
	for _, lit := range literals {
		for _, m := range sqlTableRef.FindAllStringSubmatch(lit, -1) {
			schema, tbl := strings.ToLower(m[1]), strings.ToLower(m[2])
			owner, known := own[tbl]
			if schema != "" && schema != "public" {
				owner, known = schema, isModuleSchema(schema)
			}
			if known && owner != srcMod {
				out = append(out, "R6: "+file+" -> "+owner+"."+tbl)
			}
		}
	}
	return out
}

func isModuleSchema(s string) bool {
	for _, m := range storage.ModuleSchemas {
		if m == s {
			return true
		}
	}
	return false
}

func TestModulesTouchOnlyOwnTables(t *testing.T) {
	own := tableOwners(t)
	root, err := repo.Root()
	if err != nil {
		t.Fatal(err)
	}
	fset := token.NewFileSet()
	var out []string
	files := 0
	err = filepath.Walk(filepath.Join(root, "internal", "modules"), func(p string, info os.FileInfo, err error) error {
		if err != nil || info.IsDir() || !strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "_test.go") {
			return err
		}
		rel, _ := filepath.Rel(root, p)
		rel = filepath.ToSlash(rel)
		f, err := parser.ParseFile(fset, p, nil, 0) // izohlar o'tkazib yuboriladi
		if err != nil {
			return err
		}
		files++
		var lits []string
		ast.Inspect(f, func(n ast.Node) bool {
			if bl, ok := n.(*ast.BasicLit); ok && bl.Kind == token.STRING {
				if s, err := strconv.Unquote(bl.Value); err == nil {
					lits = append(lits, s)
				}
			}
			return true
		})
		out = append(out, sqlViolations(rel, moduleOf(rel), lits, own)...)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if files < 300 {
		t.Fatalf("faqat %d modul fayli topildi - skaner noto'g'ri papkada", files)
	}
	sort.Strings(out)
	for _, v := range out {
		t.Error(v)
	}
}

// R6 haqiqatan buzilishni ushlaydi.
func TestSQLViolationsDetects(t *testing.T) {
	own := map[string]string{"favorites": "catalog", "users": "identity", "orders": "orders"}
	got := sqlViolations("internal/modules/identity/x.go", "identity", []string{
		"DELETE FROM favorites WHERE customer_id = $1",                       // R6
		"SELECT * FROM users u JOIN orders.orders o ON o.customer_id = u.id", // R6 (orders)
		"UPDATE users SET name = $1",                                         // o'ziniki
		"SELECT 1 FROM outbox.events",                                        // kit sxemasi - modul emas
	}, own)
	if len(got) != 2 {
		t.Fatalf("2 ta buzilish kutilgan: %v", got)
	}
}
