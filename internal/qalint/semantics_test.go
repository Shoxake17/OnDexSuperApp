// Package qalint — Shaddiy QA agenti uchun ilova kodidagi qoidalar
// (ONDEXECOSY-511).
//
// Shaddiy ilovani ekrandagi tugma NOMLARI orqali boshqaradi (Android
// accessibility daraxti, Flutter web semantics). Matnli tugmaning nomi
// matnidan keladi; faqat belgili (ikonka) tugmaning nomi yo'q — agent uni
// "nima ekan" deb bilmaydi va yangi funksiyani o'zi sinay olmaydi. Shu
// test har bir IconButton / FloatingActionButton'da `tooltip:` (yoki
// semanticsLabel / Text) bo'lishini talab qiladi. Yangi nomsiz tugma —
// CI qizil.
package qalint

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// Faqat tugma konstruktorlari (`IconButton.styleFrom` — uslub, tugma emas).
var buttonStart = regexp.MustCompile(`\b(IconButton(\.(filled|filledTonal|outlined))?|FloatingActionButton(\.(small|large|extended))?)\(`)

// callBlock — `open` dagi `(` dan mos `)` gacha.
func callBlock(src string, open int) string {
	depth := 0
	for j := open; j < len(src); j++ {
		switch src[j] {
		case '(':
			depth++
		case ')':
			depth--
			if depth == 0 {
				return src[open : j+1]
			}
		}
	}
	return src[open:]
}

func named(block string) bool {
	return strings.Contains(block, "tooltip:") || strings.Contains(block, "semanticsLabel") ||
		strings.Contains(block, "Text(") || strings.Contains(block, "label:")
}

func TestEveryIconButtonHasName(t *testing.T) {
	roots, _ := filepath.Glob(filepath.Join("..", "..", "apps", "*", "lib"))
	pkgs, _ := filepath.Glob(filepath.Join("..", "..", "packages", "*", "lib"))
	roots = append(roots, pkgs...)
	if len(roots) < 5 {
		t.Fatalf("ilova papkalari topilmadi: %v", roots)
	}
	checked := 0
	for _, root := range roots {
		err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(p, ".dart") || strings.HasSuffix(p, ".g.dart") {
				return err
			}
			b, err := os.ReadFile(p) //nolint:gosec // repo ichidagi manba fayllar
			if err != nil {
				return err
			}
			src := string(b)
			for _, m := range buttonStart.FindAllStringIndex(src, -1) {
				checked++
				if !named(callBlock(src, m[1]-1)) {
					line := strings.Count(src[:m[0]], "\n") + 1
					t.Errorf("%s:%d — nomsiz tugma: `tooltip: '...'` qo'shing (Shaddiy QA uni taniy olmaydi)", p, line)
				}
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	if checked < 50 {
		t.Fatalf("faqat %d ta tugma tekshirildi — skaner buzilganga o'xshaydi", checked)
	}
}
