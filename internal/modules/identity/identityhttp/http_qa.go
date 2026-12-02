package identityhttp

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"

	"chustapp/internal/kit/httpx"
	"chustapp/internal/kit/ratelimit"
)

// qaIPLimiter — QA qutisi endpointi (kalitni terib topishga qarshi).
var qaIPLimiter = ratelimit.New(0.5, 10).Shared("qaIPLimiter")

// ParseQAKeyHash — `QA_KEY_SHA256` (64 belgili hex) ni tekshiradi.
// Bo'sh qiymat — QA qutisi o'chiq (nil, nil).
func ParseQAKeyHash(raw string) ([]byte, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, nil
	}
	b, err := hex.DecodeString(raw)
	if err != nil || len(b) != sha256.Size {
		return nil, errors.New("QA_KEY_SHA256 64 belgili hex (SHA-256) bo'lishi kerak")
	}
	return b, nil
}

// qaKeyValid — `Authorization: QA <kalit>` serverdagi izga mosmi.
func (h *HTTP) qaKeyValid(r *http.Request) bool {
	key, ok := strings.CutPrefix(r.Header.Get("Authorization"), "QA ")
	if !ok || key == "" || len(key) > 256 {
		return false
	}
	sum := sha256.Sum256([]byte(key))
	return subtle.ConstantTimeCompare(sum[:], h.QAKeyHash) == 1
}

// registerQARoutes — Shaddiy QA agenti uchun (ONDEXECOSY-509).
//
// GET /v2/qa/otp?phone=+998... — QA akkauntiga yuborilgan kodni BIR MARTA
// qaytaradi. `QA_KEY_SHA256` sozlanmagan bo'lsa endpoint yo'qdek (404).
func (h *HTTP) RegisterQARoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /v2/qa/otp", func(w http.ResponseWriter, r *http.Request) {
		if len(h.QAKeyHash) == 0 {
			http.NotFound(w, r)
			return
		}
		if httpx.RateLimited(w, qaIPLimiter, httpx.ClientIP(r)) {
			return
		}
		if !h.qaKeyValid(r) {
			slog.Warn("qa: noto'g'ri kalit", "ip", httpx.ClientIP(r))
			httpx.Error(w, http.StatusUnauthorized, errors.New("QA kaliti noto'g'ri"))
			return
		}
		code, ok := h.AuthSvc.TakeQACode(r.URL.Query().Get("phone"))
		httpx.NoStore(w)
		if !ok {
			httpx.Error(w, http.StatusNotFound, fmt.Errorf("bu raqam uchun kod yo'q (avval ilovada kod so'rang)"))
			return
		}
		slog.Info("qa: kod olindi")
		httpx.WriteJSON(w, http.StatusOK, map[string]any{"code": code})
	})
}
