package shaddiy

import "testing"

// Slayder yozuvi ("Mijozga yetkazdim   »") bosilmaydigan tugun — baribir
// topiladi; tugma bo'lsa tugmaning o'zi (ichidagi matndan ustun).
func TestFindLabeledPrefersClickable(t *testing.T) {
	raw := []byte(`<hierarchy><node package="com.ondex.courier" bounds="[0,0][1080,2400]">` +
		`<node text="Mijozga yetkazdim   »" bounds="[300,2100][780,2160]"/>` +
		`<node content-desc="Olaman" clickable="true" bounds="[600,900][1000,1000]"><node text="Olaman" bounds="[700,930][900,970]"/></node>` +
		`</node></hierarchy>`)
	s, err := ParseScreen(raw)
	if err != nil {
		t.Fatal(err)
	}
	if s.Width != 1080 {
		t.Fatalf("kenglik %d", s.Width)
	}
	if e, ok := findLabeled(s, []string{"Mijozga yetkazdim"}); !ok || e.Bounds.Y1 != 2100 {
		t.Fatalf("slayder: %+v %v", e, ok)
	}
	if e, ok := findLabeled(s, []string{"olaman"}); !ok || !e.Clickable {
		t.Fatalf("tugma: %+v %v", e, ok)
	}
}
