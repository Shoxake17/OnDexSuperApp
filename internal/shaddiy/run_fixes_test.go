package shaddiy

import (
	"context"
	"strings"
	"testing"
	"time"
)

// 2026-11-30 jonli yugurishidan: `uiautomator` ning o'z yiqilishi OnDexGO
// xatosi deb hisoblanmaydi; ilovaning o'z xatolari (tirik va yiqilgan) — ha.
func TestFilterErrorsOnlyOwnProcess(t *testing.T) {
	log := strings.Join([]string{
		"11-30 00:59:30.307 E/AndroidRuntime(23256): FATAL EXCEPTION: UiAutomation",
		"11-30 00:59:30.307 E/AndroidRuntime(23256): java.lang.RuntimeException: Bad file descriptor",
		"11-30 00:59:31.000 E/flutter (  100): [ERROR] Null check operator used on a null value",
		"11-30 00:59:32.000 E/flutter ( 4242): boshqa Flutter ilova xatosi",
		"11-30 00:59:33.000 E/AndroidRuntime( 2000): FATAL EXCEPTION: main",
		"11-30 00:59:33.000 E/AndroidRuntime( 2000): Process: com.ondex.courier, PID: 2000",
	}, "\n")
	got := filterErrors(log, "com.ondex.courier", []string{"100"})
	joined := strings.Join(got, "\n")
	if strings.Contains(joined, "UiAutomation") || strings.Contains(joined, "boshqa Flutter") {
		t.Fatalf("begona jarayon xatosi olindi:\n%s", joined)
	}
	if !strings.Contains(joined, "Null check") || !strings.Contains(joined, "FATAL EXCEPTION: main") {
		t.Fatalf("ilovaning o'z xatosi tushib qoldi:\n%s", joined)
	}
	if filterErrors(log, "com.ondex.courier", nil) == nil {
		t.Fatal("yiqilgan ilova (pidof bo'sh) xatosi Process: qatoridan topilishi kerak")
	}
}

// permFake — ilova ochilganda avval tizim ruxsat oynasi chiqadi.
type permFake struct {
	*fakeApp
	pending bool
	denied  bool
}

func (p *permFake) Dump(ctx context.Context) (*Screen, error) {
	if !p.pending {
		return p.fakeApp.Dump(ctx)
	}
	id := "com.android.permissioncontroller:id/"
	return &Screen{Package: "com.android.permissioncontroller", Elements: []Element{
		{Label: "Разрешить приложению OnDexGO доступ к данным о местоположении устройства?", Clickable: true, Bounds: Rect{0, 5000, 100, 5090}},
		{Label: "При использовании приложения", ID: id + "permission_allow_foreground_only_button", Clickable: true, Bounds: Rect{0, 5100, 100, 5190}},
		{Label: "Запретить", ID: id + "permission_deny_button", Clickable: true, Bounds: Rect{0, 5200, 100, 5290}},
	}}, nil
}

func (p *permFake) Tap(ctx context.Context, x, y int) error {
	if p.pending {
		switch {
		case y >= 5100 && y < 5190:
			p.pending = false
		case y >= 5200:
			p.pending, p.denied = false, true
		}
		return nil
	}
	return p.fakeApp.Tap(ctx, x, y)
}

func TestPermissionDialogAllowedNotExplored(t *testing.T) {
	f := &permFake{fakeApp: &fakeApp{
		screens: map[string][]string{"bosh": {"Xarita", "Profil"}, "profil": {"Ommaviy oferta"}, "xarita": {}},
		links:   map[string]string{"bosh|Profil": "profil", "bosh|Xarita": "xarita"},
	}, pending: true}
	var steps []Step
	x := &Explorer{Dev: f, App: App{Name: "GO", Package: "com.ondex.test"}, Pace: time.Millisecond,
		Control: NewControl(), Deny: DefaultDeny, OnStep: func(s Step) { steps = append(steps, s) }}
	if err := x.Run(context.Background()); err != nil {
		t.Fatal(err)
	}
	if f.denied {
		t.Fatal("ruxsat rad etildi")
	}
	tapped := strings.Join(f.taps, ",")
	for _, want := range []string{"Xarita", "Profil", "Ommaviy oferta"} {
		if !strings.Contains(tapped, want) {
			t.Errorf("%q bosilmadi: %s", want, tapped)
		}
	}
	for _, s := range steps {
		if s.Action == "yo'l" || strings.Contains(s.Target, "Разрешить") {
			t.Fatalf("ruxsat oynasi ilova ekrani sifatida aylanildi: %+v", s)
		}
	}
}

// Yo'l topilmasa (qayta ochilganda boshqa ekran) — bo'lim tashlanadi, eski
// koordinatalar begona ekranda bosilmaydi.
func TestLostPathAbandonsScreen(t *testing.T) {
	f := &fakeApp{
		screens: map[string][]string{"bosh": {"Menyu"}, "menyu": {"Ichki", "Ikkinchi"}, "ichki": {"Chuqur"}, "chuqur": {}},
		links:   map[string]string{"bosh|Menyu": "menyu", "menyu|Ichki": "ichki", "ichki|Chuqur": "chuqur"},
	}
	// "Ichki" ekranidan BACK ishlamaydi va qayta ochilganda "Menyu" yo'q bo'ladi.
	stuck := &stuckFake{fakeApp: f}
	x := &Explorer{Dev: stuck, App: App{Name: "T", Package: "com.ondex.test"}, Pace: time.Millisecond,
		Control: NewControl(), Deny: DefaultDeny}
	if err := x.Run(context.Background()); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(strings.Join(f.taps, ","), "Ikkinchi") {
		t.Fatal("yo'qolgan ekranning tugmasi begona ekranda bosildi")
	}
}

