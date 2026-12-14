package kassa

import (
	"context"
	"sort"
	"sync"
	"time"
)

// MemStore — xotiradagi ombor (testlar va bazasiz dev rejimi).
type MemStore struct {
	mu     sync.Mutex
	conns  map[string]Connection
	maps   map[string]map[string]string
	photos map[string]map[string]Photo
	pushes map[string]OrderPush // provider\x00orderID
	pos    map[string]POSSale   // restaurant\x00provider\x00transaction
}

func NewMemStore() *MemStore {
	return &MemStore{conns: map[string]Connection{}, maps: map[string]map[string]string{}, photos: map[string]map[string]Photo{}, pushes: map[string]OrderPush{}, pos: map[string]POSSale{}}
}

func key(restaurantID, provider string) string { return restaurantID + "\x00" + provider }

func (m *MemStore) GetConnection(_ context.Context, restaurantID, provider string) (*Connection, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	c, ok := m.conns[key(restaurantID, provider)]
	if !ok {
		return nil, ErrNotFound
	}
	return &c, nil
}

func (m *MemStore) SaveConnection(_ context.Context, c Connection) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	k := key(c.RestaurantID, c.Provider)
	if old, ok := m.conns[k]; ok {
		c.AcceptIn = old.AcceptIn // faqat SetAcceptIn o'zgartiradi (pgstore bilan bir xil)
		c.MenuMaster = old.MenuMaster
	}
	if c.AcceptIn == "" {
		c.AcceptIn = AcceptInPoster
	}
	if c.MenuMaster == "" {
		c.MenuMaster = MenuMasterPoster
	}
	if old, ok := m.conns[k]; ok && !old.OrdersFrom.IsZero() {
		c.OrdersFrom = old.OrdersFrom // bir marta yoziladi (pgstore bilan bir xil)
	}
	m.conns[k] = c
	return nil
}

func (m *MemStore) DeleteConnection(_ context.Context, restaurantID, provider string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.conns, key(restaurantID, provider))
	return nil
}

func (m *MemStore) Connections(_ context.Context, provider string) ([]Connection, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []Connection
	for _, c := range m.conns {
		if c.Provider == provider {
			out = append(out, c)
		}
	}
	return out, nil
}

func (m *MemStore) Photos(_ context.Context, restaurantID, provider string) (map[string]Photo, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := map[string]Photo{}
	for k, v := range m.photos[key(restaurantID, provider)] {
		out[k] = v
	}
	return out, nil
}

func (m *MemStore) SavePhoto(_ context.Context, restaurantID, provider, externalID string, p Photo) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	k := key(restaurantID, provider)
	if m.photos[k] == nil {
		m.photos[k] = map[string]Photo{}
	}
	m.photos[k][externalID] = p
	return nil
}

func (m *MemStore) ProductMap(_ context.Context, restaurantID, provider string) (map[string]string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := map[string]string{}
	for k, v := range m.maps[key(restaurantID, provider)] {
		out[k] = v
	}
	return out, nil
}

func (m *MemStore) SaveProductMap(_ context.Context, restaurantID, provider, externalID, productID string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	k := key(restaurantID, provider)
	if m.maps[k] == nil {
		m.maps[k] = map[string]string{}
	}
	m.maps[k][externalID] = productID
	return nil
}

func (m *MemStore) ClaimOrderPush(_ context.Context, p OrderPush) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	k := key(p.Provider, p.OrderID)
	if _, ok := m.pushes[k]; ok {
		return false, nil
	}
	m.pushes[k] = p
	return true, nil
}

func (m *MemStore) GetOrderPush(_ context.Context, provider, orderID string) (*OrderPush, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	p, ok := m.pushes[key(provider, orderID)]
	if !ok {
		return nil, ErrNotFound
	}
	return &p, nil
}

func (m *MemStore) SaveOrderPush(_ context.Context, p OrderPush) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.pushes[key(p.Provider, p.OrderID)] = p
	return nil
}

func (m *MemStore) OrderPushes(_ context.Context, restaurantID, provider string, limit int) ([]OrderPush, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []OrderPush
	for _, p := range m.pushes {
		if p.RestaurantID == restaurantID && p.Provider == provider {
			out = append(out, p)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt.After(out[j].CreatedAt) })
	if len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

func (m *MemStore) OpenOrderPushes(_ context.Context, restaurantID, provider string, since time.Time) ([]OrderPush, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []OrderPush
	for _, p := range m.pushes {
		if p.RestaurantID == restaurantID && p.Provider == provider && p.State == PushSent &&
			!p.Done && !p.CreatedAt.Before(since) {
			out = append(out, p)
		}
	}
	return out, nil
}

func (m *MemStore) SetAcceptIn(_ context.Context, restaurantID, provider, acceptIn string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	k := key(restaurantID, provider)
	c, ok := m.conns[k]
	if !ok {
		return ErrNotFound
	}
	c.AcceptIn = acceptIn
	m.conns[k] = c
	return nil
}

func (m *MemStore) SetMenuMaster(_ context.Context, restaurantID, provider, menuMaster string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	k := key(restaurantID, provider)
	c, ok := m.conns[k]
	if !ok {
		return ErrNotFound
	}
	c.MenuMaster = menuMaster
	m.conns[k] = c
	return nil
}

func (m *MemStore) SavePOSSales(_ context.Context, sales []POSSale) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, s := range sales {
		m.pos[s.RestaurantID+"\x00"+s.Provider+"\x00"+s.TransactionID] = s
	}
	return nil
}

func (m *MemStore) POSSales(_ context.Context, restaurantID, provider string, from, to time.Time) ([]POSSale, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []POSSale
	for _, s := range m.pos {
		if s.RestaurantID == restaurantID && s.Provider == provider && !s.ClosedAt.Before(from) && s.ClosedAt.Before(to) {
			out = append(out, s)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ClosedAt.Before(out[j].ClosedAt) })
	return out, nil
}

func (m *MemStore) LatestPOSSale(_ context.Context, restaurantID, provider string) (time.Time, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var at time.Time
	for _, s := range m.pos {
		if s.RestaurantID == restaurantID && s.Provider == provider && s.ClosedAt.After(at) {
			at = s.ClosedAt
		}
	}
	return at, nil
}
