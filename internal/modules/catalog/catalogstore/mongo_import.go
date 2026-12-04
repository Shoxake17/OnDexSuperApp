package catalogstore

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/mongo"
)

// ImportCounts — ko'chirilgan yozuvlar soni (log va tekshiruv uchun).
type ImportCounts struct {
	Restaurants, Products, Promotions, Books int
}

// ImportFromMongo — DB-1 bir martalik ko'chirish: Mongo'dagi BARCHA restoran,
// taom, aksiya va kitoblarni ID va qiymatlari bilan `tx` ga yozadi.
// Chaqiruvchi (cmd/api) tranzaksiya va `catalog.import_log` belgisini
// boshqaradi - xato bo'lsa hech narsa yozilmaydi.
//
// Keyingi relizda (Mongo olib tashlanganda) bu fayl o'chiriladi.
func ImportFromMongo(ctx context.Context, db *mongo.Database, tx pgx.Tx) (ImportCounts, error) {
	var c ImportCounts
	if err := eachDoc(ctx, db.Collection("restaurants"), func(d mongoRestaurant) error {
		c.Restaurants++
		return saveRestaurant(ctx, tx, d.toDomain())
	}); err != nil {
		return c, fmt.Errorf("restoranlar: %w", err)
	}
	if err := eachDoc(ctx, db.Collection("products"), func(d mongoProduct) error {
		c.Products++
		return saveProduct(ctx, tx, d.toDomain())
	}); err != nil {
		return c, fmt.Errorf("taomlar: %w", err)
	}
	if err := eachDoc(ctx, db.Collection("promotions"), func(d mongoPromotion) error {
		c.Promotions++
		return savePromotion(ctx, tx, d.toDomain())
	}); err != nil {
		return c, fmt.Errorf("aksiyalar: %w", err)
	}
	if err := eachDoc(ctx, db.Collection("books"), func(d mongoBook) error {
		c.Books++
		return saveBook(ctx, tx, d.toCatalog())
	}); err != nil {
		return c, fmt.Errorf("kitoblar: %w", err)
	}
	return c, nil
}

func eachDoc[T any](ctx context.Context, col *mongo.Collection, fn func(T) error) error {
	cur, err := col.Find(ctx, bson.M{})
	if err != nil {
		return err
	}
	defer cur.Close(ctx)
	for cur.Next(ctx) {
		var d T
		if err := cur.Decode(&d); err != nil {
			return err
		}
		if err := fn(d); err != nil {
			return err
		}
	}
	return cur.Err()
}
