package favorites_test

import (
	"context"
	"testing"

	"chustapp/internal/kit/outbox"
	"chustapp/internal/modules/catalog/catalogstore"
	"chustapp/internal/modules/catalog/favorites"
	"chustapp/internal/modules/identity/identitystore"
	"chustapp/internal/modules/identity/users"
)

// Akkaunt o'chirildi -> `identity.user_deleted` -> catalog sevimlilarni o'zi
// tozalaydi (identity endi favorites jadvaliga tegmaydi).
func TestUserDeletedClearsFavorites(t *testing.T) {
	ctx := context.Background()
	st := outbox.NewMemoryStore()
	d := outbox.NewDispatcher(st, outbox.Config{})
	userRepo := identitystore.NewMemoryUserRepo(users.User{ID: "u1", Phone: "+998900000001"}).WithOutbox(st)
	fav := catalogstore.NewMemoryFavoritesRepo()
	favorites.RegisterOutbox(d, fav)

	for _, p := range []string{"p1", "p2"} {
		if err := fav.Add(ctx, "u1", p); err != nil {
			t.Fatal(err)
		}
	}
	if err := fav.Add(ctx, "u2", "p1"); err != nil {
		t.Fatal(err)
	}
	if err := userRepo.Delete(ctx, "u1"); err != nil {
		t.Fatal(err)
	}
	if n := d.Drain(ctx); n != 1 {
		t.Fatalf("bitta hodisa kutilgan, bajarildi %d", n)
	}
	if ids, _ := fav.ListProductIDs(ctx, "u1"); len(ids) != 0 {
		t.Fatalf("o'chirilgan akkaunt sevimlilari qoldi: %v", ids)
	}
	if ids, _ := fav.ListProductIDs(ctx, "u2"); len(ids) != 1 {
		t.Fatalf("boshqa mijoz sevimlilariga tegilmasligi kerak: %v", ids)
	}
	// Takroriy hodisa (at-least-once) xavfsiz.
	if err := fav.RemoveAll(ctx, "u1"); err != nil {
		t.Fatal(err)
	}
}
