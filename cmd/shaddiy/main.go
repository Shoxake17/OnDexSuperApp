// Command shaddiy — Shaddiy QA agenti (ONDEXECOSY-512/513): bitta buyruq
// bilan egasining telefonida OnDex ilovalarini odamdek bosib sinaydi.
//
//	shaddiy run                 — hammasi
//	shaddiy run -faqat go       — bitta ilova (ondex, go, pro, web, merchant, admin, tma)
//	shaddiy run -sekin          — kuzatish uchun sekin
//
// Boshqaruv: kompyuterda Enter — pauza/davom, "q"+Enter — to'xtatish;
// telefonda ovoz PASAYTIRISH — pauza/davom, ovoz KO'TARISH ikki marta — to'xtatish.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"time"

	"chustapp/internal/shaddiy"
)

func main() {
	if len(os.Args) < 2 || os.Args[1] != "run" {
		fmt.Println("foydalanish: shaddiy run [-faqat ilova] [-sekin] [-tez]")
		os.Exit(2)
	}
	fs := flag.NewFlagSet("run", flag.ExitOnError)
	only := fs.String("faqat", "", "faqat shu ilovalar (vergul bilan): ondex,go,pro,web,merchant,admin,tma")
	slow := fs.Bool("sekin", false, "kuzatish uchun sekin")
	fast := fs.Bool("tez", false, "tez rejim")
	maxSteps := fs.Int("qadam", 400, "har ilovaga eng ko'p qadam")
	_ = fs.Parse(os.Args[2:])

	if err := run(*only, pace(*slow, *fast), *maxSteps); err != nil {
		fmt.Fprintln(os.Stderr, "\n✖ "+err.Error())
		os.Exit(1)
	}
}

func pace(slow, fast bool) time.Duration {
	switch {
	case slow:
		return 2500 * time.Millisecond
	case fast:
		return 500 * time.Millisecond
	default:
		return 1200 * time.Millisecond
	}
}

func run(only string, pace time.Duration, maxSteps int) error {
	cfg, path, err := shaddiy.LoadConfig()
	if err != nil {
		return err
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt)
	defer cancel()

	serial, err := pickDevice(ctx, cfg)
	if err != nil {
		return err
	}
	dev := &shaddiy.ADB{Bin: cfg.ADB, Serial: serial}
	restore := dev.Prepare(ctx)
	defer restore()
	startMirror(serial)

	ctl := shaddiy.NewControl()
	ctl.OnState = func(s string) { fmt.Printf("\n   ⏯  %s\n", strings.ToUpper(s)) }
	go ctl.Keyboard(os.Stdin)
	go ctl.PhoneKeys(ctx, cfg.ADB, serial)

	out := filepath.Join("logs", "shaddiy", time.Now().Format("2006-01-02_150405"))
	if err := os.MkdirAll(out, 0o750); err != nil {
		return err
	}
	rep := newReport(out)
	defer rep.close()
	codes := shaddiy.Codes{API: cfg.API, QAKey: cfg.QAKey}

	fmt.Printf("Shaddiy QA — telefon %s, hisobot %s\n", serial, out)
	fmt.Println("Boshqaruv: Enter = pauza/davom, q+Enter = to'xtatish | telefonda: ovoz− = pauza, ovoz+ ×2 = to'xtatish")

	for _, t := range shaddiy.Targets(cfg) {
		if !selected(only, t.Key) {
			continue
		}
		if err := testOne(ctx, cfg, path, dev, ctl, codes, rep, t, pace, maxSteps); err != nil {
			if errors.Is(err, shaddiy.ErrStopped) || ctx.Err() != nil {
				fmt.Println("\n■ sinov to'xtatildi")
				break
			}
			fmt.Printf("   ✖ %s: %v\n", t.App.Name, err)
			rep.bug(shaddiy.Bug{App: t.App.Name, Kind: "run", Severity: "high", Title: "Sinov to'liq o'tmadi: " + err.Error()})
		}
	}
	rep.summary()
	rep.toPlane(ctx)
	return nil
}

func testOne(ctx context.Context, cfg *shaddiy.Config, cfgPath string, dev *shaddiy.ADB, ctl *shaddiy.Control,
	codes shaddiy.Codes, rep *report, t shaddiy.Target, pace time.Duration, maxSteps int) error {
	fmt.Printf("\n━━━ %s ━━━\n", t.App.Name)
	if !dev.Installed(ctx, t.App.Package) {
		fmt.Printf("   – telefonda %s o'rnatilmagan, o'tkazildi\n", t.App.Package)
		return nil
	}
	acc, hasAcc := cfg.Accounts[t.Account]
	if t.Account != "" && (!hasAcc || !strings.HasPrefix(acc.Phone, "+998") || len(acc.Phone) != 13) {
		return fmt.Errorf("%q QA akkaunti %s da sozlanmagan", t.Account, cfgPath)
	}
	if t.App.URL == "" && t.Account != "" {
		if !cfg.AcceptClearData {
			return fmt.Errorf("native ilova ma'lumotini tozalashga rozilik yo'q (%s: \"accept_clear_data\": true) — "+
				"aks holda Shaddiy SIZNING shaxsiy akkauntingizda ishlab qoladi", cfgPath)
		}
		if err := dev.ClearData(ctx, t.App.Package); err != nil {
			return err
		}
	}
	deny := append([]string{}, shaddiy.DefaultDeny...)
	if t.ReadOnly {
		deny = append(deny, shaddiy.ReadOnlyDeny...)
	}
	x := &shaddiy.Explorer{Dev: dev, App: t.App, Pace: pace, MaxSteps: maxSteps, Control: ctl, Deny: deny,
		Fill: shaddiy.DefaultFill, OnStep: rep.step, OnBug: rep.bug,
		Shot: func(n string) string { return filepath.Join(rep.dir, n+".png") }}
	if t.Web {
		x.SkipIDPrefix = "com.android.chrome:id/"
	}
	if t.App.URL != "" {
		x.Prime(ctx)
	} else if err := dev.Launch(ctx, t.App.Package); err != nil {
		return err
	}
	if t.Account != "" {
		if t.Web {
			if err := x.RequireLoginForm(ctx); err != nil {
				return err
			}
		}
		if err := x.Login(ctx, acc, codes); err != nil {
			return err
		}
	}
	return x.ExploreFromHere(ctx)
}