type stuckFake struct {
	*fakeApp
	launched int
}

func (s *stuckFake) Key(ctx context.Context, k string) error {
	if k == "KEYCODE_BACK" && s.top() == "ichki" {
		return nil
	}
	return s.fakeApp.Key(ctx, k)
}

func (s *stuckFake) Launch(ctx context.Context, p string) error {
	s.launched++
	if err := s.fakeApp.Launch(ctx, p); err != nil {
		return err
	}
	if s.launched > 1 {
		s.cur = []string{"chuqur"} // boshqa ekran: "Menyu" topilmaydi
	}
	return nil
}

// proFake — OnDexPro: "+998" maydonda; klaviatura ochiq paytida tugma
// daraxtda yo'q (o'lchamsiz), ENTER klaviaturani yopadi.
type proFake struct {
	loginFake
	keyboard bool
	text     string
	splash   int
}

func (f *proFake) Dump(context.Context) (*Screen, error) {
	if f.splash > 0 {
		f.splash--
		return &Screen{Package: "com.ondex.waiter"}, nil
	}
	s := &Screen{Package: "com.ondex.waiter"}
	if f.stage > 0 {
		s.Elements = []Element{{Label: "Buyurtmalar", Clickable: true, Bounds: Rect{0, 0, 100, 90}}}
		return s, nil
	}
	s.Elements = []Element{{Label: "Passkey bilan kirish", Clickable: true, Bounds: Rect{0, 100, 100, 190}},
		{Label: "Telefon raqam", Hint: "Telefon raqam", Text: "+998" + f.text, Editable: true, Bounds: Rect{0, 200, 100, 290}}}
	if !f.keyboard {
		s.Elements = append(s.Elements, Element{Label: "Telegram orqali kod olish", Clickable: true, Bounds: Rect{0, 600, 100, 690}})
	}
	return s, nil
}

func (f *proFake) Tap(_ context.Context, _, y int) error {
	switch {
	case y >= 200 && y < 290:
		f.keyboard = true
	case y >= 600:
		f.stage++
	}
	return nil
}

func (f *proFake) Type(_ context.Context, s string) error {
	f.typed = append(f.typed, s)
	f.text += s
	return nil
}

func (f *proFake) Key(_ context.Context, k string) error {
	if k == "KEYCODE_ENTER" {
		f.keyboard = false
	}
	return nil
}

func TestLoginWaitsSplashAndFindsButtonUnderKeyboard(t *testing.T) {
	f := &proFake{splash: 3}
	x := &Explorer{Dev: f, App: App{Name: "OnDexPro", Package: "com.ondex.waiter"}, Pace: time.Millisecond, Control: NewControl()}
	if err := x.Login(context.Background(), Account{Phone: "+998000000103"}, Codes{}); err != nil {
		t.Fatal(err)
	}
	if f.stage != 1 || len(f.typed) != 1 || f.typed[0] != "000000103" {
		t.Fatalf("kirish: bosqich %d, yozilgan %v", f.stage, f.typed)
	}
}

// OnDex manzil formasi: nomi hintsiz maydon yozilgach nomi matnga aylanadi —
// sahifa o'sha bo'lib qoladi va qiymatli maydon qayta to'ldirilmaydi.
func TestFilledFormSameScreenNoRefill(t *testing.T) {
	btn := Element{Label: "Saqlash", Clickable: true, Bounds: Rect{0, 0, 9, 9}}
	empty := &Screen{Package: "p", Elements: []Element{btn, {Label: "Podyezd", Editable: true, Bounds: Rect{0, 10, 9, 19}}}}
	filled := &Screen{Package: "p", Elements: []Element{btn, {Label: "test", Text: "test", Editable: true, Bounds: Rect{0, 10, 9, 19}}}}
	hinted := &Screen{Package: "p", Elements: []Element{btn, {Label: "Podyezd", Hint: "Podyezd", Editable: true, Bounds: Rect{0, 10, 9, 19}}}}
	hintedFilled := &Screen{Package: "p", Elements: []Element{btn, {Label: "Podyezd", Hint: "Podyezd", Text: "test", Editable: true, Bounds: Rect{0, 10, 9, 19}}}}
	if hinted.Signature() != hintedFilled.Signature() {
		t.Fatal("hintli maydon: yozilgach imzo o'zgarmasligi kerak")
	}
	if empty.Signature() != filled.Signature() {
		t.Fatal("hintsiz maydon: yozilgach imzo o'zgarmasligi kerak")
	}
	f := &fakeApp{}
	x := &Explorer{Dev: f, Pace: time.Millisecond, Fill: DefaultFill}
	x.fillFields(context.Background(), filled, nil)
	x.fillFields(context.Background(), hintedFilled, nil)
	if len(f.typed) != 0 {
		t.Fatalf("qiymatli maydonga qayta yozildi: %v", f.typed)
	}
}

// OnDex web: yozilgandan keyin maydon nomi yo'qoladi, qiymati "00 000 01 01" —
// u hali ham telefon maydoni va raqam QAYTA yozilmaydi.
func TestWebPhoneFieldAfterTyping(t *testing.T) {
	e := Element{Label: "00 000 01 01", Text: "00 000 01 01", Editable: true}
	if k := fieldKind(e, false); k != "telefon" {
		t.Fatalf("tur: %q", k)
	}
	if !phoneFilled("+998000000101", e.Text) || phoneFilled("+998000000101", "+998") ||
		!phoneFilled("+998000000103", "+998000000103") {
		t.Fatal("phoneFilled")
	}
}
