// Package outbox — tranzaksion outbox: modullararo hodisalar KAFOLATLI
// yetkaziladi (ADR-003, MM-2.2).
//
// ┌─ NEGA ─────────────────────────────────────────────────────────────┐
// Modul o'z holatini saqlagach boshqa modulga ta'sir qiladi (buyurtma
// yetkazildi -> keshbek; bekor qilindi -> pul qaytariladi). Avval bu
// `Save` dan KEYIN shu jarayonning o'zida chaqirilardi: jarayon aynan
// shu oraliqda o'lsa (deploy, OOM, panic) yoki chaqiruv xato bersa,
// ta'sir abadiy yo'qolardi - qayta urinish yo'q edi.
//
// Endi hodisa holat bilan BIR tranzaksiyada `outbox.events` ga yoziladi.
// Tranzaksiya commit bo'lsa hodisa ham bor, bo'lmasa ikkalasi ham yo'q.
// Dispatcher uni alohida ishchilarda bajaradi, xatoda kechikish bilan
// qayta uriniladi, `MaxAttempts` dan keyin "dead" bo'lib kuzatuvda
// ko'rinadi.
// └────────────────────────────────────────────────────────────────────┘
//
// Kafolatlar:
//   - kamida bir marta (at-least-once): handler IDEMPOTENT bo'lishi shart;
//   - bitta `Key` (masalan buyurtma ID) hodisalari yaratilish tartibida,
//     ketma-ket bajariladi; turli kalitlar parallel;
//   - bir nechta jarayon (yoki nusxa) bir jadvalni xavfsiz bo'lishadi
//     (`FOR UPDATE SKIP LOCKED` + lease).
package outbox

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"time"
)

// Event — bitta modullararo hodisa.
type Event struct {
	ID        string
	Topic     string          // masalan "orders.status_changed"
	Key       string          // tartib kaliti (masalan buyurtma ID)
	Payload   json.RawMessage // JSON
	CreatedAt time.Time
}

// Delivery — bajarish uchun olingan hodisa.
type Delivery struct {
	Event
	Attempt int // 1 dan boshlanadi
}

// Handler — hodisani bajaradi. IDEMPOTENT bo'lishi shart: bitta hodisa
// bir necha marta kelishi mumkin (lease tugashi, jarayon o'limi).
type Handler func(ctx context.Context, d Delivery) error

// ErrPermanent — qayta urinishdan foyda yo'q (masalan payload buzuq):
// hodisa darhol "dead" bo'ladi.
var ErrPermanent = errors.New("outbox: doimiy xato")

// Permanent — xatoni doimiy deb belgilaydi.
func Permanent(err error) error { return fmt.Errorf("%w: %w", ErrPermanent, err) }

// New — payload'ni JSON qilib yangi hodisa yaratadi.
func New(topic, key string, payload any) (Event, error) {
	if topic == "" || key == "" {
		return Event{}, errors.New("outbox: topic va key majburiy")
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return Event{}, fmt.Errorf("outbox: payload: %w", err)
	}
	return Event{ID: newID(), Topic: topic, Key: key, Payload: raw, CreatedAt: time.Now().UTC()}, nil
}

// Decode — payload'ni struct'ga o'qiydi; buzuq payload doimiy xato.
func (d Delivery) Decode(v any) error {
	if err := json.Unmarshal(d.Payload, v); err != nil {
		return Permanent(fmt.Errorf("payload %s: %w", d.Topic, err))
	}
	return nil
}

func newID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		// crypto/rand Go 1.24+ da xato qaytarmaydi; himoya uchun vaqt.
		return fmt.Sprintf("ev-%d", time.Now().UnixNano())
	}
	return hex.EncodeToString(b[:])
}

// Store — dispatcher ishlatadigan saqlash qatlami.
type Store interface {
	// Claim — bajarishga tayyor (har kalitning eng birinchi) hodisalarni
	// `lease` muddatiga band qiladi va urinish sonini oshiradi.
	Claim(ctx context.Context, limit int, lease time.Duration) ([]Delivery, error)
	// Done — muvaffaqiyatli bajarildi.
	Done(ctx context.Context, id string) error
	// Retry — keyinroq qayta urinish (dead=true bo'lsa endi urinilmaydi).
	Retry(ctx context.Context, id string, next time.Time, lastErr string, dead bool) error
	// Purge — `before` dan oldin bajarilganlarni o'chiradi.
	Purge(ctx context.Context, before time.Time) (int64, error)
	// Stats — kutayotgan va o'lik hodisalar soni.
	Stats(ctx context.Context) (Stats, error)
}

// Stats — kuzatuv uchun.
type Stats struct {
	Pending int64
	Dead    int64
}
