package main

// `shaddiy kalit` va `shaddiy tayyorla` (ONDEXECOSY-521): QA akkauntlarini
// prod'da odam aralashuvisiz ochadi.
//
//	kalit    — QA kaliti va QA raqamlari config.json'ga (bir marta); ekranga
//	           faqat kalitning SHA-256 izi va server sozlamalari chiqadi.
//	tayyorla — API orqali: mijoz va admin raqamlari ro'yxatdan o'tadi, test
//	           restoran egasi TOTP ulaydi, kuryer + ofitsiant + 2 taom qo'shiladi,
//	           admin parol + TOTP oladi. Parollar va TOTP kalitlari FAQAT
//	           config.json'ga yoziladi (ekranga hech qachon). Idempotent.

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"chustapp/internal/tools/shaddiy"
)

// QA raqamlari: "+998 00" operatori yo'q — raqam tirik odamniki bo'lolmaydi.
var defaultQAPhones = map[string]string{
	"mijoz": "+998000000101", "kuryer": "+998000000102", "ofitsiant": "+998000000103",
	"merchant": "+998000000104", "admin": "+998000000105",
}

var qaAccountOrder = []string{"mijoz", "kuryer", "ofitsiant", "merchant", "admin"}

func runKalit() error {
	cfg, path, err := shaddiy.LoadConfig()
	if err != nil {
		// Namuna endi yozildi — qayta o'qiymiz.
		if cfg, path, err = shaddiy.LoadConfig(); err != nil {
			return err
		}
	}
	if cfg.QAKey == "" {
		b := make([]byte, 32)
		if _, err := rand.Read(b); err != nil {
			return err
		}
		cfg.QAKey = base64.RawURLEncoding.EncodeToString(b)
	}
	if cfg.Accounts == nil {
		cfg.Accounts = map[string]shaddiy.Account{}
	}
	var phones []string
	for _, k := range qaAccountOrder {
		a := cfg.Accounts[k]
		if !strings.HasPrefix(a.Phone, "+998") || len(a.Phone) != 13 {
			a.Phone = defaultQAPhones[k]
		}
		cfg.Accounts[k] = a
		phones = append(phones, a.Phone)
	}
	if err := shaddiy.SaveConfig(cfg, path); err != nil {
		return err
	}
	sum := sha256.Sum256([]byte(cfg.QAKey))
	fmt.Println("✔ sozlama:", path)
	fmt.Println("Server .env uchun (sir EMAS — faqat iz va raqamlar):")
	fmt.Println("  QA_KEY_SHA256=" + hex.EncodeToString(sum[:]))
	fmt.Println("  QA_PHONES=" + strings.Join(phones, ","))
	fmt.Println("  QA_ADMIN_PHONE=" + cfg.Accounts["admin"].Phone)
	return nil
}

// qaAPI — prod API mijozi (faqat QA akkauntlari uchun).
type qaAPI struct {
	ctx   context.Context
	base  string
	http  *http.Client
	codes shaddiy.Codes
}

type apiErr struct {
	Status int
	Msg    string
}

func (e *apiErr) Error() string { return fmt.Sprintf("HTTP %d: %s", e.Status, e.Msg) }

func (a *qaAPI) call(method, path, bearer string, body, out any) error {
	var rd io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(a.ctx, method, a.base+path, rd)
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "Shaddiy-QA/1")
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	res, err := a.http.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	if res.StatusCode >= 300 {
		var e struct {
			Error string `json:"error"`
		}
		_ = json.Unmarshal(raw, &e)
		if e.Error == "" {
			e.Error = strings.TrimSpace(string(raw))
		}
		return &apiErr{Status: res.StatusCode, Msg: e.Error}
	}
	if out != nil {
		return json.Unmarshal(raw, out)
	}
	return nil
}

// code — kod so'raydi va QA qutisidan oladi.
func (a *qaAPI) code(phone string) (string, error) {
	if err := a.call("POST", "/auth/request-code", "", map[string]string{"phone": phone}, nil); err != nil {
		return "", fmt.Errorf("kod so'rash: %w", err)
	}
	return a.codes.QAOTP(a.ctx, phone)
}

