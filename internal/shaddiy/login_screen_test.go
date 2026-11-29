package shaddiy

import (
	"os"
	"testing"
)

// Haqiqiy telefonda (2026-11-29) olingan OnDexGO kirish ekrani: maydon
// nomi `hint` da, matnida tayyor "+998", yagona tugma — Telegram.
// Avval Shaddiy maydonni tanimay "test" yozardi va Telegram tugmasini
// "Juda ko'p urinish" bo'lguncha bosardi.
func TestRealOnDexGOLoginScreen(t *testing.T) {
	raw, err := os.ReadFile("testdata/ondexgo_login.xml")
	if err != nil {
		t.Fatal(err)
	}
	s, err := ParseScreen(raw)
	if err != nil {
		t.Fatal(err)
	}
	f, kind := loginField(s)
	if kind != "telefon" || f.Label != "Telefon raqam" || f.Text != "+998" {
		t.Fatalf("telefon maydoni topilmadi: %q %+v", kind, f)
	}
	if got := phoneSuffix("+998000000102", f.Text); got != "000000102" {
		t.Fatalf("prefiks qayta yozildi: %q", got)
	}
	if DefaultFill(f.Label) != "" {
		t.Fatal("telefon maydoniga sinov qiymati yozilmasligi kerak")
	}
	btn, ok := continueButton(s)
	if !ok || btn.Label != "Telegram orqali kod olish" {
		t.Fatalf("yagona tugma tanlanmadi: %+v %v", btn, ok)
	}
}

// Boshqa tugma bo'lsa Telegram tanlanmaydi; passkey hech qachon.
func TestContinueButtonPrefersNonTelegram(t *testing.T) {
	s := &Screen{Elements: []Element{
		{Label: "Passkey bilan kirish", Clickable: true},
		{Label: "Telegram orqali kod olish", Clickable: true},
		{Label: "Kod olish", Clickable: true},
	}}
	if b, _ := continueButton(s); b.Label != "Kod olish" {
		t.Fatalf("%q", b.Label)
	}
	s.Elements = s.Elements[:1]
	if _, ok := continueButton(s); ok {
		t.Fatal("passkey tanlanmasligi kerak")
	}
}
