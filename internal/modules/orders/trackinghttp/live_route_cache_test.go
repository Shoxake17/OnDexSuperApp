package trackinghttp

import (
	"context"
	"errors"
	"testing"
	"time"

	"chustapp/internal/modules/geo/geohttp"
	"chustapp/internal/modules/orders/tracking"
)

func TestLiveRouteCacheThrottle(t *testing.T) {
	c := NewLiveRouteCache()
	now := time.Date(2026, 9, 15, 12, 0, 0, 0, time.UTC)
	c.now = func() time.Time { return now }
	calls, fail := 0, false
	fetch := func(context.Context) (geohttp.DirectionsResult, error) {
		calls++
		if fail {
			return geohttp.DirectionsResult{}, errors.New("google")
		}
		return geohttp.DirectionsResult{DurationSeconds: 600 - calls}, nil
	}
	p1 := tracking.Point{Lat: 41.0, Lng: 71.23}
	far := tracking.Point{Lat: 41.01, Lng: 71.23} // ~1.1 km
	near := tracking.Point{Lat: 41.0103, Lng: 71.23}
	ctx := context.Background()

	step := func(d time.Duration, from tracking.Point, wantCalls int) (geohttp.DirectionsResult, bool) {
		t.Helper()
		now = now.Add(d)
		res, _, ok := c.get(ctx, "o1", from, fetch)
		if calls != wantCalls {
			t.Fatalf("+%v: kutilgan %d ta so'rov, keldi %d", d, wantCalls, calls)
		}
		return res, ok
	}
	step(0, p1, 1)
	step(10*time.Second, far, 1)  // 30 s ichida — joy o'zgarsa ham kesh
	step(40*time.Second, far, 2)  // eskirdi va kuryer uzoqlashdi
	step(40*time.Second, near, 2) // deyarli joyida — 3 daqiqagacha kesh
	step(3*time.Minute, near, 3)  // 3 daqiqadan eski — qayta hisob
	fail = true
	res, ok := step(3*time.Minute, near, 4) // Google xatosi
	if !ok || res.DurationSeconds != 597 {
		t.Fatalf("xatoda oldingi natija qolishi kerak: %+v %v", res, ok)
	}
	step(time.Second, near, 4) // xatodan keyin 15 s qayta urinilmaydi

	if !c.allowPlanned("o1") || c.allowPlanned("o1") {
		t.Fatal("A→B urinishi daqiqasiga bir bo'lishi kerak")
	}
	now = now.Add(2 * time.Hour)
	c.get(ctx, "o2", p1, fetch)
	if _, has := c.entries["o1"]; has {
		t.Fatal("eski yozuv xotiradan o'chmadi")
	}
}
