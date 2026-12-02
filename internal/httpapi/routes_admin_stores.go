package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"time"

	"chustapp/internal/kit/httpx"
	"chustapp/internal/modules/identity/authz"
	"chustapp/internal/modules/identity/users"
)

// partnerPasswordHash — superadmin hamkor (restoran, do'kon) akkaunti uchun
// kiritgan BOSHLANG'ICH parolni xeshlaydi. Parol bo'sh bo'lsa ("", nil):
// akkaunt faqat SMS/Telegram kod bilan kiradi (avvalgi xatti-harakat).
//
// ┌─ NEGA PhoneVerified=true ──────────────────────────────────────────┐
// `LoginWithPassword` tasdiqlanmagan telefonni rad etadi. Hamkor akkaunti
// SUPERADMIN tomonidan yaratiladi, ya'ni raqamni admin kafolatlaydi —
// aks holda hamkor parol bilan birinchi marta kira olmasdi (parolni
// o'rnatish uchun avval kod bilan kirishi shart bo'lardi).
//
// Xavf: admin raqamni xato yozsa, akkaunt begona raqamga bog'lanadi.
// Lekin u akkauntga parolni FAQAT admin biladi, haqiqiy egasi esa kod
// bilan kirsa ham baribir shu akkauntga tushadi (yangi akkaunt emas),
// va `/me/password` bilan parolni almashtirsa admin paroli o'chadi.
// └────────────────────────────────────────────────────────────────────┘
func partnerPasswordHash(ctx context.Context, password string) (string, error) {
	if password == "" {
		return "", nil
	}
	if err := users.ValidatePassword(password); err != nil {
		return "", err
	}
	return users.HashPassword(ctx, password)
}

// registerAdminStoreRoutes — superadmin do'konlarni boshqaradi.
//
// ┌─ BITTA EGASI — BIR NECHTA BIZNES (ONDEXECOSY-507) ───────────────────┐
// Do'kon — `businesses` katalogidagi yozuv (type store, turi `category`).
// Telefon raqam merchant realmida ALLAQACHON bo'lsa (masalan restoran
// egasi), yangi akkaunt OCHILMAYDI: do'kon o'sha egasining tashkilotiga
// biznes sifatida qo'shiladi va u Merchant panelda pastki karta menyusidan
// Restoran <-> Do'kon almashtiradi. Raqam kuryer/ofitsiantniki bo'lsa — 409
// (xodim akkaunti biznes egasiga aylantirilmaydi).
// └──────────────────────────────────────────────────────────────────────┘
func (s *Server) registerAdminStoreRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /admin/stores", s.auth([]users.Role{users.RoleAdmin}, s.adminListStores))
	mux.HandleFunc("POST /admin/stores", s.auth([]users.Role{users.RoleAdmin}, s.adminAction("store.create", false, s.adminCreateStore)))
	mux.HandleFunc("POST /admin/stores/{id}", s.auth([]users.Role{users.RoleAdmin}, s.adminUpdateStore))
	mux.HandleFunc("DELETE /admin/stores/{id}", s.auth([]users.Role{users.RoleAdmin}, s.adminAction("store.delete", true, s.adminDeleteStore)))
}

type storeCreateReq struct {
	Name     string `json:"name"`     // do'kon nomi (majburiy)
	Phone    string `json:"phone"`    // egasi telefoni (majburiy)
	Category string `json:"category"` // qurt | store | pharmacy (majburiy)
	Password string `json:"password"` // YANGI akkaunt uchun boshlang'ich parol (ixtiyoriy)
}

func (s *Server) adminCreateStore(w http.ResponseWriter, r *http.Request) {
	var req storeCreateReq
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&req); err != nil {
		httpx.Error(w, http.StatusBadRequest, err)
		return
	}
	name := strings.TrimSpace(req.Name)
	if name == "" || strings.TrimSpace(req.Phone) == "" {
		httpx.Error(w, http.StatusBadRequest, errors.New("name va phone majburiy"))
		return
	}
	if len([]rune(name)) > 120 {
		httpx.Error(w, http.StatusBadRequest, errors.New("do'kon nomi juda uzun"))
		return
	}
	// Kategoriya MAJBURIY va yopiq ro'yxatdan: u POS panelida qaysi
	// sahifalar ochiq ekanligini belgilaydi.
	category, err := users.ParseStoreCategory(req.Category)
	if err != nil {
		httpx.Error(w, http.StatusBadRequest, err)
		return
	}
	phone, err := users.NormalizePhone(req.Phone)
	if err != nil {
		httpx.Error(w, http.StatusBadRequest, err)
		return
	}
	by := users.ClaimsFrom(r).Subject
	owner, err := s.UserRepo.GetByPhoneRealm(r.Context(), users.RealmMerchant, phone)
	switch {
	case err == nil:
		s.attachStoreToOwner(w, r, owner, name, category, by, req.Password != "")
	case errors.Is(err, users.ErrUserNotFound):
		s.createStoreAccount(w, r, req.Password, phone, name, category, by)
	default:
		httpx.Error(w, http.StatusInternalServerError, err)
	}
}

