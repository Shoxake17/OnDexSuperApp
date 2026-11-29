package main

import "testing"

func TestQASigStable(t *testing.T) {
	a := qaBug{App: "OnDexGO", Kind: "crash", Title: "Ilova yopildi 12:30", Path: []string{"Profil", "Chiqish"}}
	b := a
	b.Title = "Ilova yopildi 14:05" // vaqt/raqam farqi — bitta muammo
	c := a
	c.Path = []string{"Buyurtmalar"}
	if qaSig(a) != qaSig(b) {
		t.Fatal("raqam farqi bilan imzo o'zgarmasligi kerak")
	}
	if qaSig(a) == qaSig(c) {
		t.Fatal("boshqa yo'l — boshqa muammo")
	}
	if qaPriority("urgent") != "urgent" || qaPriority("x") != "medium" {
		t.Fatal("ustuvorlik moslamasi")
	}
}
