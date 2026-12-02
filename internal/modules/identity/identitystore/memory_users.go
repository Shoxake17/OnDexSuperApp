package identitystore

import (
	"context"
	"strings"
	"sync"
	"time"

	"chustapp/internal/kit/outbox"
	"chustapp/internal/modules/identity/users"
)

type MemoryUserRepo struct {
	mu   sync.RWMutex
	data map[string]users.User // id -> user
	// aiDisabled — yordamchining O'CHIRILGAN amallari (id -> nomlar).
	// `users.User` ga qo'shilmaydi: u JSON javoblarga sizib chiqardi.
	aiDisabled map[string][]string
	ob         *outbox.MemoryStore // WithOutbox: o'chirish hodisalari
}

// WithOutbox — xotira rejimida `identity.user_deleted` shu navbatga.
func (r *MemoryUserRepo) WithOutbox(st *outbox.MemoryStore) *MemoryUserRepo {
	r.ob = st
	return r
}

func (r *MemoryUserRepo) emitDeleted(ids ...string) {
	if r.ob == nil {
		return
	}
	for _, id := range ids {
		if ev, err := outbox.New(users.TopicUserDeleted, id, users.UserDeletedEvent{UserID: id}); err == nil {
			r.ob.Add(ev)
		}
	}
}

func NewMemoryUserRepo(seed ...users.User) *MemoryUserRepo {
	r := &MemoryUserRepo{data: make(map[string]users.User)}
	for _, u := range seed {
		r.data[u.ID] = u
	}
	return r
}

// GetByPhone — Postgres bilan bir xil: bir nechta realm akkaunti bo'lsa ENG ESKISI.
func (r *MemoryUserRepo) GetByPhone(_ context.Context, phone string) (*users.User, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	var best *users.User
	for _, u := range r.data {
		if u.Phone != phone {
			continue
		}
		if best == nil || u.CreatedAt.Before(best.CreatedAt) ||
			(u.CreatedAt.Equal(best.CreatedAt) && u.ID < best.ID) {
			cp := u
			best = &cp
		}
	}
	if best == nil {
		return nil, users.ErrUserNotFound
	}
	return best, nil
}

// GetByPhoneRealm — realm ichida unikal (0069).
func (r *MemoryUserRepo) GetByPhoneRealm(_ context.Context, realm users.Realm, phone string) (*users.User, error) {
	if phone == "" || !realm.Valid() {
		return nil, users.ErrUserNotFound
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	for _, u := range r.data {
		if u.Phone == phone && users.RealmForRole(u.Role) == realm {
			cp := u
			return &cp, nil
		}
	}
	return nil, users.ErrUserNotFound
}

// GetByTelegramID — Telegram Mini App kirishi (migration 0031).
func (r *MemoryUserRepo) GetByTelegramID(_ context.Context, telegramID int64) (*users.User, error) {
	if telegramID == 0 {
		return nil, users.ErrUserNotFound
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	for _, u := range r.data {
		if u.TelegramID == telegramID {
			cp := u
			return &cp, nil
		}
	}
	return nil, users.ErrUserNotFound
}

// LinkTelegram — Postgres versiyasi bilan BIR XIL semantika: eski
// bog'lanish avval uziladi (izoh `postgres_users.go` da).
func (r *MemoryUserRepo) LinkTelegram(_ context.Context, userID string, telegramID int64) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok := r.data[userID]; !ok {
		return users.ErrUserNotFound
	}
	for id, u := range r.data {
		if u.TelegramID == telegramID && id != userID {
			u.TelegramID = 0
			r.data[id] = u
		}
	}
	u := r.data[userID]
	u.TelegramID = telegramID
	r.data[userID] = u
	return nil
}

func (r *MemoryUserRepo) GetByID(_ context.Context, id string) (*users.User, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	u, ok := r.data[id]
	if !ok {
		return nil, users.ErrUserNotFound
	}
	cp := u
	return &cp, nil
}

// Create — telefon va email UNIKALLIGI shu yerda ham tekshiriladi.
//
// Avval faqat ID bo'yicha yozilardi, ya'ni memory rejimida bitta
// telefon bilan bir necha akkaunt paydo bo'lardi va `GetByPhone`
// map'ni aylanib BEQAROR natija qaytarardi (har login boshqa
// identifikatorga tushishi mumkin edi). Postgres'da esa unikal
// indeks bor — ikki backend bir xil ishlashi SHART.
func (r *MemoryUserRepo) Create(_ context.Context, u *users.User) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	realm := users.RealmForRole(u.Role)
	for _, x := range r.data {
		if x.ID == u.ID {
			continue
		}
		// telefon REALM ichida unikal (0069), bo'sh telefon cheklanmaydi
		if u.Phone != "" && x.Phone == u.Phone && users.RealmForRole(x.Role) == realm {
			return users.ErrPhoneTaken
		}
		if u.Email != "" && strings.EqualFold(x.Email, u.Email) {
			return users.ErrEmailTaken
		}
	}
	u.Realm = users.RealmForRole(u.Role) // Postgres bilan bir xil qoida
	r.data[u.ID] = *u
	return nil
}

