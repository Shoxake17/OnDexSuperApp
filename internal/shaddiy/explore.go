package shaddiy

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
)

// App — sinaladigan ilova.
type App struct {
	Name    string
	Package string
	// URL — web ilova (Chrome'da ochiladi); bo'sh bo'lsa native.
	URL string
}

// Bug — topilgan muammo.
type Bug struct {
	App      string   `json:"app"`
	Kind     string   `json:"kind"`
	Title    string   `json:"title"`
	Path     []string `json:"path"`
	Details  []string `json:"details,omitempty"`
	Shot     string   `json:"screenshot,omitempty"`
	FoundAt  string   `json:"found_at"`
	Severity string   `json:"severity"`
}

// Step — bajarilgan bitta harakat (hisobot va jonli ko'rinish uchun).
type Step struct {
	N      int    `json:"n"`
	App    string `json:"app"`
	Action string `json:"action"`
	Target string `json:"target"`
	Result string `json:"result"`
	Ms     int64  `json:"ms"`
}

// Explorer — ilovadagi HAR BIR tugmani topib bosib chiqadi.
//
// Algoritm: chuqurlik bo'yicha. Har ekranda bosilmagan har bir element
// bosiladi; yangi ekran ochilsa — ichiga kiriladi (chuqurlik chegarasi),
// keyin "orqaga". Orqaga qaytmasa — ilova qayta ochilib, shu ekranga
// yo'l (bosilgan nomlar ketma-ketligi) qayta yuriladi.
type Explorer struct {
	Dev      Device
	App      App
	Pace     time.Duration
	MaxDepth int
	MaxSteps int
	Control  *Control
	// Deny — bu so'zlar bor tugmalar BOSILMAYDI (chiqish, akkauntni o'chirish...).
	Deny []string
	// Fill — maydon nomiga qarab yoziladigan qiymat.
	Fill func(label string) string
	// OnStep/OnBug — jonli chiqish (terminal, hisobot).
	OnStep func(Step)
	OnBug  func(Bug)
	// Shot — xato skrinshoti uchun fayl nomi yaratuvchi.
	Shot func(name string) string
	// SkipIDPrefix — brauzerning o'z tugmalari (manzil qatori, menyu) bosilmaydi.
	SkipIDPrefix string

	tried map[string]bool
	seen  map[string]bool
	steps int
}

// DefaultDeny — sinovda ham bosilmaydigan tugmalar.
var DefaultDeny = []string{
	"chiqish", "akkauntni o'chirish", "akkauntni o‘chirish", "hisobni o'chirish", "log out", "logout",
	"qo'ng'iroq", "qo‘ng‘iroq", "call", "telegramni ochish", "play market", "baholash", "ulashish", "share",
}

func (x *Explorer) denied(label string) bool {
	l := strings.ToLower(label)
	for _, d := range x.Deny {
		if strings.Contains(l, d) {
			return true
		}
	}
	return false
}

// Run — ilovani ochadi va to'liq aylanib chiqadi.
func (x *Explorer) Run(ctx context.Context) error {
	x.tried, x.seen = map[string]bool{}, map[string]bool{}
	if x.MaxDepth == 0 {
		x.MaxDepth = 6
	}
	if x.MaxSteps == 0 {
		x.MaxSteps = 400
	}
	if err := x.open(ctx); err != nil {
		return err
	}
	return x.visit(ctx, nil, 0)
}

// Prime — ilovani/sahifani ochadi (kirishdan oldin).
func (x *Explorer) Prime(ctx context.Context) { _ = x.open(ctx) }

// ExploreFromHere — joriy (kirilgan) ekrandan boshlab aylanib chiqadi.
func (x *Explorer) ExploreFromHere(ctx context.Context) error {
	x.tried, x.seen = map[string]bool{}, map[string]bool{}
	if x.MaxDepth == 0 {
		x.MaxDepth = 6
	}
	if x.MaxSteps == 0 {
		x.MaxSteps = 400
	}
	return x.visit(ctx, nil, 0)
}

// ErrForeignSession — brauzerda kirish formasi yo'q: egasining shaxsiy
// sessiyasi ochiq bo'lishi mumkin — Shaddiy unda ISHLAMAYDI.
var ErrForeignSession = errors.New("sahifada kirish formasi yo'q — Chrome'da boshqa akkaunt kirgan bo'lishi mumkin; " +
	"avval o'sha saytdan chiqing (Shaddiy faqat QA akkaunti bilan ishlaydi)")

