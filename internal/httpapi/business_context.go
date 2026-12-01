package httpapi

import (
	"context"
	"errors"
	"net/http"
	"slices"

	"chustapp/internal/modules/identity/authz"
	"chustapp/internal/modules/identity/users"
)

// Bitta egasi — bir nechta biznes (ONDEXECOSY-507, MP-1a).
//
// ┌─ QANDAY ISHLAYDI ─────────────────────────────────────────────────────┐
// Merchant panel har so'rovda faol biznesni `X-Business-ID` sarlavhasida
// yuboradi. `auth` uni a'zolik katalogi (`authz`) orqali tekshiradi va
// claims'ni SHU biznesga moslaydi: Role = restaurant | store, EntityID =
// biznesning eski obyekt ID'si. Natijada mavjud yuzlab restoran va do'kon
// handlerlari O'ZGARMAYDI — ular avvalgidek `claims.EntityID` bilan ishlaydi.
//
// XAVFSIZLIK (fail closed):
//   - sarlavha bor, lekin tekshiruv o'tmasa — so'rov RAD etiladi (akkauntning
//     o'z biznesiga jimgina tushib ketmaydi);
//   - begona biznes — 404 (borligi oshkor bo'lmaydi);
//   - hozircha FAQAT egasi (xodim ruxsatlari matritsasi MP-4 da: xodim eski
//     handlerlarda egasi huquqini olib qo'ymasligi uchun);
//   - to'xtatilgan/yopilgan biznes yoki tashkilot — 403;
//   - faqat merchant realmi akkaunti (mijoz/kuryer/admin tokeni — 403).
//
// Sarlavhasiz so'rov — eski xatti-harakat (akkauntning o'z roli), shuning
// uchun eski Windows panel build'lari ishlayveradi.
// └───────────────────────────────────────────────────────────────────────┘
const businessHeader = "X-Business-ID"

var (
	errBizContextOff   = errors.New("biznes tanlash bu serverda sozlanmagan")
	errBizNotOwner     = errors.New("bu biznesni faqat egasi boshqara oladi (xodim ruxsatlari keyingi bosqichda)")
	errBizInactive     = errors.New("biznes faol emas — OnDex qo'llab-quvvatlash xizmatiga murojaat qiling")
	errBizNotLinked    = errors.New("biznes panelga ulanmagan — administratorga murojaat qiling")
	errBizWrongAccount = errors.New("bu akkaunt biznes egasi emas")
)

// merchantOwnerRoles — biznes tanlay oladigan akkaunt rollari.
var merchantOwnerRoles = []users.Role{users.RoleRestaurant, users.RoleStore, users.RoleMerchant}

// withBusiness — `X-Business-ID` bo'lsa claims'ni shu biznesga moslaydi.
// Qaytgan status 0 — muvaffaqiyat (yoki sarlavha yo'q).
func (s *Server) withBusiness(ctx context.Context, r *http.Request, c *users.Claims) (*users.Claims, int, error) {
	biz := r.Header.Get(businessHeader)
	if biz == "" {
		return c, 0, nil
	}
	if s.Authz == nil {
		return nil, http.StatusServiceUnavailable, errBizContextOff
	}
	if !slices.Contains(merchantOwnerRoles, c.Role) {
		return nil, http.StatusForbidden, errBizWrongAccount
	}
	acc, err := s.Authz.Check(ctx, c.Subject, biz)
	switch {
	case errors.Is(err, authz.ErrNotFound):
		return nil, http.StatusNotFound, errors.New("biznes topilmadi")
	case errors.Is(err, authz.ErrSuspended):
		return nil, http.StatusForbidden, errBizInactive
	case err != nil:
		return nil, http.StatusInternalServerError, err
	}
	if !acc.IsOwner {
		return nil, http.StatusForbidden, errBizNotOwner
	}
	if acc.Business.Status != authz.BusinessActive || acc.OrgStatus == authz.OrgSuspended || acc.OrgStatus == authz.OrgRejected {
		return nil, http.StatusForbidden, errBizInactive
	}
	if acc.Business.LegacyEntityID == "" {
		return nil, http.StatusConflict, errBizNotLinked
	}
	out := *c
	switch acc.Business.Type {
	case authz.TypeRestaurant:
		out.Role = users.RoleRestaurant
	case authz.TypeStore:
		out.Role = users.RoleStore
		out.StoreCategory = acc.Business.Category
		if out.StoreCategory == "" {
			out.StoreCategory = string(users.StoreCategoryStore)
		}
	default:
		return nil, http.StatusForbidden, errBizNotLinked
	}
	out.EntityID = acc.Business.LegacyEntityID
	out.BusinessID = acc.Business.ID
	return &out, 0, nil
}

// storeCategoryOf — so'rovdagi do'konning turi. Tanlangan biznes bo'lsa
// undan; aks holda (eski bitta-do'kon akkaunti) katalogdagi biznesdan, u ham
// bo'lmasa akkauntdan. Bo'sh kategoriya — oddiy do'kon.
func (s *Server) storeCategoryOf(ctx context.Context, c *users.Claims, u *users.User) users.StoreCategory {
	if c.BusinessID != "" {
		return users.StoreCategory(c.StoreCategory)
	}
	if s.Authz != nil && c.EntityID != "" {
		if b, err := s.Authz.Store().BusinessByLegacy(ctx, authz.TypeStore, c.EntityID); err == nil && b.Category != "" {
			return users.StoreCategory(b.Category)
		}
	}
	if u != nil && u.StoreCategory != "" {
		return u.StoreCategory
	}
	return users.StoreCategoryStore
}

// activeStoreAccount — sessiya egasi faol merchant akkaunti va so'rovdagi
// do'kon ID'si. Tanlangan biznes bo'lsa akkaunt roli store bo'lishi shart emas
// (restoran egasi o'z do'konini boshqaradi).
func (s *Server) activeStoreAccount(ctx context.Context, c *users.Claims) (*users.User, bool) {
	u, err := s.UserRepo.GetByID(ctx, c.Subject)
	if err != nil || u.DeletedAt != nil || c.Role != users.RoleStore || c.EntityID == "" {
		return nil, false
	}
	if c.BusinessID == "" && (u.Role != users.RoleStore || u.EntityID != c.EntityID) {
		return nil, false
	}
	return u, true
}

// storeNames — faol do'konlar (katalog + katalogga hali kirmagan eski
// akkauntlar): ID -> nom, kategoriya bo'yicha filtr ("" — hammasi).
func (s *Server) storeNames(ctx context.Context, category users.StoreCategory) (map[string]string, error) {
	out := map[string]string{}
	inCatalog := map[string]bool{}
	if s.Authz != nil {
		list, err := s.Authz.Store().ListBusinesses(ctx, authz.TypeStore)
		if err != nil {
			return nil, err
		}
		for _, b := range list {
			inCatalog[b.LegacyEntityID] = true
			cat := b.Category
			if cat == "" {
				cat = string(users.StoreCategoryStore)
			}
			if b.Status == authz.BusinessActive && b.LegacyEntityID != "" && (category == "" || cat == string(category)) {
				out[b.LegacyEntityID] = b.Name
			}
		}
	}
	list, err := s.UserRepo.ListByRole(ctx, users.RoleStore)
	if err != nil {
		return nil, err
	}
	for _, u := range list {
		if u == nil || u.EntityID == "" || u.DeletedAt != nil || inCatalog[u.EntityID] {
			continue
		}
		cat := u.StoreCategory
		if cat == "" {
			cat = users.StoreCategoryStore
		}
		if category == "" || cat == category {
			out[u.EntityID] = u.Name
		}
	}
	return out, nil
}
