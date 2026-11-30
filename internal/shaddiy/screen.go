// Package shaddiy — Shaddiy QA agenti (ONDEXECOSY-512/513): egasining
// telefonida prod ilovalarni odamdek bosib sinaydi.
//
// Ekran Android accessibility daraxtidan o'qiladi (`uiautomator dump`):
// Flutter semantics, Chrome'dagi web sahifa va Telegram ichidagi TMA —
// hammasi shu daraxtda ko'rinadi, ya'ni bitta mexanizm hamma ilovaga.
package shaddiy

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/xml"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// Rect — ekrandagi to'rtburchak (piksel).
type Rect struct{ X1, Y1, X2, Y2 int }

// Center — bosish nuqtasi.
func (r Rect) Center() (int, int) { return (r.X1 + r.X2) / 2, (r.Y1 + r.Y2) / 2 }

// Empty — o'lchamsiz (ko'rinmaydigan) element.
func (r Rect) Empty() bool { return r.X2-r.X1 < 4 || r.Y2-r.Y1 < 4 }

// Element — ekrandagi bitta boshqariladigan element.
type Element struct {
	Label     string
	Class     string
	ID        string
	Bounds    Rect
	Clickable bool
	Editable  bool
	Scroll    bool
	Checked   bool
	Password  bool
	// Text — maydondagi joriy matn (masalan tayyor +998 prefiksi).
	Text string
	// Hint — maydon namunasi (masalan "90 123 45 67").
	Hint string
}

// Kind — hisobot uchun qisqa tur.
func (e Element) Kind() string {
	switch {
	case e.Editable:
		return "maydon"
	case e.Scroll:
		return "ro'yxat"
	default:
		return "tugma"
	}
}

// Screen — bitta ekran surati.
type Screen struct {
	Package  string
	Elements []Element
	// Texts — ekrandagi barcha matnlar (xato xabarini topish uchun).
	Texts []string
	// Labeled — joyi ma'lum har bir yozuvli tugun (bosilmaydiganlari ham):
	// surib tasdiqlanadigan slayder kabi elementlar daraxtda "clickable" emas.
	Labeled []Element
	// Width — ekran kengligi (piksel).
	Width int
}

type xmlNode struct {
	Text      string    `xml:"text,attr"`
	Desc      string    `xml:"content-desc,attr"`
	Hint      string    `xml:"hint,attr"`
	ID        string    `xml:"resource-id,attr"`
	Class     string    `xml:"class,attr"`
	Package   string    `xml:"package,attr"`
	Clickable string    `xml:"clickable,attr"`
	LongClick string    `xml:"long-clickable,attr"`
	Enabled   string    `xml:"enabled,attr"`
	Scroll    string    `xml:"scrollable,attr"`
	Checked   string    `xml:"checked,attr"`
	Password  string    `xml:"password,attr"`
	Bounds    string    `xml:"bounds,attr"`
	Children  []xmlNode `xml:"node"`
}

var boundsRe = regexp.MustCompile(`\[(\d+),(\d+)\]\[(\d+),(\d+)\]`)

func parseBounds(s string) Rect {
	m := boundsRe.FindStringSubmatch(s)
	if m == nil {
		return Rect{}
	}
	n := func(i int) int { v, _ := strconv.Atoi(m[i]); return v }
	return Rect{n(1), n(2), n(3), n(4)}
}

// ParseScreen — `uiautomator dump` XML'idan ekran.
func ParseScreen(raw []byte) (*Screen, error) {
	i := strings.Index(string(raw), "<hierarchy")
	if i < 0 {
		return nil, fmt.Errorf("uiautomator javobi XML emas: %.80q", raw)
	}
	var root struct {
		Nodes []xmlNode `xml:"node"`
	}
	if err := xml.Unmarshal(raw[i:], &root); err != nil {
		return nil, fmt.Errorf("uiautomator XML: %w", err)
	}
	s := &Screen{}
	// prev — hujjat tartibida oxirgi bosilmaydigan matn: nomsiz maydon
	// (web formadagi `<input>`) yonidagi yozuvdan ("+998") nom oladi.
	prev := ""
	var walk func(n xmlNode, inherited string)
	walk = func(n xmlNode, inherited string) {
		if s.Package == "" && n.Package != "" && n.Package != "com.android.systemui" {
			s.Package = n.Package
		}
		label := strings.TrimSpace(firstNonEmpty(n.Desc, n.Text))
		if t := strings.TrimSpace(n.Text); t != "" {
			s.Texts = append(s.Texts, t)
		}
		if d := strings.TrimSpace(n.Desc); d != "" && d != strings.TrimSpace(n.Text) {
			s.Texts = append(s.Texts, d)
		}
		editable := strings.Contains(n.Class, "EditText")
		if editable {
			// Maydon nomi ko'pincha `hint` da (Flutter: "Telefon raqam"), `text`
			// esa tayyor qiymat ("+998") — nom sifatida hint ustun.
			label = strings.TrimSpace(firstNonEmpty(n.Desc, n.Hint, n.Text))
		}
		clickable := n.Clickable == "true" || n.LongClick == "true"
		s.recordLabeled(n, clickable)
		if n.Enabled != "false" && (clickable || editable || n.Scroll == "true") {
			if label == "" {
				label = childLabel(n)
			}
			if label == "" && editable {
				label = firstNonEmpty(inherited, prev)
			}
			e := Element{Label: oneLine(label), Class: shortClass(n.Class), ID: n.ID, Bounds: parseBounds(n.Bounds),
				Clickable: clickable, Editable: editable, Scroll: n.Scroll == "true",
				Checked: n.Checked == "true", Password: n.Password == "true", Text: strings.TrimSpace(n.Text),
				Hint: strings.TrimSpace(n.Hint)}
			if !e.Bounds.Empty() && n.Package != "com.android.systemui" {
				s.Elements = append(s.Elements, e)
			}
		}
		next := inherited
		if label != "" && !clickable {
			next = label
		}
		if label != "" && !clickable && !editable {
			prev = label
		}
		for _, c := range n.Children {
			walk(c, next)
		}
	}
	for _, n := range root.Nodes {
		walk(n, "")
	}
	return s, nil
}

