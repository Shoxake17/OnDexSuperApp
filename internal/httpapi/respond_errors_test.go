package httpapi

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"chustapp/internal/kit/httpx"
	"chustapp/internal/modules/payments"
)

// 2026-11-30 qo'lda sinov logi: mijoz uzgan so'rov 500/ERROR bo'lib yozilardi,
// to'lov provayderi rad etgani ("opening_account") esa 500 "server xatosi".
func TestHTTPErrorClassifiesCanceledAndProvider(t *testing.T) {
	w := httptest.NewRecorder()
	httpx.Error(w, http.StatusInternalServerError, fmt.Errorf("so'rov: %w", context.Canceled))
	if w.Code != httpx.StatusClientClosed {
		t.Fatalf("bekor qilingan so'rov: %d", w.Code)
	}

	w = httptest.NewRecorder()
	httpx.Error(w, http.StatusInternalServerError, fmt.Errorf("to'lov: %w",
		&payments.ProviderError{Code: 5, Message: `Do'kon holati "opening_account"`}))
	if w.Code != http.StatusBadGateway || !strings.Contains(w.Body.String(), "naqd") ||
		strings.Contains(w.Body.String(), "opening_account") {
		t.Fatalf("provayder rad etdi: %d %s", w.Code, w.Body.String())
	}

	// 503 (funksiya o'chiq): xabar mijozga ko'rinadi, sozlama nomi — yo'q (ONDEXECOSY-544).
	w = httptest.NewRecorder()
	httpx.Unavailable(w, "geokodlash kaliti sozlanmagan (.env: GOOGLE_GEOCODING_API_KEY)")
	if w.Code != http.StatusServiceUnavailable || !strings.Contains(w.Body.String(), "geokodlash kaliti sozlanmagan") ||
		strings.Contains(w.Body.String(), "GOOGLE_GEOCODING_API_KEY") || strings.Contains(w.Body.String(), "server xatosi") {
		t.Fatalf("o'chiq funksiya: %d %s", w.Code, w.Body.String())
	}

	w = httptest.NewRecorder()
	httpx.Error(w, http.StatusInternalServerError, fmt.Errorf("pgx: ulanish uzildi host=db"))
	if w.Code != 500 || strings.Contains(w.Body.String(), "pgx") {
		t.Fatalf("oddiy 5xx tafsiloti yashirilishi kerak: %d %s", w.Code, w.Body.String())
	}
}
