package users

import (
	"context"
	"net/http"
)

// ┌─ SO'ROV EGASI - IDENTITY MODULINING OCHIQ API'SI (MM-1.3) ─────────────┐
// Autentifikatsiya middleware'i (httpapi) tekshirilgan Claims'ni so'rov
// kontekstiga yozadi; har qanday modulning `http.go` si uni shu yerdan
// o'qiydi. Avval kalit httpapi ichida yopiq edi va shuning uchun barcha
// endpointlar o'sha paketda yashashga majbur edi.
// └────────────────────────────────────────────────────────────────────────┘

type claimsCtxKey struct{}

// WithClaims — tekshirilgan so'rov egasini kontekstga qo'yadi (faqat
// autentifikatsiya middleware'i chaqiradi).
func WithClaims(ctx context.Context, c *Claims) context.Context {
	return context.WithValue(ctx, claimsCtxKey{}, c)
}

// ClaimsFrom — so'rov egasi; middleware'dan o'tmagan so'rovda nil.
func ClaimsFrom(r *http.Request) *Claims {
	c, _ := r.Context().Value(claimsCtxKey{}).(*Claims)
	return c
}

// AuthFunc — rol talab qiluvchi middleware imzosi. Modul uni tashqaridan
// oladi (httpapi beradi), o'zi token tekshirmaydi: kirish qoidasi BITTA joyda.
type AuthFunc func(roles []Role, next http.HandlerFunc) http.HandlerFunc

// EntityIDFor — so'rovdagi restoran ID'sini tekshiradi.
//
// Admin istalgan restoran bilan ishlay oladi; restoran akkaunti esa
// FAQAT o'zi bilan. Bu tekshiruv bitta joyda: har bir handler ichida
// qo'lda yozilsa, birortasida unutilishi mumkin edi.
func EntityIDFor(c *Claims, requested string) (string, bool) {
	if c.Role == RoleAdmin {
		if requested == "" {
			return "", false
		}
		return requested, true
	}
	if c.EntityID == "" || (requested != "" && requested != c.EntityID) {
		return "", false
	}
	return c.EntityID, true
}