// RequireLoginForm — web ilovada kirish formasi ko'rinishi SHART.
func (x *Explorer) RequireLoginForm(ctx context.Context) error {
	for i := 0; i < 4; i++ {
		scr, err := x.Dev.Dump(ctx)
		if err != nil {
			return err
		}
		if _, kind := loginField(scr); kind != "" {
			return nil
		}
		// Ba'zi sahifalarda avval "Kirish" tugmasi bosiladi.
		if e, ok := scr.Find("Kirish"); ok && !e.Editable {
			cx, cy := e.Bounds.Center()
			_ = x.Dev.Tap(ctx, cx, cy)
		}
		x.wait(ctx, 1.5)
	}
	return ErrForeignSession
}

func (x *Explorer) open(ctx context.Context) error {
	x.step("ochish", x.App.Name, x.App.URL)
	if x.App.URL != "" {
		if err := x.Dev.OpenURL(ctx, x.App.Package, x.App.URL); err != nil {
			return fmt.Errorf("%s ochilmadi: %w", x.App.Name, err)
		}
		x.wait(ctx, 4)
		// Flutter web (CanvasKit): semantics daraxtini yoqish joyi.
		if scr, err := x.Dev.Dump(ctx); err == nil {
			if e, ok := scr.Find("Enable accessibility"); ok {
				cx, cy := e.Bounds.Center()
				_ = x.Dev.Tap(ctx, cx, cy)
				x.wait(ctx, 1)
			}
		}
		return nil
	}
	if err := x.Dev.Launch(ctx, x.App.Package); err != nil {
		return fmt.Errorf("%s ochilmadi: %w", x.App.Name, err)
	}
	x.wait(ctx, 2)
	return nil
}

func (x *Explorer) wait(ctx context.Context, mult float64) {
	select {
	case <-ctx.Done():
	case <-time.After(time.Duration(float64(x.Pace) * mult)):
	}
}

func (x *Explorer) step(action, target, result string) {
	x.steps++
	if x.OnStep != nil {
		x.OnStep(Step{N: x.steps, App: x.App.Name, Action: action, Target: target, Result: result})
	}
}

func (x *Explorer) bug(ctx context.Context, b Bug) {
	b.App = x.App.Name
	b.FoundAt = time.Now().Format(time.RFC3339)
	if x.Shot != nil {
		p := x.Shot(fmt.Sprintf("%s-%d", x.App.Package, x.steps))
		if x.Dev.Screenshot(ctx, p) == nil {
			b.Shot = p
		}
	}
	if x.OnBug != nil {
		x.OnBug(b)
	}
}

// screen — joriy ekran. Tizim ruxsat oynasi (joylashuv, bildirishnoma)
// chiqsa — "ilovadan foydalanilganda"/"ruxsat" bosiladi. U ilova ekrani
// EMAS: 2026-11-30 yugurishida u OnDexGO ildiz ekrani bo'lib yo'lga yozildi,
// ruxsatdan keyin esa qayta ochilganda yo'l topilmay har bosish begona
// ekranga tushdi (250 qadam behuda).
func (x *Explorer) screen(ctx context.Context) (*Screen, error) {
	for i := 0; ; i++ {
		scr, err := x.Dev.Dump(ctx)
		if err != nil || i >= 3 {
			return scr, err
		}
		btn, ok := permissionAllow(scr)
		if !ok {
			return scr, nil
		}
		cx, cy := btn.Bounds.Center()
		if err := x.Dev.Tap(ctx, cx, cy); err != nil {
			return nil, err
		}
		x.step("ruxsat", btn.Label, "tizim oynasi")
		x.wait(ctx, 1)
	}
}

// settled — ekran tinchlanguncha kutadi (ilova ochilishi, sahifa yuklanishi):
// ketma-ket ikki surat bir xil va bosiladigan element bor. Aks holda splash
// ekranida "kirgan" deb hisoblanardi (OnDex: 0 qadam).
func (x *Explorer) settled(ctx context.Context) (*Screen, error) {
	prev := ""
	var last *Screen
	for i := 0; i < 8; i++ {
		scr, err := x.screen(ctx)
		if err != nil {
			return nil, err
		}
		last = scr
		sig := scr.Signature()
		if sig == prev && scr.Interactive() {
			return scr, nil
		}
		prev = sig
		x.wait(ctx, 0.5)
	}
	return last, nil
}

// permissionAllow — Android ruxsat oynasining "ruxsat berish" tugmasi.
func permissionAllow(s *Screen) (Element, bool) {
	dialog := strings.Contains(s.Package, "permissioncontroller")
	for _, e := range s.Elements {
		if strings.Contains(e.ID, "permissioncontroller:id/") {
			dialog = true
		}
	}
	if !dialog {
		return Element{}, false
	}
	for _, id := range []string{"permission_allow_foreground_only_button", "permission_allow_button", "permission_allow_one_time_button"} {
		for _, e := range s.Elements {
			if e.Clickable && strings.HasSuffix(e.ID, ":id/"+id) {
				return e, true
			}
		}
	}
	for _, want := range []string{"при использовании", "while using", "foydalanilganda", "разрешить", "allow", "ruxsat"} {
		for _, e := range s.Elements {
			l := strings.ToLower(e.Label)
			if e.Clickable && strings.HasPrefix(l, want) {
				return e, true
			}
		}
	}
	return Element{}, false
}

