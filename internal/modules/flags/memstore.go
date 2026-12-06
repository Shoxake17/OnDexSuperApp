package flags

import (
	"context"
	"sync"
	"time"
)

// MemStore — xotiradagi ombor (testlar va bazasiz dev rejimi).
type MemStore struct {
	mu    sync.Mutex
	flags map[string]Flag
	audit []AuditEntry
	// FailList — test uchun: List xato qaytarsin.
	FailList error
}

func NewMemStore() *MemStore { return &MemStore{flags: map[string]Flag{}} }

func (m *MemStore) List(_ context.Context) ([]Flag, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.FailList != nil {
		return nil, m.FailList
	}
	out := make([]Flag, 0, len(m.flags))
	for _, f := range m.flags {
		out = append(out, f)
	}
	return out, nil
}

func (m *MemStore) Upsert(_ context.Context, f Flag, actor, reason string) (*Flag, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var before *Flag
	if old, ok := m.flags[f.Key]; ok {
		before = &old
	}
	m.flags[f.Key] = f
	m.audit = append(m.audit, AuditEntry{
		ID: int64(len(m.audit) + 1), Key: f.Key, Actor: actor, Reason: reason,
		Before: before, After: f, At: time.Now(),
	})
	return before, nil
}

func (m *MemStore) Audit(_ context.Context, key string, limit int) ([]AuditEntry, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []AuditEntry
	for i := len(m.audit) - 1; i >= 0 && len(out) < limit; i-- {
		if key == "" || m.audit[i].Key == key {
			out = append(out, m.audit[i])
		}
	}
	return out, nil
}
