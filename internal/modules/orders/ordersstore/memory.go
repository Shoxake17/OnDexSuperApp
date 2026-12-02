// Package storage — in-memory implementatsiyalar. Faqat MVP skelet uchun;
// keyingi qadam: shu interface'larni PostgreSQL (+PostGIS) bilan almashtirish.
package ordersstore

import (
	"context"
	"crypto/rand"
	"fmt"
	"math/big"
	"sort"
	"sync"
	"time"

	"chustapp/internal/kit/outbox"
	"chustapp/internal/modules/orders"
)

type MemoryOrderRepo struct {
	mu   sync.RWMutex
	data map[string]orders.Order
	ob   *outbox.MemoryStore // WithOutbox; nil = SaveWithEvents ishlamaydi
}

func NewMemoryOrderRepo() *MemoryOrderRepo {
	return &MemoryOrderRepo{data: make(map[string]orders.Order)}
}

func (r *MemoryOrderRepo) GetByID(_ context.Context, id string) (*orders.Order, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	o, ok := r.data[id]
	if !ok {
		return nil, orders.ErrNotFound
	}
	cp := o // nusxa qaytariladi, chaqiruvchi map ichini buzmasin
	return &cp, nil
}

// Save — Postgres implementatsiyasi (PgOrderRepo.Save) bilan bir xil
// optimistik parallel boshqaruv semantikasi: mavjud buyurtma uchun
// o.Version bazadagi bilan bir xil bo'lishi SHART, aks holda ErrConflict
// (boshqa so'rov shu oraliqda allaqachon yozib ulgurgan). Mos kelsa,
// versiya +1 oshiriladi. Bu — `r.mu.Lock()` allaqachon butun map yozuvini
// ketma-ketlashtirsa ham SHART, chunki muammo map'ning o'zida emas (u xavfsiz
// edi), balki GetByID (RLock, darhol qo'yib yuboriladi) va keyingi Save
// (Lock) ORASIDA — o'sha oraliqda boshqa goroutine eskirgan holatni
// o'qib ulgurishi mumkin edi.
func (r *MemoryOrderRepo) Save(_ context.Context, o *orders.Order) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	existing, exists := r.data[o.ID]
	if exists {
		if o.Version != existing.Version {
			return orders.ErrConflict
		}
		o.Version++
	} else if o.IdempotencyKey != "" {
		// Yangi buyurtma — Postgres'dagi (customer_id, idempotency_key)
		// unique indeksga mos ravishda, shu mijoz uchun kalit allaqachon
		// ishlatilganmi tekshiramiz (Service.Create()dagi tekshiruv bilan
		// parallel so'rov orasidagi race'ga qarshi oxirgi himoya).
		for _, other := range r.data {
			if other.CustomerID == o.CustomerID && other.IdempotencyKey == o.IdempotencyKey {
				return orders.ErrDuplicateIdempotencyKey
			}
		}
	}
	// order_number faqat BIRINCHI marta (yangi buyurtma) beriladi — keyingi
	// holat o'zgarishlarida (Save qayta-qayta chaqirilganda) o'zgarmaydi.
	// Format: "DDMMYY-XXXXXXX" — birinchi 6 xona sana, keyingi 7 xona
	// TASODIFIY (1000000-9999999, nol bilan boshlanmaydi) — ketma-ket
	// hisoblagich EMAS, shuning uchun "0000123" kabi ko'p nolli raqamlar
	// chiqmaydi (foydalanuvchi so'rovi, Yandex uslubiga ko'ra). Postgres'dagi
	// UNIQUE indeksga mos (migration 0017) — kolliziya (amalda deyarli
	// imkonsiz) bo'lsa qayta generatsiya qilinadi.
	if o.OrderNumber == "" {
		for {
			// `crypto/rand` — Postgres implementatsiyasi bilan bir xil:
			// buyurtma raqamini oldindan taxmin qilib bo'lmasin.
			n, err := rand.Int(rand.Reader, big.NewInt(9_000_000))
			if err != nil {
				return fmt.Errorf("buyurtma raqamini yaratib bo'lmadi: %w", err)
			}
			randPart := 1_000_000 + int(n.Int64())
			candidate := fmt.Sprintf("%s-%07d", o.CreatedAt.Format("020106"), randPart)
			collision := false
			for _, other := range r.data {
				if other.OrderNumber == candidate {
					collision = true
					break
				}
			}
			if !collision {
				o.OrderNumber = candidate
				break
			}
		}
	}
	r.data[o.ID] = *o
	return nil
}

