package shaddiy

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"chustapp/internal/modules/identity/mfa"
)

// Account — QA akkaunti (egasining kompyuterida, repo'da EMAS).
type Account struct {
	Phone    string `json:"phone"`
	Password string `json:"password,omitempty"`
	// TOTPSecret — merchant/admin Authenticator kaliti (Shaddiy kodni o'zi hisoblaydi).
	TOTPSecret string `json:"totp_secret,omitempty"`
}

// Codes — kod manbalari: QA qutisi (server) va TOTP.
type Codes struct {
	API    string // https://api.ondex.uz
	QAKey  string
	Client *http.Client
}

// QAOTP — QA qutisidan kod (bir necha urinish: kod yaratilishi kechikishi mumkin).
func (c Codes) QAOTP(ctx context.Context, phone string) (string, error) {
	if c.QAKey == "" {
		return "", errors.New("QA kaliti sozlanmagan")
	}
	cl := c.Client
	if cl == nil {
		cl = &http.Client{Timeout: 10 * time.Second}
	}
	var last error
	for i := 0; i < 6; i++ {
		req, _ := http.NewRequestWithContext(ctx, http.MethodGet,
			strings.TrimRight(c.API, "/")+"/v2/qa/otp?phone="+url.QueryEscape(phone), nil)
		req.Header.Set("Authorization", "QA "+c.QAKey)
		res, err := cl.Do(req)
		if err == nil {
			var body struct {
				Code  string `json:"code"`
				Error string `json:"error"`
			}
			_ = json.NewDecoder(res.Body).Decode(&body)
			_ = res.Body.Close()
			if res.StatusCode == http.StatusOK && body.Code != "" {
				return body.Code, nil
			}
			last = fmt.Errorf("QA quti: %d %s", res.StatusCode, body.Error)
			if res.StatusCode == http.StatusUnauthorized {
				return "", last
			}
		} else {
			last = err
		}
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-time.After(time.Second):
		}
	}
	return "", last
}

// TOTP — joriy Authenticator kodi.
func TOTP(secret string) (string, error) { return mfa.Code(secret, time.Now()) }

// Login — umumiy, maqsadga yo'naltirilgan kirish: ekranda nima so'ralsa
// (telefon, parol, Telegram/SMS kodi, Authenticator kodi) shuni beradi va
// "davom" tugmasini bosadi — kirish maydonlari yo'qolguncha.
//
// Haqiqiy telefonda (2026-11-29) topilgan ikki qoida:
//   - bitta ekranda bir nechta maydon bo'lishi mumkin (OnDex: telefon + parol)
//     — avval HAMMASI to'ldiriladi, keyin tugma bosiladi;
//   - yozishda klaviatura chiqadi va ekran suriladi — har yozishdan keyin
//     ekran QAYTA o'qiladi, tugma eng so'nggi holatdan bosiladi (aks holda
//     bosish klaviaturaga tushadi).
func (x *Explorer) Login(ctx context.Context, acc Account, codes Codes) error {
	used := map[string]bool{}
	for round := 0; round < 14; round++ {
		if err := x.Control.Wait(ctx); err != nil {
			return err
		}
		// Tinch ekran: splash yoki o'tish paytidagi bo'sh surat "kirildi" deb
		// o'qilmasin (2026-11-30: OnDex 0 qadam, OnDex web soxta "kirildi").
		scr, err := x.settled(ctx)
		if err != nil {
			return err
		}
		fields := loginFields(scr)
		if len(fields) == 0 {
			if round > 0 {
				x.step("kirish", acc.Phone, "kirildi")
			}
			return nil // round 0: allaqachon kirgan (ma'lumot tozalangan — QA akkaunti)
		}
		kinds := make([]string, 0, len(fields))
		for _, f := range fields {
			kinds = append(kinds, f.kind)
		}
		stage := strings.Join(kinds, "+")
		key := stage + "|" + scr.Signature()
		if used[key] {
			// Bir xil bosqich ikki marta — kod/parol qabul qilinmadi.
			x.bug(ctx, Bug{Kind: "login", Severity: "high", Title: "QA akkaunti bilan kirib bo'lmadi: " + stage + " bosqichi o'tmadi",
				Path: []string{"kirish", stage}, Details: scr.Texts})
			return errors.New("kirish o'tmadi: " + stage)
		}
		used[key] = true
		if scr, err = x.fillLogin(ctx, scr, len(kinds), acc, codes); err != nil {
			return err
		}
		before := scr.Signature()
		if err := x.pressContinue(ctx, scr); err != nil {
			return err
		}
		if err := x.waitChange(ctx, before); err != nil {
			return err
		}
	}
	return errors.New("kirish juda ko'p qadam oldi")
}

