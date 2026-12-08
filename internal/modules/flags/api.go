// Package flags — feature flag'lar (AS-1.2, ONDEXECOSY-607, EPIC 600).
//
// ADR-003 modul: jadvallar o'z `flags` sxemasida (0088); boshqa modullar
// faqat shu paketning ochiq API'si (Service.Enabled) orqali so'raydi.
//
// ┌─ NEGA ─────────────────────────────────────────────────────────────────┐
// Har yangi funksiya prod'ga O'CHIQ holda chiqadi va bosqichma-bosqich
// yoqiladi: avval ichki biznes/foydalanuvchiga, keyin foizga, keyin
// hammaga. Xato chiqsa — flag o'chiriladi va funksiya DEPLOY'SIZ, bir
// necha soniyada o'chadi (ishlagan holatga qaytish).
// └────────────────────────────────────────────────────────────────────────┘
//
// Xavfsizlik qoidalari:
//   - Flag yo'q, o'chiq yoki ombor ishlamayapti = funksiya O'CHIQ.
//   - Flag'ni faqat platforma admini o'zgartiradi (Shaddiy bot — yo'q);
//     har o'zgarish sabab bilan `flags.audit` ga yoziladi.
//   - Foiz bo'yicha yoqish barqaror: bitta subyekt har safar bir xil natija
//     oladi (xesh), foiz oshganda avval yoqilganlar yoqiq qoladi.
package flags

import (
	"context"
	"errors"
	"regexp"
	"time"
)

// Flag — bitta funksiya bayrog'i.
type Flag struct {
	Key             string    `json:"key"`
	Description     string    `json:"description"`
	Enabled         bool      `json:"enabled"`
	RolloutPercent  int       `json:"rollout_percent"`
	AllowBusinesses []string  `json:"allow_businesses"`
	DenyBusinesses  []string  `json:"deny_businesses"`
	AllowUsers      []string  `json:"allow_users"`
	Public          bool      `json:"public"`
	UpdatedAt       time.Time `json:"updated_at"`
	UpdatedBy       string    `json:"updated_by"`
}

// Subject — kim uchun so'ralmoqda. Ikkalasi bo'sh bo'lishi mumkin (mehmon).
type Subject struct {
	UserID     string
	BusinessID string
}

// AuditEntry — o'zgarishlar tarixi yozuvi.
type AuditEntry struct {
	ID     int64     `json:"id"`
	Key    string    `json:"key"`
	Actor  string    `json:"actor"`
	Reason string    `json:"reason"`
	Before *Flag     `json:"before,omitempty"`
	After  Flag      `json:"after"`
	At     time.Time `json:"at"`
}

// Store — ombor porti (PGStore / MemStore).
type Store interface {
	List(ctx context.Context) ([]Flag, error)
	// Upsert — flag'ni saqlaydi va audit yozuvini O'SHA tranzaksiyada
	// qo'shadi. Avvalgi holatni qaytaradi (yangi bo'lsa nil).
	Upsert(ctx context.Context, f Flag, actor, reason string) (*Flag, error)
	Audit(ctx context.Context, key string, limit int) ([]AuditEntry, error)
}

var (
	ErrInvalid  = errors.New("flag ma'lumoti noto'g'ri")
	ErrNoReason = errors.New("o'zgartirish sababi majburiy")
)

var keyRe = regexp.MustCompile(`^[a-z][a-z0-9_.-]{1,63}$`)

// Validate — flag maydonlarini tekshiradi (bazadagi CHECK bilan bir xil).
func (f *Flag) Validate() error {
	if !keyRe.MatchString(f.Key) {
		return ErrInvalid
	}
	if f.RolloutPercent < 0 || f.RolloutPercent > 100 {
		return ErrInvalid
	}
	if len(f.Description) > 500 || len(f.AllowBusinesses)+len(f.DenyBusinesses)+len(f.AllowUsers) > 1000 {
		return ErrInvalid
	}
	return nil
}

// FullyOn — flag barcha foydalanuvchilarga to'liq yoqilganmi.
func (f Flag) FullyOn() bool {
	return f.Enabled && f.RolloutPercent == 100 && len(f.DenyBusinesses) == 0
}