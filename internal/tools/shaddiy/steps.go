package shaddiy

import (
	"context"
	"fmt"
	"strings"
	"time"
)

// Maqsadli qadamlar (ONDEXECOSY-535, `shaddiy zanjir -telefon`): tadqiqotchi
// har tugmani bosadi, bular esa AYNAN kerakli tugmani kutib bosadi —
// zanjirning kuryer/ofitsiant qismini telefondagi haqiqiy ilovada bajarish uchun.

// Open — ilovani ochadi; kirish formasi chiqsa QA akkaunti bilan kiradi.
func (x *Explorer) Open(ctx context.Context, acc Account, codes Codes) error {
	if err := x.open(ctx); err != nil {
		return err
	}
	return x.Login(ctx, acc, codes)
}

// WaitElement — nomida `want` dan biri bor yozuvli tugun ko'ringuncha kutadi.
// Bosiladigan tugun ustun (tugma ichidagi matndan ko'ra tugmaning o'zi).
func (x *Explorer) WaitElement(ctx context.Context, timeout time.Duration, want ...string) (Element, error) {
	deadline := time.Now().Add(timeout)
	for {
		if err := x.Control.Wait(ctx); err != nil {
			return Element{}, err
		}
		scr, err := x.screen(ctx)
		if err != nil {
			return Element{}, err
		}
		if e, ok := findLabeled(scr, want); ok {
			return e, nil
		}
		if time.Now().After(deadline) {
			return Element{}, fmt.Errorf("%q %v ichida ko'rinmadi (ekranda: %s)", strings.Join(want, "/"), timeout,
				oneLine(strings.Join(scr.Texts, " | ")))
		}
		select {
		case <-ctx.Done():
			return Element{}, ctx.Err()
		case <-time.After(700 * time.Millisecond):
		}
	}
}

func findLabeled(s *Screen, want []string) (Element, bool) {
	var found *Element
	for _, w := range want {
		w = strings.ToLower(w)
		for i := range s.Labeled {
			e := s.Labeled[i]
			if !strings.Contains(strings.ToLower(e.Label), w) {
				continue
			}
			if e.Clickable {
				return e, true
			}
			if found == nil {
				found = &s.Labeled[i]
			}
		}
	}
	if found != nil {
		return *found, true
	}
	return Element{}, false
}

// TapOn — elementni bosadi va qadamni yozadi.
func (x *Explorer) TapOn(ctx context.Context, e Element, what string) error {
	cx, cy := e.Bounds.Center()
	if err := x.Dev.Tap(ctx, cx, cy); err != nil {
		return err
	}
	x.step("bosish", what, "")
	x.wait(ctx, 1)
	return nil
}

// SlideOn — "surib tasdiqlang" slayderi: tutqich yo'lakning chap chetida,
// yozuv markazda — chapdan o'ngga to'liq suriladi. `attempt` tutqich
// joyini biroz siljitadi (birinchi urinish o'tmasa).
func (x *Explorer) SlideOn(ctx context.Context, e Element, what string, attempt int, width int) error {
	if width <= 0 {
		width = e.Bounds.X2 + e.Bounds.X1
	}
	_, cy := e.Bounds.Center()
	start := []float64{0.11, 0.08, 0.15}[attempt%3]
	if err := x.Dev.Swipe(ctx, int(float64(width)*start), cy, int(float64(width)*0.96), cy, 900*time.Millisecond); err != nil {
		return err
	}
	x.step("surish", what, "")
	x.wait(ctx, 1)
	return nil
}

// ScreenWidth — joriy ekran kengligi.
func (x *Explorer) ScreenWidth(ctx context.Context) int {
	if scr, err := x.screen(ctx); err == nil {
		return scr.Width
	}
	return 0
}

// Snapshot — hisobot uchun skrinshot (yo'li qaytadi, bo'lmasa bo'sh).
func (x *Explorer) Snapshot(ctx context.Context, name string) string {
	if x.Shot == nil {
		return ""
	}
	p := x.Shot(name)
	if x.Dev.Screenshot(ctx, p) != nil {
		return ""
	}
	return p
}
