package catalog

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"chustapp/internal/modules/orders"
)

// ┌─ TAOM QO'SHIMCHALARI (ONDEXECOSY-683) ───────────────────────────────┐
// Taomda qo'shimcha guruhlari bo'lishi mumkin ("Sous", "Qo'shimcha"): har
// guruhda variantlar (nom + qo'shimcha narx), tanlov chegarasi Min..Max.
// Narx HAR DOIM serverda katalogdan hisoblanadi - klient yuborgan narx
// ishlatilmaydi (klient faqat variant ID'larini yuboradi).
// Qo'shimcha narxi qatorning bir dona narxiga qo'shiladi (taomning o'z
// chegirma narxi faqat asosiy narxga taalluqli, qo'shimchaga emas).
// └──────────────────────────────────────────────────────────────────────┘

const (
	MaxModifierGroups  = 10
	MaxModifierOptions = 30
	MaxModifierName    = 60
	// MaxModifierPrice — bitta qo'shimcha narxi chegarasi (10 mln so'm).
	MaxModifierPrice = 1_000_000_000
)

// ModifierGroup — qo'shimchalar guruhi.
type ModifierGroup struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	// Min — majburiy tanlov soni (0 - ixtiyoriy); Max — ko'pi bilan.
	Min     int              `json:"min"`
	Max     int              `json:"max"`
	Options []ModifierOption `json:"options"`
}

// ModifierOption — guruhdagi bitta variant.
type ModifierOption struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	PriceTiyin int64  `json:"price_tiyin"`
	Available  bool   `json:"available"`
}

// ErrModifiers — tanlangan qo'shimchalar noto'g'ri.
var ErrModifiers = errors.New("qo'shimchalar noto'g'ri")

func newModID() string {
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// NormalizeModifiers — paneldan kelgan guruhlarni tekshiradi va tozalaydi
// (bo'sh ID'larga yangi ID beriladi).
func NormalizeModifiers(groups []ModifierGroup) ([]ModifierGroup, error) {
	if len(groups) > MaxModifierGroups {
		return nil, fmt.Errorf("qo'shimcha guruhlari %d tadan oshmasligi kerak", MaxModifierGroups)
	}
	seen := map[string]bool{}
	out := make([]ModifierGroup, 0, len(groups))
	for _, g := range groups {
		g.Name = strings.TrimSpace(g.Name)
		if g.Name == "" || utf8.RuneCountInString(g.Name) > MaxModifierName {
			return nil, errors.New("qo'shimcha guruhi nomi bo'sh yoki juda uzun")
		}
		if len(g.Options) == 0 || len(g.Options) > MaxModifierOptions {
			return nil, fmt.Errorf("%q guruhida 1-%d ta variant bo'lishi kerak", g.Name, MaxModifierOptions)
		}
		if g.Max <= 0 {
			g.Max = 1
		}
		if g.Min < 0 || g.Min > g.Max || g.Max > len(g.Options) {
			return nil, fmt.Errorf("%q guruhida tanlov chegarasi noto'g'ri (min %d, max %d)", g.Name, g.Min, g.Max)
		}
		if g.ID == "" {
			g.ID = newModID()
		}
		if seen[g.ID] {
			return nil, errors.New("qo'shimcha ID'lari takrorlangan")
		}
		seen[g.ID] = true
		opts := make([]ModifierOption, 0, len(g.Options))
		for _, o := range g.Options {
			o.Name = strings.TrimSpace(o.Name)
			if o.Name == "" || utf8.RuneCountInString(o.Name) > MaxModifierName {
				return nil, fmt.Errorf("%q guruhida variant nomi bo'sh yoki juda uzun", g.Name)
			}
			if o.PriceTiyin < 0 || o.PriceTiyin > MaxModifierPrice {
				return nil, fmt.Errorf("%q narxi noto'g'ri", o.Name)
			}
			if o.ID == "" {
				o.ID = newModID()
			}
			if seen[o.ID] {
				return nil, errors.New("qo'shimcha ID'lari takrorlangan")
			}
			seen[o.ID] = true
			opts = append(opts, o)
		}
		g.Options = opts
		out = append(out, g)
	}
	return out, nil
}

// ResolveModifiers — tanlangan variant ID'lari -> bir dona uchun qo'shimcha
// narx va buyurtma qatoridagi surat. Har guruh chegarasi tekshiriladi.
func (p *Product) ResolveModifiers(selected []string) (int64, []orders.ItemModifier, error) {
	if len(selected) == 0 && len(p.Modifiers) == 0 {
		return 0, nil, nil
	}
	if len(selected) > MaxModifierGroups*MaxModifierOptions {
		return 0, nil, ErrModifiers
	}
	want := map[string]bool{}
	for _, id := range selected {
		if want[id] {
			return 0, nil, fmt.Errorf("%w: variant takrorlangan", ErrModifiers)
		}
		want[id] = true
	}
	var add int64
	var snap []orders.ItemModifier
	for _, g := range p.Modifiers {
		n := 0
		for _, o := range g.Options {
			if !want[o.ID] {
				continue
			}
			if !o.Available {
				return 0, nil, fmt.Errorf("%w: %q hozir yo'q", ErrModifiers, o.Name)
			}
			delete(want, o.ID)
			n++
			add += o.PriceTiyin
			snap = append(snap, orders.ItemModifier{GroupID: g.ID, OptionID: o.ID, Group: g.Name, Name: o.Name, PriceTiyin: o.PriceTiyin})
		}
		if n < g.Min {
			return 0, nil, fmt.Errorf("%w: %s - %q dan kamida %d ta tanlang", ErrModifiers, p.Name, g.Name, g.Min)
		}
		if n > g.Max {
			return 0, nil, fmt.Errorf("%w: %s - %q dan ko'pi bilan %d ta", ErrModifiers, p.Name, g.Name, g.Max)
		}
	}
	if len(want) > 0 {
		return 0, nil, fmt.Errorf("%w: %s uchun noma'lum variant", ErrModifiers, p.Name)
	}
	return add, snap, nil
}
