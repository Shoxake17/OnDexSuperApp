package users

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"
)

// ┌─ QA AKKAUNTLARI: KOD QUTISI (`QA_PHONES`, ONDEXECOSY-509) ───────────┐
// Shaddiy QA agenti prod ilovalarni test akkauntlari bilan sinaydi. Kod
// odatda Telegram botiga keladi — agent uni o'qiy olmaydi. QA raqamlari
// uchun kod Telegram'ga EMAS, server xotirasidagi QA qutisiga tushadi va
// agent uni `GET /v2/qa/otp` orqali maxfiy QA kaliti bilan oladi.
//
// TEST_OTP (sobit kod) dan farqi va xavfsizlik chegaralari:
//
//  1. O'chiq holat — standart. `QA_PHONES` bo'sh bo'lsa hech narsa ishlamaydi.
//  2. Kod SOBIT EMAS: har safar tasodifiy, oddiy kod mexanizmi bilan bir
//     xil (5 daqiqa, 5 urinish, 60 s pauza, bir martalik, sutkalik chegara).
//  3. Qutidagi kod BIR MARTA olinadi va muddati kod muddatiga teng.
//  4. Faqat ruxsat etilgan rollar (`qaRoles`): mijoz, kuryer, ofitsiant va
//     admin. Restoran/do'kon egasi QA kodi bilan ochilmaydi (parol + TOTP).
//     ADMIN uchun kod faqat BIRINCHI omil: keyin parol + TOTP baribir
//     so'raladi, QA admin esa serverda FAQAT O'QIYDI (httpapi/qa_sandbox.go,
//     ONDEXECOSY-510). Shuning uchun QA_PHONES'ga HAQIQIY admin raqamini
//     yozmang — u ham faqat o'qiydigan bo'lib qoladi.
//  5. O'chirilgan akkaunt tiklanmaydi. Raqamda HECH QANDAY akkaunt bo'lmasa
//     kod qutiga tushadi — bu oddiy mijoz ro'yxatdan o'tishi (QA raqami
//     operatorsiz "+998 00", ya'ni tirik odamniki emas; ONDEXECOSY-521).
//  6. Kalit faqat egasining kompyuterida; serverda faqat SHA-256 izi.
//  7. Test restoran EGASI (rol restaurant/store) faqat uning biznesi
//     `QA_RESTAURANTS` da bo'lsa (`WithQABusinesses`): haqiqiy restoran
//     egasining raqami ro'yxatga tushib qolsa ham kod qutiga TUSHMAYDI.
// └───────────────────────────────────────────────────────────────────────┘

// qaRoles — QA kodi ochishi mumkin bo'lgan rollar.
var qaRoles = map[Role]bool{RoleCustomer: true, RoleCourier: true, RoleWaiter: true, RoleAdmin: true}

// qaOwnerRoles — faqat QA biznesiga bog'langan bo'lsa ruxsat.
var qaOwnerRoles = map[Role]bool{RoleRestaurant: true, RoleStore: true}

type qaCode struct {
	code    string
	expires time.Time
}

type qaInbox struct {
	mu    sync.Mutex
	codes map[string]qaCode
}

// WithQALogin — QA kod qutisini yoqadi.
func (s *Service) WithQALogin(rawPhones []string) (*Service, error) {
	if len(rawPhones) == 0 {
		return nil, errors.New("QA raqamlari ro'yxati bo'sh")
	}
	phones := make(map[string]bool, len(rawPhones))
	for _, raw := range rawPhones {
		p, err := NormalizePhone(raw)
		if err != nil {
			return nil, fmt.Errorf("QA raqami %q: %w", raw, err)
		}
		if s.isTestPhone(p) {
			return nil, fmt.Errorf("QA raqami %s TEST_OTP ro'yxatida ham bor", p)
		}
		phones[p] = true
	}
	s.qaPhones = phones
	s.qaBox = &qaInbox{codes: map[string]qaCode{}}
	return s, nil
}

// WithQABusinesses — QA test bizneslari (`QA_RESTAURANTS`): ularning egasi
// ham QA kodi bilan kiradi (7-qoida). `WithQALogin` dan keyin chaqiriladi.
func (s *Service) WithQABusinesses(ids []string) *Service {
	m := make(map[string]bool, len(ids))
	for _, id := range ids {
		if id != "" {
			m[id] = true
		}
	}
	s.qaBusinesses = m
	return s
}

// qaAccount — `phone` hozir QA kodi bilan ochiladigan akkauntmi. Raqamning
// HAR realmdagi akkaunti tekshiriladi (0069: bitta raqamda mijoz va merchant
// akkaunti bo'lishi mumkin) — bittasi ham ruxsatsiz bo'lsa, rad.
func (s *Service) qaAccount(ctx context.Context, phone string) bool {
	if !s.qaPhones[phone] {
		return false
	}
	for _, realm := range []Realm{RealmCustomer, RealmMerchant, RealmPlatform} {
		u, err := s.users.GetByPhoneRealm(ctx, realm, phone)
		if errors.Is(err, ErrUserNotFound) {
			continue
		}
		if err != nil {
			slog.Warn("qa akkaunt: foydalanuvchini o'qib bo'lmadi", "err", err)
			return false
		}
		if u.IsDeleted() {
			return false
		}
		if !qaRoles[u.Role] && !(qaOwnerRoles[u.Role] && u.EntityID != "" && s.qaBusinesses[u.EntityID]) {
			return false
		}
	}
	return true
}

// QAEnabled — QA_PHONES yoqilganmi.
func (s *Service) QAEnabled() bool { return len(s.qaPhones) > 0 }

// IsQAPhone — raqam QA ro'yxatidami (sandbox ko'rinishi uchun: QA
// akkaunti faqat QA bizneslarini ko'radi va faqat ularga buyurtma beradi).
func (s *Service) IsQAPhone(rawPhone string) bool {
	if len(s.qaPhones) == 0 {
		return false
	}
	phone, err := NormalizePhone(rawPhone)
	return err == nil && s.qaPhones[phone]
}

// QALoginActive — bu raqamning kodi QA qutisiga tushadimi.
func (s *Service) QALoginActive(ctx context.Context, rawPhone string) bool {
	if len(s.qaPhones) == 0 {
		return false
	}
	phone, err := NormalizePhone(rawPhone)
	if err != nil {
		return false
	}
	return s.qaAccount(ctx, phone)
}

// issueQACode — oddiy kod yaratadi va uni QA qutisiga qo'yadi.
func (s *Service) issueQACode(ctx context.Context, rawPhone string) (string, string, error) {
	phone, code, err := s.IssueCode(ctx, rawPhone)
	if err != nil {
		return "", "", err
	}
	s.qaBox.mu.Lock()
	s.qaBox.codes[phone] = qaCode{code: code, expires: s.now().Add(codeTTL)}
	s.qaBox.mu.Unlock()
	slog.Info("qa: kod qutiga qo'yildi")
	return phone, code, nil
}

// TakeQACode — QA qutisidan kodni BIR MARTA oladi.
func (s *Service) TakeQACode(rawPhone string) (string, bool) {
	if s.qaBox == nil {
		return "", false
	}
	phone, err := NormalizePhone(rawPhone)
	if err != nil {
		return "", false
	}
	s.qaBox.mu.Lock()
	defer s.qaBox.mu.Unlock()
	c, ok := s.qaBox.codes[phone]
	delete(s.qaBox.codes, phone)
	if !ok || s.now().After(c.expires) {
		return "", false
	}
	return c.code, true
}
