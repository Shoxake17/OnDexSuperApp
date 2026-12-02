package storage

import "strings"

// ModuleSchemas — MM-2.1 (ADR-003): jadvallari o'z sxemasiga ko'chgan
// modullar (`migrations/0084_module_schemas.sql`). Tartib `search_path`
// tartibi: modul sxemalari `public` DAN OLDIN, shunda nomi bilan yozilgan
// so'rov (`FROM users`) jadvalning o'ziga boradi, `public` dagi moslik
// view'iga emas.
//
// O'z sxemasini boshidan nom bilan ishlatadigan modullar (reservation,
// tablebill, flow, shop) bu ro'yxatda YO'Q - ular har doim `shop.products`
// kabi to'liq nom yozadi.
var ModuleSchemas = []string{
	"identity", "notify", "orders", "payments", "wallet", "couriers",
	"catalog", "tables", "partner", "merchant", "support", "assistant",
}

// SearchPath — ilova ulanishlari va migratsiyalar uchun `search_path`.
func SearchPath() string {
	return strings.Join(ModuleSchemas, ", ") + ", public"
}