// waitChange — tugmadan keyin ekran almashguncha kutadi (server javobi
// sekin bo'lishi mumkin): aks holda o'sha forma qayta to'ldirilardi.
func (x *Explorer) waitChange(ctx context.Context, before string) error {
	x.wait(ctx, 1)
	for i := 0; i < 10; i++ {
		scr, err := x.screen(ctx)
		if err != nil {
			return err
		}
		if scr.Signature() != before {
			return nil
		}
		x.wait(ctx, 0.5)
	}
	return nil
}

// pressContinue — "davom" tugmasini bosadi. Tugma klaviatura ostida qolsa
// (OnDexPro: passkey bloki tufayli forma baland — tugma daraxtda o'lchamsiz)
// ENTER bilan klaviatura yopiladi va tugma qayta qidiriladi.
func (x *Explorer) pressContinue(ctx context.Context, scr *Screen) error {
	btn, ok := continueButton(scr)
	if !ok {
		if err := x.Dev.Key(ctx, "KEYCODE_ENTER"); err != nil {
			return err
		}
		x.wait(ctx, 1)
		next, err := x.screen(ctx)
		if err != nil {
			return err
		}
		if btn, ok = continueButton(next); !ok {
			return nil // ENTER o'zi yuborgan bo'lishi mumkin
		}
	}
	bx, by := btn.Bounds.Center()
	if err := x.Dev.Tap(ctx, bx, by); err != nil {
		return err
	}
	x.step("bosish", btn.Label, "")
	return nil
}

// fillLogin — ekrandagi barcha kirish maydonlarini to'ldiradi; har yozishdan
// keyin ekran qayta o'qiladi (klaviatura uni suradi) va so'nggisi qaytadi.
func (x *Explorer) fillLogin(ctx context.Context, scr *Screen, n int, acc Account, codes Codes) (*Screen, error) {
	done := map[string]bool{}
	for len(done) < n {
		f, ok := nextLoginField(scr, done)
		if !ok {
			break
		}
		done[f.kind] = true
		if f.kind == "telefon" && phoneFilled(acc.Phone, f.el.Text) {
			continue // raqam allaqachon yozilgan (oldingi urinish) — qayta qo'shilmasin
		}
		if f.kind != "telefon" && f.el.HasValue() {
			continue // parol/kod yozilgan — ustiga qo'shilsa noto'g'ri bo'ladi
		}
		value, err := x.loginValue(ctx, f.kind, acc, codes)
		if err != nil {
			return nil, fmt.Errorf("kirish (%s): %w", f.kind, err)
		}
		shown := strings.Repeat("•", len(value))
		if f.kind == "telefon" {
			value = phoneInput(value, f.el)
			shown = value
		}
		cx, cy := f.el.Bounds.Center()
		if err := x.Dev.Tap(ctx, cx, cy); err != nil {
			return nil, err
		}
		x.wait(ctx, 0.4)
		if err := x.Dev.Type(ctx, value); err != nil {
			return nil, err
		}
		x.step("yozish", f.el.Label, shown)
		x.wait(ctx, 0.6)
		if scr, err = x.Dev.Dump(ctx); err != nil {
			return nil, err
		}
	}
	return scr, nil
}

func (x *Explorer) loginValue(ctx context.Context, kind string, acc Account, codes Codes) (string, error) {
	switch kind {
	case "telefon":
		return acc.Phone, nil
	case "parol":
		if acc.Password == "" {
			return "", errors.New("akkaunt paroli sozlanmagan")
		}
		return acc.Password, nil
	case "totp":
		if acc.TOTPSecret == "" {
			return "", errors.New("akkaunt TOTP kaliti sozlanmagan")
		}
		return TOTP(acc.TOTPSecret)
	default: // otp — QA qutisi
		return codes.QAOTP(ctx, acc.Phone)
	}
}

// phoneSuffix — maydonda tayyor turgan prefiks ("+998") qayta yozilmaydi:
// aks holda "+998+998..." bo'lib, ilova raqamni rad etadi.
func phoneSuffix(phone, current string) string {
	cur := strings.TrimSpace(current)
	if cur != "" && strings.HasPrefix(phone, cur) {
		return strings.TrimPrefix(phone, cur)
	}
	return phone
}

