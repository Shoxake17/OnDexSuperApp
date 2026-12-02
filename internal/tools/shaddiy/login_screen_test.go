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

func screenFrom(t *testing.T, name string) *Screen {
	t.Helper()
	raw, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	s, err := ParseScreen(raw)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// OnDex (mijoz): telefon + parol BIR ekranda, "+998" maydondan tashqarida —
// ikkalasi ham topiladi, telefonga 9 raqam yoziladi, tugma "Kirish" (passkey emas).
func TestRealOnDexLoginScreen(t *testing.T) {
	s := screenFrom(t, "ondex_login.xml")
	f := loginFields(s)
	if len(f) != 2 || f[0].kind != "telefon" || f[1].kind != "parol" {
		t.Fatalf("maydonlar: %+v", f)
	}
	if got := phoneInput("+998000000101", f[0].el); got != "000000101" {
		t.Fatalf("telefon: %q", got)
	}
	if b, ok := continueButton(s); !ok || b.Label != "Kirish" {
		t.Fatalf("tugma: %+v", b)
	}
}

// OnDexGO: Telegram 409 dan keyin — "SMS kod" (QA qutisi), raqam endi matn.
func TestRealOnDexGOCodeScreen(t *testing.T) {
	s := screenFrom(t, "ondexgo_code.xml")
	f := loginFields(s)
	if len(f) != 1 || f[0].kind != "otp" {
		t.Fatalf("maydonlar: %+v", f)
	}
	if b, ok := continueButton(s); !ok || b.Label != "Kirish" {
		t.Fatalf("tugma: %+v", b)
	}
}

// OnDex web (Chrome): nomsiz <input>, yonida "+998" — telefon, 9 raqam.
func TestRealOnDexWebLogin(t *testing.T) {
	s := screenFrom(t, "web_ondex_login.xml")
	f := loginFields(s)
	if len(f) != 1 || f[0].kind != "telefon" {
		t.Fatalf("maydonlar: %+v", f)
	}
	if got := phoneInput("+998000000101", f[0].el); got != "000000101" {
		t.Fatalf("telefon: %q", got)
	}
	// "Davom etish" raqam kiritilguncha o'chiq — "Parol bilan kirish"
	// (usul almashtirgich) tanlanmasligi SHART.
	if b, ok := continueButton(s); ok && b.Label != "Davom etish" {
		t.Fatalf("tugma: %+v", b)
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
