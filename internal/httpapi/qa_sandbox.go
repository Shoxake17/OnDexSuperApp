package httpapi

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"sync"
	"time"

	"chustapp/internal/modules/catalog"
)

// ┌─ QA SANDBOX (ONDEXECOSY-509) ─────────────────────────────────────────┐
// Shaddiy QA agenti PROD'da sinaydi. Haqiqiy odamlarga tegmasligi uchun:
//
//   - `QA_RESTAURANTS` dagi restoranlar (Shaddiy Test) oddiy mijozga
//     KO'RINMAYDI: ro'yxat, qidiruv, kartochka, menyu, agent API.
//   - QA akkaunti (`QA_PHONES`) ro'yxatda FAQAT shu restoranlarni ko'radi.
//   - Buyurtma ikki tomonga ham yopiq: oddiy mijoz test restoraniga, QA
//     akkaunti haqiqiy restoranga buyurtma BERA OLMAYDI (server tekshiradi).
//
// Kesh: QA javobi doim tokenli so'rovga — `publicCache` uni `private`
// qiladi, ya'ni umumiy (CDN) keshga test restoranlari tushmaydi.
// └───────────────────────────────────────────────────────────────────────┘

var errQARestaurant = errors.New("restoran topilmadi")

// qaUserCache — foydalanuvchi QA akkauntimi (5 daqiqa kesh: har ro'yxat
// so'rovida bazaga bormaslik uchun).
type qaUserCache struct {
	mu sync.Mutex
	m  map[string]qaUserEntry
}

type qaUserEntry struct {
	qa  bool
	exp time.Time
}

func (s *Server) qaSandboxOn() bool { return len(s.QARestaurants) > 0 }

// isQARestaurant — restoran Shaddiy test restoranimi.
func (s *Server) isQARestaurant(id string) bool { return s.QARestaurants[id] }

// isQAUser — akkaunt QA ro'yxatidami (sandbox yoqilganda).
func (s *Server) isQAUser(ctx context.Context, userID string) bool {
	return s.qaSandboxOn() && s.isQAAccount(ctx, userID)
}

// qaAdminSafePaths — QA admin uchun ham ochiq yozuvchi so'rovlar (sessiya
// boshqaruvi, jonli kanal bileti): ular ma'lumot o'zgartirmaydi.
var qaAdminSafePaths = map[string]bool{
	"/auth/logout": true, "/v2/auth/logout": true, "/ws/ticket": true,
}

// qaAdminReadOnly — QA admin (QA_PHONES dagi admin akkaunti, ONDEXECOSY-510)
// FAQAT O'QIYDI: Shaddiy admin panelning hamma sahifasini ochadi, lekin
// haqiqiy restoran, foydalanuvchi yoki pulga tegadigan hech bir yozuvchi
// so'rov o'tmaydi. Tekshiruv serverda — klient chetlab o'ta olmaydi.
func (s *Server) qaAdminReadOnly(r *http.Request, userID string) bool {
	switch r.Method {
	case http.MethodGet, http.MethodHead, http.MethodOptions:
		return false
	}
	if qaAdminSafePaths[r.URL.Path] {
		return false
	}
	return s.isQAAccount(r.Context(), userID)
}

var errQAAdminReadOnly = errors.New("QA admin faqat o'qiydi — o'zgartirish ruxsat etilmagan")

// isQAAccount — akkaunt QA_PHONES ro'yxatidami (5 daqiqa kesh).
func (s *Server) isQAAccount(ctx context.Context, userID string) bool {
	if userID == "" || s.AuthSvc == nil || !s.AuthSvc.QAEnabled() {
		return false
	}
	now := time.Now()
	s.qaUsers.mu.Lock()
	if e, ok := s.qaUsers.m[userID]; ok && now.Before(e.exp) {
		s.qaUsers.mu.Unlock()
		return e.qa
	}
	s.qaUsers.mu.Unlock()
	u, err := s.UserRepo.GetByID(ctx, userID)
	if err != nil {
		return false
	}
	qa := s.AuthSvc.IsQAPhone(u.Phone)
	s.qaUsers.mu.Lock()
	if s.qaUsers.m == nil || len(s.qaUsers.m) > 10000 {
		s.qaUsers.m = map[string]qaUserEntry{}
	}
	s.qaUsers.m[userID] = qaUserEntry{qa: qa, exp: now.Add(5 * time.Minute)}
	s.qaUsers.mu.Unlock()
	return qa
}

