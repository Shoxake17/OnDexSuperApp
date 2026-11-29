package shaddiy

import "testing"

func TestParseUIADump(t *testing.T) {
	raw := []byte(`{"window":"OnDex Merchant","texts":["Buyurtmalar","Telefon raqami"],"elements":[` +
		`{"label":"Buyurtmalar","type":"Button","id":"","edit":false,"pass":false,"x1":10,"y1":20,"x2":110,"y2":60},` +
		`{"label":"Telefon raqami","type":"Edit","id":"phone","edit":true,"pass":false,"x1":10,"y1":100,"x2":310,"y2":140}]}`)
	s, err := ParseUIADump(raw, "ondex_merchant")
	if err != nil {
		t.Fatal(err)
	}
	if len(s.Elements) != 2 || !s.Elements[0].Clickable || !s.Elements[1].Editable || s.Package != "ondex_merchant" {
		t.Fatalf("%+v", s)
	}
	if f, kind := loginField(s); kind != "telefon" || f.ID != "phone" {
		t.Fatalf("kirish maydoni: %q %+v", kind, f)
	}
	if _, err := ParseUIADump([]byte(`{"error":"oyna topilmadi"}`), "x"); err == nil {
		t.Fatal("xato qaytishi kerak")
	}
}
