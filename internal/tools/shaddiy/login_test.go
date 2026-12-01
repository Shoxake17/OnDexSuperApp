package shaddiy

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// loginFake — telefon -> kod (QA qutisi) -> parol -> TOTP -> bosh sahifa.
type loginFake struct {
	stage int
	typed []string
	taps  int
}

func (f *loginFake) Dump(context.Context) (*Screen, error) {
	s := &Screen{Package: "com.ondex.test"}
	btn := Element{Label: "Davom etish", Clickable: true, Bounds: Rect{0, 500, 100, 590}}
	switch f.stage {
	case 0:
		s.Elements = []Element{{Label: "Telefon raqam", Editable: true, Bounds: Rect{0, 0, 100, 90}}, btn}
	case 1:
		s.Elements = []Element{{Label: "Telegramdan kelgan kod", Editable: true, Bounds: Rect{0, 0, 100, 90}}, btn}
	case 2:
		s.Elements = []Element{{Label: "Parol", Editable: true, Password: true, Bounds: Rect{0, 0, 100, 90}}, btn}
	case 3:
		s.Texts = []string{"Autentifikator ilovasidagi 6 xonali kodni kiriting"}
		s.Elements = []Element{{Label: "Kod", Editable: true, Bounds: Rect{0, 0, 100, 90}}, btn}
	default:
		s.Elements = []Element{{Label: "Buyurtmalar", Clickable: true, Bounds: Rect{0, 0, 100, 90}}}
	}
	return s, nil
}
func (f *loginFake) Tap(_ context.Context, _, y int) error {
	f.taps++
	if y > 500 {
		f.stage++
	}
	return nil
}
func (f *loginFake) Type(_ context.Context, s string) error   { f.typed = append(f.typed, s); return nil }
func (f *loginFake) Key(context.Context, string) error        { return nil }
func (f *loginFake) Launch(context.Context, string) error     { return nil }
func (f *loginFake) Running(context.Context, string) bool     { return true }
func (f *loginFake) Screenshot(context.Context, string) error { return nil }
func (f *loginFake) Errors(context.Context, string) []string  { return nil }
func (f *loginFake) OpenURL(context.Context, string, string) error {
	return nil
}
func (f *loginFake) Swipe(context.Context, int, int, int, int, time.Duration) error { return nil }

func TestLoginFullFlowWithQAInboxAndTOTP(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "QA kalit" || r.URL.Query().Get("phone") != "+998770000011" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		_, _ = w.Write([]byte(`{"code":"123456"}`))
	}))
	defer srv.Close()
	f := &loginFake{}
	x := &Explorer{Dev: f, App: App{Name: "T", Package: "com.ondex.test"}, Pace: time.Millisecond, Control: NewControl()}
	acc := Account{Phone: "+998770000011", Password: "Qa-Parol-1", TOTPSecret: "JBSWY3DPEHPK3PXP"}
	if err := x.Login(context.Background(), acc, Codes{API: srv.URL, QAKey: "kalit"}); err != nil {
		t.Fatal(err)
	}
	if len(f.typed) != 4 || f.typed[0] != acc.Phone || f.typed[1] != "123456" || f.typed[2] != acc.Password || len(f.typed[3]) != 6 {
		t.Fatalf("kirish ketma-ketligi noto'g'ri: %v", f.typed)
	}
	if f.stage != 4 {
		t.Fatalf("bosh sahifaga yetmadi: bosqich %d", f.stage)
	}
}

func TestRequireLoginFormStopsOnForeignSession(t *testing.T) {
	f := &loginFake{stage: 9} // kirish formasi yo'q — kimdir allaqachon kirgan
	x := &Explorer{Dev: f, App: App{Name: "T", Package: "p"}, Pace: time.Millisecond, Control: NewControl()}
	if err := x.RequireLoginForm(context.Background()); err != ErrForeignSession {
		t.Fatalf("begona sessiyada to'xtashi kerak: %v", err)
	}
	if err := (&Explorer{Dev: &loginFake{}, Pace: time.Millisecond}).RequireLoginForm(context.Background()); err != nil {
		t.Fatalf("forma bor — o'tishi kerak: %v", err)
	}
}

func TestQAOTPWrongKeyFailsFast(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer srv.Close()
	start := time.Now()
	_, err := Codes{API: srv.URL, QAKey: "x"}.QAOTP(context.Background(), "+998770000011")
	if err == nil || !strings.Contains(err.Error(), "401") || time.Since(start) > 500*time.Millisecond {
		t.Fatalf("noto'g'ri kalit darhol xato berishi kerak: %v", err)
	}
}
