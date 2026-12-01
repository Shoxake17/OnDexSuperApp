// Package repo — testlar uchun repozitoriy ildizini topish.
//
// Ba'zi testlar Go kodini boshqa qatlamlar bilan solishtiradi (Dart, web,
// migratsiya, compose). Avval ular `../../apps/...` kabi qattiq nisbiy yo'l
// ishlatardi va paket ko'chirilganda (modulli monolit, MM-1) jim buzilardi.
// Endi ildiz `go.mod` bo'yicha topiladi - paket chuqurligiga bog'liq emas.
package repo

import (
	"errors"
	"os"
	"path/filepath"
)

// Root — joriy papkadan yuqoriga qarab `go.mod` bor birinchi papka.
func Root() (string, error) {
	dir, err := os.Getwd()
	if err != nil {
		return "", err
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir, nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", errors.New("go.mod topilmadi")
		}
		dir = parent
	}
}

// Path — ildizga nisbatan yo'l; topilmasa panika (faqat testlarda).
func Path(parts ...string) string {
	root, err := Root()
	if err != nil {
		panic(err)
	}
	return filepath.Join(append([]string{root}, parts...)...)
}
