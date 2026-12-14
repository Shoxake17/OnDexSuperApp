package kassa

import (
	"strings"
	"testing"

	"chustapp/internal/modules/kassa/poster"
)

// ONDEXECOSY-673: POST /api/orders da pul SO'MDA (prod sinovi: price 18000
// -> chek 1800000 tiyin), onlayn buyurtmadan farqli.
func TestBuildOrderSomAndComment(t *testing.T) {
	o := &OrderInfo{Number: "131226-1", Type: "delivery", CustomerName: " Ali ", CustomerPhone: "90 123 45 67",
		AddressText: "Navoiy 1", DeliveryFeeTiyin: 500000, TotalTiyin: 4000000, Prepaid: true, DiscountTiyin: 100000,
		Lines: []OrderLine{{ProductID: "x", Qty: 2, PriceTiyin: 1800000}}}
	req := BuildOrder(o, "1", "5", []poster.IncomingProduct{{ProductID: "6", Count: 2, Price: 1800000}})
	if req.SpotID != "1" || !req.AutoAccept || req.ServiceMode != poster.ServiceDelivery {
		t.Fatalf("so'rov: %+v", req)
	}
	if len(req.Products) != 1 || req.Products[0].Price != 18000 || req.Products[0].Count != 2 || req.Products[0].ID != "6" {
		t.Fatalf("qator so'mda bo'lishi kerak: %+v", req.Products)
	}
	if req.Delivery == nil || req.Delivery.DeliveryPrice != 5000 || req.Delivery.CourierID != 5 {
		t.Fatalf("yetkazish so'mda: %+v", req.Delivery)
	}
	if req.Client == nil || req.Client.Phone != "+998901234567" || req.Client.FirstName != "Ali" || req.Client.Address.Street != "Navoiy 1" {
		t.Fatalf("mijoz: %+v", req.Client)
	}
	for _, want := range []string{"OnDex #131226-1", "To'langan (onlayn): 40000 so'm", "OnDex chegirmasi 1000 so'm narxlarga taqsimlangan"} {
		if !strings.Contains(req.Comment, want) {
			t.Fatalf("izohda %q yo'q: %q", want, req.Comment)
		}
	}
	pk := BuildOrder(&OrderInfo{Number: "2", Type: "pickup"}, "1", "5", nil)
	if pk.ServiceMode != poster.ServiceTakeaway || pk.Delivery != nil || pk.Client != nil || !strings.Contains(pk.Comment, "Naqd") {
		t.Fatalf("olib ketish: %+v", pk)
	}
}

func TestPushableByAcceptIn(t *testing.T) {
	for _, c := range []struct {
		status, mode string
		want         bool
	}{
		{"created", AcceptInPoster, true}, {"created", AcceptInOnDex, false},
		{"accepted", AcceptInOnDex, true}, {"ready", AcceptInOnDex, true}, {"ready", AcceptInPoster, false},
		{"rejected", AcceptInOnDex, false}, {"picked_up", AcceptInOnDex, false},
	} {
		if got := pushable(&OrderInfo{Type: "delivery", Status: c.status}, c.mode); got != c.want {
			t.Errorf("%s/%s: %v", c.status, c.mode, got)
		}
	}
}

// ONDEXECOSY-674: kuryer lavozim yoki ism bo'yicha topiladi (egasi emas).
func TestCourierOf(t *testing.T) {
	emps := []poster.Employee{
		{ID: "4", Name: "Shoxrux", RoleName: "Владелец"},
		{ID: "9", Name: "Ali", RoleName: "Курьер"},
		{ID: "5", Name: "OnDex Kuryer", RoleName: "Kuryer"},
	}
	if got := poster.CourierOf(emps); got != "5" {
		t.Fatalf("kuryer: %q", got)
	}
	if got := poster.CourierOf(emps[:1]); got != "" {
		t.Fatalf("kuryer yo'q: %q", got)
	}
}
