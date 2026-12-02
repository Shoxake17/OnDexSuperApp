package storage

import (
	"context"
	"embed"
	"fmt"
	"log/slog"
	"sort"

	"github.com/jackc/pgx/v5/pgxpool"
)

//go:embed migrations/*.sql
var migrationFS embed.FS

// migrateLockKey — migratsiya advisory lock kaliti (o'zgarmas, "ondexmig").
const migrateLockKey int64 = 0x6f6e6465786d6967

// MigrationSQL — bitta migratsiya fayli matni (modul testlari o'z
// jadvali sxemasini tekshiradi).
func MigrationSQL(name string) ([]byte, error) {
	return migrationFS.ReadFile("migrations/" + name)
}

// Migrate — migrations/ papkadagi .sql fayllarni nom tartibida, har birini bir marta
// qo'llaydi. Qo'llanganlar schema_migrations jadvalida qayd etiladi.
func Migrate(ctx context.Context, pool *pgxpool.Pool) error {
	// `CREATE TABLE IF NOT EXISTS` ham parallel chaqiruvda poygaga tushadi
	// (pg_type unique xatosi) — u ham qulf ostida.
	if err := func() error {
		tx, err := pool.Begin(ctx)
		if err != nil {
			return err
		}
		defer func() { _ = tx.Rollback(ctx) }()
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock($1)`, migrateLockKey); err != nil {
			return err
		}
		// `public.` ATAYLAB: search_path'da modul sxemalari birinchi -
		// nomsiz `CREATE TABLE IF NOT EXISTS` bo'sh jurnalni o'sha sxemada
		// yaratib, hamma migratsiyani qayta qo'llagan bo'lardi.
		if _, err := tx.Exec(ctx,
			`CREATE TABLE IF NOT EXISTS public.schema_migrations (
				version    TEXT PRIMARY KEY,
				applied_at TIMESTAMPTZ NOT NULL DEFAULT now()
			)`); err != nil {
			return err
		}
		return tx.Commit(ctx)
	}(); err != nil {
		return fmt.Errorf("schema_migrations yaratishda xato: %w", err)
	}

	entries, err := migrationFS.ReadDir("migrations")
	if err != nil {
		return err
	}
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		names = append(names, e.Name())
	}
	sort.Strings(names)

	for _, name := range names {
		var exists bool
		if err := pool.QueryRow(ctx,
			`SELECT EXISTS(SELECT 1 FROM public.schema_migrations WHERE version = $1)`, name,
		).Scan(&exists); err != nil {
			return err
		}
		if exists {
			continue
		}
		sqlBytes, err := migrationFS.ReadFile("migrations/" + name)
		if err != nil {
			return err
		}
		tx, err := pool.Begin(ctx)
		if err != nil {
			return err
		}
		// ┌─ BIR NECHTA NUSXA BIR VAQTDA ISHGA TUSHSA ──────────────────────┐
		// Ikki API nusxasi (yoki rolling deploy) bitta migratsiyani parallel
		// qo'llab, ikkinchisi "already exists" bilan yiqilardi. Tranzaksiya
		// darajasidagi advisory lock: PgBouncer transaction rejimida ham
		// ishlaydi (sessiya darajasidagi `pg_advisory_lock` ishlamaydi).
		// Qulfdan keyin holat QAYTA tekshiriladi.
		// └─────────────────────────────────────────────────────────────────┘
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock($1)`, migrateLockKey); err != nil {
			_ = tx.Rollback(ctx)
			return fmt.Errorf("migratsiya qulfi: %w", err)
		}
		if err := tx.QueryRow(ctx,
			`SELECT EXISTS(SELECT 1 FROM public.schema_migrations WHERE version = $1)`, name,
		).Scan(&exists); err != nil {
			_ = tx.Rollback(ctx)
			return err
		}
		if exists {
			_ = tx.Rollback(ctx)
			continue
		}
		// MM-2.1: migratsiya qaysi pool'dan kelishidan qat'i nazar bir xil nom
		// yechimi (modul sxemalari, keyin public). Sxema hali yo'q bo'lsa
		// Postgres uni o'tkazib yuboradi - eski migratsiyalar public'ga yozadi.
		if _, err := tx.Exec(ctx, `SELECT set_config('search_path', $1, true)`, SearchPath()); err != nil {
			_ = tx.Rollback(ctx)
			return fmt.Errorf("migratsiya search_path: %w", err)
		}
		// Argumentsiz Exec simple protocol ishlatadi — bitta faylda bir nechta
		// SQL statement bo'lishi mumkin.
		if _, err := tx.Exec(ctx, string(sqlBytes)); err != nil {
			_ = tx.Rollback(ctx)
			return fmt.Errorf("migratsiya %s xato: %w", name, err)
		}
		if _, err := tx.Exec(ctx,
			`INSERT INTO public.schema_migrations (version) VALUES ($1)`, name); err != nil {
			_ = tx.Rollback(ctx)
			return err
		}
		if err := tx.Commit(ctx); err != nil {
			return err
		}
		slog.Info("migratsiya qo'llandi", "version", name)
	}
	return nil
}
