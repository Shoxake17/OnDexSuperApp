package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"

	"chustapp/internal/modules/catalog/catalogstore"
	"chustapp/internal/modules/qurt/qurtstore"
)

// mongoImportName — catalog.import_log dagi belgi.
const mongoImportName = "mongo-catalog-qurt"

// importMongoOnce — DB-1: katalog va qurt ma'lumotini MongoDB'dan Postgres'ga
// BIR MARTA ko'chiradi.
//
//   - Belgi (`catalog.import_log`) bo'lsa - Mongo'ga ULANMAYDI ham (Mongo
//     o'chirilgandan keyin ham API ishlayveradi).
//   - Hammasi BITTA tranzaksiyada + advisory lock: deploy paytida ikki
//     konteyner birga ishga tushsa ham bir marta; xato bo'lsa hech narsa
//     yozilmaydi va API to'xtaydi (yarim katalog bilan ishlamaydi).
//
// Keyingi relizda (Mongo butunlay olib tashlanganda) o'chiriladi.
func importMongoOnce(pool *pgxpool.Pool) error {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()

	var done bool
	if err := pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM catalog.import_log WHERE name = $1)`,
		mongoImportName).Scan(&done); err != nil {
		return err
	}
	if done {
		return nil
	}
	uri := os.Getenv("MONGODB_URI")
	if uri == "" {
		// Yangi o'rnatish (Mongo hech qachon bo'lmagan): ko'chiradigan narsa yo'q.
		slog.Info("katalog: MONGODB_URI yo'q - Mongo'dan ko'chirish kerak emas")
		return nil
	}
	client, err := mongo.Connect(ctx, options.Client().ApplyURI(uri))
	if err != nil {
		return fmt.Errorf("mongo: %w", err)
	}
	defer func() { _ = client.Disconnect(context.Background()) }()
	if err := client.Ping(ctx, nil); err != nil {
		return fmt.Errorf("mongo ping: %w", err)
	}
	dbName := os.Getenv("MONGODB_DB")
	if dbName == "" {
		dbName = "chustapp"
	}
	mdb := client.Database(dbName)

	return pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext($1))`, mongoImportName); err != nil {
			return err
		}
		// Qulfdan keyin qayta: boshqa konteyner ulgurgan bo'lishi mumkin.
		if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM catalog.import_log WHERE name = $1)`,
			mongoImportName).Scan(&done); err != nil || done {
			return err
		}
		cat, err := catalogstore.ImportFromMongo(ctx, mdb, tx)
		if err != nil {
			return err
		}
		qc, err := qurtstore.ImportFromMongo(ctx, mdb, tx)
		if err != nil {
			return err
		}
		details, _ := json.Marshal(map[string]int{
			"restaurants": cat.Restaurants, "products": cat.Products, "promotions": cat.Promotions,
			"books": cat.Books, "qurt_products": qc.Products, "qurt_orders": qc.Orders,
		})
		if _, err := tx.Exec(ctx, `INSERT INTO catalog.import_log (name, details) VALUES ($1, $2)`,
			mongoImportName, details); err != nil {
			return err
		}
		slog.Info("DB-1: katalog va qurt MongoDB'dan Postgres'ga ko'chirildi",
			"restoranlar", cat.Restaurants, "taomlar", cat.Products, "aksiyalar", cat.Promotions,
			"kitoblar", cat.Books, "qurt_mahsulot", qc.Products, "qurt_buyurtma", qc.Orders)
		return nil
	})
}
