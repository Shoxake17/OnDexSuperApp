package main

import (
	"archive/zip"
	"os"
	"path/filepath"
	"testing"
)

func writePanelZip(t *testing.T, names ...string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "p.zip")
	f, err := os.Create(p)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(f)
	for _, n := range names {
		w, err := zw.Create(n)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = w.Write([]byte("x"))
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	_ = f.Close()
	return p
}

// FF-5: faqat haqiqiy panel zip'i joylanadi (ildizda exe + data/app.so);
// Windows zip'idagi teskari chiziq ham tanilishi kerak.
func TestCheckPanelZip(t *testing.T) {
	if err := checkPanelZip(writePanelZip(t, "chust_admin.exe", `data\app.so`), "chust_admin.exe"); err != nil {
		t.Fatalf("to'g'ri zip rad etildi: %v", err)
	}
	if err := checkPanelZip(writePanelZip(t, "chust_restaurant.exe", "data/app.so"), "chust_admin.exe"); err == nil {
		t.Fatal("boshqa panel zip'i qabul qilindi")
	}
	if err := checkPanelZip(writePanelZip(t, "chust_admin.exe"), "chust_admin.exe"); err == nil {
		t.Fatal("app.so'siz zip qabul qilindi")
	}
}

func TestPublishPanelReleaseRejectsBadSignature(t *testing.T) {
	p := writePanelZip(t, "chust_admin.exe", "data/app.so")
	z := filepath.Join(filepath.Dir(p), "a.zip")
	if err := os.Rename(p, z); err != nil {
		t.Fatal(err)
	}
	if err := publishPanelRelease(z, "0.1.0+1", "admin-win", "AAAA"); err == nil {
		t.Fatal("noto'g'ri imzo bilan joylashga ruxsat berildi")
	}
	if err := publishPanelRelease(z, "0.1.0+1", "android", ""); err == nil {
		t.Fatal("panel bo'lmagan kanal qabul qilindi")
	}
}