func (r *MemoryUserRepo) GetByEmail(_ context.Context, email string) (*users.User, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	for _, u := range r.data {
		if u.Email != "" && strings.EqualFold(u.Email, email) {
			cp := u
			return &cp, nil
		}
	}
	return nil, users.ErrUserNotFound
}

func (r *MemoryUserRepo) UpdateProfile(_ context.Context, id string, p users.ProfileUpdate) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	u, ok := r.data[id]
	if !ok {
		return users.ErrUserNotFound
	}
	if p.Email != nil && *p.Email != "" {
		for _, x := range r.data {
			if x.ID != id && strings.EqualFold(x.Email, *p.Email) {
				return users.ErrEmailTaken
			}
		}
	}
	if p.FirstName != nil {
		u.FirstName = *p.FirstName
	}
	if p.LastName != nil {
		u.LastName = *p.LastName
	}
	if p.Email != nil {
		u.Email = *p.Email
	}
	if p.PasswordHash != nil {
		u.PasswordHash = *p.PasswordHash
	}
	// `Name` FAQAT ism/familiya berilganda qayta hisoblanadi — Postgres
	// implementatsiyasi bilan bir xil (u yerdagi izohga qarang).
	if p.FirstName != nil || p.LastName != nil {
		u.Name = strings.TrimSpace(u.FirstName + " " + u.LastName)
	}
	r.data[id] = u
	return nil
}

// SetPasswordHash — FAQAT parol hash'i (`UpdateProfile` dan farqli
// o'laroq `Name` ni qayta hisoblamaydi).
func (r *MemoryUserRepo) SetPasswordHash(_ context.Context, id, hash string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	u, ok := r.data[id]
	if !ok {
		return users.ErrUserNotFound
	}
	u.PasswordHash = hash
	r.data[id] = u
	return nil
}

func (r *MemoryUserRepo) SetStoreProfile(_ context.Context, id, name string, category users.StoreCategory) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	u, ok := r.data[id]
	if !ok || u.Role != users.RoleStore {
		return users.ErrUserNotFound
	}
	u.Name = name
	u.StoreCategory = category
	r.data[id] = u
	return nil
}

// ── Yordamchi amallariga ruxsat ──
//
// Alohida xaritada: `users.User` ga maydon qo'shilsa u JSON javoblarga
// ham sizib chiqardi (`/me`), bu esa ruxsatlar ro'yxatini kutilmagan
// joyda ko'rsatib qo'yardi.
func (r *MemoryUserRepo) DisabledAITools(_ context.Context, id string) ([]string, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	if r.aiDisabled == nil {
		return nil, nil
	}
	src := r.aiDisabled[id]
	if len(src) == 0 {
		return nil, nil
	}
	// Nusxa: chaqiruvchi o'zgartirsa ichki holat buzilmasin.
	return append([]string(nil), src...), nil
}

func (r *MemoryUserRepo) SetDisabledAITools(_ context.Context, id string, tools []string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok := r.data[id]; !ok {
		return users.ErrUserNotFound
	}
	if r.aiDisabled == nil {
		r.aiDisabled = map[string][]string{}
	}
	r.aiDisabled[id] = append([]string(nil), tools...)
	return nil
}

func (r *MemoryUserRepo) MarkEmailVerified(_ context.Context, id string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	u, ok := r.data[id]
	if !ok {
		return users.ErrUserNotFound
	}
	u.EmailVerified = true
	r.data[id] = u
	return nil
}

func (r *MemoryUserRepo) MarkPhoneVerified(_ context.Context, id string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	u, ok := r.data[id]
	if !ok {
		return users.ErrUserNotFound
	}
	u.PhoneVerified = true
	r.data[id] = u
	return nil
}

