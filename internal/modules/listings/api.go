// Package listings — e'lonlar dvigateli (ENG-4, EPIC LS 392). Birinchi
// kategoriyalar — IshJoy: vakansiya va rezyume. Uy-joy va avto keyin shu
// dvigatelda yangi kategoriya bo'lib qo'shiladi (alohida modul EMAS).
//
// ADR-003 modul (ONDEXECOSY-623): jadvallar o'z `listings` sxemasida
// (migratsiya 0089_listings.sql); boshqa modullar bilan faqat portlar
// (Phones, Notifier) orqali. Modul flag ortida: `listings.enabled`.
//
// ┌─ XAVFSIZLIK INVARIANTLARI (buzish = xavfsizlik xatosi) ─────────────┐
// │ 1. Moderatsiyadan o'tmagan e'lon (status != published) faqat        │
// │    muallifga va adminga ko'rinadi. Ommaviy so'rovlar DOIM            │
// │    `status = published` bilan filtrlaydi.                            │
// │ 2. Muallif o'z e'lonini o'zi `published` qila OLMAYDI — faqat        │
// │    `pending` ga yuboradi (CanTransition: ByAuthor).                  │
// │ 3. Telefon raqami javoblarda HECH QACHON yo'q; faqat show_phone=true │
// │    bo'lsa, alohida endpoint orqali, limit + phone_view audit bilan.  │
// │ 4. Foydalanuvchi matni oddiy matn sifatida saqlanadi va qaytariladi  │
// │    (HTML emas); uzunliklar Validate va bazadagi CHECK bilan cheklangan.│
// │ 5. Begona e'lonni tahrirlash/o'chirish — ErrForbidden (muallif ID     │
// │    tokendan olinadi, so'rov tanasidan EMAS).                          │
// └──────────────────────────────────────────────────────────────────────┘
package listings

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"
	"unicode/utf8"
)

// FlagKey — modulni yoqadigan feature flag.
const FlagKey = "listings.enabled"

// Category — e'lon turi. Yangi kategoriya = shu ro'yxat + migratsiyadagi
// CHECK + attrs sxemasi.
type Category string

const (
	CatJobVacancy Category = "job.vacancy" // ish beruvchi: vakansiya
	CatJobResume  Category = "job.resume"  // ish izlovchi: rezyume
)

// Categories — qo'llab-quvvatlanadigan kategoriyalar.
var Categories = []Category{CatJobVacancy, CatJobResume}

func (c Category) Valid() bool {
	for _, k := range Categories {
		if c == k {
			return true
		}
	}
	return false
}

// Status — e'lon holati.
type Status string

const (
	StatusDraft     Status = "draft"
	StatusPending   Status = "pending"   // moderatsiya kutmoqda
	StatusPublished Status = "published" // ommaga ko'rinadi
	StatusRejected  Status = "rejected"  // admin rad etdi (sabab bilan)
	StatusHidden    Status = "hidden"    // shikoyatlar yoki admin yashirdi
	StatusArchived  Status = "archived"  // muallif yopdi yoki muddati tugadi
)

// Actor — holatni kim o'zgartirmoqda.
type Actor int

const (
	ByAuthor Actor = iota
	ByAdmin
	BySystem // avto-yashirish, avto-arxiv
)

// transitions — ruxsat etilgan holat o'tishlari. Ro'yxatda yo'q o'tish =
// ErrTransition. Muallif hech qachon published'ga o'tkaza olmaydi.
var transitions = map[Actor]map[Status][]Status{
	ByAuthor: {
		StatusDraft:     {StatusPending, StatusArchived},
		StatusPending:   {StatusDraft, StatusArchived},
		StatusRejected:  {StatusDraft, StatusPending, StatusArchived},
		StatusPublished: {StatusArchived, StatusPending}, // tahrir -> qayta moderatsiya
		StatusArchived:  {StatusPending},                 // qayta joylash -> moderatsiya
	},
	ByAdmin: {
		StatusPending:   {StatusPublished, StatusRejected},
		StatusPublished: {StatusHidden, StatusArchived},
		StatusHidden:    {StatusPublished, StatusRejected},
	},
	BySystem: {
		StatusPublished: {StatusHidden, StatusArchived},
	},
}

// CanTransition — `by` e'lonni `from` dan `to` ga o'tkaza oladimi.
func CanTransition(by Actor, from, to Status) bool {
	for _, s := range transitions[by][from] {
		if s == to {
			return true
		}
	}
	return false
}

