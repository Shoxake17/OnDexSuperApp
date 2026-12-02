// Kesh kalitlari va handler'larga xos javob shakllari.
package httpapi

// keyin tegishli kalit(lar) darhol tozalanadi — TTL faqat zaxira sifatida.
const restaurantsCacheKey = "cache:restaurants:list"

func menuCacheKey(restaurantID string) string { return "cache:menu:" + restaurantID }
