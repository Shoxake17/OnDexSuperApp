package storage

import (
	"context"
	"testing"
)

// Migratsiyalardan keyin: 0084 ro'yxatidagi jadvallar modul sxemasida,
// `public` da moslik view'i qolmagan (0085), ilova nomsiz so'rov bilan
// jadvalni topadi.
func TestModuleTablesLiveInModuleSchemas(t *testing.T) {
	pool := realmTestPool(t)
	ctx := context.Background()

	var views int
	if err := pool.QueryRow(ctx, `
		SELECT count(*) FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace
		WHERE n.nspname = 'public' AND c.relkind = 'v'
		  AND obj_description(c.oid, 'pg_class') LIKE 'MM-2.1 moslik:%'`).Scan(&views); err != nil {
		t.Fatal(err)
	}
	if views != 0 {
		t.Fatalf("public da %d ta moslik view'i qoldi", views)
	}

	for tbl, sch := range map[string]string{
		"users": "identity", "orders": "orders", "payments": "payments",
		"couriers": "couriers", "support_threads": "support", "voice_clips": "assistant",
	} {
		var got string
		if err := pool.QueryRow(ctx,
			`SELECT n.nspname FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace
			 WHERE c.oid = to_regclass($1)`, tbl).Scan(&got); err != nil {
			t.Fatalf("%s topilmadi: %v", tbl, err)
		}
		if got != sch {
			t.Errorf("%s: sxema %q, kutilgan %q", tbl, got, sch)
		}
	}
}