// visit — `path` orqali yetib kelingan joriy ekranni aylanib chiqadi.
func (x *Explorer) visit(ctx context.Context, path []string, depth int) error {
	read := x.screen
	if depth == 0 {
		read = x.settled
	}
	scr, err := read(ctx)
	if err != nil {
		return err
	}
	sig := scr.Signature()
	if x.seen[sig] && depth > 0 {
		return nil
	}
	x.seen[sig] = true
	x.fillFields(ctx, scr, path)

	for i := 0; i < len(scr.Elements); i++ {
		if err := x.Control.Wait(ctx); err != nil {
			return err
		}
		if x.steps >= x.MaxSteps {
			return nil
		}
		e := scr.Elements[i]
		key := sig + "|" + e.Label + "|" + fmt.Sprint(e.Bounds)
		if !e.Clickable || e.Editable || e.Label == "" || x.tried[key] || x.denied(e.Label) ||
			(x.SkipIDPrefix != "" && strings.HasPrefix(e.ID, x.SkipIDPrefix)) {
			continue
		}
		x.tried[key] = true
		cx, cy := e.Bounds.Center()
		start := time.Now()
		if err := x.Dev.Tap(ctx, cx, cy); err != nil {
			return err
		}
		x.wait(ctx, 1)
		here := append(append([]string{}, path...), e.Label)
		after, err := x.check(ctx, here)
		x.stepTimed("bosish", e.Label, x.describe(scr, after), start)
		if err != nil {
			return err
		}
		if after == nil { // ilova yopildi — qayta ochib, shu ekranga qaytamiz
			ok, err := x.reopenTo(ctx, sig, path)
			if err != nil {
				return err
			}
			if !ok && depth > 0 {
				return nil
			}
			continue
		}
		if after.Signature() == sig {
			continue
		}
		if after.Package == x.App.Package && depth+1 < x.MaxDepth {
			if err := x.visit(ctx, here, depth+1); err != nil {
				return err
			}
		}
		ok, err := x.back(ctx, sig, path)
		if err != nil {
			return err
		}
		// Ekranga qaytib bo'lmadi — eski koordinatalar endi BEGONA ekranda:
		// bu bo'lim tashlanadi (ildiz bundan mustasno — u ilova boshi).
		if !ok && depth > 0 {
			return nil
		}
	}
	return nil
}

func (x *Explorer) stepTimed(action, target, result string, start time.Time) {
	x.steps++
	if x.OnStep != nil {
		x.OnStep(Step{N: x.steps, App: x.App.Name, Action: action, Target: target, Result: result,
			Ms: time.Since(start).Milliseconds()})
	}
}

func (x *Explorer) describe(before, after *Screen) string {
	switch {
	case after == nil:
		return "ilova yopildi"
	case after.Package != x.App.Package:
		return "boshqa ilovaga o'tdi: " + after.Package
	case after.Signature() == before.Signature():
		return "o'sha ekran"
	default:
		return "yangi ekran"
	}
}

// check — bosishdan keyingi holat: yiqilish, xato xabari, logcat.
func (x *Explorer) check(ctx context.Context, path []string) (*Screen, error) {
	if !x.Dev.Running(ctx, x.App.Package) && x.App.URL == "" {
		x.bug(ctx, Bug{Kind: "crash", Severity: "urgent", Title: "Ilova yopilib qoldi (crash)", Path: path,
			Details: x.Dev.Errors(ctx, x.App.Package)})
		return nil, nil
	}
	scr, err := x.screen(ctx)
	if err != nil {
		return nil, err
	}
	if errs := x.Dev.Errors(ctx, x.App.Package); len(errs) > 0 {
		x.bug(ctx, Bug{Kind: "log", Severity: "high", Title: "Ilova logida xato", Path: path, Details: errs})
	}
	for _, t := range scr.Texts {
		if looksLikeError(t) {
			x.bug(ctx, Bug{Kind: "ui-error", Severity: "medium", Title: "Ekranda xato xabari: " + oneLine(t), Path: path})
			break
		}
	}
	return scr, nil
}

// looksLikeError — foydalanuvchiga ko'rsatilgan texnik xato matni.
func looksLikeError(t string) bool {
	l := strings.ToLower(t)
	for _, s := range []string{"server xatosi", "exception", "null check operator", "type '", "is not a subtype",
		"keyinroq urinib", "xatolik yuz berdi", "something went wrong", "failed host lookup", "socketexception",
		"500", "502", "503"} {
		if strings.Contains(l, s) && len(l) < 300 {
			if s == "500" || s == "502" || s == "503" {
				if !strings.Contains(l, "xato") && !strings.Contains(l, "error") {
					continue
				}
			}
			return true
		}
	}
	return false
}