func selected(only, key string) bool {
	if only == "" {
		return true
	}
	for _, k := range strings.Split(only, ",") {
		if strings.TrimSpace(k) == key {
			return true
		}
	}
	return false
}

func pickDevice(ctx context.Context, cfg *shaddiy.Config) (string, error) {
	if cfg.ADB == "" {
		cfg.ADB = "adb"
	}
	list, err := shaddiy.Devices(ctx, cfg.ADB)
	if err != nil {
		return "", fmt.Errorf("adb ishlamadi (%s): %w", cfg.ADB, err)
	}
	if cfg.Serial != "" {
		for _, s := range list {
			if s == cfg.Serial {
				return s, nil
			}
		}
		return "", fmt.Errorf("telefon %s ulanmagan", cfg.Serial)
	}
	switch len(list) {
	case 0:
		return "", errors.New("telefon ulanmagan: USB orqali ulang va \"USB debugging\"ga ruxsat bering")
	case 1:
		return list[0], nil
	default:
		return "", fmt.Errorf("bir nechta qurilma: %v — config.json da \"serial\" ni belgilang", list)
	}
}

// startMirror — scrcpy bo'lsa telefon ekrani kompyuterda katta oynada.
func startMirror(serial string) {
	bin, err := exec.LookPath("scrcpy")
	if err != nil {
		return
	}
	cmd := exec.Command(bin, "-s", serial, "--window-title", "Shaddiy QA", "--stay-awake") //nolint:gosec // scrcpy PATH'dan
	_ = cmd.Start()
}

// report — terminal + fayllar.
type report struct {
	dir   string
	steps *os.File
	bugs  []shaddiy.Bug
	n     int
	start time.Time
}

func newReport(dir string) *report {
	f, _ := os.Create(filepath.Join(dir, "steps.jsonl")) //nolint:gosec // o'z hisobot papkamiz
	return &report{dir: dir, steps: f, start: time.Now()}
}

func (r *report) step(s shaddiy.Step) {
	r.n++
	line := fmt.Sprintf("   %3d. %-7s %s", s.N, s.Action, s.Target)
	if s.Result != "" {
		line += "  → " + s.Result
	}
	if s.Ms > 0 {
		line += fmt.Sprintf("  (%d ms)", s.Ms)
	}
	fmt.Println(line)
	if r.steps != nil {
		_ = json.NewEncoder(r.steps).Encode(s)
	}
}

func (r *report) bug(b shaddiy.Bug) {
	r.bugs = append(r.bugs, b)
	fmt.Printf("   🐞 [%s] %s — %s\n", b.Severity, b.Title, strings.Join(b.Path, " › "))
}

func (r *report) close() {
	if r.steps != nil {
		_ = r.steps.Close()
	}
}

// toPlane — topilgan muammolar Plane'ga (planesync qa, ONDEXECOSY-518): egasining
// Plane kaliti (%USERPROFILE%\.plane_token) bo'lsa avtomatik.
func (r *report) toPlane(ctx context.Context) {
	home, _ := os.UserHomeDir()
	token := filepath.Join(home, ".plane_token")
	if len(r.bugs) == 0 {
		return
	}
	if _, err := os.Stat(token); err != nil {
		fmt.Println("Plane kaliti yo'q — muammolar faqat hisobotda")
		return
	}
	cmd := exec.CommandContext(ctx, "go", "run", "./cmd/planesync", "qa", "--file", filepath.Join(r.dir, "bugs.json")) //nolint:gosec // o'z repomiz buyrug'i
	cmd.Env = append(os.Environ(), "PLANE_API_KEY_FILE="+token)
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	if err := cmd.Run(); err != nil {
		fmt.Println("Plane'ga yozib bo'lmadi:", err)
	}
}

func (r *report) summary() {
	b, _ := json.MarshalIndent(r.bugs, "", "  ")
	_ = os.WriteFile(filepath.Join(r.dir, "bugs.json"), b, 0o600)
	fmt.Printf("\n━━━ Natija: %d qadam, %d ta muammo, %s ━━━\nHisobot: %s\n", r.n, len(r.bugs),
		time.Since(r.start).Round(time.Second), r.dir)
}
