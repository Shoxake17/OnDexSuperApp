package shaddiy

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

// WinDevice — Windows ilovasi (OnDex Merchant / Admin .exe) UI Automation
// orqali (scripts/shaddiy/uia.ps1, ONDEXECOSY-516). Kursor tugmaga silliq
// suriladi — egasi harakatni ekranda ko'radi.
type WinDevice struct {
	Script  string // uia.ps1 yo'li
	Exe     string // ilova .exe
	Process string // jarayon nomi (.exe siz)
	Title   string // oyna sarlavhasi (qismi)
}

type uiaDump struct {
	Error    string   `json:"error"`
	Window   string   `json:"window"`
	Texts    []string `json:"texts"`
	Elements []struct {
		Label string `json:"label"`
		Type  string `json:"type"`
		ID    string `json:"id"`
		Edit  bool   `json:"edit"`
		Pass  bool   `json:"pass"`
		X1    int    `json:"x1"`
		Y1    int    `json:"y1"`
		X2    int    `json:"x2"`
		Y2    int    `json:"y2"`
	} `json:"elements"`
}

func (w *WinDevice) call(ctx context.Context, args ...string) ([]byte, error) {
	full := append([]string{"-NoProfile", "-ExecutionPolicy", "Bypass", "-File", w.Script}, args...)
	out, err := exec.CommandContext(ctx, "powershell.exe", full...).Output() //nolint:gosec // repo skripti
	if err != nil {
		return nil, fmt.Errorf("uia %s: %w", args[0], err)
	}
	return out, nil
}

// ParseUIADump — uia.ps1 dump JSON'idan ekran.
func ParseUIADump(raw []byte, pkg string) (*Screen, error) {
	var d uiaDump
	if err := json.Unmarshal(raw, &d); err != nil {
		return nil, fmt.Errorf("uia javobi: %w", err)
	}
	if d.Error != "" {
		return nil, errors.New(d.Error)
	}
	s := &Screen{Package: pkg, Texts: d.Texts}
	for _, e := range d.Elements {
		s.Elements = append(s.Elements, Element{Label: oneLine(e.Label), Class: e.Type, ID: e.ID,
			Bounds: Rect{e.X1, e.Y1, e.X2, e.Y2}, Clickable: !e.Edit, Editable: e.Edit, Password: e.Pass})
	}
	return s, nil
}

func (w *WinDevice) Dump(ctx context.Context) (*Screen, error) {
	out, err := w.call(ctx, "dump", "-Title", w.Title)
	if err != nil {
		return nil, err
	}
	return ParseUIADump(out, w.Process)
}

func (w *WinDevice) Tap(ctx context.Context, x, y int) error {
	_, err := w.call(ctx, "click", "-X", strconv.Itoa(x), "-Y", strconv.Itoa(y))
	return err
}

func (w *WinDevice) Type(ctx context.Context, text string) error {
	_, err := w.call(ctx, "type", "-Text", text)
	return err
}

// Key — Android tugma nomlari Windows'ga moslanadi (Orqaga = Esc).
func (w *WinDevice) Key(ctx context.Context, key string) error {
	k := map[string]string{"KEYCODE_BACK": "{ESC}", "KEYCODE_ESCAPE": "{ESC}", "KEYCODE_ENTER": "{ENTER}"}[key]
	if k == "" {
		return nil // HOME va boshqalar — Windows'da ma'nosiz
	}
	_, err := w.call(ctx, "key", "-Key", k)
	return err
}

func (w *WinDevice) Swipe(ctx context.Context, _, y1, _, y2 int, _ time.Duration) error {
	k := "{PGDN}"
	if y2 > y1 {
		k = "{PGUP}"
	}
	_, err := w.call(ctx, "key", "-Key", k)
	return err
}

func (w *WinDevice) Launch(ctx context.Context, _ string) error {
	if w.Running(ctx, "") {
		return nil
	}
	if _, err := w.call(ctx, "launch", "-Exe", w.Exe); err != nil {
		return err
	}
	for i := 0; i < 20; i++ { // oyna paydo bo'lguncha
		if _, err := w.Dump(ctx); err == nil {
			return nil
		}
		time.Sleep(500 * time.Millisecond)
	}
	return errors.New("ilova oynasi ochilmadi: " + w.Title)
}

func (w *WinDevice) OpenURL(ctx context.Context, _, _ string) error { return w.Launch(ctx, "") }

func (w *WinDevice) Running(ctx context.Context, _ string) bool {
	out, err := w.call(ctx, "running", "-Name", w.Process)
	return err == nil && strings.Contains(string(out), "true")
}

func (w *WinDevice) Screenshot(ctx context.Context, path string) error {
	_, err := w.call(ctx, "shot", "-Title", w.Title, "-Path", path)
	return err
}

// Errors — Windows ilovasida logcat yo'q; yiqilish Running orqali ushlanadi.
func (w *WinDevice) Errors(context.Context, string) []string { return nil }
