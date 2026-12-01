package alerts

import "chustapp/internal/modules/identity/users"

// ManagerTopicIfRestaurant — rahbariyat kanaliga obuna FAQAT restoran
// akkauntiga. Affitsiant bir xil `EntityID` ga ega, lekin to'lov
// summalari va xodimlar o'zgarishini ko'rmasligi kerak.
func ManagerTopicIfRestaurant(role, entityID string) []string {
	if role != string(users.RoleRestaurant) || entityID == "" {
		return nil
	}
	return []string{Topic(entityID)}
}
