// MM-1.3: domensiz HTTP yordamchilari (avval internal/httpapi ichida edi) -
// modullarning http qismi ham shularni ishlatadi.
package httpx

import (
	"bytes"
	"encoding/json"
	"net/http"
	"time"

	"chustapp/internal/kit/ratelimit"
)

// AllowBoth — ikkita cheklovni ketma-ket tekshiradi va rad etilganda
// tegishli kutish vaqtini qaytaradi.
//
// Birinchisi rad etsa ikkinchisi UMUMAN tekshirilmaydi (token bekorga
// sarflanmasin) — bu `!a.Allow() || !b.Allow()` ning xatti-harakati
// bilan bir xil.
func AllowBoth(a *ratelimit.Limiter, ka string, b *ratelimit.Limiter, kb string) (bool, time.Duration) {
	if ok, wait := a.AllowWithWait(ka); !ok {
		return false, wait
	}
	if ok, wait := b.AllowWithWait(kb); !ok {
		return false, wait
	}
	return true, 0
}

// RateLimited — cheklovni tekshiradi. Rad etilsa javobni (aniq kutish
// vaqti bilan) O'ZI yozadi va `true` qaytaradi.
//
// Chaqirish: `if RateLimited(w, otpIPLimiter, clientIP(r)) { return }`
func RateLimited(w http.ResponseWriter, l *ratelimit.Limiter, key string) bool {
	ok, wait := l.AllowWithWait(key)
	if ok {
		return false
	}
	TooManyRequests(w, wait)
	return true
}

// RateLimitedBoth — ikkita cheklov (odatda IP + global) uchun.
func RateLimitedBoth(w http.ResponseWriter,
	a *ratelimit.Limiter, ka string, b *ratelimit.Limiter, kb string) bool {
	ok, wait := AllowBoth(a, ka, b, kb)
	if ok {
		return false
	}
	TooManyRequests(w, wait)
	return true
}

// NoStore — token javoblari hech qayerda keshlanmasin (RFC 6749 5.1).
func NoStore(w http.ResponseWriter) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Pragma", "no-cache")
}

// WriteRawJSON — oldindan kodlangan JSON (writeJSON bilan bir xil sarlavhalar).
func WriteRawJSON(w http.ResponseWriter, status int, body []byte) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = w.Write(body)
}

func DecodeStrict(raw json.RawMessage, dst any) error {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	return dec.Decode(dst)
}

// DecodeOptionalJSON — tana bo'sh bo'lishi mumkin (masalan, sababsiz bekor qilish).
func DecodeOptionalJSON(r *http.Request, dst any) error {
	if r.Body == nil || r.ContentLength == 0 {
		return nil
	}
	return json.NewDecoder(r.Body).Decode(dst)
}
