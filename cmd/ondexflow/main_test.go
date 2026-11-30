package main

import (
	"archive/zip"
	"os"
	"path/filepath"
	"testing"
)

func writeZip(t *testing.T, path string, files map[string]string) {
	t.Helper()
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	w := zip.NewWriter(f)
	for name, body := range files {
		fw, err := w.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := fw.Write([]byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
}

// OnDexPro Play Market orqali (AAB) tarqatiladi (Plane 541): AAB ichidagi
// `base/` prefiksi olib tashlanib, APK bilan bir xil tekshiruvlar ishlaydi.
func TestReadAPKAcceptsAAB(t *testing.T) {
	dir := t.TempDir()
	yaml := "app_id: 9bd4a0e1\nbase_url: https://api.ondex.uz/flow\npatch_public_key: PUB\n"
	aab := filepath.Join(dir, "app.aab")
	writeZip(t, aab, map[string]string{
		"base/lib/arm64-v8a/libapp.so":              "LIBAPP",
		"base/assets/flutter_assets/shorebird.yaml": yaml,
		"base/dex/classes.dex":                      "DEX",
		"base/manifest/AndroidManifest.xml":         "MANIFEST",
		"BUNDLE-METADATA/com.android.tools/x.pb":    "META",
		"BundleConfig.pb":                           "CFG",
		"META-INF/UPLOAD.RSA":                       "SIG",
	})
	info, err := readAPK(aab)
	if err != nil {
		t.Fatal(err)
	}
	if string(info.libapps["aarch64"]) != "LIBAPP" {
		t.Fatalf("libapp topilmadi: %v", info.libapps)
	}
	if info.yaml["app_id"] != "9bd4a0e1" {
		t.Fatalf("shorebird.yaml: %v", info.yaml)
	}
	if err := checkFlowBuild(info, "PUB", "https://api.ondex.uz"); err != nil {
		t.Fatal(err)
	}
	for name := range info.entries {
		if name == "BundleConfig.pb" || filepath.Dir(name) == "META-INF" || len(name) > 5 && name[:5] == "base/" {
			t.Fatalf("solishtirishga kirmasligi kerak: %s", name)
		}
	}
	if _, ok := info.entries["dex/classes.dex"]; !ok {
		t.Fatalf("modul fayllari prefikssiz bo'lishi kerak: %v", info.entries)
	}

	// APK o'zgarishsiz ishlaydi.
	apk := filepath.Join(dir, "app.apk")
	writeZip(t, apk, map[string]string{"lib/arm64-v8a/libapp.so": "LIBAPP", "META-INF/CERT.RSA": "SIG", "classes.dex": "DEX"})
	info, err = readAPK(apk)
	if err != nil || string(info.libapps["aarch64"]) != "LIBAPP" {
		t.Fatalf("apk: %v %v", info, err)
	}
	if _, ok := info.entries["META-INF/CERT.RSA"]; ok {
		t.Fatal("imzo solishtirilmasligi kerak")
	}
}
