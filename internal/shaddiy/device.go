package shaddiy

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Device — Shaddiy boshqaradigan telefon (sinovda soxta qurilma).
type Device interface {
	Dump(ctx context.Context) (*Screen, error)
	Tap(ctx context.Context, x, y int) error
	Type(ctx context.Context, text string) error
	Key(ctx context.Context, key string) error
	Swipe(ctx context.Context, x1, y1, x2, y2 int, d time.Duration) error
	Launch(ctx context.Context, pkg string) error
	OpenURL(ctx context.Context, browserPkg, url string) error
	Running(ctx context.Context, pkg string) bool
	Screenshot(ctx context.Context, path string) error
	// Errors — oxirgi chaqiruvdan beri ilova xatolari (logcat).
	Errors(ctx context.Context, pkg string) []string
}

// ADB — haqiqiy telefon (USB yoki Wi-Fi adb).
type ADB struct {
	Bin    string
	Serial string
	since  string
}

func (a *ADB) cmd(ctx context.Context, args ...string) *exec.Cmd {
	if a.Serial != "" {
		args = append([]string{"-s", a.Serial}, args...)
	}
	return exec.CommandContext(ctx, a.Bin, args...) //nolint:gosec // adb yo'li operator sozlamasidan
}

// Shell — `adb shell ...` natijasi.
func (a *ADB) Shell(ctx context.Context, args ...string) (string, error) {
	out, err := a.cmd(ctx, append([]string{"shell"}, args...)...).CombinedOutput()
	return string(out), err
}

func (a *ADB) run(ctx context.Context, args ...string) error {
	out, err := a.Shell(ctx, args...)
	if err != nil {
		return fmt.Errorf("adb shell %s: %w: %s", strings.Join(args, " "), err, strings.TrimSpace(out))
	}
	return nil
}

// Devices — ulangan qurilmalar seriyalari.
func Devices(ctx context.Context, bin string) ([]string, error) {
	out, err := exec.CommandContext(ctx, bin, "devices").Output() //nolint:gosec // adb yo'li operator sozlamasidan
	if err != nil {
		return nil, err
	}
	var list []string
	for _, line := range strings.Split(string(out), "\n")[1:] {
		f := strings.Fields(line)
		if len(f) == 2 && f[1] == "device" {
			list = append(list, f[0])
		}
	}
	return list, nil
}

// Prepare — sinov rejimi: bosishlar ekranda ko'rinadi, ekran o'chmaydi.
// Qaytgan funksiya sozlamalarni avvalgi holiga qaytaradi.
func (a *ADB) Prepare(ctx context.Context) (restore func()) {
	prevTouches, _ := a.Shell(ctx, "settings", "get", "system", "show_touches")
	_ = a.run(ctx, "settings", "put", "system", "show_touches", "1")
	_ = a.run(ctx, "svc", "power", "stayon", "true")
	_ = a.run(ctx, "input", "keyevent", "KEYCODE_WAKEUP")
	a.since = time.Now().Format("01-02 15:04:05.000")
	return func() {
		c, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		v := strings.TrimSpace(prevTouches)
		if v != "1" {
			v = "0"
		}
		_ = a.run(c, "settings", "put", "system", "show_touches", v)
		_ = a.run(c, "svc", "power", "stayon", "false")
	}
}

// Dump — joriy ekran (accessibility daraxti).
func (a *ADB) Dump(ctx context.Context) (*Screen, error) {
	var last error
	for i := 0; i < 3; i++ {
		out, err := a.cmd(ctx, "exec-out", "uiautomator", "dump", "/dev/tty").Output()
		if err == nil {
			if s, perr := ParseScreen(out); perr == nil {
				return s, nil
			} else {
				last = perr
			}
		} else {
			last = err
		}
		time.Sleep(400 * time.Millisecond)
	}
	return nil, fmt.Errorf("ekranni o'qib bo'lmadi: %w", last)
}

func (a *ADB) Tap(ctx context.Context, x, y int) error {
	return a.run(ctx, "input", "tap", strconv.Itoa(x), strconv.Itoa(y))
}

// Type — matnni HARFMA-HARF yozadi (odam tezligida ko'rinsin).
func (a *ADB) Type(ctx context.Context, text string) error {
	for _, word := range strings.SplitAfter(text, " ") {
		w := strings.TrimSuffix(word, " ")
		if w != "" {
			if err := a.run(ctx, "input", "text", adbEscape(w)); err != nil {
				return err
			}
		}
		if strings.HasSuffix(word, " ") {
			if err := a.run(ctx, "input", "keyevent", "KEYCODE_SPACE"); err != nil {
				return err
			}
		}
	}
	return nil
}

func adbEscape(s string) string {
	var b strings.Builder
	for _, r := range s {
		if strings.ContainsRune(`\'"()<>|;&*~$!?#`+"`", r) {
			b.WriteRune('\\')
		}
		b.WriteRune(r)
	}
	return b.String()
}

