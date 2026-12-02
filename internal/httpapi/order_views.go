package httpapi

import (
	"context"

	"chustapp/internal/modules/orders"
	"chustapp/internal/modules/orders/orderaccess"
)

// restaurantOrderViews — restoran xodimi (yoki admin) O'Z buyurtmalarini
// ko'rayotgandagi shakl: har bir buyurtmaga mijoz telefoni va (bo'lsa)
// kuryer ismi qo'shiladi.
//
// FAQAT egalik tekshiruvidan KEYIN chaqiriladi — bu maydonlar ochiq
// endpointlarda hech qachon ko'rinmaydi (`customerPhoneFor` izohiga
// qarang). Bir sahifada bir mijozning bir nechta buyurtmasi bo'lsa, u
// bir marta so'raladi.
func (s *Server) restaurantOrderViews(ctx context.Context, list []*orders.Order) []map[string]any {
	type courierName struct {
		name  string
		found bool
	}
	phones := map[string]string{}
	couriersByID := map[string]courierName{}

	out := make([]map[string]any, 0, len(list))
	for _, o := range list {
		phone, ok := phones[o.CustomerID]
		if !ok {
			phone = orderaccess.CustomerPhoneFor(ctx, s.UserRepo, o.CustomerID)
			phones[o.CustomerID] = phone
		}
		entry := orderaccess.WithExtraField(o, "customer_phone", phone)
		if o.CourierID != "" {
			c, ok := couriersByID[o.CourierID]
			if !ok {
				if found, err := s.CourierRepo.GetByID(ctx, o.CourierID); err == nil {
					c = courierName{name: found.Name, found: true}
				}
				couriersByID[o.CourierID] = c
			}
			if c.found {
				entry = orderaccess.WithExtraField(entry, "courier_name", c.name)
			}
		}
		out = append(out, entry)
	}
	return out
}
