// Command newmodule — yangi ADR-003 modulini shablon bo'yicha yaratadi
// (AS-1.3, ONDEXECOSY-608, EPIC 600 "Avtomatik Shaddiy").
//
//	go run ./cmd/newmodule -name club -title "Computer Club: o'rin bron" -plane ONDEXECOSY-620
//
// Yaratadi: internal/modules/<name>/{api,service,memstore,pgstore}.go,
// service_test.go, <name>http/http_<name>.go, migratsiya (keyingi raqam),
// internal/e2e/scenario_<name>_test.go; va `// newmodule:...` langarlari
// oldiga ulash kodini qo'shadi (server.go, main.go, world.go).
//
// Modul flag ortida tug'iladi: `<name>.enabled` yoqilmaguncha 404.
//
// Xavfsizlik: hamma o'zgarish avval XOTIRADA tayyorlanadi va tekshiriladi;
// biror qadam xato bo'lsa hech bir fayl yozilmaydi. Mavjud fayl hech
// qachon ustidan yozilmaydi.
package main

import (
	"bytes"
	"embed"
	"errors"
	"flag"
	"fmt"
	"go/format"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"text/template"
)

//go:embed templates/*.tmpl
var tmplFS embed.FS

var nameRe = regexp.MustCompile(`^[a-z][a-z0-9]{2,19}$`)

// reserved — modul nomi bo'la olmaydigan so'zlar (Go kalit so'zlari,
// mavjud ildiz paketlar, Postgres tizim sxemalari).
var reserved = []string{
	"break", "case", "chan", "const", "continue", "default", "defer", "else",
	"fallthrough", "for", "func", "go", "goto", "if", "import", "interface",
	"map", "package", "range", "return", "select", "struct", "switch", "type", "var",
	"kit", "httpapi", "e2e", "tools", "modules", "public", "information_schema",
	"pg_catalog", "pg_toast", "outbox", "test", "main", "internal",
}

type params struct {
	Name, Exported, Title, Plane, Migration string
}

type change struct {
	path    string
	content []byte
	create  bool // true: yangi fayl (mavjud bo'lsa — xato)
}

func main() {
	name := flag.String("name", "", "modul nomi: kichik harf va raqam, 3-20 belgi")
	title := flag.String("title", "", "modul tavsifi (bir gap)")
	plane := flag.String("plane", "", "Plane vazifasi, masalan ONDEXECOSY-620")
	root := flag.String("root", ".", "repo ildizi (go.mod joyi)")
	dry := flag.Bool("dry-run", false, "faqat ro'yxatni ko'rsatish, yozmaslik")
	flag.Parse()

	changes, err := plan(*root, *name, *title, *plane)
	if err != nil {
		fmt.Fprintln(os.Stderr, "XATO:", err)
		os.Exit(1)
	}
	for _, c := range changes {
		verb := "o'zgaradi"
		if c.create {
			verb = "yaratiladi"
		}
		fmt.Printf("%-10s %s\n", verb, c.path)
	}
	if *dry {
		return
	}
	if err := apply(changes); err != nil {
		fmt.Fprintln(os.Stderr, "XATO:", err)
		os.Exit(1)
	}
	fmt.Printf("\nTayyor. Keyingi qadam: go build ./... && go test ./internal/modules/%s/... ./internal/e2e/\n", *name)
	fmt.Printf("Modul o'chiq holda tug'ildi: prod'da yoqish — admin, flag %q.\n", *name+".enabled")
}

