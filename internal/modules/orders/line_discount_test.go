package orders

import (
	"context"
	"testing"

	"chustapp/internal/modules/catalog/promotions"
)

// ONDEXECOSY-705: aksiya faqat bitta taomga - buyurtma qatoriga aynan shu
// qatorning chegirmasi yoziladi (kassa chekida shu qatorga tushadi), klient
// yuborgan qiymat esa e'tiborsiz qoladi.
func TestCreateStoresLineDiscounts(t *testing.T) {
	promo := activePromo(&promotions.Promotion{
		ID: "pr1", Name: "20%", Type: promotions.TypePercent,
		DiscountUnit: promotions.DiscountUnitPercent, DiscountValue: 20,
		AppliesToProducts: true, TargetProductIDs: []string{"lavash"},
	})
	svc := newPricingService(promo)
	o, err := svc.Create(context.Background(), &Order{CustomerID: "c1", RestaurantID: "r1", Items: []Item{
		{ProductID: "club", Name: "Club Sandwich", Qty: 1, PriceTiyin: 4300000, LineDiscountTiyin: 999},
		{ProductID: "lavash", Name: "Lavash", Qty: 1, PriceTiyin: 3600000},
	}})
	if err != nil {
		t.Fatal(err)
	}
	if o.DiscountTiyin != 720000 {
		t.Fatalf("chegirma: %d", o.DiscountTiyin)
	}
	if o.Items[0].LineDiscountTiyin != 0 || o.Items[1].LineDiscountTiyin != 720000 {
		t.Fatalf("qator chegirmalari: %d, %d", o.Items[0].LineDiscountTiyin, o.Items[1].LineDiscountTiyin)
	}
}
