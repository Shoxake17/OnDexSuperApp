package kassa

import (
	"context"
	"strings"
	"sync"

	"chustapp/internal/modules/kassa/poster"
)

// Umumiy mijoz (ONDEXECOSY-691, poster/clients.go izohiga qarang).
const (
	onDexClientGroup = "OnDex onlayn"
	onDexClientName  = "OnDex mijozi"
)

// onDexClients — Poster akkaunti -> umumiy mijoz ID'si (jarayon keshi;
// qayta ishga tushganda Poster'dan nomi bo'yicha topiladi, nusxa yaratilmaydi).
var onDexClients sync.Map

// onDexClientID — akkauntdagi umumiy "OnDex" mijozi: guruh va mijoz nomi
// bo'yicha topiladi, yo'q bo'lsa yaratiladi.
func (s *Service) onDexClientID(ctx context.Context, cl *poster.Client, conn *Connection) (string, error) {
	key := conn.Account + "/" + conn.RestaurantID
	if v, ok := onDexClients.Load(key); ok {
		return v.(string), nil
	}
	groups, err := cl.ClientGroups(ctx)
	if err != nil {
		return "", err
	}
	groupID := ""
	for _, g := range groups {
		if string(g.Deleted) != "1" && strings.EqualFold(strings.TrimSpace(g.Name), onDexClientGroup) {
			groupID = string(g.ID)
			break
		}
	}
	if groupID == "" {
		if groupID, err = cl.CreateClientGroup(ctx, onDexClientGroup); err != nil {
			return "", err
		}
	}
	clients, err := cl.ClientsInGroup(ctx, groupID)
	if err != nil {
		return "", err
	}
	id := ""
	for _, c := range clients {
		if string(c.Deleted) != "1" && string(c.ID) != "" && string(c.ID) != "0" {
			id = string(c.ID)
			break
		}
	}
	if id == "" {
		if id, err = cl.CreateClient(ctx, onDexClientName, groupID,
			"OnDex buyurtmalari uchun umumiy mijoz. Shaxsiy ma'lumot OnDex'da saqlanadi."); err != nil {
			return "", err
		}
	}
	onDexClients.Store(key, id)
	return id, nil
}

// forgetOnDexClient — mijoz Poster'da o'chirilgan bo'lishi mumkin: keyingi
// urinishda qayta topiladi/yaratiladi.
func forgetOnDexClient(conn *Connection) {
	onDexClients.Delete(conn.Account + "/" + conn.RestaurantID)
}
