package shaddiy

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"
)

const sampleDump = `UI hierchary dumped to: /dev/tty<?xml version='1.0' encoding='UTF-8' standalone='yes' ?><hierarchy rotation="0">
<node index="0" text="" content-desc="" class="android.widget.FrameLayout" package="com.ondex.courier" clickable="false" enabled="true" scrollable="false" bounds="[0,0][1080,2400]">
  <node index="0" text="" content-desc="Buyurtmalar" class="android.view.View" package="com.ondex.courier" clickable="true" enabled="true" bounds="[0,2200][540,2400]" />
  <node index="1" text="" content-desc="" class="android.view.View" package="com.ondex.courier" clickable="true" enabled="true" bounds="[540,2200][1080,2400]">
    <node index="0" text="Profil" class="android.view.View" package="com.ondex.courier" clickable="false" enabled="true" bounds="[600,2250][900,2350]" />
  </node>
  <node index="2" text="" content-desc="Ism" class="android.view.View" package="com.ondex.courier" clickable="false" enabled="true" bounds="[0,100][1080,200]">
    <node index="0" text="" class="android.widget.EditText" package="com.ondex.courier" clickable="true" enabled="true" password="false" bounds="[0,200][1080,300]" />
  </node>
  <node index="3" text="Server xatosi, keyinroq urinib ko'ring" class="android.view.View" package="com.ondex.courier" clickable="false" enabled="true" bounds="[0,400][1080,500]" />
  <node index="4" text="" content-desc="O'chiq" class="android.view.View" package="com.ondex.courier" clickable="true" enabled="false" bounds="[0,600][1080,700]" />
</node></hierarchy>`

func TestParseScreen(t *testing.T) {
	s, err := ParseScreen([]byte(sampleDump))
	if err != nil {
		t.Fatal(err)
	}
	if s.Package != "com.ondex.courier" {
		t.Fatalf("paket: %q", s.Package)
	}
	labels := map[string]Element{}
	for _, e := range s.Elements {
		labels[e.Label] = e
	}
	if _, ok := labels["Buyurtmalar"]; !ok {
		t.Fatalf("content-desc nomi olinmadi: %+v", s.Elements)
	}
	if _, ok := labels["Profil"]; !ok {
		t.Fatalf("nomsiz konteyner ichki matndan nom olmadi: %+v", s.Elements)
	}
	if e, ok := labels["Ism"]; !ok || !e.Editable {
		t.Fatalf("maydon yorlig'i ota-elementdan olinmadi: %+v", s.Elements)
	}
	if _, ok := labels["O'chiq"]; ok {
		t.Fatal("o'chiq (enabled=false) element bosiladiganlar ro'yxatiga tushmasligi kerak")
	}
	if !s.HasText("server xatosi") {
		t.Fatal("ekran matnlari yig'ilmadi")
	}
	if x, y := labels["Buyurtmalar"].Bounds.Center(); x != 270 || y != 2300 {
		t.Fatalf("markaz: %d,%d", x, y)
	}
}

func TestSignatureIgnoresNumbers(t *testing.T) {
	a := &Screen{Package: "p", Elements: []Element{{Label: "Savat 3 ta", Clickable: true}}}
	b := &Screen{Package: "p", Elements: []Element{{Label: "Savat 12 ta", Clickable: true}}}
	c := &Screen{Package: "p", Elements: []Element{{Label: "Profil", Clickable: true}}}
	if a.Signature() != b.Signature() || a.Signature() == c.Signature() {
		t.Fatal("imzo raqamlarni e'tiborsiz qoldirishi va nomlarni farqlashi kerak")
	}
}

// fakeApp — ekranlar grafi: tugma nomi -> keyingi ekran.
type fakeApp struct {
	screens map[string][]string // ekran -> tugmalar
	links   map[string]string   // "ekran|tugma" -> ekran
	crashOn string
	cur     []string // ekranlar steki
	running bool
	taps    []string
	typed   []string
}

func (f *fakeApp) screen(name string) *Screen {
	s := &Screen{Package: "com.ondex.test"}
	for i, b := range f.screens[name] {
		s.Elements = append(s.Elements, Element{Label: b, Clickable: true, Bounds: Rect{0, i * 100, 100, i*100 + 90}})
	}
	if name == "forma" {
		s.Elements = append(s.Elements, Element{Label: "Mahsulot nomi", Editable: true, Bounds: Rect{0, 900, 100, 990}})
	}
	if name == "xato" {
		s.Texts = append(s.Texts, "Server xatosi, keyinroq urinib ko'ring")
	}
	return s
}

func (f *fakeApp) top() string { return f.cur[len(f.cur)-1] }

