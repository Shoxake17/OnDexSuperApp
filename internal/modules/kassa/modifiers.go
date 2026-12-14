package kassa

import (
	"strconv"
	"strings"

	"chustapp/internal/modules/kassa/poster"
)

// ┌─ TAOM QO'SHIMCHALARI POSTER BILAN (ONDEXECOSY-683) ──────────────────┐
// Poster taomining qo'shimcha guruhlari (group_modifications) OnDex taomiga
// "pg-<guruh>"/"pm-<qo'shimcha>" ID'lari bilan ko'chiriladi; restoran OnDex'da
// o'zi qo'shgan guruhlar (boshqa ID) tegilmaydi. Buyurtmada "pm-" qo'shimchalar
// Poster'ga modification bilan yuboriladi va Poster ularning narxini o'zi
// qo'shadi - shuning uchun qator narxidan ular ayiriladi (chek summasi =
// OnDex summasi). OnDex'ning o'z qo'shimchalari narxi qatorda qoladi, nomi
// izohga yoziladi.
// └──────────────────────────────────────────────────────────────────────┘

const maxPosterModOptions = 30

// posterModGroups — Poster guruhlari -> kassa guruhlari (o'chirilgan va
// bo'sh guruhlar tashlanadi; chegaralar mos holga keltiriladi).
func posterModGroups(groups []poster.DishModGroup) []ModGroup {
	var out []ModGroup
	for _, g := range groups {
		name := strings.TrimSpace(g.Name)
		if string(g.Deleted) == "1" || name == "" || string(g.ID) == "" {
			continue
		}
		var opts []ModOption
		for _, m := range g.Modifications {
			mn := strings.TrimSpace(m.Name)
			if mn == "" || string(m.ID) == "" || len(opts) >= maxPosterModOptions {
				continue
			}
			opts = append(opts, ModOption{ID: PosterModOptionPrefix + string(m.ID), Name: truncateRunes(mn, 60),
				PriceTiyin: m.PriceTiyin(), Available: true})
		}
		if len(opts) == 0 {
			continue
		}
		mx := g.Max()
		if mx <= 0 || mx > len(opts) {
			mx = len(opts)
		}
		mn := min(max(g.Min(), 0), mx)
		out = append(out, ModGroup{ID: PosterModGroupPrefix + string(g.ID), Name: truncateRunes(name, 60),
			Min: mn, Max: mx, Options: opts})
		if len(out) >= 10 {
			break
		}
	}
	return out
}

// mergePosterMods — OnDex'ning o'z guruhlari + Poster guruhlari (Poster'niki
// yangilanadi). Bo'sh natija - nil (taqqoslash barqaror bo'lsin).
func mergePosterMods(cur, fromPoster []ModGroup) []ModGroup {
	var out []ModGroup
	for _, g := range cur {
		if !strings.HasPrefix(g.ID, PosterModGroupPrefix) {
			out = append(out, g)
		}
	}
	out = append(out, fromPoster...)
	if len(out) == 0 {
		return nil
	}
	return out
}

// LineMod — buyurtma qatoridagi tanlangan qo'shimcha.
type LineMod struct {
	OptionID   string
	Name       string
	PriceTiyin int64
}

// posterLine — qator -> Poster mahsuloti: Poster qo'shimchalari modification
// bilan (narxi qatordan ayiriladi), qolganlari nomi bilan qaytariladi.
func posterLine(ext string, l OrderLine) (poster.IncomingProduct, []string) {
	base, mod := poster.SplitExternal(ext)
	p := poster.IncomingProduct{ProductID: base, ModificatorID: mod, Count: l.Qty, Price: l.PriceTiyin}
	var other []string
	for _, m := range l.Mods {
		if id, ok := strings.CutPrefix(m.OptionID, PosterModOptionPrefix); ok {
			if n, err := strconv.Atoi(id); err == nil && n > 0 && p.Price-m.PriceTiyin > 0 {
				p.DishMods = append(p.DishMods, n)
				p.Price -= m.PriceTiyin
				continue
			}
		}
		other = append(other, m.Name)
	}
	p.Modification = poster.MarshalModification(p.DishMods)
	return p, other
}
