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

	"chustapp/internal/identity/mfa"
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
func (x *Explorer) Login(ctx context.Context, acc Account, codes Codes) error {
	used := map[string]bool{}
	for round := 0; round < 14; round++ {
		if err := x.Control.Wait(ctx); err != nil {
			return err
		}
		scr, err := x.Dev.Dump(ctx)
		if err != nil {
			return err
		}
		field, kind := loginField(scr)
		if kind == "" {
			if round == 0 {
				return nil // allaqachon kirgan (ilova ma'lumoti tozalangan bo'lsa — QA akkaunti)
			}
			x.step("kirish", acc.Phone, "kirildi")
			return nil
		}
		value, err := x.loginValue(ctx, kind, scr, acc, codes)
		if err != nil {
			return fmt.Errorf("kirish (%s): %w", kind, err)
		}
		key := kind + "|" + scr.Signature()
		if used[key] {
			// Bir xil bosqich ikki marta — kod/parol qabul qilinmadi.
			x.bug(ctx, Bug{Kind: "login", Severity: "high", Title: "QA akkaunti bilan kirib bo'lmadi: " + kind + " bosqichi o'tmadi",
				Path: []string{"kirish", kind}, Details: scr.Texts})
			return errors.New("kirish o'tmadi: " + kind)
		}
		used[key] = true
		cx, cy := field.Bounds.Center()
		if err := x.Dev.Tap(ctx, cx, cy); err != nil {
			return err
		}
		x.wait(ctx, 0.4)
		if kind == "telefon" {
			value = phoneSuffix(value, field.Text)
		}
		if err := x.Dev.Type(ctx, value); err != nil {
			return err
		}
		shown := value
		if kind != "telefon" {
			shown = strings.Repeat("•", len(value))
		}
		x.step("yozish", field.Label, shown)
		x.wait(ctx, 0.5)
		if btn, ok := continueButton(scr); ok {
			bx, by := btn.Bounds.Center()
			_ = x.Dev.Key(ctx, "KEYCODE_ESCAPE")
			if err := x.Dev.Tap(ctx, bx, by); err != nil {
				return err
			}
			x.step("bosish", btn.Label, "")
		} else {
			_ = x.Dev.Key(ctx, "KEYCODE_ENTER")
		}
		x.wait(ctx, 2.5)
	}
	return errors.New("kirish juda ko'p qadam oldi")
}

func (x *Explorer) loginValue(ctx context.Context, kind string, scr *Screen, acc Account, codes Codes) (string, error) {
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
		_ = scr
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

// loginField — ekrandagi kirish maydoni va uning turi.
func loginField(s *Screen) (Element, string) {
	totpScreen := s.HasText("autentifikator") || s.HasText("authenticator")
	for _, e := range s.Elements {
		if !e.Editable {
			continue
		}
		l := strings.ToLower(e.Label)
		switch {
		case strings.Contains(l, "telefon") || strings.Contains(l, "phone") || strings.HasPrefix(strings.TrimSpace(e.Text), "+998"):
			return e, "telefon"
		case strings.Contains(l, "parol") || e.Password:
			return e, "parol"
		case strings.Contains(l, "kod") || strings.Contains(l, "code"):
			if totpScreen {
				return e, "totp"
			}
			return e, "otp"
		}
	}
	return Element{}, ""
}

// continueButton — "Davom etish", "Kirish", "Kod olish" kabi tugma.
// "Telegram orqali ..." faqat boshqa tugma bo'lmasa: QA raqami uchun server
// Telegram'ni 409 bilan rad etadi va ilova kodni QA qutisiga so'raydi
// (OnDexGO/OnDexPro'da boshqa tugma yo'q). "Passkey" hech qachon.
func continueButton(s *Screen) (Element, bool) {
	wants := []string{"davom", "kirish", "kod olish", "kodni olish", "tasdiqlash", "yuborish", "keyingi"}
	for _, allowTelegram := range []bool{false, true} {
		for _, want := range wants {
			for _, e := range s.Elements {
				l := strings.ToLower(e.Label)
				if !e.Clickable || e.Editable || !strings.Contains(l, want) || strings.Contains(l, "passkey") {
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
