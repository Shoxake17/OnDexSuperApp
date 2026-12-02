package identityhttp

import (
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"time"

	"chustapp/internal/kit/httpx"
	"chustapp/internal/modules/identity"
	"chustapp/internal/modules/identity/users"
	"chustapp/internal/modules/orders/delivery"
	"chustapp/internal/modules/orders/orderaccess"
)

func (h *HTTP) RegisterMeRoutes(mux *http.ServeMux) {
	// POST /me — mijoz o'z ismi/familiyasini saqlaydi.
	//
	// Bu endpoint AVVAL UMUMAN YO'Q EDI: `users.name` ustuni bor edi-yu,
	// mijoz ilovasida uni to'ldirishning hech qanday yo'li yo'q edi va
	// profil har doim "Mijoz" deb ko'rsatardi.
	mux.HandleFunc("POST /me", h.Auth(nil,
		func(w http.ResponseWriter, r *http.Request) {
			var req struct {
				FirstName string `json:"first_name"`
				LastName  string `json:"last_name"`
			}
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				httpx.Error(w, http.StatusBadRequest, err)
				return
			}
			if err := h.AuthSvc.UpdateName(r.Context(), users.ClaimsFrom(r).Subject,
				req.FirstName, req.LastName); err != nil {
				httpx.Error(w, http.StatusBadRequest, err)
				return
			}
			u, err := h.UserRepo.GetByID(r.Context(), users.ClaimsFrom(r).Subject)
			if err != nil {
				httpx.Error(w, http.StatusInternalServerError, err)
				return
			}
			httpx.WriteJSON(w, http.StatusOK, u)
		}))

	// POST /me/password — parol o'rnatish/o'zgartirish.
	//
	// JORIY PAROL: akkauntda parol allaqachon bo'lsa, `current_password`
	// SHART. Avval bu tekshiruv yo'q edi va o'g'irlangan token (masalan
	// qulfsiz qolgan telefon) egasiga parolni jimgina almashtirib,
	// pastdagi `Revoke` orqali HAQIQIY egani tizimdan chiqarib yuborish
	// imkonini berardi. Parol hali yo'q bo'lsa (SMS bilan kirgan yoki
	// endigina raqamini tasdiqlagan foydalanuvchi) so'ralmaydi —
	// ro'yxatdan o'tish oqimi aynan shu holatdan foydalanadi.
	//
	// SESSIYALAR: parol o'zgargach BARCHA eski sessiyalar BEKOR
	// QILINADI. Sabab: parol o'zgartirishning asosiy holati —
	// "akkauntim buzilgan deb o'ylayapman". Eski token tirik qolsa,
	// hujumchi 30 kun davomida kira olardi va parol o'zgarishi
	// ma'nosiz bo'lardi.
	//
	// YANGI TOKEN: bekor qilish chaqiruvchining O'Z tokenini ham
	// yaroqsiz qiladi, shuning uchun javobda darhol yangi token
	// beriladi. Busiz foydalanuvchi parolni o'zgartirgani uchun
	// "jazolanib", tizimdan chiqarib yuborilardi.
	mux.HandleFunc("POST /me/password", h.Auth(nil,
		func(w http.ResponseWriter, r *http.Request) {
			var req struct {
				CurrentPassword string `json:"current_password"`
				Password        string `json:"password"`
				PasswordConfirm string `json:"password_confirm"`
			}
			if !httpx.DecodeJSON(w, r, &req) {
				return
			}
			c := users.ClaimsFrom(r)
			uid := c.Subject
			// SMS kod bilan HOZIRGINA kirgan bo'lsa joriy parol
			// so'ralmaydi — parolini unutgan odam uni ayta olmaydi,
			// SMS esa egalikni isbotlaydi. Muddat 15 daqiqa
			// (`users.PhoneProofWindow`), ya'ni o'g'irlangan token
			// bu imtiyozni uzoq saqlab qolmaydi.
			if err := h.AuthSvc.SetPassword(r.Context(), uid,
				req.CurrentPassword, req.Password, req.PasswordConfirm,
				c.HasFreshPhoneProof(time.Now())); err != nil {
				respondAuthError(w, err, http.StatusBadRequest)
				return
			}
			h.Revoked.Revoke(r.Context(), uid)
			u, err := h.UserRepo.GetByID(r.Context(), uid)
			if err != nil {
				httpx.Error(w, http.StatusInternalServerError, err)
				return
			}
			// Markaziy sessiyadagi mijoz (137): BARCHA sessiyalar markazda
			// ham yopiladi va shu qurilmaga YANGI sessiya beriladi —
			// parolni almashtirgan odam o'zi chiqib ketmaydi.
			if h.Identity == nil {
				httpx.Unavailable(w, "sessiya xizmati sozlanmagan")
				return
			}
			if users.RealmForRole(u.Role) == users.RealmCustomer {
				if _, err := h.Identity.RevokeAllForUser(r.Context(), uid, "password_changed"); err != nil {
					httpx.Error(w, http.StatusInternalServerError, err)
					return
				}
				tok, err := h.Identity.Create(r.Context(), identity.CreateInput{UserID: uid, ClientID: identity.CustomerClientID,
					AMR: []string{"pwd"}, Meta: identity.Meta{IP: httpx.ClientIP(r), UserAgent: r.UserAgent(), DeviceName: r.Header.Get("X-Ondex-Client")}})
				if err != nil {
					httpx.Error(w, http.StatusInternalServerError, err)
					return
				}
				httpx.NoStore(w)
				httpx.WriteJSON(w, http.StatusOK, map[string]any{"password_set": true, "token": tok.AccessToken,
					"access_token": tok.AccessToken, "refresh_token": tok.RefreshToken, "expires_at": tok.ExpiresAt})
				return
			}
			// Merchant/admin: barcha markaziy sessiyalar yopiladi — o'z ilovasiga
			// qaytadan kiradi (eski HS256 token endi YO'Q, ONDEXECOSY-483).
			if _, err := h.Identity.RevokeAllForUser(r.Context(), uid, "password_changed"); err != nil {
				httpx.Error(w, http.StatusInternalServerError, err)
				return
			}
			httpx.WriteJSON(w, http.StatusOK, map[string]any{"password_set": true, "relogin_required": true})
		}))

	// POST /me/delete-account — "Akkauntni o'chirish" (Google Play/App
	// Store talabi: hisobni o'chirish imkoni ilova ICHIDA ham bo'lishi
	// shart, faqat veb sahifada emas — veb nusxasi
	// https://ondex.uz/delete-account).
	//
	// FAQAT MIJOZ: kuryer/affitsiant/restoran akkauntlari xodim
	// yozuviga ergashadi va o'z hayot davri qoidasiga ega
	// (`staff-module-architecture`) — bu yo'l ularga aralashmaydi.
	//
	// MA'LUMOT SAQLANADI. Faqat kirish yopiladi va barcha sessiyalar
	// bekor qilinadi (`AuthSvc.DeleteAccount` izohiga qarang). Akkaunt
	// keyin O'SHA telefon/email bilan qayta tasdiqlansa avtomatik
	// tiklanadi.
	mux.HandleFunc("POST /me/delete-account", h.Auth([]users.Role{users.RoleCustomer},
		func(w http.ResponseWriter, r *http.Request) {
			var req struct {
				CurrentPassword string `json:"current_password"`
			}
			if !httpx.DecodeJSON(w, r, &req) {
				return
			}
			c := users.ClaimsFrom(r)
			if err := h.AuthSvc.DeleteAccount(r.Context(), c.Subject,
				req.CurrentPassword, c.HasFreshPhoneProof(time.Now())); err != nil {
				respondAuthError(w, err, http.StatusBadRequest)
				return
			}
			// Qo'lidagi token (shu jumladan hozirgi so'rovniki) DARHOL
			// yaroqsiz bo'ladi — "chiqish" emas, akkaunt yopilishi.
			h.Revoked.Revoke(r.Context(), c.Subject)
			if h.Identity != nil {
				// Markaziy sessiyalar ham (137) — o'chirilgan akkaunt hech qaysi qurilmada qolmaydi.
				// bug.md 10: bekor qilinmasa jimgina o'tib ketmasin — o'chirilgan
				// akkaunt sessiyasi qolishi xavfsizlik hodisasi.
				if _, err := h.Identity.RevokeAllForUser(r.Context(), c.Subject, "account_deleted"); err != nil {
					slog.Error("akkaunt o'chirildi, lekin markaziy sessiyalar bekor qilinmadi", "user", c.Subject, "err", err)
				}
			}
			httpx.WriteJSON(w, http.StatusOK, map[string]any{"deleted": true})
		}))

	mux.HandleFunc("GET /me", h.Auth(nil,
		func(w http.ResponseWriter, r *http.Request) {
			u, err := h.UserRepo.GetByID(r.Context(), users.ClaimsFrom(r).Subject)
			if err != nil {
				httpx.Error(w, http.StatusNotFound, err)
				return
			}
			httpx.WriteJSON(w, http.StatusOK, u)
		}))

	// GET /me/address — mijozning xaritadan tanlagan yetkazib berish
	// manzilini qaytaradi (hali tanlanmagan bo'lsa bo'sh/0 qiymatlar).
	mux.HandleFunc("GET /me/address", h.Auth(nil,
		func(w http.ResponseWriter, r *http.Request) {
			u, err := h.UserRepo.GetByID(r.Context(), users.ClaimsFrom(r).Subject)
			if err != nil {
				httpx.Error(w, http.StatusNotFound, err)
				return
			}
			httpx.WriteJSON(w, http.StatusOK, u.Address)
		}))

	// POST /me/address — xarita ekranida "Tayyor" bosilganda manzil
	// tafsilotlari shu foydalanuvchi akkauntiga saqlanadi. Faqat mijoz
	// (RoleCustomer) emas, ISTALGAN login qilgan foydalanuvchiga ochiq —
	// aks holda avval kuryer/boshqa rolga o'tgan akkaunt (bir xil telefon
	// raqami customer_app'da ham ishlatilaveradi) 403 bilan bloklanib
	// qolar edi, garchi bu shunchaki shaxsiy manzilni saqlash bo'lsa ham.
	mux.HandleFunc("POST /me/address", h.Auth(nil,
		func(w http.ResponseWriter, r *http.Request) {
			var addr users.AddressDetails
			if err := json.NewDecoder(r.Body).Decode(&addr); err != nil {
				httpx.Error(w, http.StatusBadRequest, err)
				return
			}
			// Matn maydonlarining uzunligi (bug.md 26-band): avval
			// chegara umuman yo'q edi va profilga ~1 MB matn saqlash
			// mumkin edi — u keyin panelga, kuryerga va chekka
			// chiqardi.
			if err := addr.Validate(); err != nil {
				httpx.Error(w, http.StatusBadRequest, err)
				return
			}
			// Koordinata tekshiruvi + hudud tekshiruvi bitta chaqiruvda
			// (`CheckPoint`). Hudud tekshiruvi buyurtma bosqichiga
			// yetmasdan, manzil saqlanayotgan paytdayoq aytilgani ma'qul.
			switch err := delivery.CheckPoint(addr.Lat, addr.Lng); {
			case errors.Is(err, delivery.ErrBadCoords):
				httpx.Error(w, http.StatusBadRequest, errors.New("lat/lng noto'g'ri"))
				return
			case errors.Is(err, delivery.ErrOutsideArea):
				httpx.Error(w, http.StatusBadRequest, orderaccess.ErrOutsideServiceArea)
				return
			}
			if err := h.UserRepo.UpdateAddress(r.Context(), users.ClaimsFrom(r).Subject, addr); err != nil {
				httpx.Error(w, http.StatusBadRequest, err)
				return
			}
			httpx.WriteJSON(w, http.StatusOK, addr)
		}))

	// ---------- Buyurtmalar (token talab qilinadi) ----------

	// POST /orders — istalgan login qilgan foydalanuvchi (faqat mijoz
	// bilan cheklanmagan — Yandex Eats/Wolt'dagi kabi kuryer yoki restoran
	// xodimi ham shaxsan o'zi uchun taom buyurtma qila oladi; bir xil
	// telefon raqami avval kuryer bo'lib ro'yxatdan o'tgan bo'lsa, endi u
	// customer_app'da 403 bilan bloklanib qolmasligi kerak). Buyurtma
	// beruvchi FAQAT product_id + qty yuboradi; narx, nom va restoran
	// katalogdan aniqlanadi (narxni soxtalashtirib bo'lmaydi).
}
