package couriers

import (
	"context"
	"testing"
	"time"
)

func availableOf(r *fakeRepo, id string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.available[id]
}

// ONDEXECOSY-659: javobsiz takliflar kuryerni HECH QACHON liniyadan
// chiqarmaydi - u liniyada qoladi va keyingi takliflarni oladi.
func TestMissedOffersNeverTakeCourierOffline(t *testing.T) {
	repo := newFakeRepo("jim")
	n := &fakeNotifier{}
	d := NewDispatcher(repo, n, newFakeGeoClient(map[string]time.Duration{"jim": 5 * time.Minute}),
		40*time.Millisecond)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() { _, _ = d.Dispatch(ctx, "o1", DispatchParams{PreparationTime: 20 * time.Minute}) }()

	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) && n.offerCount("jim") < 5 {
		time.Sleep(5 * time.Millisecond)
	}
	if got := n.offerCount("jim"); got < 5 {
		t.Fatalf("liniyadagi kuryerga takliflar kelaverishi kerak edi, keldi: %d", got)
	}
	if !availableOf(repo, "jim") {
		t.Fatal("javobsiz takliflardan keyin kuryer liniyadan chiqarildi")
	}
}

func TestRecordMissedKeepsCourierOnline(t *testing.T) {
	repo := newFakeRepo("k")
	d := NewDispatcher(repo, &fakeNotifier{}, newFakeGeoClient(nil), time.Second)
	for range 10 {
		d.recordMissed(context.Background(), "k")
	}
	if !availableOf(repo, "k") {
		t.Fatal("kuryer liniyadan chiqarildi")
	}
}
