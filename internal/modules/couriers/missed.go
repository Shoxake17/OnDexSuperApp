package couriers

import (
	"context"
	"log/slog"
)

// ┌─ AVTOMATIK LINIYADAN CHIQARISH YO'Q (ONDEXECOSY-659, 2026-12-13) ──┐
// Avval kuryer ketma-ket 3 ta taklifga javob bermasa liniyadan
// chiqarilardi. Amalda bitta buyurtmaning qayta yuborilgan to'lqinlari
// 3 ta "javobsiz" bo'lib sanalib, ishlab turgan kuryer 75 soniyada
// liniyadan chiqib ketardi. Egasi qarori: kuryer liniyadan FAQAT O'ZI
// bosganda chiqadi. Javobsiz taklif endi faqat logga yoziladi.
// └────────────────────────────────────────────────────────────────────┘

// resetMissed — kuryer taklifga javob berdi.
func (d *Dispatcher) resetMissed(courierID string) {
	d.mu.Lock()
	delete(d.missed, courierID)
	d.mu.Unlock()
}

// recordMissed — taklif muddati kuryer javobisiz tugadi (faqat hisob va log).
func (d *Dispatcher) recordMissed(_ context.Context, courierID string) {
	d.mu.Lock()
	d.missed[courierID]++
	n := d.missed[courierID]
	d.mu.Unlock()
	slog.Info("dispatch: taklif javobsiz qoldi", "courier", courierID, "ketma-ket", n)
}
