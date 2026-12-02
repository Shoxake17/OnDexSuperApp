// Command panelsign — Windows panel yangilanishlarini imzolash (FF-5,
// ONDEXECOSY-547).
//
// ┌─ NEGA IMZO, SHA-256 YETARLI EMASMI ───────────────────────────────┐
// Panel yangilanishni cdn.ondex.uz dagi manifestdan oladi va zip'ni
// o'rnatadi - ya'ni restoran/admin kompyuterida kod ishga tushadi.
// Manifestdagi SHA-256 faqat "yuklash buzilmadi" deydi: R2 kaliti yoki
// CDN buzilsa, hujumchi zip'ni HAM, xeshni HAM almashtira oladi. Shuning
// uchun xesh Ed25519 bilan imzolanadi, ochiq kalit esa panel ichida
// (`packages/ondex_support/lib/src/panel_update_key.dart`). Yopiq kalit
// FAQAT shu kompyuterda (%USERPROFILE%\.ondexflow\keys), serverda yo'q.
// └───────────────────────────────────────────────────────────────────┘
//
//	go run ./cmd/panelsign -keygen
//	go run ./cmd/panelsign -channel admin-win -version 0.1.17+17 -zip F:\OndexProd\arxiv\OnDex-Admin-0.1.17_17-win-x64.zip
package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"chustapp/internal/kit/panelupdate"
)

func main() {
	home, _ := os.UserHomeDir()
	keyPath := flag.String("key", filepath.Join(home, ".ondexflow", "keys", "panels_ed25519.key"), "yopiq kalit fayli")
	keygen := flag.Bool("keygen", false, "yangi kalit juftligini yaratish (mavjud bo'lsa ustidan yozmaydi)")
	channel := flag.String("channel", "", "admin-win yoki restoran-win")
	version := flag.String("version", "", "X.Y.Z+N")
	zipPath := flag.String("zip", "", "panel zip fayli")
	flag.Parse()

	if err := run(*keyPath, *keygen, *channel, *version, *zipPath); err != nil {
		fmt.Fprintln(os.Stderr, "XATO:", err)
		os.Exit(1)
	}
}

func run(keyPath string, keygen bool, channel, version, zipPath string) error {
	if keygen {
		if _, err := os.Stat(keyPath); err == nil {
			return fmt.Errorf("%s allaqachon bor - ustidan yozilmaydi (eski panellar yangi kalitni tanimaydi)", keyPath)
		}
		pub, priv, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			return err
		}
		if err := os.MkdirAll(filepath.Dir(keyPath), 0o700); err != nil {
			return err
		}
		if err := os.WriteFile(keyPath, []byte(hex.EncodeToString(priv.Seed())), 0o600); err != nil {
			return err
		}
		fmt.Println("Yopiq kalit:", keyPath, "(zaxira nusxasini oflayn saqlang)")
		fmt.Println("Ochiq kalit (base64):", base64.StdEncoding.EncodeToString(pub))
		return nil
	}

	if channel == "" || version == "" || zipPath == "" {
		return errors.New("-channel, -version va -zip kerak")
	}
	raw, err := os.ReadFile(keyPath) //nolint:gosec // ishlab chiquvchining o'z kaliti
	if err != nil {
		return fmt.Errorf("kalit o'qilmadi: %w", err)
	}
	seed, err := hex.DecodeString(strings.TrimSpace(string(raw)))
	if err != nil || len(seed) != ed25519.SeedSize {
		return errors.New("kalit fayli buzilgan")
	}
	priv := ed25519.NewKeyFromSeed(seed)

	f, err := os.Open(zipPath) //nolint:gosec // ishlab chiquvchi bergan fayl
	if err != nil {
		return err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return err
	}
	digest := hex.EncodeToString(h.Sum(nil))

	msg, err := panelupdate.Message(channel, version, digest)
	if err != nil {
		return err
	}
	sig := ed25519.Sign(priv, msg)
	if !panelupdate.Verify(channel, version, digest, base64.StdEncoding.EncodeToString(sig)) {
		return errors.New("imzo panelga joylangan ochiq kalit bilan mos emas - kalit almashganmi?")
	}
	fmt.Println("SHA-256 :", digest)
	fmt.Println("Imzo    :", base64.StdEncoding.EncodeToString(sig))
	return nil
}
