package main

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"chustapp/internal/kit/panelupdate"
	"chustapp/internal/modules/media/images"
)

// ┌─ WINDOWS PANEL YANGILANISHI (FF-5, ONDEXECOSY-547) ───────────────┐
// Admin va Restoran panellari Windows'da zip'dan ishlaydi. Avval har
// yangi versiya qo'lda tarqatilardi va eski .exe'lar oylab ishlab
// qolardi (eski Admin 24 soatda 3972 ta 401). Endi panel o'zi
// `releases/<kanal>/latest.json` ni tekshiradi, yangisini yuklab,
// IMZOSINI tekshirib, o'rnatadi (`ondex_support/panel_updater.dart`).
//
//	r2upload -env ~/ondex/.env -channel admin-win -release-version 0.1.17+17 \
//	         -signature <panelsign chiqargan imzo> -panel-release OnDex-Admin-0.1.17_17-win-x64.zip
//
// Imzo lokal kompyuterda (`cmd/panelsign`) qo'yiladi; bu yerda faqat
// tekshiriladi - noto'g'ri imzoli zip joylanmaydi (panellar uni baribir
// rad etardi).
// └───────────────────────────────────────────────────────────────────┘

const maxPanelZipBytes = 300 << 20

// panelManifest — `releases/<kanal>/latest.json`.
type panelManifest struct {
	Version     string `json:"version"`
	Build       int    `json:"build"`
	URL         string `json:"url"`
	SizeBytes   int64  `json:"size_bytes"`
	SHA256      string `json:"sha256"`
	Signature   string `json:"signature"`
	PublishedAt string `json:"published_at"`
}

// checkPanelZip — zip ildizida kanal exe'si va `data/app.so` bor.
func checkPanelZip(path, exe string) error {
	zr, err := zip.OpenReader(path)
	if err != nil {
		return fmt.Errorf("zip ochilmadi: %w", err)
	}
	defer zr.Close()
	var hasExe, hasApp bool
	for _, f := range zr.File {
		name := strings.ReplaceAll(f.Name, `\`, "/")
		switch {
		case strings.EqualFold(name, exe):
			hasExe = true
		case strings.EqualFold(name, "data/app.so"):
			hasApp = true
		}
	}
	if !hasExe || !hasApp {
		return fmt.Errorf("panel zip emas: ildizda %s yoki data/app.so yo'q", exe)
	}
	return nil
}

func publishPanelRelease(zipPath, version, channel, signature string) error {
	exe, ok := panelupdate.Channels[channel]
	if !ok {
		return fmt.Errorf("panel kanali admin-win yoki restoran-win bo'lishi kerak, %q emas", channel)
	}
	if !strings.EqualFold(filepath.Ext(zipPath), ".zip") {
		return errors.New("fayl .zip bo'lishi kerak")
	}
	semver, build, err := parseReleaseVersion(version)
	if err != nil {
		return fmt.Errorf("-release-version majburiy: %w", err)
	}
	info, err := os.Stat(zipPath)
	if err != nil {
		return err
	}
	if info.Size() <= 0 || info.Size() > maxPanelZipBytes {
		return fmt.Errorf("zip hajmi g'alati: %d bayt", info.Size())
	}
	if err := checkPanelZip(zipPath, exe); err != nil {
		return err
	}
	digest, err := fileSHA256(zipPath)
	if err != nil {
		return err
	}
	if !panelupdate.Verify(channel, fmt.Sprintf("%s+%d", semver, build), digest, strings.TrimSpace(signature)) {
		return errors.New("imzo noto'g'ri yoki yo'q (-signature): panelsign bilan shu zip va versiyaga imzolang")
	}

	if err := checkReleaseTarget(os.Getenv("R2_PUBLIC_URL")); err != nil {
		return err
	}
	store, err := newStore()
	if err != nil {
		return fmt.Errorf("R2 sozlanmadi: %w", err)
	}
	f, err := os.Open(zipPath) //nolint:gosec // yuqorida tekshirilgan fayl
	if err != nil {
		return err
	}
	defer f.Close()

	prefix := "releases/" + channel + "/"
	key := fmt.Sprintf("%sondex-%s-%s-%d.zip", prefix, channel, semver, build)
	fmt.Printf("Yuklanmoqda: %s → %s (%.1f MB)\n", zipPath, key, float64(info.Size())/(1<<20))
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
	defer cancel()
	url, err := store.UploadWithOptions(ctx, key, f, info.Size(), images.UploadOptions{
		ContentType:        "application/zip",
		ContentDisposition: fmt.Sprintf(`attachment; filename="ondex-%s-%s.zip"`, channel, semver),
		CacheControl:       "public, max-age=31536000, immutable",
	})
	if err != nil {
		return fmt.Errorf("zip yuklanmadi: %w", err)
	}
	body, err := json.MarshalIndent(panelManifest{
		Version: semver, Build: build, URL: url, SizeBytes: info.Size(), SHA256: digest,
		Signature: strings.TrimSpace(signature), PublishedAt: time.Now().UTC().Format(time.RFC3339),
	}, "", "  ")
	if err != nil {
		return err
	}
	// Manifest zip'dan KEYIN: yarim yo'lda uzilsa panellar eskisida qoladi.
	if _, err := store.UploadWithOptions(ctx, prefix+"latest.json", bytes.NewReader(body), int64(len(body)), images.UploadOptions{
		ContentType:  "application/json",
		CacheControl: "public, max-age=60",
	}); err != nil {
		return fmt.Errorf("manifest yozilmadi (zip joylandi, panellar uni ko'rmaydi): %w", err)
	}
	fmt.Println("\nPanel relizi joylandi.")
	fmt.Println("Versiya :", semver, "build", build)
	fmt.Println("URL     :", url)
	fmt.Println("SHA-256 :", digest)
	fmt.Println("Panellar keyingi tekshiruvda (ochilishda yoki 6 soatda) yangilanishni taklif qiladi.")
	return nil
}
