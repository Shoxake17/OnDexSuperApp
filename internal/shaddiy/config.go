package shaddiy

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Config — `%USERPROFILE%\.shaddiy\config.json` (repo'da EMAS: kalit va
// QA parollari faqat egasining kompyuterida).
type Config struct {
	API         string             `json:"api"`
	QAKey       string             `json:"qa_key"`
	ADB         string             `json:"adb"`
	Serial      string             `json:"serial"`
	TelegramBot string             `json:"telegram_bot"`
	Accounts    map[string]Account `json:"accounts"`
	// AcceptClearData — egasi rozi: native ilovalar ma'lumoti sinov oldidan
	// tozalanadi (shaxsiy sessiya chiqadi, Shaddiy QA akkaunti bilan kiradi).
	AcceptClearData bool `json:"accept_clear_data"`
	// WindowsApps — kompyuterdagi .exe panellar (kalit: merchant_win, admin_win).
	WindowsApps map[string]WinApp `json:"windows_apps"`
	// OutputDir — hisobot, skrinshot, bugs.json papkasi. Bo'sh bo'lsa
	// `DefaultOutputDir` (C: tizim diski to'lib qolmasin).
	OutputDir string `json:"output_dir,omitempty"`
	// Sessions — `zanjir` xodim sessiyalarining refresh tokenlari (kalit:
	// akkaunt). Har yugurishda yangi kod so'ralmaydi: raqamga kuniga 10 ta
	// kod limiti bor (2026-11-30: merchant 429). Fayl 0600, repo'da emas.
	Sessions map[string]string `json:"sessions,omitempty"`
}

// DefaultOutputDir — D: bor bo'lsa `D:\ShaddiyQA\hisobotlar`, aks holda
// joriy papkadagi `logs\shaddiy`.
func DefaultOutputDir() string {
	if st, err := os.Stat(`D:\`); err == nil && st.IsDir() {
		return `D:\ShaddiyQA\hisobotlar`
	}
	return filepath.Join("logs", "shaddiy")
}

// Output — amaldagi hisobot papkasi.
func (c *Config) Output() string {
	if strings.TrimSpace(c.OutputDir) != "" {
		return c.OutputDir
	}
	return DefaultOutputDir()
}

// WinApp — Windows ilovasi sozlamasi.
type WinApp struct {
	Exe   string `json:"exe"`
	Title string `json:"title"`
}

// ConfigDir — sozlama papkasi.
func ConfigDir() string {
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".shaddiy")
}

// LoadConfig — sozlamani o'qiydi; yo'q bo'lsa namunasini yozib, xato qaytaradi.
func LoadConfig() (*Config, string, error) {
	path := filepath.Join(ConfigDir(), "config.json")
	b, err := os.ReadFile(path) //nolint:gosec // egasining o'z sozlama fayli
	if errors.Is(err, os.ErrNotExist) {
		if mkErr := os.MkdirAll(ConfigDir(), 0o700); mkErr != nil {
			return nil, path, mkErr
		}
		sample := Config{API: "https://api.ondex.uz", ADB: `E:\Sdk\platform-tools\adb.exe`,
			Accounts: map[string]Account{
				"mijoz": {Phone: "+998...", Password: ""}, "kuryer": {Phone: "+998..."},
				"ofitsiant": {Phone: "+998..."}, "merchant": {Phone: "+998...", Password: "", TOTPSecret: ""},
				"admin": {Phone: "+998...", Password: "", TOTPSecret: ""},
			}}
		out, _ := json.MarshalIndent(sample, "", "  ")
		if wErr := os.WriteFile(path, out, 0o600); wErr != nil {
			return nil, path, wErr
		}
		return nil, path, fmt.Errorf("sozlama yo'q edi — namuna yozildi: %s (to'ldiring)", path)
	}
	if err != nil {
		return nil, path, err
	}
	var c Config
	if err := json.Unmarshal(b, &c); err != nil {
		return nil, path, fmt.Errorf("%s: %w", path, err)
	}
	if c.API == "" {
		c.API = "https://api.ondex.uz"
	}
	return &c, path, nil
}

// SaveConfig — sozlamani faqat egasi o'qiy oladigan qilib yozadi (0600).
// Avval vaqtinchalik faylga, keyin almashtirish: yarim yozilgan fayl
// QA kalitlarini yo'qotmasin.
func SaveConfig(c *Config, path string) error {
	out, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, out, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// Target — sinov rejasidagi bitta ilova.
type Target struct {
	Key     string // --faqat qiymati
	App     App
	Account string // Config.Accounts kaliti
	// ReadOnly — buyurtma/to'lov tugmalari ham bosilmaydi (QA akkauntsiz).
	ReadOnly bool
	// Web — brauzerdagi sahifa: kirish formasi SHART (Chrome'da egasining
	// shaxsiy sessiyasi bo'lsa sinov to'xtaydi).
	Web bool
	// Win — kompyuterdagi .exe (UI Automation): kirish formasi ham SHART.
	Win *WinApp
}

const chrome = "com.android.chrome"

// Targets — OnDex ekotizimining telefonda sinaladigan ilovalari.
func Targets(c *Config) []Target {
	t := []Target{
		{Key: "ondex", App: App{Name: "OnDex", Package: "com.ondex.customer"}, Account: "mijoz"},
		{Key: "go", App: App{Name: "OnDexGO", Package: "com.ondex.courier"}, Account: "kuryer"},
		{Key: "pro", App: App{Name: "OnDexPro", Package: "com.ondex.waiter"}, Account: "ofitsiant"},
		{Key: "web", App: App{Name: "OnDex web", Package: chrome, URL: "https://ondex.uz/login"}, Account: "mijoz", Web: true},
		{Key: "merchant", App: App{Name: "Merchant web", Package: chrome, URL: "https://merchant.ondex.uz/"}, Account: "merchant", Web: true},
		{Key: "admin", App: App{Name: "Admin web", Package: chrome, URL: "https://admin.ondex.uz/"}, Account: "admin", Web: true},
	}
	for _, k := range []struct{ key, name, acc string }{{"merchant_win", "OnDex Merchant (Windows)", "merchant"},
		{"admin_win", "Admin (Windows)", "admin"}} {
		if w, ok := c.WindowsApps[k.key]; ok && w.Exe != "" {
			w := w
			proc := strings.TrimSuffix(filepath.Base(w.Exe), filepath.Ext(w.Exe))
			t = append(t, Target{Key: k.key, App: App{Name: k.name, Package: proc}, Account: k.acc, Win: &w})
		}
	}
	if bot := strings.TrimPrefix(strings.TrimSpace(c.TelegramBot), "@"); bot != "" {
		// TMA Telegram akkaunti orqali kiradi (QA akkaunti emas) — faqat ko'rish.
		t = append(t, Target{Key: "tma", App: App{Name: "OnDex TMA", Package: "org.telegram.messenger",
			URL: "https://t.me/" + bot + "?startapp"}, ReadOnly: true})
	}
	return t
}

// ReadOnlyDeny — QA akkauntisiz ilovada (TMA) qo'shimcha taqiq.
var ReadOnlyDeny = []string{"buyurtma berish", "buyurtmani tasdiqlash", "tasdiqlash", "to'lash", "to‘lash",
	"savatga", "rasmiylashtirish", "o'chirish", "o‘chirish", "bekor qilish", "saqlash", "yuborish"}
