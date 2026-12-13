package panelupdate

import (
	"os"
	"regexp"
	"testing"

	"chustapp/internal/kit/repo"
)

// Ochiq kalit Go va Dart'da AYNAN bir xil bo'lishi shart: farq qilsa
// panellar har yangilanishni "imzo noto'g'ri" deb rad etadi (yoki aksincha,
// joylovchi tekshirgan kalit panellarnikidan boshqa bo'lardi).
func TestPublicKeyMatchesDart(t *testing.T) {
	for _, f := range [][]string{
		{"packages", "ondex_support", "lib", "src", "panel_update_key.dart"},
		{"packages", "ondex_core", "lib", "src", "app_update", "app_update_key.dart"},
	} {
		b, err := os.ReadFile(repo.Path(f...))
		if err != nil {
			t.Fatal(err)
		}
		m := regexp.MustCompile(`k(?:Panel|App)UpdatePublicKey\s*=\s*'([^']+)'`).FindSubmatch(b)
		if m == nil {
			t.Fatalf("%s: ochiq kalit topilmadi", f[len(f)-1])
		}
		if string(m[1]) != PublicKeyB64 {
			t.Fatalf("%s: Dart kaliti %q, Go kaliti %q - bir xil emas", f[len(f)-1], m[1], PublicKeyB64)
		}
	}
}

// Xabar shakli Dart'dagi `AppUpdater.signedMessage` bilan bir xil (Dart
// testida xuddi shu satr bor).
func TestAppMessage(t *testing.T) {
	good := "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	msg, err := AppMessage("ondexgo", "0.1.9+9", good, 8)
	if err != nil || string(msg) != "ondex-app-update/v1\nondexgo\n0.1.9+9\n"+good+"\n8" {
		t.Fatalf("%q %v", msg, err)
	}
	for name, c := range map[string]struct {
		ch, v string
		min   int
	}{
		"panel kanali":      {"admin-win", "0.1.9+9", 0},
		"min_build > build": {"ondexgo", "0.1.9+9", 10},
		"manfiy min_build":  {"ondexgo", "0.1.9+9", -1},
		"versiya":           {"ondexgo", "0.1.9", 0},
	} {
		if _, err := AppMessage(c.ch, c.v, good, c.min); err == nil {
			t.Errorf("%s: xato kutilgan", name)
		}
	}
	if VerifyApp("ondexgo", "0.1.9+9", good, 0, "AAAA") {
		t.Fatal("soxta imzo qabul qilindi")
	}
}

func TestMessageRejectsBadInput(t *testing.T) {
	good := "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	if _, err := Message("admin-win", "0.1.17+17", good); err != nil {
		t.Fatal(err)
	}
	for name, c := range map[string][3]string{
		"kanal":       {"android", "0.1.17+17", good},
		"versiya":     {"admin-win", "0.1.17", good},
		"sha":         {"admin-win", "0.1.17+17", "abc"},
		"kanal bo'sh": {"", "0.1.17+17", good},
	} {
		if _, err := Message(c[0], c[1], c[2]); err == nil {
			t.Errorf("%s: xato kutilgan", name)
		}
	}
	if Verify("admin-win", "0.1.17+17", good, "AAAA") {
		t.Fatal("soxta imzo qabul qilindi")
	}
}