// back — oldingi ekranga qaytish; bo'lmasa qayta ochib yo'lni yurish.
// false — `want` ekraniga qaytib bo'lmadi.
func (x *Explorer) back(ctx context.Context, want string, path []string) (bool, error) {
	for i := 0; i < 2; i++ {
		x.step("orqaga", "", "")
		if err := x.Dev.Key(ctx, "KEYCODE_BACK"); err != nil {
			return false, err
		}
		x.wait(ctx, 0.8)
		scr, err := x.screen(ctx)
		if err != nil {
			return false, err
		}
		if scr.Signature() == want {
			return true, nil
		}
	}
	return x.reopenTo(ctx, want, path)
}

// reopenTo — qayta ochib yo'lni yuradi va `want` ekraniga yetganini tekshiradi.
func (x *Explorer) reopenTo(ctx context.Context, want string, path []string) (bool, error) {
	if err := x.reopen(ctx, path); err != nil {
		return false, err
	}
	scr, err := x.settled(ctx)
	if err != nil {
		return false, err
	}
	if scr.Signature() == want {
		return true, nil
	}
	x.step("yo'l", strings.Join(path, " › "), "ekranga qaytib bo'lmadi — keyingi bo'limga o'tadi")
	return false, nil
}

// reopen — ilovani qayta ochib `path` bo'yicha qayta yuradi.
func (x *Explorer) reopen(ctx context.Context, path []string) error {
	_ = x.Dev.Key(ctx, "KEYCODE_HOME")
	if err := x.open(ctx); err != nil {
		return err
	}
	for i, label := range path {
		read := x.screen
		if i == 0 {
			read = x.settled
		}
		scr, err := read(ctx)
		if err != nil {
			return err
		}
		e, ok := scr.Find(label)
		if !ok {
			x.step("yo'l", label, "topilmadi — ilova boshidan davom etadi")
			return nil
		}
		cx, cy := e.Bounds.Center()
		if err := x.Dev.Tap(ctx, cx, cy); err != nil {
			return err
		}
		x.wait(ctx, 1)
	}
	return nil
}

// fillFields — bo'sh matn maydonlarini nomiga mos qiymat bilan to'ldiradi.
func (x *Explorer) fillFields(ctx context.Context, scr *Screen, path []string) {
	if x.Fill == nil {
		return
	}
	for _, e := range scr.Elements {
		if !e.Editable || e.HasValue() || x.denied(e.Label) || (x.SkipIDPrefix != "" && strings.HasPrefix(e.ID, x.SkipIDPrefix)) {
			continue // brauzer manzil qatori — sahifa maydoni emas
		}
		v := x.Fill(e.Label)
		if v == "" {
			continue
		}
		cx, cy := e.Bounds.Center()
		if x.Dev.Tap(ctx, cx, cy) != nil {
			return
		}
		x.wait(ctx, 0.4)
		if x.Dev.Type(ctx, v) == nil {
			x.step("yozish", e.Label, maskIfSecret(e, v))
		}
	}
	_ = x.Dev.Key(ctx, "KEYCODE_ESCAPE")
	_ = path
}

func maskIfSecret(e Element, v string) string {
	if e.Password {
		return strings.Repeat("•", len(v))
	}
	return v
}

// DefaultFill — maydon nomiga qarab sinov qiymati.
func DefaultFill(label string) string {
	l := strings.ToLower(label)
	switch {
	case strings.Contains(l, "parol"), strings.Contains(l, "kod"), strings.Contains(l, "telefon"),
		strings.Contains(l, "karta"), strings.Contains(l, "pin"):
		return "" // kirish ma'lumotlari faqat kirish retseptida
	case strings.Contains(l, "narx"), strings.Contains(l, "summa"), strings.Contains(l, "miqdor"),
		strings.Contains(l, "soni"), strings.Contains(l, "qoldiq"):
		return "1000"
	case strings.Contains(l, "email"), strings.Contains(l, "pochta"):
		return "shaddiy@test.ondex.uz"
	case strings.Contains(l, "qidir"), strings.Contains(l, "search"):
		return "osh"
	case strings.Contains(l, "ism"), strings.Contains(l, "nom"), strings.Contains(l, "name"):
		return "Shaddiy Test"
	case strings.Contains(l, "manzil"), strings.Contains(l, "izoh"), strings.Contains(l, "tavsif"):
		return "Shaddiy QA sinovi"
	default:
		return "test"
	}
}