// recordLabeled — joyi ma'lum yozuvli tugun (bosilmaydigani ham) va ekran kengligi.
func (s *Screen) recordLabeled(n xmlNode, clickable bool) {
	b := parseBounds(n.Bounds)
	if b.Empty() || n.Package == "com.android.systemui" {
		return
	}
	if b.X2 > s.Width {
		s.Width = b.X2
	}
	if t := strings.TrimSpace(firstNonEmpty(n.Desc, n.Text)); t != "" {
		s.Labeled = append(s.Labeled, Element{Label: oneLine(t), Bounds: b, Clickable: clickable,
			Class: shortClass(n.Class), ID: n.ID})
	}
}

// childLabel — nomsiz bosiladigan konteyner: ichidagi matnlardan nom.
func childLabel(n xmlNode) string {
	var parts []string
	var walk func(n xmlNode)
	walk = func(n xmlNode) {
		if len(parts) >= 3 {
			return
		}
		if t := strings.TrimSpace(firstNonEmpty(n.Desc, n.Text)); t != "" {
			parts = append(parts, t)
			return
		}
		for _, c := range n.Children {
			walk(c)
		}
	}
	for _, c := range n.Children {
		walk(c)
	}
	return strings.Join(parts, " · ")
}

// Signature — ekranning "qaysi sahifa" belgisi: paket + bosiladigan
// elementlar nomlari (tartibsiz, raqamlar olib tashlangan — narx yoki
// vaqt o'zgarsa ham sahifa o'sha).
func (s *Screen) Signature() string {
	var labels []string
	for _, e := range s.Elements {
		switch {
		case e.Editable:
			// Maydon nomi hint yo'q bo'lsa uning MATNI — yozilgach o'zgaradi va
			// o'sha sahifa "yangi ekran" bo'lib qolardi (2026-11-30: manzil
			// formasi cheksiz qayta to'ldirildi). Faqat barqaror hint olinadi.
			labels = append(labels, "✎"+digits.ReplaceAllString(e.Hint, "#"))
		case e.Clickable:
			labels = append(labels, digits.ReplaceAllString(e.Label, "#"))
		}
	}
	sort.Strings(labels)
	h := sha256.Sum256([]byte(s.Package + "|" + strings.Join(labels, "|")))
	return hex.EncodeToString(h[:6])
}

// Find — nomi `label` bilan boshlanadigan (katta-kichik harf farqsiz)
// birinchi element.
func (s *Screen) Find(label string) (Element, bool) {
	l := strings.ToLower(label)
	for _, e := range s.Elements {
		if strings.ToLower(e.Label) == l {
			return e, true
		}
	}
	for _, e := range s.Elements {
		if strings.HasPrefix(strings.ToLower(e.Label), l) || strings.Contains(strings.ToLower(e.Label), l) {
			return e, true
		}
	}
	return Element{}, false
}

// Interactive — ekranda bosiladigan yoki yoziladigan element bormi
// (splash/yuklanish ekranida yo'q).
func (s *Screen) Interactive() bool {
	for _, e := range s.Elements {
		if e.Clickable || e.Editable {
			return true
		}
	}
	return false
}

// HasValue — maydonda allaqachon qiymat bor (namuna/hint emas).
func (e Element) HasValue() bool {
	t := strings.TrimSpace(e.Text)
	return t != "" && t != e.Hint
}

// HasText — ekranda shu matn bormi.
func (s *Screen) HasText(sub string) bool {
	sub = strings.ToLower(sub)
	for _, t := range s.Texts {
		if strings.Contains(strings.ToLower(t), sub) {
			return true
		}
	}
	return false
}

var digits = regexp.MustCompile(`\d+`)

func firstNonEmpty(v ...string) string {
	for _, s := range v {
		if strings.TrimSpace(s) != "" {
			return s
		}
	}
	return ""
}

func oneLine(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > 80 {
		return string(r[:80]) + "…"
	}
	return s
}

func shortClass(c string) string {
	if i := strings.LastIndex(c, "."); i >= 0 {
		return c[i+1:]
	}
	return c
}