// Listing — bitta e'lon.
type Listing struct {
	ID           string          `json:"id"`
	Category     Category        `json:"category"`
	AuthorID     string          `json:"author_id"`
	Title        string          `json:"title"`
	Body         string          `json:"body"`
	City         string          `json:"city"`
	District     string          `json:"district"`
	Lat          *float64        `json:"lat,omitempty"`
	Lng          *float64        `json:"lng,omitempty"`
	SalaryMin    *int64          `json:"salary_min,omitempty"`
	SalaryMax    *int64          `json:"salary_max,omitempty"`
	Attrs        json.RawMessage `json:"attrs"`
	ShowPhone    bool            `json:"show_phone"`
	Status       Status          `json:"status"`
	RejectReason string          `json:"reject_reason,omitempty"`
	ReportCount  int             `json:"report_count"`
	CreatedAt    time.Time       `json:"created_at"`
	UpdatedAt    time.Time       `json:"updated_at"`
	PublishedAt  *time.Time      `json:"published_at,omitempty"`
	ExpiresAt    *time.Time      `json:"expires_at,omitempty"`
}

// Cheklovlar — bazadagi CHECK bilan bir xil.
const (
	MaxTitle    = 120
	MinTitle    = 3
	MaxBody     = 5000
	MaxCity     = 60
	MaxDistrict = 60
	MaxAttrs    = 16 << 10
	MaxReason   = 500
	MaxMessage  = 1000
)

// Validate — umumiy maydonlar (kategoriyaga xos attrs — alohida, IJ-1/IJ-2).
func (l *Listing) Validate() error {
	l.Title, l.Body = strings.TrimSpace(l.Title), strings.TrimSpace(l.Body)
	l.City, l.District = strings.TrimSpace(l.City), strings.TrimSpace(l.District)
	n := utf8.RuneCountInString
	switch {
	case !l.Category.Valid():
		return ErrInvalid
	case n(l.Title) < MinTitle || n(l.Title) > MaxTitle || n(l.Body) > MaxBody:
		return ErrInvalid
	case n(l.City) < 2 || n(l.City) > MaxCity || n(l.District) > MaxDistrict:
		return ErrInvalid
	case (l.Lat == nil) != (l.Lng == nil):
		return ErrInvalid
	case l.Lat != nil && (*l.Lat < -90 || *l.Lat > 90 || *l.Lng < -180 || *l.Lng > 180):
		return ErrInvalid
	case l.SalaryMin != nil && *l.SalaryMin < 0, l.SalaryMax != nil && *l.SalaryMax < 0:
		return ErrInvalid
	case l.SalaryMin != nil && l.SalaryMax != nil && *l.SalaryMin > *l.SalaryMax:
		return ErrInvalid
	case len(l.Attrs) > MaxAttrs:
		return ErrInvalid
	}
	if len(l.Attrs) == 0 {
		l.Attrs = json.RawMessage(`{}`)
	}
	var obj map[string]any
	if json.Unmarshal(l.Attrs, &obj) != nil || obj == nil {
		return ErrInvalid
	}
	return nil
}

// ModerationEntry — moderatsiya tarixi yozuvi.
type ModerationEntry struct {
	ListingID string    `json:"listing_id"`
	Actor     string    `json:"actor"`
	Action    string    `json:"action"` // submit|approve|reject|hide|auto_hide|restore|archive|auto_archive
	Reason    string    `json:"reason,omitempty"`
	At        time.Time `json:"at"`
}

// Store — ombor porti (PGStore / MemStore). IJ-0 asosiy amallar; keyingi
// vazifalar (ro'yxat, murojaat, shikoyat) o'z metodlarini qo'shadi.
type Store interface {
	Insert(ctx context.Context, l Listing) error
	Get(ctx context.Context, id string) (*Listing, error)
	// Update — e'lonni to'liq yozadi, faqat bazadagi updated_at `prev` ga
	// teng bo'lsa (optimistik qulf). Aks holda ErrConflict.
	Update(ctx context.Context, l Listing, prev time.Time) error
	ListByAuthor(ctx context.Context, authorID string, limit int) ([]Listing, error)
	CountByAuthorSince(ctx context.Context, authorID string, since time.Time) (int, error)
	AddModeration(ctx context.Context, e ModerationEntry) error
	// ListExpired — published va expires_at <= now bo'lganlar (eskisi oldin).
	ListExpired(ctx context.Context, now time.Time, limit int) ([]Listing, error)
}

// Phones — muallif telefon raqami (identity moduli porti). Raqam faqat
// IJ-7 endpointida, limit va audit bilan ishlatiladi.
type Phones interface {
	PhoneOf(ctx context.Context, userID string) (string, error)
}

// Notification — foydalanuvchiga bildirishnoma (IJ-9).
type Notification struct {
	UserID string
	Kind   string // listing_approved|listing_rejected|application_new|offer_new|...
	Title  string
	Body   string
	Data   map[string]string
}

// Notifier — bildirishnoma porti (notify moduli).
type Notifier interface {
	Notify(ctx context.Context, n Notification)
}

var (
	ErrInvalid    = errors.New("ma'lumot noto'g'ri")
	ErrNotFound   = errors.New("topilmadi")
	ErrForbidden  = errors.New("ruxsat yo'q")
	ErrTransition = errors.New("bu holatga o'tkazib bo'lmaydi")
	ErrConflict   = errors.New("e'lon boshqa joyda o'zgartirildi - qayta oching")
	ErrLimit      = errors.New("limitdan oshdingiz - keyinroq urinib ko'ring")
)