func (a *ADB) Key(ctx context.Context, key string) error {
	return a.run(ctx, "input", "keyevent", key)
}

func (a *ADB) Swipe(ctx context.Context, x1, y1, x2, y2 int, d time.Duration) error {
	return a.run(ctx, "input", "swipe", strconv.Itoa(x1), strconv.Itoa(y1), strconv.Itoa(x2), strconv.Itoa(y2),
		strconv.Itoa(int(d/time.Millisecond)))
}

func (a *ADB) Launch(ctx context.Context, pkg string) error {
	return a.run(ctx, "monkey", "-p", pkg, "-c", "android.intent.category.LAUNCHER", "1")
}

// OpenURL — sahifani brauzerda (Chrome) yoki havolani ilovada (Telegram) ochadi.
func (a *ADB) OpenURL(ctx context.Context, pkg, url string) error {
	return a.run(ctx, "am", "start", "-a", "android.intent.action.VIEW", "-d", url, "-p", pkg)
}

// ClearData — ilova ma'lumotini tozalaydi (egasining shaxsiy sessiyasi
// o'chadi va Shaddiy faqat QA akkaunti bilan kiradi).
func (a *ADB) ClearData(ctx context.Context, pkg string) error {
	return a.run(ctx, "pm", "clear", pkg)
}

// Installed — paket telefonda bormi.
func (a *ADB) Installed(ctx context.Context, pkg string) bool {
	out, err := a.Shell(ctx, "pm", "path", pkg)
	return err == nil && strings.Contains(out, "package:")
}

// Running — ilova jarayoni tirikmi (yopilib qolmadimi).
func (a *ADB) Running(ctx context.Context, pkg string) bool {
	out, err := a.Shell(ctx, "pidof", pkg)
	return err == nil && strings.TrimSpace(out) != ""
}

// Screenshot — PNG faylga (binar oqim to'g'ridan-to'g'ri faylga).
func (a *ADB) Screenshot(ctx context.Context, path string) error {
	var buf bytes.Buffer
	c := a.cmd(ctx, "exec-out", "screencap", "-p")
	c.Stdout = &buf
	if err := c.Run(); err != nil {
		return err
	}
	if buf.Len() < 100 {
		return errors.New("skrinshot bo'sh")
	}
	return os.WriteFile(path, buf.Bytes(), 0o600)
}

// Errors — `since` dan beri logcat'dagi Flutter/Android xatolari.
func (a *ADB) Errors(ctx context.Context, pkg string) []string {
	args := []string{"logcat", "-d", "-v", "time", "*:E"}
	if a.since != "" {
		args = append(args, "-T", a.since)
	}
	out, err := a.cmd(ctx, args...).Output()
	a.since = time.Now().Format("01-02 15:04:05.000")
	if err != nil {
		return nil
	}
	pids, _ := a.Shell(ctx, "pidof", pkg)
	return filterErrors(string(out), pkg, strings.Fields(pids))
}

// logPid — `-v time` qatoridagi jarayon raqami: "E/flutter(23256): ...".
var logPid = regexp.MustCompile(`^\S+ \S+ [A-Z]/[^(]*\(\s*(\d+)\)`)

// filterErrors — faqat ILOVA jarayonining ma'noli xato qatorlari. Boshqa
// jarayonlar hisobga olinmaydi: 2026-11-30 da `uiautomator` ning o'z
// yiqilishi ("FATAL EXCEPTION: UiAutomation") OnDexGO xatosi deb ikki
// soxta bug ochdi (ONDEXECOSY-533/534). Ilova yiqilgan bo'lsa pidof bo'sh —
// uning PID'i "Process: <pkg>, PID: N" qatoridan olinadi.
func filterErrors(logcat, pkg string, pids []string) []string {
	lines := strings.Split(logcat, "\n")
	own := map[string]bool{}
	for _, p := range pids {
		own[p] = true
	}
	for _, l := range lines {
		if strings.Contains(l, "Process: "+pkg+",") {
			if m := logPid.FindStringSubmatch(strings.TrimSpace(l)); m != nil {
				own[m[1]] = true
			}
		}
	}
	var out []string
	for _, l := range lines {
		l = strings.TrimSpace(l)
		m := logPid.FindStringSubmatch(l)
		mine := m != nil && own[m[1]]
		switch {
		case l == "":
		case strings.Contains(l, "ANR in "+pkg),
			strings.Contains(l, "chromium") && strings.Contains(l, "Uncaught"):
			out = append(out, l)
		case mine && (strings.Contains(l, "E/flutter") || strings.Contains(l, "AndroidRuntime")):
			out = append(out, l)
		}
		if len(out) >= 20 {
			break
		}
	}
	return out
}
