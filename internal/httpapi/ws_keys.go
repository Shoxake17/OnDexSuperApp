package httpapi

import (
	"net/http"

	"chustapp/internal/modules/notify"
	"chustapp/internal/modules/notify/alerts"
	"chustapp/internal/modules/realtime/wshttp"
)

// wsSubscriptionKeys — `GET /ws` ulanishi obuna bo'ladigan kalitlar.
//
// Ikkala shox (Bearer va bilet) AYNAN shu funksiyadan o'tadi: avval
// kalitlar ikki joyda alohida yig'ilardi va shoxlar bir-biridan
// jimgina farq qilib qolardi (`?ticket=` shoxi umuman xom ID
// ishlatardi — hech kim jonli xabar olmasdi).
//
// `userID`, `entityID` va `role` — HAR DOIM server manbasidan
// (tekshirilgan JWT yoki bilet). So'rov parametrlaridan faqat
// `restaurant_id` (ochiq kanal) va `order_id` (egalik tekshiruvi
// bilan) olinadi — bug.md 29-band shu joyda edi.
func (s *Server) wsSubscriptionKeys(r *http.Request, userID, entityID, role string) []string {
	keys := []string{
		notify.User(userID),
		notify.Entity(notify.ModuleFood, entityID), // kuryer/restoran/xodim ISH kanali
	}
	// ?restaurant_id= — FAQAT ochiq kanal (menyu/aksiya/3D signali).
	// Bu ma'lumot GET endpointlarida allaqachon ochiq.
	if restaurantID := r.URL.Query().Get("restaurant_id"); restaurantID != "" {
		keys = append(keys, notify.PublicEntity(notify.ModuleFood, restaurantID))
	}
	// ?order_id= — kuryerning JONLI GPS'i shaxsiy ma'lumot: faqat shu
	// buyurtmaning HAQIQIY mijozi obuna bo'la oladi.
	if orderID := r.URL.Query().Get("order_id"); orderID != "" && s.OrderRepo != nil {
		o, err := s.OrderRepo.GetByID(r.Context(), orderID)
		if err == nil && o.CustomerID == userID {
			keys = append(keys, notify.Order(orderID))
		}
	}
	keys = append(keys, alerts.ManagerTopicIfRestaurant(role, entityID)...)
	return append(keys, wshttp.AdminTopicIfAdmin(role)...)
}
