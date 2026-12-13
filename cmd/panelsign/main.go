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
//	go run ./cmd/panelsign -channel ondexgo -version 0.1.9+9 -zip F:\OndexProd\apk\courier_app-0.1.9_9.apk [-min-build 9]
//
// Mobil ilova (android, ondexgo, ondexpro) APK'si ham shu kalit bilan, lekin
// boshqa xabar shaklida imzolanadi (`panelupdate.AppMessage`, ONDEXECOSY-663).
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
	zipPath := flag.String("zip", "", "panel zip yoki ilova APK fayli")
	minBuild := flag.Int("min-build", 0, "faqat APK: shundan eski build'lar MAJBURIY yangilanadi (0 - majburiy emas)")
	flag.Parse()

	if err := run(*keyPath, *keygen, *channel, *version, *zipPath, *minBuild); err != nil {
		fmt.Fprintln(os.Stderr, "XATO:", err)
		os.Exit(1)
	}
}

func run(keyPath string, keygen bool, channel, version, zipPath string, minBuild int) error {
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

	isApp := panelupdate.APKChannels[channel]
	var msg []byte
	if isApp {
		msg, err = panelupdate.AppMessage(channel, version, digest, minBuild)
	} else {
		if minBuild != 0 {
			return errors.New("-min-build faqat APK kanallari uchun")
		}
		msg, err = panelupdate.Message(channel, version, digest)
	}
	if err != nil {
		return err
	}
	sig := base64.StdEncoding.EncodeToString(ed25519.Sign(priv, msg))
	ok := panelupdate.Verify(channel, version, digest, sig)
	if isApp {
		ok = panelupdate.VerifyApp(channel, version, digest, minBuild, sig)
	}
	if !ok {
		return errors.New("imzo ilovalarga joylangan ochiq kalit bilan mos emas - kalit almashganmi?")
	}
	fmt.Println("SHA-256 :", digest)
	if isApp {
		fmt.Println("MinBuild:", minBuild)
	}
	fmt.Println("Imzo    :", sig)
	return nil
}
