package qurtstore

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/mongo"
)

// ImportCounts — ko'chirilgan yozuvlar soni.
type ImportCounts struct{ Products, Orders int }

// ImportFromMongo — DB-1 bir martalik ko'chirish: qurt mahsulotlari (qoldiq
// va band AYNAN) va buyurtmalari (versiya, tarix, naqd holati bilan).
// Keyingi relizda o'chiriladi.
func ImportFromMongo(ctx context.Context, db *mongo.Database, tx pgx.Tx) (ImportCounts, error) {
	var c ImportCounts
	if err := eachDoc(ctx, db.Collection("qurt_products"), func(d mongoQurtProduct) error {
		c.Products++
		return importProduct(ctx, tx, d.toDomain())
	}); err != nil {
		return c, fmt.Errorf("qurt mahsulotlari: %w", err)
	}
	if err := eachDoc(ctx, db.Collection("qurt_orders"), func(d mongoQurtOrder) error {
		c.Orders++
		return importOrder(ctx, tx, d.toDomain())
	}); err != nil {
		return c, fmt.Errorf("qurt buyurtmalari: %w", err)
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
