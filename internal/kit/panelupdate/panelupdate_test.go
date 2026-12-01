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
	b, err := os.ReadFile(repo.Path("packages", "ondex_support", "lib", "src", "panel_update_key.dart"))
	if err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile(`kPanelUpdatePublicKey\s*=\s*'([^']+)'`).FindSubmatch(b)
	if m == nil {
		t.Fatal("Dart faylida kPanelUpdatePublicKey topilmadi")
	}
	if string(m[1]) != PublicKeyB64 {
		t.Fatalf("Dart kaliti %q, Go kaliti %q - bir xil emas", m[1], PublicKeyB64)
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