// attachStoreToOwner — mavjud merchant egasiga yangi do'kon biznesi.
func (s *Server) attachStoreToOwner(w http.ResponseWriter, r *http.Request, owner *users.User, name string, category users.StoreCategory, by string, passwordGiven bool) {
	if owner.IsDeleted() {
		httpx.Error(w, http.StatusConflict, errors.New("bu raqamdagi akkaunt o'chirilgan — boshqa raqam kiriting"))
		return
	}
	if !slices.Contains(merchantOwnerRoles, owner.Role) {
		httpx.Error(w, http.StatusConflict, errors.New("bu raqam xodim (kuryer/ofitsiant) akkaunti — biznes egasi bo'la olmaydi"))
		return
	}
	if s.Authz == nil {
		httpx.Error(w, http.StatusConflict, errors.New("bu telefon raqam allaqachon ro'yxatda"))
		return
	}
	if passwordGiven {
		slog.Info("do'kon mavjud egaga qo'shildi — kiritilgan parol e'tiborsiz (egasi o'z paroli bilan kiradi)", "owner", owner.ID)
	}
	biz, err := s.addStoreBusiness(r.Context(), owner, httpx.NewID(), name, category, by)
	if err != nil {
		httpx.Error(w, http.StatusInternalServerError, err)
		return
	}
	slog.Info("do'kon mavjud egaga biriktirildi", "store", biz.LegacyEntityID, "business", biz.ID, "owner", owner.ID, "by", by)
	httpx.WriteJSON(w, http.StatusCreated, map[string]any{
		"store": map[string]string{"id": biz.LegacyEntityID, "business_id": biz.ID, "name": name,
			"phone": owner.Phone, "category": string(category)},
		"attached": true, "password_ignored": passwordGiven,
		"owner": map[string]string{"id": owner.ID, "name": owner.Name, "role": string(owner.Role)},
	})
}

// createStoreAccount — yangi egasi akkaunti + katalogda do'kon biznesi.
func (s *Server) createStoreAccount(w http.ResponseWriter, r *http.Request, password, phone, name string, category users.StoreCategory, by string) {
	hash, err := partnerPasswordHash(r.Context(), password)
	if err != nil {
		httpx.Error(w, http.StatusBadRequest, err)
		return
	}
	account := users.User{
		ID: httpx.NewID(), Phone: phone, Name: name,
		Role: users.RoleStore, EntityID: httpx.NewID(), StoreCategory: category,
		PasswordHash: hash, PhoneVerified: hash != "",
		CreatedAt: time.Now(),
	}
	if err := s.UserRepo.Create(r.Context(), &account); err != nil {
		httpx.Error(w, http.StatusInternalServerError, err)
		return
	}
	bizID := ""
	if s.Authz != nil {
		// Katalogga yozilmasa ham akkaunt ishlaydi (eski yo'l) — faqat log.
		if b, err := s.addStoreBusiness(r.Context(), &account, account.EntityID, name, category, by); err != nil {
			slog.Error("do'kon katalogga yozilmadi", "store", account.EntityID, "err", err)
		} else {
			bizID = b.ID
		}
	}
	slog.Info("do'kon akkaunti yaratildi", "store", account.EntityID, "by", by)
	httpx.WriteJSON(w, http.StatusCreated, map[string]any{
		"store": map[string]string{"id": account.EntityID, "business_id": bizID, "name": name, "phone": phone,
			"category": string(category)},
		"attached": false,
		"account":  account,
	})
}

