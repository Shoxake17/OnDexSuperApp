package identity

import (
	"net/http"

	"chustapp/internal/modules/identity/users"
)

// ┌─ CORE SHARTNOMASI: KIRISH VA ROLLAR (ARX-2, ONDEXECOSY-649) ─────────┐
// Boshqa xizmatlar (Restoran, Market, ...) endpointlarini himoyalash uchun
// identity'ning ICHKI paketini (`identity/users`) emas, shu ildiz paketni
// import qiladi - xizmat chegarasi qoidasi R8 (kit/qalint).
//
// Hozircha tur taxalluslari (alias): xatti-harakat `users` bilan bir xil,
// ya'ni mavjud kod o'zgarmaydi. Xizmat alohida serverga ko'chganda shu
// shartnoma JWKS bilan tokenni o'zi tekshiradigan amalga almashadi.
// └───────────────────────────────────────────────────────────────────────┘

// AuthFunc — rol bo'yicha himoya o'rami.
type AuthFunc = users.AuthFunc

// Role — foydalanuvchi roli.
type Role = users.Role

// Claims — tokendagi ma'lumot.
type Claims = users.Claims

// Rollar.
const (
	RoleCustomer   = users.RoleCustomer
	RoleRestaurant = users.RoleRestaurant
	RoleWaiter     = users.RoleWaiter
	RoleCourier    = users.RoleCourier
	RoleStore      = users.RoleStore
	RoleMerchant   = users.RoleMerchant
	RoleAdmin      = users.RoleAdmin
)

// ClaimsFrom — so'rovdagi token ma'lumoti (Auth o'ramidan keyin).
func ClaimsFrom(r *http.Request) *Claims { return users.ClaimsFrom(r) }
