package httpapi

import (
	"net/http"
	"net/http/httptest"

	"testing"

	"chustapp/internal/kit/httpx"
)

// Haqiqiy CORS middleware bilan: ochiq javob origin'ga bog'liq emas (`*`),
// tokenli javob esa ruxsat etilgan origin'ni aks ettiradi.
func TestPublicCache_WithRealCORS(t *testing.T) {
	const origin = "https://panel.example"
	h := withCORS(httpx.PublicCache(5, 30, func(w http.ResponseWriter, r *http.Request) { httpx.WriteJSON(w, 200, map[string]string{"v": "a"}) }), []string{origin}, false)
	get := func(hdr map[string]string) *httptest.ResponseRecorder {
		req := httptest.NewRequest("GET", "/x", nil)
		for k, v := range hdr {
			req.Header.Set(k, v)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}
	// Native ilova (Origin yo'q) ham, brauzer ham BIR XIL nusxani oladi.
	for name, hdr := range map[string]map[string]string{
		"native":  nil,
		"brauzer": {"Origin": origin},
		"begona":  {"Origin": "https://boshqa.example"},
	} {
		if got := get(hdr).Header().Get("Access-Control-Allow-Origin"); got != "*" {
			t.Errorf("%s: ACAO = %q, kutilgan *", name, got)
		}
	}
	rec := get(map[string]string{"Origin": origin, "Authorization": "Bearer t"})
	if got := rec.Header().Get("Access-Control-Allow-Origin"); got != origin {
		t.Errorf("tokenli: ACAO = %q, kutilgan %q", got, origin)
	}
}