func (r *MemoryUserRepo) UpdateRole(_ context.Context, id string, role users.Role, entityID string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	u, ok := r.data[id]
	if !ok {
		return users.ErrUserNotFound
	}
	realm := users.RealmForRole(role)
	for xid, x := range r.data { // Postgres 0069 indeksi bilan bir xil
		if xid != id && u.Phone != "" && x.Phone == u.Phone && users.RealmForRole(x.Role) == realm {
			return users.ErrPhoneTaken
		}
	}
	u.Role = role
	u.EntityID = entityID
	u.Realm = realm
	r.data[id] = u
	return nil
}

func (r *MemoryUserRepo) UpdateAddress(_ context.Context, id string, addr users.AddressDetails) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	u, ok := r.data[id]
	if !ok {
		return users.ErrUserNotFound
	}
	u.Address = addr
	r.data[id] = u
	return nil
}

func (r *MemoryUserRepo) DeleteByRoleEntity(_ context.Context, role users.Role, entityID string) ([]string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	var ids []string
	for id, u := range r.data {
		if u.Role == role && u.EntityID == entityID {
			ids = append(ids, u.ID)
			delete(r.data, id)
		}
	}
	r.emitDeleted(ids...)
	return ids, nil
}

// Delete — bitta akkauntni o'chiradi.
//
// XOTIRA REJIMIDA sevimlilar/bildirishnomalar ALOHIDA do'konlarda va
// ular bu yerdan ko'rinmaydi. Bu farq ataylab: xotira rejimi faqat
// testlar va bazasiz dev uchun, ma'lumot esa jarayon tugashi bilan
// baribir yo'qoladi. Production yo'li — `PgUserRepo.Delete`.
func (r *MemoryUserRepo) Delete(_ context.Context, id string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok := r.data[id]; !ok {
		return users.ErrUserNotFound
	}
	delete(r.data, id)
	r.emitDeleted(id)
	return nil
}

// SoftDelete — Postgres versiyasi bilan bir xil semantika: faqat
// `DeletedAt` yoziladi, boshqa hech narsaga tegilmaydi.
func (r *MemoryUserRepo) SoftDelete(_ context.Context, id string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	u, ok := r.data[id]
	if !ok {
		return users.ErrUserNotFound
	}
	now := time.Now()
	u.DeletedAt = &now
	r.data[id] = u
	return nil
}

func (r *MemoryUserRepo) Reactivate(_ context.Context, id string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	u, ok := r.data[id]
	if !ok {
		return users.ErrUserNotFound
	}
	u.DeletedAt = nil
	r.data[id] = u
	return nil
}

func (r *MemoryUserRepo) GetByRoleEntity(_ context.Context, role users.Role, entityID string) (*users.User, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	var found *users.User
	for _, u := range r.data {
		if u.Role != role || u.EntityID != entityID {
			continue
		}
		if found == nil || u.CreatedAt.Before(found.CreatedAt) {
			cp := u
			found = &cp
		}
	}
	if found == nil {
		return nil, users.ErrUserNotFound
	}
	return found, nil
}

func (r *MemoryUserRepo) ListByRole(_ context.Context, role users.Role) ([]*users.User, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	var list []*users.User
	for _, u := range r.data {
		if u.Role == role {
			cp := u
			list = append(list, &cp)
		}
	}
	return list, nil
}

type MemoryCodeStore struct {
	mu   sync.Mutex
	data map[string]users.Code // phone -> code
}

func NewMemoryCodeStore() *MemoryCodeStore {
	return &MemoryCodeStore{data: make(map[string]users.Code)}
}

func (s *MemoryCodeStore) Save(_ context.Context, c *users.Code) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.data[c.Target] = *c
	return nil
}

func (s *MemoryCodeStore) Get(_ context.Context, phone string) (*users.Code, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	c, ok := s.data[phone]
	if !ok {
		return nil, users.ErrInvalidCode
	}
	cp := c
	return &cp, nil
}

// IncrementAttempts — mutex ostida oshiradi va yangi qiymatni qaytaradi
// (oshirish va o'qish bo'linmasligi shart — service.go izohiga qarang).
func (s *MemoryCodeStore) IncrementAttempts(_ context.Context, phone string) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	c, ok := s.data[phone]
	if !ok {
		return 0, nil
	}
	c.Attempts++
	s.data[phone] = c
	return c.Attempts, nil
}

// Take — xesh mos bo'lsa yozuvni o'chiradi (bir martalik, users.CodeTaker).
func (s *MemoryCodeStore) Take(_ context.Context, phone, codeHash string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	c, ok := s.data[phone]
	if !ok || c.CodeHash != codeHash {
		return false, nil
	}
	delete(s.data, phone)
	return true, nil
}

func (s *MemoryCodeStore) Delete(_ context.Context, phone string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.data, phone)
	return nil
}
