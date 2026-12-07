package main

import (
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestInsertAtAnchors(t *testing.T) {
	src := "package x\n\nfunc f() {\n\ta()\n\t// newmodule:routes\n}\n"
	out, err := insertAtAnchors([]byte(src), map[string]string{"routes": "b()\nc()"})
	if err != nil {
		t.Fatal(err)
	}
	want := "package x\n\nfunc f() {\n\ta()\n\tb()\n\tc()\n\t// newmodule:routes\n}\n"
	if string(out) != want {
		t.Fatalf("natija:\n%s\nkutilgan:\n%s", out, want)
	}
	// Langar qoladi — ikkinchi modul ham qo'shila oladi.
	if !strings.Contains(string(out), "// newmodule:routes") {
		t.Fatal("langar saqlanishi kerak")
	}
	if _, err := insertAtAnchors([]byte(src), map[string]string{"yoq": "x"}); err == nil {
		t.Fatal("yo'q langar — xato bo'lishi kerak")
	}
	dup := src + "// newmodule:routes\n"
	if _, err := insertAtAnchors([]byte(dup), map[string]string{"routes": "x"}); err == nil {
		t.Fatal("ikki marta langar — xato bo'lishi kerak")
	}
}

func repoRoot(t *testing.T) string {
	t.Helper()
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	return root
}

func TestPlanRejectsBadInput(t *testing.T) {
	root := repoRoot(t)
	cases := []struct{ name, title, plane string }{
		{"Ab", "x", "ONDEXECOSY-1"},
		{"ab", "x", "ONDEXECOSY-1"},       // juda qisqa
		{"func", "x", "ONDEXECOSY-1"},     // Go kalit so'zi
		{"kit", "x", "ONDEXECOSY-1"},      // zaxira
		{"flags", "x", "ONDEXECOSY-1"},    // mavjud modul
		{"newmod", "", "ONDEXECOSY-1"},    // sarlavhasiz
		{"newmod", "a`b", "ONDEXECOSY-1"}, // xavfli belgi
		{"newmod", "ok", "PLANE-1"},       // Plane formati
		{"new_mod", "ok", "ONDEXECOSY-1"}, // pastki chiziq
	}
	for _, c := range cases {
		if _, err := plan(root, c.name, c.title, c.plane); err == nil {
			t.Errorf("%+v: rad etilishi kerak edi", c)
		}
	}
}

// Haqiqiy repoga qarshi rejalashtirish: hech narsa YOZILMAYDI, lekin
// shablonlar render bo'ladi, Go fayllar parse bo'ladi, langarlar topiladi.
func TestPlanAgainstRealRepoWritesNothing(t *testing.T) {
	root := repoRoot(t)
	changes, err := plan(root, "zzdemo", "Sinov moduli", "ONDEXECOSY-608")
	if err != nil {
		t.Fatal(err)
	}
	if len(changes) != 11 {
		t.Fatalf("%d ta o'zgarish, kutilgan 11 (8 yangi + 3 ulash)", len(changes))
	}
	fset := token.NewFileSet()
	for _, c := range changes {
		if strings.HasSuffix(c.path, ".go") {
			if _, err := parser.ParseFile(fset, c.path, c.content, 0); err != nil {
				t.Errorf("%s parse bo'lmadi: %v", c.path, err)
			}
		}
		if c.create {
			if _, err := os.Stat(c.path); err == nil {
				t.Errorf("reja mavjud faylni yaratmoqchi: %s", c.path)
			}
		} else if !strings.Contains(string(c.content), "zzdemo") {
			t.Errorf("%s ga ulash qo'shilmagan", c.path)
		}
	}
	if _, err := os.Stat(filepath.Join(root, "internal", "modules", "zzdemo")); err == nil {
		t.Fatal("plan() diskka yozmasligi kerak")
	}
}
