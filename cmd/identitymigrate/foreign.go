package main

import (
	"context"

	"github.com/jackc/pgx/v5/pgxpool"

	"chustapp/internal/modules/identity/legacymigrate"
	"chustapp/internal/modules/identity/users"
)

// loadForeignLinks — A1b rejasi uchun BOSHQA modullardagi bog'lanishlar
// (faqat o'qish): kuryer havzasi (couriers), xodim yozuvi (merchant),
// avval mijoz bo'lgan xodimlarning buyurtmalari (orders).
//
// Nega shu yerda: bu bir martalik ko'chirish VOSITASI - modullarni yig'uvchi
// joy. identity moduli boshqa modul jadvalini o'qimaydi (ADR-003).
func loadForeignLinks(ctx context.Context, pool *pgxpool.Pool, in *legacymigrate.Input) error {
	if err := eachRow(ctx, pool, `SELECT id, restaurant_id FROM couriers WHERE deleted_at IS NULL`, nil,
		func(scan func(...any) error) error {
			var id, p string
			if err := scan(&id, &p); err != nil {
				return err
			}
			in.CourierPools[id] = p
			return nil
		}); err != nil {
		return err
	}
	if err := eachRow(ctx, pool,
		`SELECT user_id, id, restaurant_id, status FROM staff_members WHERE user_id IS NOT NULL`, nil,
		func(scan func(...any) error) error {
			var uid string
			var l legacymigrate.StaffLink
			if err := scan(&uid, &l.MemberID, &l.RestaurantID, &l.Status); err != nil {
				return err
			}
			// bitta akkauntda bir nechta yozuv bo'lsa - faoli ustun
			if prev, ok := in.StaffByUser[uid]; !ok || prev.Status != "active" {
				in.StaffByUser[uid] = l
			}
			return nil
		}); err != nil {
		return err
	}

	// Avval mijoz bo'lgan ofitsiant/kuryerlar: rol identity'dan (in.Users),
	// buyurtmalar soni orders'dan.
	var staffIDs []string
	for _, u := range in.Users {
		if u.Role == users.RoleWaiter || u.Role == users.RoleCourier {
			staffIDs = append(staffIDs, u.ID)
		}
	}
	if len(staffIDs) == 0 {
		return nil
	}
	return eachRow(ctx, pool,
		`SELECT customer_id, count(*) FROM orders WHERE customer_id = ANY($1) GROUP BY customer_id`,
		[]any{staffIDs},
		func(scan func(...any) error) error {
			var uid string
			var n int
			if err := scan(&uid, &n); err != nil {
				return err
			}
			in.CustomerOrders[uid] = n
			return nil
		})
}

func eachRow(ctx context.Context, pool *pgxpool.Pool, sql string, args []any, fn func(scan func(...any) error) error) error {
	rows, err := pool.Query(ctx, sql, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		if err := fn(rows.Scan); err != nil {
			return err
		}
	}
	return rows.Err()
}