type outcome struct {
	Tokens *struct {
		AccessToken  string `json:"access_token"`
		RefreshToken string `json:"refresh_token"`
	} `json:"tokens"`
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token"`
	// MFA bosqichi — server uni TEKIS qaytaradi (httpapi.writeOutcome):
	// {"mfa_required":true,"mfa_token":"..","method":".."}.
	MFAToken string `json:"mfa_token"`
	Method   string `json:"method"`
}

func (o *outcome) pending() bool { return o.MFAToken != "" && o.Method != "" }

func (o *outcome) access() string {
	if o.Tokens != nil && o.Tokens.AccessToken != "" {
		return o.Tokens.AccessToken
	}
	return o.AccessToken
}

func (o *outcome) refresh() string {
	if o.Tokens != nil && o.Tokens.RefreshToken != "" {
		return o.Tokens.RefreshToken
	}
	return o.RefreshToken
}

func strongPassword() string {
	b := make([]byte, 18)
	_, _ = rand.Read(b)
	return "Qa-" + base64.RawURLEncoding.EncodeToString(b) + "7!"
}

// secondFactor — merchant/admin MFA bosqichlari: parol o'rnatish, parol,
// TOTP ulash yoki TOTP. Yangi parol/kalit `acc` ga yoziladi (chaqiruvchi saqlaydi).
func (a *qaAPI) secondFactor(o *outcome, acc *shaddiy.Account) (string, error) {
	fin, err := a.mfa(o, acc)
	if err != nil {
		return "", err
	}
	return fin.access(), nil
}

// mfa — MFA bosqichlaridan o'tadi va yakuniy tokenlarni (refresh bilan) qaytaradi.
func (a *qaAPI) mfa(o *outcome, acc *shaddiy.Account) (*outcome, error) {
	for i := 0; i < 5 && o.pending(); i++ {
		tok := o.MFAToken
		next := &outcome{}
		switch o.Method {
		case "password_set":
			if acc.Password == "" {
				acc.Password = strongPassword()
			}
			if err := a.call("POST", "/v2/auth/mfa/password", "", map[string]string{"mfa_token": tok,
				"password": acc.Password, "password_confirm": acc.Password}, next); err != nil {
				return nil, fmt.Errorf("parol o'rnatish: %w", err)
			}
		case "password":
			if acc.Password == "" {
				return nil, errors.New("akkauntda parol bor, lekin config.json'da yo'q — egasi tiklashi kerak")
			}
			if err := a.call("POST", "/v2/auth/mfa/factor", "", map[string]string{"mfa_token": tok,
				"password": acc.Password}, next); err != nil {
				return nil, fmt.Errorf("parol: %w", err)
			}
		case "totp_enroll":
			var en struct {
				Secret string `json:"secret"`
			}
			if err := a.call("POST", "/v2/auth/mfa/totp/enroll", "", map[string]string{"mfa_token": tok}, &en); err != nil {
				return nil, fmt.Errorf("TOTP ulash: %w", err)
			}
			acc.TOTPSecret = en.Secret
			c, err := shaddiy.TOTP(en.Secret)
			if err != nil {
				return nil, err
			}
			if err := a.call("POST", "/v2/auth/mfa/totp/confirm", "", map[string]string{"mfa_token": tok, "code": c}, next); err != nil {
				return nil, fmt.Errorf("TOTP tasdiq: %w", err)
			}
		case "totp":
			if acc.TOTPSecret == "" {
				return nil, errors.New("TOTP allaqachon ulangan, lekin kaliti config.json'da yo'q — egasi tiklash kodi bilan qayta ulashi kerak")
			}
			c, err := shaddiy.TOTP(acc.TOTPSecret)
			if err != nil {
				return nil, err
			}
			if err := a.call("POST", "/v2/auth/mfa/verify", "", map[string]string{"mfa_token": tok, "code": c}, next); err != nil {
				return nil, fmt.Errorf("TOTP: %w", err)
			}
		default:
			return nil, fmt.Errorf("kutilmagan bosqich %q", o.Method)
		}
		o = next
	}
	if o.access() != "" {
		return o, nil
	}
	return nil, errors.New("sessiya ochilmadi")
}

func (a *qaAPI) logout(tok string) {
	_ = a.call("POST", "/v2/auth/logout", tok, map[string]string{}, nil)
}

