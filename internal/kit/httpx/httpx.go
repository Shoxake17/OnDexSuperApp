// Package httpx — barcha modullarning HTTP qismi uchun umumiy javob
// yordamchilari (MM-1.3, ADR-003).
//
// Avval bular `internal/httpapi` ning yopiq funksiyalari edi va shuning
// uchun har bir endpoint shu bitta paketda yashashga majbur edi. Endi
// modul o'z `http.go` ida xuddi shu xatti-harakatni (xato matni, 499,
// 5xx yashirish, JSON) qayta yozmasdan ishlatadi. `kit` modullarni
// bilmaydi: modulga xos xatolar o'z javobini `Responder` orqali o'zi
// beradi (masalan to'lov provayderi rad etishi -> 502).
package httpx

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// StatusClientClosed — mijoz so'rovni o'zi bekor qilgan (nginx 499).
// Bu server xatosi emas: 500 qaytarilsa ogohlantirish shovqini va
// noto'g'ri SLO bo'lardi.
const StatusClientClosed = 499

// Responder — o'z HTTP javobini biladigan xato (modulga xos).
type Responder interface {
	error
	HTTPStatus() int
	HTTPBody() map[string]string
}

// NewID — 16 belgili tasodifiy hex ID.
func NewID() string {
	b := make([]byte, 8)
	if _, err := rand.Read(b); err != nil {
		panic("crypto/rand ishlamadi: " + err.Error())
	}
	return hex.EncodeToString(b)
}

// WriteJSON — JSON javob.
func WriteJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

// TooManyRequests — 429 + Retry-After va odam tilidagi kutish vaqti.
func TooManyRequests(w http.ResponseWriter, wait time.Duration) {
	secs := int(wait.Seconds())
	if secs < 1 {
		secs = 1
	}
	w.Header().Set("Retry-After", strconv.Itoa(secs))
	WriteJSON(w, http.StatusTooManyRequests, map[string]any{
		"error":       "Juda ko'p urinish — " + HumanDuration(secs) + " kuting",
		"retry_after": secs,
	})
}

// HumanDuration — "2 daqiqa 5 soniya" ko'rinishi.
func HumanDuration(secs int) string {
	if secs < 60 {
		return strconv.Itoa(secs) + " soniya"
	}
	m := secs / 60
	s := secs % 60
	if m >= 60 {
		h := m / 60
		m %= 60
		if m == 0 {
			return strconv.Itoa(h) + " soat"
		}
		return strconv.Itoa(h) + " soat " + strconv.Itoa(m) + " daqiqa"
	}
	if s == 0 {
		return strconv.Itoa(m) + " daqiqa"
	}
	return strconv.Itoa(m) + " daqiqa " + strconv.Itoa(s) + " soniya"
}

// Unavailable — sozlanmagan ixtiyoriy funksiya (503). `.env` haqidagi
// texnik izoh foydalanuvchiga ko'rsatilmaydi, faqat logga.
func Unavailable(w http.ResponseWriter, msg string) {
	user := msg
	if i := strings.Index(user, " (.env:"); i >= 0 {
		user = user[:i]
	}
	slog.Warn("funksiya o'chiq", "xabar", msg)
	WriteJSON(w, http.StatusServiceUnavailable, map[string]string{"error": user, "code": "unavailable"})
}

// Error — xato javobi. 5xx matni foydalanuvchiga ko'rsatilmaydi (ichki
// tafsilot sizmasin), mijoz bekor qilgan so'rov 499, `Responder` o'z
// javobini beradi.
func Error(w http.ResponseWriter, status int, err error) {
	if errors.Is(err, context.Canceled) {
		slog.Info("mijoz so'rovni bekor qildi", "err", err)
		WriteJSON(w, StatusClientClosed, map[string]string{"error": "so'rov bekor qilindi"})
		return
	}
	var r Responder
	if errors.As(err, &r) {
		slog.Warn("modul xatosi", "status", r.HTTPStatus(), "err", r.Error())
		WriteJSON(w, r.HTTPStatus(), r.HTTPBody())
		return
	}
	if status >= 500 {
		slog.Error("server xatosi", "status", status, "err", err)
		WriteJSON(w, status, map[string]string{"error": "server xatosi, keyinroq urinib ko'ring"})
		return
	}
	WriteJSON(w, status, map[string]string{"error": err.Error()})
}

// DecodeJSON — so'rov tanasini o'qiydi; xato bo'lsa 400 yozib false qaytaradi.
func DecodeJSON(w http.ResponseWriter, r *http.Request, dst any) bool {
	if err := json.NewDecoder(r.Body).Decode(dst); err != nil {
		Error(w, http.StatusBadRequest, errors.New("so'rov formati noto'g'ri"))
		return false
	}
	return true
}

// DecodeRaw — `decodeJSON` bilan bir xil, lekin XOM tanani ham
// qaytaradi.
//
// Nega kerak: to'lov provayderining callback'i nizo chiqqanda yagona
// dalil bo'ladi, shuning uchun u AYNAN kelgan holida bazaga yoziladi.
// Struct'ga dekodlangan nusxa yetarli emas — undagi noma'lum
// maydonlar yo'qoladi.
func DecodeRaw(w http.ResponseWriter, r *http.Request, dst any) ([]byte, bool) {
	raw, err := io.ReadAll(r.Body)
	if err != nil {
		Error(w, http.StatusBadRequest, errors.New("so'rovni o'qib bo'lmadi"))
		return nil, false
	}
	if err := json.Unmarshal(raw, dst); err != nil {
		Error(w, http.StatusBadRequest, errors.New("so'rov formati noto'g'ri"))
		return nil, false
	}
	return raw, true
}
