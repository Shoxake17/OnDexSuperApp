package e2e

import (
	"context"
	"crypto/md5" //nolint:gosec // Poster imzosi
	"encoding/hex"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"chustapp/internal/e2e/report"
	"chustapp/internal/modules/kassa"
)

// posterWebhook — Poster ilovasi siri bilan imzolangan voqea tanasi.
func posterWebhook(object, objectID, action string, ts int64, secret string) map[string]any {
	parts := []string{"e2ecafe", object, objectID, action, strconv.FormatInt(ts, 10), secret}
	sum := md5.Sum([]byte(strings.Join(parts, ";"))) //nolint:gosec // Poster imzosi
	id, _ := strconv.Atoi(objectID)
	return map[string]any{"account": "e2ecafe", "account_number": "123456", "object": object, "object_id": id,
		"action": action, "time": strconv.FormatInt(ts, 10), "verify": hex.EncodeToString(sum[:])}
}

// kassaPosterApp (ONDEXECOSY-684): OnDex Poster ilovasi.
//   - OAuth: panel havola oladi (faqat restoran), "go" holatni cookie'ga
//     qo'yib Poster'ga yo'naltiradi, callback kodni tokenga almashtiradi:
//     ulanish app_linked, akkaunt logini bilan; buzilgan holat/kod - 400;
//   - webhook: imzosiz/soxta - 403, to'g'risi 200 {"status":"accept"},
//     takror voqea navbatga ikkinchi marta tushmaydi; ishlovchi menyu
//     voqeasida Poster narxini darhol oladi va oxirgi webhook vaqtini yozadi;
//   - Poster'da ilova o'chirilsa ulanish app_linked=false bo'ladi.
func kassaPosterApp(t *testing.T, w *World, base string) {
	t.Helper()
	w.Do(t, w.Customer, "POST", base+"/oauth/start", nil).Expect(t, 403)
	var start struct {
		URL string `json:"url"`
	}
	w.Do(t, w.Owner, "POST", base+"/oauth/start", nil).Expect(t, 200).JSON(t, &start)
	if !strings.Contains(start.URL, base+"/oauth/go?s=") {
		t.Fatalf("OAuth havolasi: %q", start.URL)
	}
	cl := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	type reply struct {
		StatusCode int
		Header     http.Header
		cookies    []*http.Cookie
	}
	get := func(path string, cookies ...*http.Cookie) reply {
		req, _ := http.NewRequest(http.MethodGet, w.Srv.URL+path, nil)
		for _, c := range cookies {
			req.AddCookie(c)
		}
		start := time.Now()
		resp, err := cl.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		pathOnly, _, _ := strings.Cut(path, "?")
		Rec.AddCall(report.Call{Scenario: w.scenario, Step: w.step, Method: http.MethodGet, Path: pathOnly,
			Route: MatchRoute(Routes, http.MethodGet, pathOnly), Status: resp.StatusCode,
			Ms: float64(time.Since(start).Microseconds()) / 1000, Actor: "brauzer/Poster"})
		return reply{StatusCode: resp.StatusCode, Header: resp.Header, cookies: resp.Cookies()}
	}
	if r := get(base + "/oauth/go?s=buzilgan"); r.StatusCode != 400 {
		t.Fatalf("buzilgan holat 400 bo'lishi kerak: %d", r.StatusCode)
	}
	goResp := get(start.URL[strings.Index(start.URL, base):])
	loc := goResp.Header.Get("Location")
	if goResp.StatusCode != http.StatusFound || !strings.Contains(loc, "/auth?") || !strings.Contains(loc, "application_id="+PosterAppID) ||
		!strings.Contains(loc, "response_type=code") {
		t.Fatalf("Poster'ga yo'naltirish: %d %q", goResp.StatusCode, loc)
	}
	var cookie *http.Cookie
	for _, c := range goResp.cookies {
		if c.Name == "ondex_poster_oauth" && c.HttpOnly && c.Secure {
			cookie = c
		}
	}
	if cookie == nil {
		t.Fatal("OAuth holati cookie'si (HttpOnly, Secure) yo'q")
	}
	if r := get(base+"/oauth/callback?code=noto'g'ri&account=e2ecafe", cookie); r.StatusCode != 400 {
		t.Fatalf("noto'g'ri kod 400: %d", r.StatusCode)
	}
	if r := get(base + "/oauth/callback?code=" + PosterOAuthCode + "&account=e2ecafe"); r.StatusCode != 400 {
		t.Fatalf("holatsiz callback 400: %d", r.StatusCode)
	}
	if r := get(base+"/oauth/callback?code="+PosterOAuthCode+"&account=e2ecafe", cookie); r.StatusCode != 200 {
		t.Fatalf("callback: %d", r.StatusCode)
	}
	var st struct {
		AppAvailable bool              `json:"app_available"`
		Connection   *kassa.Connection `json:"connection"`
	}
	w.Do(t, w.Owner, "GET", base, nil).Expect(t, 200).JSON(t, &st)
	if !st.AppAvailable || st.Connection == nil || !st.Connection.AppLinked || st.Connection.AccountLogin != "e2ecafe" ||
		st.Connection.Account != "123456" {
		t.Fatalf("OAuth ulanishi: %+v", st.Connection)
	}

	// ── Webhook ──
	ts := w.now().Unix()
	w.Do(t, nil, "POST", base+"/webhook", posterWebhook("product", "101", "changed", ts, "boshqa-sir")).Expect(t, 403)
	w.Do(t, nil, "POST", base+"/webhook", map[string]any{"account": "x"}).Expect(t, 400)
	w.Poster.SetPrice("Kapuchino", 2900000)
	ok := w.Do(t, nil, "POST", base+"/webhook", posterWebhook("product", "101", "changed", ts, PosterAppSecret)).Expect(t, 200)
	if !strings.Contains(string(ok.Body), `"accept"`) {
		t.Fatalf("Poster javobi: %s", ok.Body)
	}
	w.Do(t, nil, "POST", base+"/webhook", posterWebhook("product", "101", "changed", ts, PosterAppSecret)).Expect(t, 200)
	if n := w.api.KassaSvc.ProcessWebhooks(context.Background()); n != 1 {
		t.Fatalf("takror voqea bir marta ishlanishi kerak, ishlandi: %d", n)
	}
	var menu []map[string]any
	w.Do(t, w.Owner, "GET", "/restaurants/"+RestA+"/products", nil).Expect(t, 200).JSON(t, &menu)
	price := -1.0
	for _, p := range menu {
		if p["name"] == "Kapuchino" {
			price = p["price_tiyin"].(float64)
		}
	}
	if price != 2900000 {
		t.Fatalf("webhook'dan keyin narx darhol yangilanishi kerak: %v", price)
	}
	w.Do(t, w.Owner, "GET", base, nil).Expect(t, 200).JSON(t, &st)
	if st.Connection.LastWebhookAt.IsZero() {
		t.Fatal("oxirgi webhook vaqti yozilmadi")
	}

	w.Do(t, nil, "POST", base+"/webhook", posterWebhook("application", "1", "removed", ts+1, PosterAppSecret)).Expect(t, 200)
	w.api.KassaSvc.ProcessWebhooks(context.Background())
	w.Do(t, w.Owner, "GET", base, nil).Expect(t, 200).JSON(t, &st)
	if st.Connection.AppLinked {
		t.Fatal("Poster'da ilova o'chirilgach app_linked=false bo'lishi kerak")
	}
	// Qayta shaxsiy token bilan ulanadi (keyingi ssenariylar uchun).
	w.Do(t, w.Owner, "POST", base+"/connect", map[string]any{"token": PosterToken}).Expect(t, 200)
}
