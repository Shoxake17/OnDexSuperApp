package kassa

import (
	"context"
	"sync"
)

// MemStore — xotiradagi ombor (testlar va bazasiz dev rejimi).
type MemStore struct {
	mu     sync.Mutex
	conns  map[string]Connection
	maps   map[string]map[string]string
	photos map[string]map[string]Photo
}

func NewMemStore() *MemStore {
	return &MemStore{conns: map[string]Connection{}, maps: map[string]map[string]string{}, photos: map[string]map[string]Photo{}}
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
	m.conns[key(c.RestaurantID, c.Provider)] = c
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
