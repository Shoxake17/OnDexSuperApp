package main

import (
	"context"
	"log/slog"
	"os"
	"strconv"
	"time"

	"github.com/prometheus/client_golang/prometheus"

	"chustapp/internal/httpapi"
	"chustapp/internal/kit/outbox"
	"chustapp/internal/kit/safego"
)

// outboxConfigFromEnv — dispatcher sozlamalari (vertikal masshtab):
//
//	OUTBOX_WORKERS       — parallel handlerlar (standart: 2 x GOMAXPROCS)
//	OUTBOX_MAX_ATTEMPTS  — shundan keyin "dead" (standart 12)
//
// Ko'proq yadro berilsa ishchilar soni o'zi oshadi; qo'lda kerak bo'lsa env.
func outboxConfigFromEnv() outbox.Config {
	return outbox.Config{
		Workers:     atoiOr("OUTBOX_WORKERS", os.Getenv("OUTBOX_WORKERS")),
		MaxAttempts: atoiOr("OUTBOX_MAX_ATTEMPTS", os.Getenv("OUTBOX_MAX_ATTEMPTS")),
	}
}

// atoiOr — env qiymati; bo'sh yoki noto'g'ri bo'lsa 0 (= standart).
func atoiOr(name, v string) int {
	if v == "" {
		return 0
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < 0 {
		slog.Warn("env qiymati noto'g'ri - standart ishlatiladi", "env", name, "qiymat", v)
		return 0
	}
	return n
}

// startOutbox — dispatcher'ni fon goroutine'ida ishga tushiradi. Qaytgan
// funksiya to'xtatadi va boshlangan handlerlar tugashini kutadi (graceful).
func startOutbox(d *outbox.Dispatcher) (stop func(timeout time.Duration)) {
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	safego.Go("outbox.dispatcher", func() {
		defer close(done)
		d.Run(ctx)
	})
	cfg := d.Config()
	slog.Info("rejim: outbox dispatcher (MM-2.2)", "ishchilar", cfg.Workers, "partiya", cfg.Batch,
		"max_urinish", cfg.MaxAttempts)
	return func(timeout time.Duration) {
		cancel()
		select {
		case <-done:
		case <-time.After(timeout):
			slog.Warn("outbox: handlerlar o'z vaqtida tugamadi - lease tugagach qayta olinadi")
		}
	}
}

// registerOutboxMetrics — navbat holati: `pending` o'sib borsa handlerlar
// ulgurmayapti yoki tashqi xizmat yiqilgan; `dead` > 0 - qo'lda ko'rish.
func registerOutboxMetrics(d *outbox.Dispatcher) {
	stats := func(f func(outbox.Stats) int64) func() float64 {
		return func() float64 {
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			s, err := d.Store().Stats(ctx)
			if err != nil {
				return -1
			}
			return float64(f(s))
		}
	}
	counter := func(i int) func() float64 {
		return func() float64 {
			p, f, dd := d.Counters()
			return float64([]int64{p, f, dd}[i])
		}
	}
	httpapi.MetricsRegistry().MustRegister(
		prometheus.NewGaugeFunc(prometheus.GaugeOpts{Name: "ondex_outbox_pending", Help: "Bajarilishini kutayotgan outbox hodisalari."},
			stats(func(s outbox.Stats) int64 { return s.Pending })),
		prometheus.NewGaugeFunc(prometheus.GaugeOpts{Name: "ondex_outbox_dead", Help: "O'lik (qo'lda ko'rish kerak) outbox hodisalari."},
			stats(func(s outbox.Stats) int64 { return s.Dead })),
		prometheus.NewCounterFunc(prometheus.CounterOpts{Name: "ondex_outbox_processed_total", Help: "Bajarilgan hodisalar."}, counter(0)),
		prometheus.NewCounterFunc(prometheus.CounterOpts{Name: "ondex_outbox_failed_total", Help: "Xato bergan urinishlar."}, counter(1)),
		prometheus.NewCounterFunc(prometheus.CounterOpts{Name: "ondex_outbox_dead_total", Help: "O'lik deb belgilanganlar."}, counter(2)),
	)
}