// qaViewer — so'rov QA akkauntidanmi. Claims kontekstda bo'lmasa (ochiq
// endpoint) Bearer token FAQAT shu yerda — sandbox yoqilganda — tekshiriladi:
// oddiy so'rovlar uchun qo'shimcha imzo tekshiruvi yo'q.
func (s *Server) qaViewer(r *http.Request) bool {
	if !s.qaSandboxOn() {
		return false
	}
	c := claimsFrom(r)
	if c == nil {
		h := r.Header.Get("Authorization")
		if !strings.HasPrefix(h, "Bearer ") {
			return false
		}
		parsed, err := s.parseBearer(r.Context(), strings.TrimPrefix(h, "Bearer "))
		if err != nil {
			return false
		}
		if s.Revoked != nil && parsed.IssuedAt != nil && s.Revoked.IsRevoked(parsed.Subject, parsed.IssuedAt.Time) {
			return false
		}
		c = parsed
	}
	return s.isQAUser(r.Context(), c.Subject)
}

// qaFilterRestaurants — oddiy mijozga test restoranlarsiz, QA akkauntiga
// FAQAT test restoranlari.
func (s *Server) qaFilterRestaurants(r *http.Request, list []*catalog.Restaurant) []*catalog.Restaurant {
	if !s.qaSandboxOn() {
		return list
	}
	qa := s.qaViewer(r)
	out := make([]*catalog.Restaurant, 0, len(list))
	for _, rest := range list {
		if s.isQARestaurant(rest.ID) == qa {
			out = append(out, rest)
		}
	}
	return out
}

// withoutQARestaurants — test restoranlarisiz ro'yxat (platforma statistikasi).
func (s *Server) withoutQARestaurants(list []*catalog.Restaurant) []*catalog.Restaurant {
	if !s.qaSandboxOn() {
		return list
	}
	out := make([]*catalog.Restaurant, 0, len(list))
	for _, r := range list {
		if !s.isQARestaurant(r.ID) {
			out = append(out, r)
		}
	}
	return out
}

// qaRestaurantIDs — sandbox restoranlari ID'lari (SQL istisnosi uchun).
func (s *Server) qaRestaurantIDs() []string {
	ids := make([]string, 0, len(s.QARestaurants))
	for id := range s.QARestaurants {
		ids = append(ids, id)
	}
	return ids
}

// qaFilterSearch — qidiruv natijalari uchun `qaFilterRestaurants` qoidasi.
func (s *Server) qaFilterSearch(r *http.Request, list []*catalog.ProductSearchResult) []*catalog.ProductSearchResult {
	if !s.qaSandboxOn() {
		return list
	}
	qa := s.qaViewer(r)
	out := make([]*catalog.ProductSearchResult, 0, len(list))
	for _, p := range list {
		if s.isQARestaurant(p.RestaurantID) == qa {
			out = append(out, p)
		}
	}
	return out
}

// qaHiddenFrom — bu restoran so'rovchiga yashirinmi (kartochka/menyu):
// test restorani faqat QA akkauntiga ko'rinadi.
func (s *Server) qaHiddenFrom(r *http.Request, restaurantID string) bool {
	return s.isQARestaurant(restaurantID) && !s.qaViewer(r)
}

// qaOrderGuard — buyurtma sandbox chegarasini kesib o'tmaydi: QA akkaunti
// faqat test restoraniga, oddiy mijoz faqat haqiqiy restoranga.
func (s *Server) qaOrderGuard(ctx context.Context, customerID, restaurantID string) error {
	if !s.qaSandboxOn() {
		return nil
	}
	if s.isQARestaurant(restaurantID) != s.isQAUser(ctx, customerID) {
		return errQARestaurant
	}
	return nil
}