func (f *fakeApp) Dump(context.Context) (*Screen, error) { return f.screen(f.top()), nil }
func (f *fakeApp) Tap(_ context.Context, x, y int) error {
	btns := f.screens[f.top()]
	i := y / 100
	if i >= len(btns) {
		return nil // maydon
	}
	f.taps = append(f.taps, btns[i])
	if btns[i] == f.crashOn {
		f.running = false
		return nil
	}
	if next, ok := f.links[f.top()+"|"+btns[i]]; ok {
		f.cur = append(f.cur, next)
	}
	return nil
}
func (f *fakeApp) Type(_ context.Context, s string) error { f.typed = append(f.typed, s); return nil }
func (f *fakeApp) Key(_ context.Context, k string) error {
	switch k {
	case "KEYCODE_BACK":
		if len(f.cur) > 1 {
			f.cur = f.cur[:len(f.cur)-1]
		}
	case "KEYCODE_HOME":
	}
	return nil
}
func (f *fakeApp) Swipe(context.Context, int, int, int, int, time.Duration) error { return nil }
func (f *fakeApp) Launch(context.Context, string) error {
	f.running, f.cur = true, []string{"bosh"}
	return nil
}
func (f *fakeApp) OpenURL(ctx context.Context, _, _ string) error { return f.Launch(ctx, "") }
func (f *fakeApp) Running(context.Context, string) bool           { return f.running }
func (f *fakeApp) Screenshot(context.Context, string) error       { return nil }
func (f *fakeApp) Errors(context.Context, string) []string        { return nil }

func TestExplorerVisitsEveryButtonAndFindsBugs(t *testing.T) {
	f := &fakeApp{
		screens: map[string][]string{
			"bosh":   {"Menyu", "Profil", "Chiqish", "Yiqit"},
			"menyu":  {"Osh", "Forma"},
			"osh":    {"Savatga"},
			"profil": {"Xato sahifa"},
			"xato":   {},
			"forma":  {"Saqlash"},
		},
		links: map[string]string{
			"bosh|Menyu": "menyu", "bosh|Profil": "profil", "menyu|Osh": "osh",
			"menyu|Forma": "forma", "profil|Xato sahifa": "xato",
		},
		crashOn: "Yiqit",
	}
	var bugs []Bug
	x := &Explorer{Dev: f, App: App{Name: "Test", Package: "com.ondex.test"}, Pace: time.Millisecond,
		Control: NewControl(), Deny: DefaultDeny, Fill: DefaultFill, OnBug: func(b Bug) { bugs = append(bugs, b) }}
	if err := x.Run(context.Background()); err != nil {
		t.Fatal(err)
	}
	tapped := strings.Join(f.taps, ",")
	for _, want := range []string{"Menyu", "Osh", "Savatga", "Forma", "Saqlash", "Profil", "Xato sahifa", "Yiqit"} {
		if !strings.Contains(tapped, want) {
			t.Errorf("%q bosilmadi (bosilganlar: %s)", want, tapped)
		}
	}
	if strings.Contains(tapped, "Chiqish") {
		t.Error("taqiqlangan \"Chiqish\" bosildi")
	}
	if len(f.typed) == 0 || f.typed[0] != "Shaddiy Test" {
		t.Errorf("forma maydoni to'ldirilmadi: %v", f.typed)
	}
	kinds := map[string]bool{}
	for _, b := range bugs {
		kinds[b.Kind] = true
	}
	if !kinds["crash"] || !kinds["ui-error"] {
		t.Fatalf("crash va ekrandagi xato topilishi kerak edi: %+v", bugs)
	}
	for _, b := range bugs {
		if b.Kind == "crash" && fmt.Sprint(b.Path) != "[Yiqit]" {
			t.Errorf("crash yo'li: %v", b.Path)
		}
	}
}

func TestControlPauseStop(t *testing.T) {
	c := NewControl()
	c.Toggle()
	done := make(chan error, 1)
	go func() { done <- c.Wait(context.Background()) }()
	select {
	case <-done:
		t.Fatal("pauzada Wait qaytmasligi kerak")
	case <-time.After(30 * time.Millisecond):
	}
	c.scanKeys(strings.NewReader("/dev/input/event1: EV_KEY KEY_VOLUMEUP DOWN\n/dev/input/event1: EV_KEY KEY_VOLUMEUP DOWN\n"))
	if err := <-done; err != ErrStopped {
		t.Fatalf("ikki marta ovoz+ — to'xtatish kerak edi: %v", err)
	}
}

// Hisobot papkasi: sozlamadagisi ustun, bo'sh bo'lsa standart (C: emas).
func TestConfigOutputDir(t *testing.T) {
	c := &Config{OutputDir: `E:\qa`}
	if c.Output() != `E:\qa` {
		t.Fatal(c.Output())
	}
	c.OutputDir = " "
	if got := c.Output(); got != DefaultOutputDir() || strings.HasPrefix(strings.ToUpper(got), `C:`) {
		t.Fatal(got)
	}
}