func (r *MemoryOrderRepo) FindByIdempotencyKey(_ context.Context, customerID, key string) (*orders.Order, error) {
	if key == "" {
		return nil, orders.ErrNotFound
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	for _, o := range r.data {
		if o.CustomerID == customerID && o.IdempotencyKey == key {
			cp := o
			return &cp, nil
		}
	}
	return nil, orders.ErrNotFound
}

func (r *MemoryOrderRepo) HasActiveByRestaurant(_ context.Context, restaurantID string) (bool, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	for _, o := range r.data {
		if o.RestaurantID == restaurantID && !o.IsTerminal() {
			return true, nil
		}
	}
	return false, nil
}

// HasActiveByCustomer — mijozning yakunlanmagan buyurtmasi bormi
// (bug.md 27-band). Postgres versiyasi bilan bir xil mantiq: BUTUN
// tarix bo'yicha, oxirgi N ta emas.
func (r *MemoryOrderRepo) HasActiveByCustomer(_ context.Context, customerID string) (bool, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	for _, o := range r.data {
		if o.CustomerID == customerID && !o.IsTerminal() {
			return true, nil
		}
	}
	return false, nil
}

// GetActiveByCourier — postgres.go'dagi PgOrderRepo bilan bir xil mantiq
// (eng so'nggi yakunlanmagan buyurtma).
func (r *MemoryOrderRepo) GetActiveByCourier(_ context.Context, courierID string) (*orders.Order, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	var best *orders.Order
	for _, o := range r.data {
		if o.CourierID != courierID || o.IsTerminal() {
			continue
		}
		if best == nil || o.CreatedAt.After(best.CreatedAt) {
			cp := o
			best = &cp
		}
	}
	if best == nil {
		return nil, orders.ErrNotFound
	}
	return best, nil
}

func (r *MemoryOrderRepo) ListRecent(_ context.Context, limit int) ([]*orders.Order, error) {
	return r.listFiltered(limit, func(*orders.Order) bool { return true })
}

// ListAwaitingCourier — kuryer kutayotgan yetkazish buyurtmalari.
// PgOrderRepo bilan bir xil qoida: `orders.Order.AwaitsCourier`.
func (r *MemoryOrderRepo) ListAwaitingCourier(_ context.Context, limit int) ([]*orders.Order, error) {
	return r.listFiltered(limit, (*orders.Order).AwaitsCourier)
}

// ListAbandonedUnpaid — Postgres implementatsiyasi bilan bir xil predikat.
func (r *MemoryOrderRepo) ListAbandonedUnpaid(_ context.Context, before time.Time, limit int) ([]string, error) {
	list, err := r.listFiltered(limit, func(o *orders.Order) bool {
		return o.Status == orders.StatusCreated && o.PaymentMethod == orders.PaymentCard &&
			o.PaymentState == orders.PaymentAwaiting && o.CreatedAt.Before(before)
	})
	ids := make([]string, 0, len(list))
	for _, o := range list {
		ids = append(ids, o.ID)
	}
	return ids, err
}

// ListReadyPickups — tayyor, hali olinmagan olib ketish buyurtmalari.
func (r *MemoryOrderRepo) ListReadyPickups(_ context.Context, limit int) ([]*orders.Order, error) {
	return r.listFiltered(limit, func(o *orders.Order) bool {
		return o.IsPickup() && o.Status == orders.StatusReady
	})
}

// ListByRestaurant — to'lanmagan KARTA buyurtmalari ro'yxatga
// tushmaydi (Postgres implementatsiyasidagi bilan bir xil qoida —
// izohi o'sha yerda).
func (r *MemoryOrderRepo) ListByRestaurant(_ context.Context, restaurantID string, limit int) ([]*orders.Order, error) {
	return r.listFiltered(limit, func(o *orders.Order) bool {
		return o.RestaurantID == restaurantID && !o.AwaitingPayment()
	})
}

func (r *MemoryOrderRepo) ListByCustomer(_ context.Context, customerID string, limit int) ([]*orders.Order, error) {
	return r.listFiltered(limit, func(o *orders.Order) bool { return o.CustomerID == customerID })
}

// CountByCustomerAndRestaurant — bekor qilingan/rad etilganlarni
// HISOBGA OLMASDAN sanaydi (promotions.TypeLoyalty uchun "haqiqiy
// buyurtma bergan" degani, urinib bekor qilinganini emas).
func (r *MemoryOrderRepo) CountByCustomerAndRestaurant(_ context.Context, customerID, restaurantID string) (int, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	count := 0
	for _, o := range r.data {
		if o.CustomerID == customerID && o.RestaurantID == restaurantID &&
			o.Status != orders.StatusCancelled && o.Status != orders.StatusRejected {
			count++
		}
	}
	return count, nil
}

func (r *MemoryOrderRepo) listFiltered(limit int, keep func(*orders.Order) bool) ([]*orders.Order, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	var list []*orders.Order
	for _, o := range r.data {
		cp := o
		if keep(&cp) {
			list = append(list, &cp)
		}
	}
	sort.Slice(list, func(i, j int) bool { return list[i].CreatedAt.After(list[j].CreatedAt) })
	if len(list) > limit {
		list = list[:limit]
	}
	return list, nil
}