// phoneInput — maydonga yoziladigan qism. Prefiks maydon ICHIDA bo'lsa
// (OnDexGO: matn "+998") — qolgani; maydon TASHQARISIDA bo'lsa (OnDex:
// yonida "+998", namuna "90 123 45 67"; web: yonidagi "+998") — 9 raqam.
func phoneInput(phone string, e Element) string {
	if strings.TrimSpace(e.Text) != "" {
		return phoneSuffix(phone, e.Text)
	}
	if strings.HasPrefix(strings.TrimSpace(e.Label), "+998") || localPhoneHint(e.Hint) {
		return strings.TrimPrefix(phone, "+998")
	}
	return phone
}

// phoneFilled — maydonda shu raqam allaqachon bor (web uni "00 000 01 01"
// deb formatlaydi, native "+998000000101").
func phoneFilled(phone, text string) bool {
	d := strings.Map(func(r rune) rune {
		if r >= '0' && r <= '9' {
			return r
		}
		return -1
	}, text)
	return len(d) >= 9 && strings.HasSuffix(phone, d[len(d)-9:])
}

// localPhoneHint — namuna mahalliy raqammi ("90 123 45 67": 9 raqam, +998'siz).
func localPhoneHint(h string) bool {
	if strings.Contains(h, "+") {
		return false
	}
	n := 0
	for _, r := range h {
		switch {
		case r >= '0' && r <= '9':
			n++
		case r == ' ' || r == '-' || r == '(' || r == ')':
		default:
			return false
		}
	}
	return n == 9
}

type loginInput struct {
	el   Element
	kind string
}

// loginFields — ekrandagi kirish maydonlari (tur bo'yicha bittadan, tartibda).
func loginFields(s *Screen) []loginInput {
	totpScreen := s.HasText("autentifikator") || s.HasText("authenticator")
	seen := map[string]bool{}
	var out []loginInput
	for _, e := range s.Elements {
		if !e.Editable {
			continue
		}
		kind := fieldKind(e, totpScreen)
		if kind == "" || seen[kind] {
			continue
		}
		seen[kind] = true
		out = append(out, loginInput{el: e, kind: kind})
	}
	return out
}

func fieldKind(e Element, totpScreen bool) string {
	l := strings.ToLower(e.Label)
	switch {
	case strings.Contains(l, "telefon") || strings.Contains(l, "phone") ||
		strings.HasPrefix(strings.TrimSpace(e.Text), "+998") || strings.HasPrefix(strings.TrimSpace(e.Label), "+998") ||
		localPhoneHint(e.Hint) || localPhoneHint(e.Text):
		// Text: yozilgandan keyin web maydon nomini yo'qotadi, qiymati "00 000 01 01".
		return "telefon"
	case strings.Contains(l, "parol") || strings.Contains(l, "password") || e.Password:
		return "parol"
	case strings.Contains(l, "kod") || strings.Contains(l, "code"):
		if totpScreen {
			return "totp"
		}
		return "otp"
	}
	return ""
}

func nextLoginField(s *Screen, done map[string]bool) (loginInput, bool) {
	for _, f := range loginFields(s) {
		if !done[f.kind] {
			return f, true
		}
	}
	return loginInput{}, false
}

// loginField — birinchi kirish maydoni (eski chaqiruvlar va testlar uchun).
func loginField(s *Screen) (Element, string) {
	if f := loginFields(s); len(f) > 0 {
		return f[0].el, f[0].kind
	}
	return Element{}, ""
}

// continueButton — "Davom etish", "Kirish", "Kod olish" kabi tugma.
// "Telegram orqali ..." faqat boshqa tugma bo'lmasa: QA raqami uchun server
// Telegram'ni 409 bilan rad etadi va ilova kodni QA qutisiga so'raydi
// (OnDexGO/OnDexPro'da boshqa tugma yo'q). "Passkey" va usul almashtiruvchi
// "Parol/Google bilan kirish" hech qachon (forma boshqasiga o'tib ketadi).
func continueButton(s *Screen) (Element, bool) {
	wants := []string{"davom", "kirish", "kod olish", "kodni olish", "tasdiqlash", "yuborish", "keyingi"}
	for _, allowTelegram := range []bool{false, true} {
		for _, want := range wants {
			for _, e := range s.Elements {
				l := strings.ToLower(e.Label)
				if !e.Clickable || e.Editable || !strings.Contains(l, want) || strings.Contains(l, "passkey") ||
					(strings.Contains(l, "bilan kirish") && !strings.Contains(l, "telegram")) {
					continue
				}
				if strings.Contains(l, "telegram") && !allowTelegram {
					continue
				}
				return e, true
			}
		}
	}
	return Element{}, false
}
