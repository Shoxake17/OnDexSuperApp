package httpapi

import (
	"context"
	"errors"

	"chustapp/internal/modules/identity/users"
	"chustapp/internal/modules/orders"
)

// blockIfBusy — akkauntni o'chirish HOZIR xavfsizmi.
//
// Yakunlanmagan buyurtma o'rtasida akkauntni o'chirish jonli oqimni
// buzadi: kuryer manzilni ko'rsatuvchi mijozsiz qoladi yoki buyurtma
// hech kim bajara olmaydigan holatda osilib qoladi. Shu sabab bu
// hollarda 409 qaytariladi — superadmin avval buyurtmani yakunlaydi.
func (s *Server) blockIfBusy(ctx context.Context, u *users.User) error {
	switch u.Role {
	case users.RoleCourier:
		if u.EntityID == "" {
			return nil
		}
		if _, err := s.OrderRepo.GetActiveByCourier(ctx, u.EntityID); err == nil {
			return errors.New("bu kuryer hozir buyurtma yetkazyapti — avval o'sha buyurtma yakunlansin")
		} else if !errors.Is(err, orders.ErrNotFound) {
			return err
		}
	case users.RoleCustomer:
		// ┌─ TUZATILGAN NOSOZLIK (bug.md 27-band) ────────────────┐
		// Avval bu yerda `ListByCustomer(ctx, u.ID, 20)` turardi
		// va izohda "faol buyurtma har doim shular orasida
		// bo'ladi" deb yozilgandi. Bu NOTO'G'RI: faol mijozda
		// yakunlanmagan buyurtma eng yangi 20 tadan pastda qolib
		// ketishi mumkin — o'shanda akkaunt o'chirilardi va
		// buyurtma EGASIZ qolardi.
		//
		// Endi savol bazaga TO'G'RIDAN-TO'G'RI beriladi (butun
		// tarix bo'yicha `EXISTS`) — kuryer uchun allaqachon
		// ishlatilgan naqsh.
		// └────────────────────────────────────────────────────────┘
		active, err := s.OrderRepo.HasActiveByCustomer(ctx, u.ID)
		if err != nil {
			return err
		}
		if active {
			return errors.New("bu mijozning yakunlanmagan buyurtmasi bor — avval u yopilsin")
		}
	}
	return nil
}
