package catalog

import (
	"errors"
	"testing"
)

func TestNormalizeAndResolveModifiers(t *testing.T) {
	g, err := NormalizeModifiers([]ModifierGroup{{Name: " Sous ", Min: 1, Options: []ModifierOption{
		{Name: "Ketchup", Available: true}, {Name: "Pishloq", PriceTiyin: 300000, Available: true}}}})
	if err != nil || g[0].ID == "" || g[0].Max != 1 || g[0].Name != "Sous" || g[0].Options[1].ID == "" {
		t.Fatalf("normalize: %+v %v", g, err)
	}
	p := &Product{Name: "Burger", Modifiers: g}
	if _, _, err := p.ResolveModifiers(nil); !errors.Is(err, ErrModifiers) {
		t.Fatalf("majburiy guruh: %v", err)
	}
	add, snap, err := p.ResolveModifiers([]string{g[0].Options[1].ID})
	if err != nil || add != 300000 || len(snap) != 1 || snap[0].Group != "Sous" {
		t.Fatalf("resolve: %d %+v %v", add, snap, err)
	}
	if _, _, err := p.ResolveModifiers([]string{g[0].Options[1].ID, g[0].Options[1].ID}); err == nil {
		t.Fatal("takror variant rad etilishi kerak")
	}
	plain := &Product{Name: "Osh"}
	if add, _, err := plain.ResolveModifiers(nil); err != nil || add != 0 {
		t.Fatal("qo'shimchasiz taom")
	}
	if _, _, err := plain.ResolveModifiers([]string{"x"}); err == nil {
		t.Fatal("qo'shimchasiz taomga variant rad etilishi kerak")
	}
}
