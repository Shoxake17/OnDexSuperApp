// WebSocket obuna kalitlari.
//
// Sxema `internal/notify/topic.go` da BIR JOYDA belgilangan — bu yerda
// faqat qisqa yorliqlar. Avval kalitlar ikki xil tizimda aralash edi
// (xom ID va "restaurant:<id>" mavzular), o'sha yerdagi izohga qarang.
package httpapi

import "chustapp/internal/modules/notify"

// sendPublicRestaurantEvent — ochiq signalni IKKALA kanalga yuboradi:
// mijozlarga (ochiq kanal) va restoran panelining o'ziga (xodim
// kanali). Ochiq signallar shu funksiya orqali o'tishi kerak.
func (s *Server) sendPublicRestaurantEvent(restaurantID string, event map[string]any) {
	if s.Hub == nil || restaurantID == "" {
		return
	}
	s.Hub.Send(notify.PublicEntity(notify.ModuleFood, restaurantID), event)
	s.Hub.Send(notify.Entity(notify.ModuleFood, restaurantID), event)
}
