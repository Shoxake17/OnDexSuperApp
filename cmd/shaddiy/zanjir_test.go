package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync/atomic"
	"testing"

	"chustapp/internal/tools/shaddiy"
)

// Ikkinchi yugurish KOD SO'RAMAYDI — saqlangan sessiya yangilanadi (raqamga
// kuniga 10 ta kod limiti: 2026-11-30 merchant 429). Yangilanmasa — kod.
func TestStaffReusesSessionWithoutCode(t *testing.T) {
	var codes, refreshes atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/auth/request-code":
			codes.Add(1)
		case "/v2/qa/otp":
			_, _ = w.Write([]byte(`{"code":"111111"}`))
		case "/v2/auth/merchant/otp/verify":
			_, _ = w.Write([]byte(`{"access_token":"A1","refresh_token":"R1"}`))
		case "/v2/auth/token/refresh":
			var b struct {
				RefreshToken string `json:"refresh_token"`
			}
			_ = json.NewDecoder(r.Body).Decode(&b)
			if b.RefreshToken != "R1" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			refreshes.Add(1)
			_, _ = w.Write([]byte(`{"access_token":"A2","refresh_token":"R2"}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()
	cfg := &shaddiy.Config{API: srv.URL, QAKey: "k"}
	c := &chain{cfg: cfg, cfgPath: filepath.Join(t.TempDir(), "config.json"),
		a: &qaAPI{ctx: context.Background(), base: srv.URL, http: srv.Client(),
			codes: shaddiy.Codes{API: srv.URL, QAKey: "k", Client: srv.Client()}}}
	acc := &shaddiy.Account{Phone: "+998000000102"}

	tok, reused, err := c.staff(acc, "ondex-go")
	if err != nil || tok != "A1" || reused || codes.Load() != 1 {
		t.Fatalf("birinchi kirish: %q %v %v kodlar=%d", tok, reused, err, codes.Load())
	}
	tok, reused, err = c.staff(acc, "ondex-go")
	if err != nil || tok != "A2" || !reused || codes.Load() != 1 || refreshes.Load() != 1 {
		t.Fatalf("ikkinchi kirish kod so'ramasligi kerak: %q %v %v kodlar=%d", tok, reused, err, codes.Load())
	}
	if cfg.Sessions["+998000000102|ondex-go"] != "R2" {
		t.Fatalf("aylangan refresh saqlanmadi: %v", cfg.Sessions)
	}
	// R2 server uchun yaroqsiz — kodga qaytadi.
	if _, reused, err = c.staff(acc, "ondex-go"); err != nil || reused || codes.Load() != 2 {
		t.Fatalf("yaroqsiz sessiyada kodga qaytishi kerak: %v %v kodlar=%d", reused, err, codes.Load())
	}
}