// addStoreBusiness — egasining tashkilotiga (yo'q bo'lsa yaratib) do'kon biznesi.
func (s *Server) addStoreBusiness(ctx context.Context, owner *users.User, legacyID, name string, category users.StoreCategory, by string) (*authz.Business, error) {
	st := s.Authz.Store()
	org, err := st.OwnedOrg(ctx, owner.ID)
	if errors.Is(err, authz.ErrNotFound) {
		orgName := strings.TrimSpace(owner.Name)
		if orgName == "" {
			orgName = name
		}
		org = &authz.Organization{ID: httpx.NewID(), Name: orgName, OwnerUserID: owner.ID}
		if err := st.CreateOrganization(ctx, org); err != nil {
			return nil, err
		}
		// Superadmin yaratgan hamkor — KYC keyin to'ldiriladi (legacymigrate qoidasi).
		if err := st.UpdateOrganizationStatus(ctx, org.ID, authz.OrgActive, "", by); err != nil {
			return nil, err
		}
		if err := st.CreateMembership(ctx, &authz.Membership{ID: httpx.NewID(), UserID: owner.ID, OrgID: org.ID,
			IsOwner: true, Status: authz.MemberActive, CreatedBy: by}); err != nil {
			return nil, err
		}
	} else if err != nil {
		return nil, err
	}
	b := &authz.Business{ID: httpx.NewID(), OrgID: org.ID, Type: authz.TypeStore, LegacyEntityID: legacyID,
		Name: name, Status: authz.BusinessActive, Category: string(category)}
	if err := st.CreateBusiness(ctx, b); err != nil {
		return nil, err
	}
	s.Authz.Invalidate()
	return b, nil
}

// storeRef — do'kon: katalog yozuvi va/yoki eski (bitta-do'kon) akkaunti.
type storeRef struct {
	biz     *authz.Business
	account *users.User // akkauntning O'Z do'koni shu bo'lsa
}

func (s *Server) findStore(ctx context.Context, id string) (storeRef, bool) {
	var ref storeRef
	if s.Authz != nil {
		if b, err := s.Authz.Store().BusinessByLegacy(ctx, authz.TypeStore, id); err == nil && b.Status != authz.BusinessClosed {
			ref.biz = b
		}
	}
	if acc, err := s.UserRepo.GetByRoleEntity(ctx, users.RoleStore, id); err == nil && !acc.IsDeleted() {
		ref.account = acc
	}
	return ref, ref.biz != nil || ref.account != nil
}

