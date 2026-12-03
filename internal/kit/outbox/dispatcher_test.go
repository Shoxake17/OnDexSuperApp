package outbox

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func fastCfg() Config {
	return Config{Workers: 4, Poll: 5 * time.Millisecond, Lease: 2 * time.Second,
		BaseBackoff: time.Millisecond, MaxBackoff: 5 * time.Millisecond, MaxAttempts: 3}
}

func mustNew(t *testing.T, topic, key string, p any) Event {
	t.Helper()
	e, err := New(topic, key, p)
	if err != nil {
		t.Fatal(err)
	}
	return e
}

func runFor(t *testing.T, d *Dispatcher, until func() bool) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { d.Run(ctx); close(done) }()
	deadline := time.Now().Add(3 * time.Second)
	for !until() {
		if time.Now().After(deadline) {
			cancel()
			<-done
			t.Fatal("kutilgan holatga yetmadi")
		}
		time.Sleep(2 * time.Millisecond)
	}
	cancel()
	<-done
}

// Bitta kalit hodisalari yaratilish tartibida, turli kalitlar hammasi bajariladi.
func TestDispatcherOrdersPerKey(t *testing.T) {
	st := NewMemoryStore()
	d := NewDispatcher(st, fastCfg())
	var mu sync.Mutex
	got := map[string][]int{}
	var n atomic.Int64
	d.Handle("t", func(_ context.Context, dl Delivery) error {
		var v int
		if err := dl.Decode(&v); err != nil {
			return err
		}
		mu.Lock()
		got[dl.Key] = append(got[dl.Key], v)
		mu.Unlock()
		n.Add(1)
		return nil
	})
	for i := 0; i < 20; i++ {
		st.Add(mustNew(t, "t", "a", i), mustNew(t, "t", "b", i))
	}
	runFor(t, d, func() bool { return n.Load() == 40 })
	for _, k := range []string{"a", "b"} {
		for i, v := range got[k] {
			if v != i {
				t.Fatalf("%s kaliti tartibi buzildi: %v", k, got[k])
			}
		}
	}
	if s, _ := st.Stats(context.Background()); s.Pending != 0 || s.Dead != 0 {
		t.Fatalf("stats %+v", s)
	}
}

// Xato -> qayta urinish; muvaffaqiyatdan keyin keyingi hodisa keladi.
func TestDispatcherRetriesThenSucceeds(t *testing.T) {
	st := NewMemoryStore()
	d := NewDispatcher(st, fastCfg())
	var calls atomic.Int64
	var second atomic.Bool
	d.Handle("t", func(_ context.Context, dl Delivery) error {
		var v int
		_ = dl.Decode(&v)
		if v == 2 {
			second.Store(true)
			return nil
		}
		if calls.Add(1) < 2 {
			return errors.New("vaqtincha")
		}
		return nil
	})
	st.Add(mustNew(t, "t", "k", 1), mustNew(t, "t", "k", 2))
	runFor(t, d, second.Load)
	if calls.Load() != 2 {
		t.Fatalf("birinchi hodisa %d marta chaqirildi, 2 kutilgan", calls.Load())
	}
}

// MaxAttempts / Permanent / panic -> dead; o'lik hodisa kalitni to'smaydi.
func TestDispatcherDeadLetters(t *testing.T) {
	st := NewMemoryStore()
	d := NewDispatcher(st, fastCfg())
	var after atomic.Bool
	d.Handle("fail", func(context.Context, Delivery) error { return errors.New("doim") })
	d.Handle("perm", func(context.Context, Delivery) error { return Permanent(errors.New("buzuq")) })
	d.Handle("panic", func(context.Context, Delivery) error { panic("bum") })
	d.Handle("ok", func(context.Context, Delivery) error { after.Store(true); return nil })
	st.Add(mustNew(t, "fail", "k", 1), mustNew(t, "perm", "p", 1), mustNew(t, "panic", "x", 1),
		mustNew(t, "ok", "k", 2))
	runFor(t, d, func() bool {
		s, _ := st.Stats(context.Background())
		return s.Dead == 3 && after.Load()
	})
	_, _, dead := d.Counters()
	if dead != 3 {
		t.Fatalf("dead hisoblagich %d", dead)
	}
}

// Lease tugasa (jarayon o'lgan deb) hodisa yana olinadi.
func TestMemoryClaimLeaseExpires(t *testing.T) {
	st := NewMemoryStore()
	now := time.Now()
	st.now = func() time.Time { return now }
	st.Add(mustNew(t, "t", "k", 1))
	ctx := context.Background()
	if got, _ := st.Claim(ctx, 10, time.Minute); len(got) != 1 {
		t.Fatalf("birinchi claim %d", len(got))
	}
	if got, _ := st.Claim(ctx, 10, time.Minute); len(got) != 0 {
		t.Fatal("lease ichida qayta olinmasligi kerak")
	}
	now = now.Add(2 * time.Minute)
	got, _ := st.Claim(ctx, 10, time.Minute)
	if len(got) != 1 || got[0].Attempt != 2 {
		t.Fatalf("lease tugagach qayta olinishi kerak: %+v", got)
	}
}

func TestBackoffBounded(t *testing.T) {
	d := NewDispatcher(NewMemoryStore(), Config{BaseBackoff: time.Second, MaxBackoff: time.Minute})
	for a := 1; a < 40; a++ {
		if b := d.backoff(a, "ev-1"); b <= 0 || b > time.Minute+time.Minute/5 {
			t.Fatalf("attempt %d: backoff %v", a, b)
		}
	}
	if d.backoff(3, "a") == d.backoff(3, "b") && d.backoff(3, "c") == d.backoff(3, "d") {
		t.Fatal("turli hodisalar bir xil paytga to'planmasligi kerak")
	}
}
