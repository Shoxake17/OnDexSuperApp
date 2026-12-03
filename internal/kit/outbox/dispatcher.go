package outbox

import (
	"context"
	"errors"
	"fmt"
	"hash/fnv"
	"log/slog"
	"runtime"
	"strconv"
	"sync"
	"sync/atomic"
	"time"
)

// Config — dispatcher sozlamalari; nol qiymatlar standartga almashadi.
type Config struct {
	// Workers — bir vaqtda bajariladigan hodisalar. Standart: CPU soni x2
	// (vertikal masshtab: ko'proq yadro = ko'proq ishchi). Handlerlar asosan
	// I/O (baza, provayder) kutadi, shuning uchun yadrodan ko'p.
	Workers int
	// Batch — bir so'rovda olinadigan hodisalar (standart Workers x2).
	Batch int
	// Lease — handler shu vaqtda tugamasa hodisa qayta olinadi (standart 60s).
	Lease time.Duration
	// HandlerTimeout — bitta handler chegarasi (standart 30s, Lease'dan kichik).
	HandlerTimeout time.Duration
	// Poll — bo'sh navbatda tekshirish oralig'i (standart 1s; Wake darhol uyg'otadi).
	Poll time.Duration
	// MaxAttempts — shundan keyin "dead" (standart 12 - ~2.5 soatgacha).
	MaxAttempts int
	// BaseBackoff/MaxBackoff — eksponensial kechikish (2s .. 30daq).
	BaseBackoff, MaxBackoff time.Duration
	// Retention — bajarilganlar shuncha saqlanadi (standart 7 kun).
	Retention time.Duration
}

func (c *Config) defaults() {
	if c.Workers <= 0 {
		c.Workers = 2 * runtime.GOMAXPROCS(0)
	}
	if c.Batch <= 0 {
		c.Batch = 2 * c.Workers
	}
	if c.Lease <= 0 {
		c.Lease = 60 * time.Second
	}
	if c.HandlerTimeout <= 0 || c.HandlerTimeout >= c.Lease {
		c.HandlerTimeout = c.Lease / 2
	}
	if c.Poll <= 0 {
		c.Poll = time.Second
	}
	if c.MaxAttempts <= 0 {
		c.MaxAttempts = 12
	}
	if c.BaseBackoff <= 0 {
		c.BaseBackoff = 2 * time.Second
	}
	if c.MaxBackoff <= 0 {
		c.MaxBackoff = 30 * time.Minute
	}
	if c.Retention <= 0 {
		c.Retention = 7 * 24 * time.Hour
	}
}

// Dispatcher — hodisalarni handlerlarga yetkazadi.
type Dispatcher struct {
	store    Store
	cfg      Config
	mu       sync.RWMutex
	handlers map[string]Handler
	wake     chan struct{}

	processed atomic.Int64
	failed    atomic.Int64
	dead      atomic.Int64
}

// NewDispatcher — dispatcher (Run chaqirilguncha hech narsa qilmaydi).
func NewDispatcher(store Store, cfg Config) *Dispatcher {
	cfg.defaults()
	return &Dispatcher{store: store, cfg: cfg, handlers: map[string]Handler{}, wake: make(chan struct{}, 1)}
}

// Config — amaldagi sozlamalar (log/metrika uchun).
func (d *Dispatcher) Config() Config { return d.cfg }

// Handle — mavzuga handler. Bitta mavzuga bitta handler (ikkinchisi panic:
// ulash xatosi ishga tushishdayoq ko'rinsin).
func (d *Dispatcher) Handle(topic string, h Handler) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if _, dup := d.handlers[topic]; dup {
		panic("outbox: " + topic + " uchun handler allaqachon bor")
	}
	d.handlers[topic] = h
}

// Wake — yangi hodisa yozildi: kutmasdan darhol olsin. Bloklamaydi.
func (d *Dispatcher) Wake() {
	if d == nil {
		return
	}
	select {
	case d.wake <- struct{}{}:
	default:
	}
}

// Counters — jarayon boshidan beri: bajarilgan, xato bergan, o'lik.
func (d *Dispatcher) Counters() (processed, failed, dead int64) {
	return d.processed.Load(), d.failed.Load(), d.dead.Load()
}

// Store — saqlash qatlami (metrika uchun Stats).
func (d *Dispatcher) Store() Store { return d.store }

// Run — ctx bekor bo'lguncha ishlaydi; qaytishdan oldin boshlangan
// handlerlar tugashini kutadi.
func (d *Dispatcher) Run(ctx context.Context) {
	var wg sync.WaitGroup
	defer wg.Wait()
	wg.Add(1)
	go func() { defer wg.Done(); d.purgeLoop(ctx) }()

	sem := make(chan struct{}, d.cfg.Workers)
	for ctx.Err() == nil {
		batch, err := d.store.Claim(ctx, d.cfg.Batch, d.cfg.Lease)
		if err != nil {
			if ctx.Err() == nil {
				slog.Error("outbox: hodisalarni olib bo'lmadi", "err", err)
			}
			d.sleep(ctx, d.cfg.Poll)
			continue
		}
		if len(batch) == 0 {
			d.sleep(ctx, d.cfg.Poll)
			continue
		}
		var bw sync.WaitGroup
		for _, dl := range batch {
			sem <- struct{}{}
			bw.Add(1)
			go func(dl Delivery) {
				defer func() { <-sem; bw.Done() }()
				d.deliver(ctx, dl)
			}(dl)
		}
		// Butun partiya tugaguncha kutiladi: keyingi Claim shu kalitlarning
		// navbatdagi hodisalarini ko'radi (tartib saqlanadi).
		bw.Wait()
	}
}

