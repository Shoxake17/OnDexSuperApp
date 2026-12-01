package httpx

import (
	"net/url"
	"strings"
)

// IsSafeMediaURL — manzil mijozga ko'rsatish uchun xavfsizmi.
//
// Qabul qilinadi:
//   - bo'sh satr (maydon ixtiyoriy);
//   - `https://host/...`;
//   - nisbiy yo'l `/uploads/...` (lokal disk rejimi — `images.Store`
//     shunday manzil qaytaradi).
//
// Rad etiladi: `javascript:`, `data:`, `file:`, `http://` va sxemasiz
// `//host` (protokolga nisbiy — brauzer uni mutlaq deb o'qiydi).
func IsSafeMediaURL(raw string) bool {
	s := strings.TrimSpace(raw)
	if s == "" {
		return true // maydon ixtiyoriy
	}
	// Nisbiy yo'l — o'z serverimiz. `//host` BUNGA KIRMAYDI.
	if strings.HasPrefix(s, "/") {
		return !strings.HasPrefix(s, "//") && !strings.HasPrefix(s, "/\\")
	}
	u, err := url.Parse(s)
	if err != nil {
		return false
	}
	// `https` — yagona ruxsat etilgan mutlaq sxema. `http` ham rad
	// etiladi: aralash kontent sifatida brauzer uni baribir bloklaydi
	// (68-band aynan shu haqda edi).
	return u.Scheme == "https" && u.Host != ""
}