func plan(root, name, title, plane string) ([]change, error) {
	if !nameRe.MatchString(name) || slices.Contains(reserved, name) {
		return nil, fmt.Errorf("modul nomi %q yaroqsiz (kichik harf/raqam, 3-20, zaxira so'z emas)", name)
	}
	title = strings.TrimSpace(title)
	if title == "" || strings.ContainsAny(title, "\n\r`") {
		return nil, errors.New("-title majburiy, bir qator, ` belgisisiz")
	}
	if !regexp.MustCompile(`^ONDEXECOSY-\d+$`).MatchString(plane) {
		return nil, errors.New("-plane ONDEXECOSY-N shaklida bo'lishi kerak")
	}
	if _, err := os.Stat(filepath.Join(root, "go.mod")); err != nil {
		return nil, errors.New("-root repo ildizi emas (go.mod topilmadi)")
	}
	modDir := filepath.Join(root, "internal", "modules", name)
	if _, err := os.Stat(modDir); err == nil {
		return nil, fmt.Errorf("modul allaqachon bor: %s", modDir)
	}
	migDir := filepath.Join(root, "internal", "kit", "storage", "migrations")
	next, err := nextMigration(migDir)
	if err != nil {
		return nil, err
	}
	migName := fmt.Sprintf("%04d_%s.sql", next, name)
	p := params{
		Name: name, Exported: strings.ToUpper(name[:1]) + name[1:],
		Title: title, Plane: plane, Migration: "migratsiya " + migName,
	}

	files := []struct{ tmpl, path string }{
		{"api.go.tmpl", filepath.Join(modDir, "api.go")},
		{"service.go.tmpl", filepath.Join(modDir, "service.go")},
		{"memstore.go.tmpl", filepath.Join(modDir, "memstore.go")},
		{"pgstore.go.tmpl", filepath.Join(modDir, "pgstore.go")},
		{"service_test.go.tmpl", filepath.Join(modDir, "service_test.go")},
		{"http.go.tmpl", filepath.Join(modDir, name+"http", "http_"+name+".go")},
		{"migration.sql.tmpl", filepath.Join(migDir, migName)},
		{"scenario_test.go.tmpl", filepath.Join(root, "internal", "e2e", "scenario_"+name+"_test.go")},
	}
	var out []change
	for _, f := range files {
		b, err := render(f.tmpl, p)
		if err != nil {
			return nil, err
		}
		if _, err := os.Stat(f.path); err == nil {
			return nil, fmt.Errorf("fayl allaqachon bor: %s", f.path)
		}
		out = append(out, change{path: f.path, content: b, create: true})
	}

	M, m := p.Exported, name
	wiring := []struct {
		file    string
		inserts map[string]string // langar -> qo'shiladigan kod
	}{
		{filepath.Join(root, "internal", "httpapi", "server.go"), map[string]string{
			"imports": fmt.Sprintf("%q\n%q", "chustapp/internal/modules/"+m, "chustapp/internal/modules/"+m+"/"+m+"http"),
			"fields":  fmt.Sprintf("// %sSvc — %s (%s). nil = o'chiq.\n%sSvc *%s.Service", M, title, plane, M, m),
			// Doim ro'yxatdan o'tadi (authz matritsasi 401 ni tekshiradi);
			// xizmat ulanmagan bo'lsa handler 503 qaytaradi.
			"routes": fmt.Sprintf("(&%shttp.HTTP{Auth: s.auth, Flags: s.FlagsSvc, Svc: s.%sSvc}).Register(mux)", m, M),
		}},
		{filepath.Join(root, "cmd", "api", "main.go"), map[string]string{
			"imports": fmt.Sprintf("%q", "chustapp/internal/modules/"+m),
			"services": fmt.Sprintf("// ── %s (%s, modul: internal/modules/%s) ──\n{\n\tvar st %s.Store\n\tif pgPool != nil {\n\t\tst = %s.NewPGStore(pgPool)\n\t} else {\n\t\tst = %s.NewMemStore()\n\t}\n\tapi.%sSvc = %s.New(st)\n}\n",
				title, plane, m, m, m, m, M, m),
		}},
		{filepath.Join(root, "internal", "e2e", "world.go"), map[string]string{
			"imports": fmt.Sprintf("%q", "chustapp/internal/modules/"+m),
			"world":   fmt.Sprintf("api.%sSvc = %s.New(%s.NewMemStore())", M, m, m),
		}},
	}
	for _, wf := range wiring {
		src, err := os.ReadFile(wf.file)
		if err != nil {
			return nil, err
		}
		updated, err := insertAtAnchors(src, wf.inserts)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", wf.file, err)
		}
		formatted, err := format.Source(updated)
		if err != nil {
			return nil, fmt.Errorf("%s: ulashdan keyin gofmt xatosi: %w", wf.file, err)
		}
		out = append(out, change{path: wf.file, content: formatted})
	}
	return out, nil
}