// Drain — tayyor hodisalarni SHU goroutine'da, navbat bo'shaguncha
// bajaradi (kechiktirilgan qayta urinishlar kutilmaydi). Testlar va e2e
// uchun: HTTP javobidan oldin ta'sirlar tugagan bo'ladi (deterministik).
// Bajarilgan urinishlar sonini qaytaradi.
func (d *Dispatcher) Drain(ctx context.Context) int {
	n := 0
	for ctx.Err() == nil {
		batch, err := d.store.Claim(ctx, d.cfg.Batch, d.cfg.Lease)
		if err != nil || len(batch) == 0 {
			return n
		}
		for _, dl := range batch {
			d.deliver(ctx, dl)
			n++
		}
	}
	return n
}

func (d *Dispatcher) sleep(ctx context.Context, dur time.Duration) {
	t := time.NewTimer(dur)
	defer t.Stop()
	select {
	case <-ctx.Done():
	case <-d.wake:
	case <-t.C:
	}
}

func (d *Dispatcher) deliver(ctx context.Context, dl Delivery) {
	d.mu.RLock()
	h := d.handlers[dl.Topic]
	d.mu.RUnlock()

	var err error
	if h == nil {
		// Yangi versiya hali ishga tushmagan bo'lishi mumkin (rolling deploy):
		// darhol o'ldirmaymiz, odatdagidek qayta uriniladi.
		err = fmt.Errorf("handler yo'q: %s", dl.Topic)
	} else {
		err = d.call(ctx, h, dl)
	}
	// Natija yozuvi ctx bekor bo'lsa ham yozilsin (graceful shutdown).
	wctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	if err == nil {
		d.processed.Add(1)
		if derr := d.store.Done(wctx, dl.ID); derr != nil {
			slog.Error("outbox: done yozilmadi (hodisa qayta keladi)", "id", dl.ID, "err", derr)
		}
		return
	}
	d.failed.Add(1)
	dead := errors.Is(err, ErrPermanent) || dl.Attempt >= d.cfg.MaxAttempts
	next := time.Now().Add(d.backoff(dl.Attempt, dl.ID))
	if dead {
		d.dead.Add(1)
		slog.Error("outbox: hodisa O'LDI - qo'lda ko'rish kerak",
			"topic", dl.Topic, "key", dl.Key, "id", dl.ID, "attempt", dl.Attempt, "err", err)
	} else {
		slog.Warn("outbox: handler xatosi, qayta uriniladi",
			"topic", dl.Topic, "key", dl.Key, "attempt", dl.Attempt, "next", next, "err", err)
	}
	if rerr := d.store.Retry(wctx, dl.ID, next, err.Error(), dead); rerr != nil {
		slog.Error("outbox: retry yozilmadi", "id", dl.ID, "err", rerr)
	}
}

// call — panic'ni xatoga aylantiradi (bitta buzuq handler dispatcher'ni
// yiqitmasin) va timeout qo'yadi.
func (d *Dispatcher) call(ctx context.Context, h Handler, dl Delivery) (err error) {
	hctx, cancel := context.WithTimeout(ctx, d.cfg.HandlerTimeout)
	defer cancel()
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("handler panic: %v", r)
		}
	}()
	return h(hctx, dl)
}

// backoff — eksponensial kechikish +/-10% tarqatish. Tarqatish hodisa ID'si
// va urinishdan (FNV xesh) - tasodif kerak emas, bir vaqtda yiqilgan
// hodisalar baribir turli paytga yoyiladi va natija qayta takrorlanadi.
func (d *Dispatcher) backoff(attempt int, id string) time.Duration {
	b := d.cfg.BaseBackoff
	for i := 1; i < attempt && b < d.cfg.MaxBackoff; i++ {
		b *= 2
	}
	if b > d.cfg.MaxBackoff {
		b = d.cfg.MaxBackoff
	}
	h := fnv.New64a()
	_, _ = h.Write([]byte(id))
	_, _ = h.Write([]byte(strconv.Itoa(attempt)))
	j := time.Duration(h.Sum64() % uint64(b/5+1)) //nolint:gosec // G115: modul b/5 dan kichik, int64 ga sig'adi
	return b - b/10 + j
}

func (d *Dispatcher) purgeLoop(ctx context.Context) {
	t := time.NewTicker(time.Hour)
	defer t.Stop()
	for {
		n, err := d.store.Purge(ctx, time.Now().Add(-d.cfg.Retention))
		if err != nil && ctx.Err() == nil {
			slog.Warn("outbox: tozalash xatosi", "err", err)
		} else if n > 0 {
			slog.Info("outbox: eski hodisalar tozalandi", "soni", n)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}
