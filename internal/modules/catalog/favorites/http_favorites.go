package favorites

import (
	"fmt"
	"net/http"
	"slices"

	"chustapp/internal/kit/httpx"
	"chustapp/internal/modules/catalog"
	"chustapp/internal/modules/identity/users"
)

// HTTP — modulning HTTP qismi (MM-1.3, ADR-003). Bog'liqliklarni
// kompozitsiya ildizi (httpapi.Server) beradi; kirish qoidasi Auth orqali.
type HTTP struct {
	Auth          users.AuthFunc
	CatalogRepo   catalog.Repository
	FavoritesRepo Repository
}

func (h *HTTP) RegisterFavorites(mux *http.ServeMux) {
	// ---------- Istaklarim (favorites) ----------
	// Istalgan login qilgan foydalanuvchi o'zining yurak belgisi bilan
	// saqlagan mahsulotlarini boshqaradi. Har doim FAQAT o'z ro'yxati —
	// customer_id JWT claims'dan olinadi, so'rovdan emas (soxtalashtirib
	// bo'lmaydi).

	// POST /favorites/{productId} — mahsulot HAQIQATDA katalogda mavjudligi
	// tekshiriladi (o'chirilgan/soxta ID bilan chalkash yozuv qolmasin).
	// Idempotent: allaqachon saqlangan bo'lsa ham xato qaytarmaydi.
	mux.HandleFunc("POST /favorites/{productId}", h.Auth(nil,
		func(w http.ResponseWriter, r *http.Request) {
			productID := r.PathValue("productId")
			products, err := h.CatalogRepo.GetProductsByIDs(r.Context(), []string{productID})
			if err != nil {
				httpx.Error(w, http.StatusInternalServerError, err)
				return
			}
			if len(products) == 0 {
				httpx.Error(w, http.StatusNotFound, catalog.ErrNotFound)
				return
			}
			// Yuqori chegara — avval umuman yo'q edi: bitta akkaunt
			// sikl bilan cheksiz yozuv qo'shib, bazani shishirishi
			// mumkin edi. 500 ta — haqiqiy foydalanuvchi uchun mo'l.
			// Tekshiruv IDEMPOTENTLIKNI buzmasligi kerak, shuning
			// uchun allaqachon saqlangan mahsulot chegaradan qat'i
			// nazar qayta qo'shilaveradi (aks holda ro'yxat to'lganda
			// yurakni qayta bosish xato berardi).
			const maxFavorites = 500
			existing, err := h.FavoritesRepo.ListProductIDs(r.Context(), users.ClaimsFrom(r).Subject)
			if err != nil {
				httpx.Error(w, http.StatusInternalServerError, err)
				return
			}
			if len(existing) >= maxFavorites && !slices.Contains(existing, productID) {
				httpx.Error(w, http.StatusBadRequest,
					fmt.Errorf("istaklar ro'yxati to'lgan (maksimal %d)", maxFavorites))
				return
			}
			if err := h.FavoritesRepo.Add(r.Context(), users.ClaimsFrom(r).Subject, productID); err != nil {
				httpx.Error(w, http.StatusInternalServerError, err)
				return
			}
			httpx.WriteJSON(w, http.StatusOK, map[string]bool{"favorited": true})
		}))

	// DELETE /favorites/{productId} — ro'yxatda bo'lmasa ham xato
	// qaytarmaydi (mijoz ikki marta bossa ham xavfsiz).
	mux.HandleFunc("DELETE /favorites/{productId}", h.Auth(nil,
		func(w http.ResponseWriter, r *http.Request) {
			productID := r.PathValue("productId")
			if err := h.FavoritesRepo.Remove(r.Context(), users.ClaimsFrom(r).Subject, productID); err != nil {
				httpx.Error(w, http.StatusInternalServerError, err)
				return
			}
			httpx.WriteJSON(w, http.StatusOK, map[string]bool{"favorited": false})
		}))

	// GET /favorites/ids — YENGIL versiya: faqat ID'lar ro'yxati, hech
	// qanday katalog/restoran boyitishisiz (GET /favorites'dan farqli).
	// Mijoz ilovasi menyu/turkum ekranlarida yurak belgisining boshlang'ich
	// holatini bilish uchun FAQAT ID kerak — to'liq (nomi/narxi/rasmi/
	// restorani bilan) ro'yxatni so'rash har safar keraksiz katalog+
	// restoran DB so'rovlariga olib kelardi (ayniqsa mijoz ko'p restoran
	// menyusini ochib-yopib yursa).
	mux.HandleFunc("GET /favorites/ids", h.Auth(nil,
		func(w http.ResponseWriter, r *http.Request) {
			ids, err := h.FavoritesRepo.ListProductIDs(r.Context(), users.ClaimsFrom(r).Subject)
			if err != nil {
				httpx.Error(w, http.StatusInternalServerError, err)
				return
			}
			httpx.WriteJSON(w, http.StatusOK, ids)
		}))

	// GET /favorites — mijozning to'liq "Istaklarim" ro'yxati (mahsulot +
	// restoran ma'lumoti bilan, /products/search bilan bir xil
	// ProductSearchResult shaklida — mijoz ilovasi bir xil kartochka
	// vidjetini qayta ishlata oladi).
	mux.HandleFunc("GET /favorites", h.Auth(nil,
		func(w http.ResponseWriter, r *http.Request) {
			ids, err := h.FavoritesRepo.ListProductIDs(r.Context(), users.ClaimsFrom(r).Subject)
			if err != nil {
				httpx.Error(w, http.StatusInternalServerError, err)
				return
			}
			if len(ids) == 0 {
				httpx.WriteJSON(w, http.StatusOK, []any{})
				return
			}
			products, err := h.CatalogRepo.GetProductsByIDs(r.Context(), ids)
			if err != nil {
				httpx.Error(w, http.StatusInternalServerError, err)
				return
			}
			byID := make(map[string]*catalog.Product, len(products))
			for _, p := range products {
				byID[p.ID] = p
			}
			restaurantCache := map[string]*catalog.Restaurant{}
			// ids tartibi (ListProductIDs — eng yangisi birinchi) saqlanadi;
			// GetProductsByIDs buni kafolatlamaydi.
			out := make([]*catalog.ProductSearchResult, 0, len(ids))
			for _, id := range ids {
				p, ok := byID[id]
				if !ok {
					continue // mahsulot keyinchalik restoran tomonidan o'chirilgan
				}
				rest, ok := restaurantCache[p.RestaurantID]
				if !ok {
					rest, _ = h.CatalogRepo.GetRestaurant(r.Context(), p.RestaurantID)
					restaurantCache[p.RestaurantID] = rest
				}
				res := &catalog.ProductSearchResult{Product: *p}
				if rest != nil {
					res.AttachRestaurant(rest)
				}
				out = append(out, res)
			}
			httpx.WriteJSON(w, http.StatusOK, out)
		}))
}