func runTayyorla() error {
	cfg, path, err := shaddiy.LoadConfig()
	if err != nil {
		return err
	}
	if cfg.QAKey == "" {
		return errors.New("QA kaliti yo'q — avval `shaddiy kalit`")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	cl := &http.Client{Timeout: 20 * time.Second}
	a := &qaAPI{ctx: ctx, base: strings.TrimRight(cfg.API, "/"), http: cl,
		codes: shaddiy.Codes{API: cfg.API, QAKey: cfg.QAKey, Client: cl}}
	save := func() {
		if err := shaddiy.SaveConfig(cfg, path); err != nil {
			fmt.Println("✖ config.json saqlanmadi:", err)
		}
	}
	var problems []string
	report := func(name string, err error) {
		if err != nil {
			problems = append(problems, name+": "+err.Error())
			fmt.Println("  ✖", name+":", err)
			return
		}
		fmt.Println("  ✔", name)
	}

	// 1. Mijoz — oddiy ro'yxatdan o'tish (kod QA qutisidan).
	mij := cfg.Accounts["mijoz"]
	merr := a.customer(&mij, true)
	cfg.Accounts["mijoz"] = mij
	save()
	report("mijoz (parol)", merr)
	// 2. Test restoran egasi: kod -> TOTP ulash; kuryer, ofitsiant, menyu.
	mer := cfg.Accounts["merchant"]
	restID, err := a.merchant(&mer, cfg)
	cfg.Accounts["merchant"] = mer
	save()
	report("merchant (TOTP + xodimlar + menyu)", err)
	if restID != "" {
		fmt.Println("    test restoran:", restID)
	}
	// 3. Admin: kod -> parol -> TOTP (QA_ADMIN_PHONE bilan ko'tarilgan bo'lsa).
	adm := cfg.Accounts["admin"]
	err = a.admin(&adm)
	cfg.Accounts["admin"] = adm
	save()
	report("admin (parol + TOTP)", err)

	if len(problems) > 0 {
		return fmt.Errorf("%d ta bosqich bajarilmadi (yuqoriga qarang) — tuzatilgach `shaddiy tayyorla` ni qayta ishga tushiring", len(problems))
	}
	fmt.Println("✔ hammasi tayyor — `shaddiy run -sekin`")
	return nil
}

func (a *qaAPI) signupCustomer(phone string) error {
	return a.customer(&shaddiy.Account{Phone: phone}, false)
}

// customer — kod bilan kirish (yo'q bo'lsa ro'yxatdan o'tish). withPassword:
// OnDex ilovasi telefon + PAROL so'raydi — parol yo'q bo'lsa o'rnatiladi
// (kod bilan hozirgina kirilgani uchun joriy parol so'ralmaydi).
func (a *qaAPI) customer(acc *shaddiy.Account, withPassword bool) error {
	if withPassword && acc.Password != "" {
		var out outcome
		err := a.call("POST", "/auth/login", "", map[string]string{"login": acc.Phone, "password": acc.Password}, &out)
		if err == nil {
			a.logout(out.access())
			return nil
		}
	}
	c, err := a.code(acc.Phone)
	if err != nil {
		return err
	}
	var out outcome
	if err := a.call("POST", "/auth/verify", "", map[string]string{"phone": acc.Phone, "code": c}, &out); err != nil {
		return err
	}
	tok := out.access()
	if tok == "" {
		return errors.New("sessiya ochilmadi")
	}
	defer a.logout(tok)
	if !withPassword {
		return nil
	}
	pwd := strongPassword()
	if err := a.call("POST", "/me/password", tok, map[string]string{"password": pwd, "password_confirm": pwd}, nil); err != nil {
		return fmt.Errorf("parol o'rnatish: %w", err)
	}
	acc.Password = pwd
	return nil
}

func (a *qaAPI) merchant(acc *shaddiy.Account, cfg *shaddiy.Config) (string, error) {
	c, err := a.code(acc.Phone)
	if err != nil {
		return "", fmt.Errorf("%w (test restoran yaratilganmi va QA_RESTAURANTS'dami?)", err)
	}
	var o outcome
	if err := a.call("POST", "/v2/auth/merchant/otp/verify", "", map[string]string{"phone": acc.Phone, "code": c,
		"client_id": "merchant-web", "device_name": "Shaddiy QA"}, &o); err != nil {
		return "", err
	}
	tok, err := a.secondFactor(&o, acc)
	if err != nil {
		return "", err
	}
	defer a.logout(tok)
	var me struct {
		EntityID string `json:"entity_id"`
	}
	if err := a.call("GET", "/me", tok, nil, &me); err != nil || me.EntityID == "" {
		return "", fmt.Errorf("restoran ID topilmadi: %v", err)
	}
	rid := me.EntityID
	// Xodimlar (bor bo'lsa 409 — o'tkaziladi).
	for _, s := range []struct{ key, pos, name string }{{"kuryer", "courier", "Shaddiy Kuryer"}, {"ofitsiant", "waiter", "Shaddiy Ofitsiant"}} {
		body := map[string]any{"first_name": s.name, "last_name": "QA", "phone": cfg.Accounts[s.key].Phone,
			"position": s.pos, "app_access": true, "hired_on": time.Now().Format("2006-01-02"),
			"schedule": map[string]any{"days": []int{1, 2, 3, 4, 5, 6, 7}, "start": "00:00", "end": "23:59"}}
		if err := a.call("POST", "/restaurants/"+rid+"/staff", tok, body, nil); err != nil {
			var ae *apiErr
			if !errors.As(err, &ae) || ae.Status != http.StatusConflict {
				return rid, fmt.Errorf("xodim %s: %w", s.key, err)
			}
		}
	}
	return rid, a.menu(tok, rid)
}

// menu — kamida 2 ta SOTUVDAGI taom. `available` berilmasa taom o'chiq
// yaratiladi (2026-11-30: zanjir "sotuvdagi taom yo'q" deb to'xtadi) —
// mavjud o'chiq QA taomlari ham yoqiladi (POST to'liq yozuv bilan yangilaydi).
func (a *qaAPI) menu(tok, rid string) error {
	var menu []map[string]any
	if err := a.call("GET", "/restaurants/"+rid+"/products", tok, nil, &menu); err != nil {
		return fmt.Errorf("menyu: %w", err)
	}
	for _, p := range menu {
		if p["available"] == true {
			continue
		}
		p["available"] = true
		if err := a.call("POST", "/restaurants/"+rid+"/products", tok, p, nil); err != nil {
			return fmt.Errorf("taomni sotuvga qo'yish: %w", err)
		}
	}
	for i, p := range []map[string]any{{"name": "Shaddiy osh", "category": "Taomlar", "price_tiyin": 100000, "available": true},
		{"name": "Shaddiy choy", "category": "Ichimliklar", "price_tiyin": 50000, "available": true}} {
		if i < len(menu) {
			continue
		}
		if err := a.call("POST", "/restaurants/"+rid+"/products", tok, p, nil); err != nil {
			return fmt.Errorf("taom: %w", err)
		}
	}
	return nil
}

func (a *qaAPI) admin(acc *shaddiy.Account) error {
	c, err := a.code(acc.Phone)
	if err != nil {
		return err
	}
	var o outcome
	if err := a.call("POST", "/v2/auth/admin/otp/verify", "", map[string]string{"phone": acc.Phone, "code": c,
		"client_id": "admin-web", "device_name": "Shaddiy QA"}, &o); err != nil {
		var ae *apiErr
		if !errors.As(err, &ae) || ae.Status != http.StatusUnauthorized {
			return err
		}
		// Hali admin emas: raqam avval mijoz sifatida ochiladi (QA_ADMIN_PHONE
		// faqat MAVJUD akkauntni ko'taradi). Kod ishlatildi — 60 s pauza.
		fmt.Println("    admin akkaunti hali yo'q — mijoz sifatida ochilmoqda (61 s kutish)...")
		select {
		case <-a.ctx.Done():
			return a.ctx.Err()
		case <-time.After(61 * time.Second):
		}
		if err := a.signupCustomer(acc.Phone); err != nil {
			return err
		}
		return errors.New("akkaunt ochildi — endi server API'ni qayta ishga tushirishi kerak (QA_ADMIN_PHONE), keyin `shaddiy tayyorla` ni qayta ishga tushiring")
	}
	tok, err := a.secondFactor(&o, acc)
	if err != nil {
		return err
	}
	a.logout(tok)
	return nil
}