func render(tmpl string, p params) ([]byte, error) {
	t, err := template.ParseFS(tmplFS, "templates/"+tmpl)
	if err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	if err := t.Execute(&buf, p); err != nil {
		return nil, err
	}
	if strings.HasSuffix(tmpl, ".go.tmpl") {
		b, err := format.Source(buf.Bytes())
		if err != nil {
			return nil, fmt.Errorf("%s: yaratilgan kod gofmt'dan o'tmadi: %w", tmpl, err)
		}
		return b, nil
	}
	return buf.Bytes(), nil
}

// insertAtAnchors — har `// newmodule:<langar>` qatoridan OLDIN kodni
// langar chekinishi bilan qo'shadi. Langar yo'q yoki ikki marta — xato.
func insertAtAnchors(src []byte, inserts map[string]string) ([]byte, error) {
	lines := strings.Split(string(src), "\n")
	keys := make([]string, 0, len(inserts))
	for k := range inserts {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		marker := "// newmodule:" + k
		idx := -1
		for i, l := range lines {
			if strings.TrimSpace(l) == marker {
				if idx >= 0 {
					return nil, fmt.Errorf("langar %q ikki marta", marker)
				}
				idx = i
			}
		}
		if idx < 0 {
			return nil, fmt.Errorf("langar %q topilmadi", marker)
		}
		indent := lines[idx][:len(lines[idx])-len(strings.TrimLeft(lines[idx], "\t "))]
		var add []string
		for _, l := range strings.Split(strings.TrimRight(inserts[k], "\n"), "\n") {
			if l == "" {
				add = append(add, "")
			} else {
				add = append(add, indent+l)
			}
		}
		lines = append(lines[:idx], append(add, lines[idx:]...)...)
	}
	return []byte(strings.Join(lines, "\n")), nil
}

func nextMigration(dir string) (int, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return 0, err
	}
	maxN := 0
	for _, e := range entries {
		n, err := strconv.Atoi(strings.SplitN(e.Name(), "_", 2)[0])
		if err == nil && n > maxN {
			maxN = n
		}
	}
	if maxN == 0 {
		return 0, errors.New("migratsiyalar topilmadi")
	}
	return maxN + 1, nil
}

// apply — fayllarni yozadi. Biror yozuv xato bo'lsa, shu chaqiruvda
// yozilganlar qaytariladi (yangi fayllar o'chiriladi, o'zgarganlar tiklanadi).
func apply(changes []change) error {
	type undo struct {
		path string
		old  []byte // nil = yangi fayl edi
	}
	var done []undo
	rollback := func() {
		for i := len(done) - 1; i >= 0; i-- {
			u := done[i]
			if u.old == nil {
				_ = os.Remove(u.path)
			} else {
				_ = os.WriteFile(u.path, u.old, 0o644)
			}
		}
	}
	for _, c := range changes {
		var old []byte
		if c.create {
			if _, err := os.Stat(c.path); err == nil {
				rollback()
				return fmt.Errorf("fayl paydo bo'lib qoldi: %s", c.path)
			}
		} else {
			b, err := os.ReadFile(c.path)
			if err != nil {
				rollback()
				return err
			}
			old = b
		}
		if err := os.MkdirAll(filepath.Dir(c.path), 0o755); err != nil {
			rollback()
			return err
		}
		if err := os.WriteFile(c.path, c.content, 0o644); err != nil {
			rollback()
			return err
		}
		done = append(done, undo{c.path, old})
	}
	return nil
}
