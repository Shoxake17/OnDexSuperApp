package outbox

import (
	"context"
	"sync"
	"time"
)

// MemoryStore — Postgres'siz rejim (lokal dev, testlar) uchun xuddi shu
// semantika: kalit bo'yicha tartib, lease, qayta urinish, dead.
// Jarayon o'lsa yo'qoladi - xotira repolari ham xuddi shunday.
type MemoryStore struct {
	mu   sync.Mutex
	seq  int64
	recs []*memRec
	now  func() time.Time
}

type memRec struct {
	ev       Event
	seq      int64
	status   string
	attempts int
	next     time.Time
	doneAt   time.Time
	lastErr  string
}

// NewMemoryStore — xotiradagi outbox.
func NewMemoryStore() *MemoryStore { return &MemoryStore{now: time.Now} }

// Add — hodisalarni qo'shadi (xotira repolari Save ichida chaqiradi).
func (s *MemoryStore) Add(evs ...Event) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, e := range evs {
		dup := false
		for _, r := range s.recs {
			if r.ev.ID == e.ID {
				dup = true
				break
			}
		}
		if dup {
			continue
		}
		s.seq++
		// Darhol tayyor (Postgres'dagi `DEFAULT now()` kabi) - store soati
		// bo'yicha, hodisa yaratilgan vaqtga bog'liq emas.
		s.recs = append(s.recs, &memRec{ev: e, seq: s.seq, status: "pending", next: s.now()})
	}
}

// Claim — Postgres versiyasi bilan bir xil qoida.
func (s *MemoryStore) Claim(_ context.Context, limit int, lease time.Duration) ([]Delivery, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	seenKey := map[string]bool{}
	var out []Delivery
	for _, r := range s.recs { // recs seq bo'yicha tartibda
		if r.status != "pending" {
			continue
		}
		if seenKey[r.ev.Key] {
			continue // oldingi hodisa hali tugamagan
		}
		seenKey[r.ev.Key] = true
		if r.next.After(now) {
			continue
		}
		r.attempts++
		r.next = now.Add(lease)
		out = append(out, Delivery{Event: r.ev, Attempt: r.attempts})
		if len(out) >= limit {
			break
		}
	}
	return out, nil
}

func (s *MemoryStore) find(id string) *memRec {
	for _, r := range s.recs {
		if r.ev.ID == id {
			return r
		}
	}
	return nil
}

// Done — bajarildi.
func (s *MemoryStore) Done(_ context.Context, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if r := s.find(id); r != nil {
		r.status, r.doneAt, r.lastErr = "done", s.now(), ""
	}
	return nil
}

// Retry — keyinroq qayta (yoki dead).
func (s *MemoryStore) Retry(_ context.Context, id string, next time.Time, lastErr string, dead bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if r := s.find(id); r != nil {
		r.next, r.lastErr = next, lastErr
		if dead {
			r.status = "dead"
		}
	}
	return nil
}

// Purge — eski bajarilganlarni o'chiradi.
func (s *MemoryStore) Purge(_ context.Context, before time.Time) (int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	kept := s.recs[:0]
	var n int64
	for _, r := range s.recs {
		if r.status == "done" && r.doneAt.Before(before) {
			n++
			continue
		}
		kept = append(kept, r)
	}
	s.recs = kept
	return n, nil
}

// Stats — kutayotgan/o'lik.
func (s *MemoryStore) Stats(_ context.Context) (Stats, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var st Stats
	for _, r := range s.recs {
		switch r.status {
		case "pending":
			st.Pending++
		case "dead":
			st.Dead++
		}
	}
	return st, nil
}
