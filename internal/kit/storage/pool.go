package storage

import (
	"context"
	"os"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgconn/ctxwatch"
	"github.com/jackc/pgx/v5/pgxpool"

	"chustapp/internal/kit/runtimex"
)

// DefaultMaxConns — DSN'da `pool_max_conns` berilmagan bo'lsa ishlatiladigan
// ulanishlar chegarasi: 4 x GOMAXPROCS, [20, 60] oralig'ida; `DB_MAX_CONNS`
// env ustun.
//
// Nega: pgx standarti max(4, CPU soni) — 6 yadroli VPS'da atigi 6 ulanish.
// Postgres so'rovlari ms'larda tugaydi, lekin buyurtma yaratish tranzaksiya
// ichida bir nechta so'rov qiladi: kam ulanishda yuk oshganda so'rovlar
// pool navbatida kutadi (kechikish ortadi), bazaning o'zi esa bo'sh turadi.
//
// VERTIKAL MASSHTAB: serverga yadro qo'shilsa ilova ko'proq parallel so'rov
// bajaradi - pool ham CPU bilan o'sadi (4 yadro = 20, 8 = 32, 15+ = 60).
// Pastki chegara 20 - avvalgi qat'iy qiymat: kam yadroda ham pasaymaydi.
// Yuqori chegara 60 — Postgres'ning standart `max_connections=100` idan
// past: zaxira, admin va migratsiya vositalari uchun joy qoladi. 60 dan
// ko'p kerak bo'lsa avval Postgres'da max_connections oshiriladi, keyin
// `DB_MAX_CONNS`.
func DefaultMaxConns() int32 {
	return int32(runtimex.Scaled(os.Getenv("DB_MAX_CONNS"), 4, 20, 60)) //nolint:gosec // [20,60] yoki musbat env
}

// NewPool — pgx pool; DSN'da `pool_max_conns` bo'lsa o'sha qiymat, aks holda
// DefaultMaxConns.
func NewPool(ctx context.Context, dsn string) (*pgxpool.Pool, error) {
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		return nil, err
	}
	if !strings.Contains(dsn, "pool_max_conns") {
		cfg.MaxConns = DefaultMaxConns()
	}
	if !strings.Contains(dsn, "pool_min_conns") {
		cfg.MinConns = 2 // birinchi so'rovlar ulanish ochishni kutmasin
	}
	cfg.ConnConfig.BuildContextWatcherHandler = cancelRequestHandler
	// MM-2.1: modul jadvallari o'z sxemasida - har ulanish ularni nomi bilan
	// topadi (DSN'da aniq search_path berilgan bo'lsa, o'sha ustun).
	if _, set := cfg.ConnConfig.RuntimeParams["search_path"]; !set {
		cfg.ConnConfig.RuntimeParams["search_path"] = SearchPath()
	}
	return pgxpool.NewWithConfig(ctx, cfg)
}

// cancelDeadlineDelay — Postgres bekor qilish so'roviga javob bermasa,
// shundan keyin ulanish baribir uziladi (zaxira yo'l).
const cancelDeadlineDelay = 2 * time.Second

// cancelRequestHandler — so'rov konteksti bekor bo'lganda (mijoz uzildi,
// timeout) ulanishni YOPMAYDI: Postgres'ga cancel yuboradi, ulanish pool'ga
// qaytadi.
//
// ┌─ NEGA ─────────────────────────────────────────────────────────────┐
// pgx standarti ulanishga darhol deadline qo'yadi -> ulanish buziladi va
// yopiladi. Yuklama testida (2026-11-14) to'yinish paytida 1511 marta
// qayta ulanildi: har biri SCRAM autentifikatsiyasi (API va Postgres
// CPU'si) -> sekinlik -> yana timeout -> yana qayta ulanish (spiral).
// └────────────────────────────────────────────────────────────────────┘
func cancelRequestHandler(pgConn *pgconn.PgConn) ctxwatch.Handler {
	return &pgconn.CancelRequestContextWatcherHandler{Conn: pgConn, DeadlineDelay: cancelDeadlineDelay}
}