// POST /admin/stores/{id} — do'kon nomi va/yoki kategoriyasini o'zgartirish.
// O'zgarish keyingi so'rovdayoq kuchga kiradi (katalog keshi tozalanadi).
func (s *Server) adminUpdateStore(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var req struct {
		Name     *string `json:"name"`
		Category *string `json:"category"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&req); err != nil {
		httpx.Error(w, http.StatusBadRequest, err)
		return
	}
	ref, ok := s.findStore(r.Context(), id)
	if !ok {
		httpx.Error(w, http.StatusNotFound, errors.New("do'kon topilmadi"))
		return
	}
	var name string
	var category users.StoreCategory
	if ref.biz != nil {
		name, category = ref.biz.Name, users.StoreCategory(ref.biz.Category)
	} else {
		name, category = ref.account.Name, ref.account.StoreCategory
	}
	if req.Name != nil {
		name = strings.TrimSpace(*req.Name)
		if name == "" || len([]rune(name)) > 120 {
			httpx.Error(w, http.StatusBadRequest, errors.New("do'kon nomi bo'sh yoki juda uzun"))
			return
		}
	}
	if req.Category != nil {
		c, err := users.ParseStoreCategory(*req.Category)
		if err != nil {
			httpx.Error(w, http.StatusBadRequest, err)
			return
		}
		category = c
	}
	if ref.biz != nil {
		if err := s.Authz.Store().UpdateBusiness(r.Context(), ref.biz.ID, name, string(category), ""); err != nil {
			httpx.Error(w, http.StatusInternalServerError, err)
			return
		}
		s.Authz.Invalidate()
	}
	if ref.account != nil {
		if err := s.UserRepo.SetStoreProfile(r.Context(), ref.account.ID, name, category); err != nil {
			httpx.Error(w, http.StatusInternalServerError, err)
			return
		}
	}
	slog.Info("do'kon yangilandi", "store", id, "category", category, "by", users.ClaimsFrom(r).Subject)
	httpx.WriteJSON(w, http.StatusOK, map[string]string{"id": id, "name": name, "category": string(category)})
}

// DELETE /admin/stores/{id} — do'konni yopadi. Egasining BOSHQA bizneslari
// bo'lmasa eski akkaunti ham o'chiriladi (tokenlari bekor) — avvalgi xatti-harakat.
func (s *Server) adminDeleteStore(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	ref, ok := s.findStore(r.Context(), id)
	if !ok {
		httpx.Error(w, http.StatusNotFound, errors.New("do'kon topilmadi"))
		return
	}
	if ref.biz != nil {
		if err := s.Authz.Store().UpdateBusiness(r.Context(), ref.biz.ID, "", "", authz.BusinessClosed); err != nil {
			httpx.Error(w, http.StatusInternalServerError, err)
			return
		}
		s.Authz.Invalidate()
	}
	if ref.account != nil && !s.ownsOtherBusinesses(r.Context(), ref.account.ID, ref.biz) {
		deleted, err := s.UserRepo.DeleteByRoleEntity(r.Context(), users.RoleStore, id)
		if err != nil {
			httpx.Error(w, http.StatusInternalServerError, err)
			return
		}
		for _, uid := range deleted {
			s.Revoked.Revoke(r.Context(), uid)
		}
	}
	// Do'konning qurt mahsulotlari ham mijozdan olib tashlanadi.
	if s.QurtRepo != nil {
		if err := s.QurtRepo.DeleteByStore(r.Context(), id); err != nil {
			slog.Error("do'kon mahsulotlarini o'chirishda xato", "store", id, "err", err)
		}
	}
	slog.Info("do'kon o'chirildi", "store", id, "by", users.ClaimsFrom(r).Subject)
	httpx.WriteJSON(w, http.StatusOK, map[string]bool{"deleted": true})
}

// ownsOtherBusinesses — egasida shu do'kondan boshqa FAOL biznes bormi.
func (s *Server) ownsOtherBusinesses(ctx context.Context, userID string, except *authz.Business) bool {
	if s.Authz == nil {
		return false
	}
	list, err := s.Authz.List(ctx, userID)
	if err != nil {
		return true // shubha bo'lsa akkauntni o'chirmaymiz
	}
	for _, a := range list {
		if a.IsOwner && a.Business.Status == authz.BusinessActive && (except == nil || a.Business.ID != except.ID) {
			return true
		}
	}
	return false
}

// GET /admin/stores — barcha faol do'konlar egasi bilan:
// [{entity_id, business_id, user_id, name, phone, category, owner_name, owner_role}].
func (s *Server) adminListStores(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	out := []map[string]any{}
	seen := map[string]bool{}
	owners := map[string]*users.User{}
	ownerOf := func(id string) *users.User {
		if u, ok := owners[id]; ok {
			return u
		}
		u, err := s.UserRepo.GetByID(ctx, id)
		if err != nil {
			u = nil
		}
		owners[id] = u
		return u
	}
	if s.Authz != nil {
		list, err := s.Authz.Store().ListBusinesses(ctx, authz.TypeStore)
		if err != nil {
			httpx.Error(w, http.StatusInternalServerError, err)
			return
		}
		for _, b := range list {
			seen[b.LegacyEntityID] = true
			if b.Status == authz.BusinessClosed || b.LegacyEntityID == "" {
				continue
			}
			row := map[string]any{"entity_id": b.LegacyEntityID, "business_id": b.ID, "name": b.Name,
				"category": b.Category, "status": b.Status}
			if org, err := s.Authz.Store().GetOrganization(ctx, b.OrgID); err == nil {
				if u := ownerOf(org.OwnerUserID); u != nil {
					row["user_id"], row["phone"], row["owner_name"], row["owner_role"] = u.ID, u.Phone, u.Name, string(u.Role)
				}
			}
			out = append(out, row)
		}
	}
	legacy, err := s.UserRepo.ListByRole(ctx, users.RoleStore)
	if err != nil {
		httpx.Error(w, http.StatusInternalServerError, err)
		return
	}
	for _, u := range legacy {
		if u == nil || u.EntityID == "" || u.IsDeleted() || seen[u.EntityID] {
			continue
		}
		cat := u.StoreCategory
		if cat == "" {
			cat = users.StoreCategoryStore
		}
		out = append(out, map[string]any{"entity_id": u.EntityID, "business_id": "", "user_id": u.ID, "name": u.Name,
			"phone": u.Phone, "category": string(cat), "status": authz.BusinessActive, "owner_name": u.Name,
			"owner_role": string(u.Role)})
	}
	httpx.NoStore(w)
	httpx.WriteJSON(w, http.StatusOK, out)
}
