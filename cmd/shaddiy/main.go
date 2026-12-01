// Command shaddiy — Shaddiy QA agenti (ONDEXECOSY-512..517): bitta buyruq
// bilan egasining telefonida OnDex ilovalarini odamdek sinaydi.
//
//	shaddiy run [-faqat go] [-sekin|-tez]  — tadqiqotchi: har ilovada HAR tugma
//	shaddiy ssenariy [-yangi 3]            — AI agent: ilovalar aro ssenariylar +
//	                                         Plane'da so'nggi N kunda Done bo'lgan funksiyalar
//	shaddiy maqsad -ilova ondex "matn"     — AI agent: bitta o'zbekcha maqsad
//
// Boshqaruv: kompyuterda Enter — pauza/davom, "q"+Enter — to'xtatish;
// telefonda ovoz PASAYTIRISH — pauza/davom, ovoz KO'TARISH ikki marta — to'xtatish.
// AI agent ANTHROPIC_API_KEY (yoki `ant auth login` profili) bilan ishlaydi.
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

	"github.com/anthropics/anthropic-sdk-go/v2"

	"chustapp/internal/tools/shaddiy"
)

const usage = `foydalanish:
  shaddiy kalit                          (bir marta: QA kaliti + raqamlar config.json'ga)
  shaddiy tayyorla                       (QA akkauntlari, test restoran xodimlari, menyu)
  shaddiy zanjir [-telefon] [yetkazish|stol]  (buyurtma zanjiri: mijoz -> restoran -> kuryer / ofitsiant;
                                         -telefon: kuryer/ofitsiant telefondagi OnDexGO/OnDexPro'da)
  shaddiy run [-faqat ondex,go,pro,web,merchant,admin,tma] [-sekin|-tez] [-qadam 400]
  shaddiy ssenariy [-yangi 3] [-sekin|-tez]
  shaddiy maqsad -ilova ondex "o'zbekcha maqsad" [-sekin|-tez]`

func main() {
	if len(os.Args) < 2 {
		fmt.Println(usage)
		os.Exit(2)
	}
	cmd := os.Args[1]
	fs := flag.NewFlagSet(cmd, flag.ExitOnError)
	only := fs.String("faqat", "", "run: faqat shu ilovalar (vergul bilan)")
	slow := fs.Bool("sekin", false, "kuzatish uchun sekin")
	fast := fs.Bool("tez", false, "tez rejim")
	maxSteps := fs.Int("qadam", 400, "run: har ilovaga eng ko'p qadam")
	newDays := fs.Int("yangi", 3, "ssenariy: Plane'da so'nggi N kunda Done bo'lgan funksiyalar (0 — yo'q)")
	app := fs.String("ilova", "ondex", "maqsad: boshlanadigan ilova")
	phone := fs.Bool("telefon", false, "zanjir: kuryer/ofitsiant qadamlari telefondagi ilovada")
	_ = fs.Parse(os.Args[2:])

	// Telefonsiz buyruqlar (ONDEXECOSY-521).
	switch cmd {
	case "kalit":
		if err := runKalit(); err != nil {
			fail(err)
		}
		return
	case "tayyorla":
		if err := runTayyorla(); err != nil {
			fail(err)
		}
		return
	case "zanjir":
		if err := runZanjir(strings.TrimSpace(fs.Arg(0)), *phone); err != nil {
			fail(err)
		}
		return
	}

	s, err := newSession(pace(*slow, *fast))
	if err != nil {
		fail(err)
	}
	defer s.close()
	switch cmd {
	case "run":
		err = s.runExplore(*only, *maxSteps)
	case "ssenariy":
		err = s.runScenarios(*newDays)
	case "maqsad":
		goal := strings.TrimSpace(strings.Join(fs.Args(), " "))
		if goal == "" {
			err = errors.New("maqsad matni kerak")
			break
		}
		err = s.runGoals([]shaddiy.Scenario{{Name: "Maqsad", App: *app, Goal: goal}})
	default:
		err = errors.New(usage)
	}
	s.finish()
	if err != nil {
		fail(err)
	}
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, "\n✖ "+err.Error())
	os.Exit(1)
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

// session — bitta sinov yugurishi: telefon, boshqaruv, hisobot, kirilgan ilovalar.
type session struct {
	ctx     context.Context
	cancel  context.CancelFunc
	cfg     *shaddiy.Config
	cfgPath string
	dev     *shaddiy.ADB
	ctl     *shaddiy.Control
	codes   shaddiy.Codes
	rep     *report
	pace    time.Duration
	restore func()
	// ready — shu yugurishda tayyorlangan (tozalangan + QA bilan kirilgan) ilovalar.
	ready map[string]bool
}

func newSession(pace time.Duration) (*session, error) {
	cfg, path, err := shaddiy.LoadConfig()
	if err != nil {
		return nil, err
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt)
	serial, err := pickDevice(ctx, cfg)
	if err != nil {
		cancel()
		return nil, err
	}
	s := &session{ctx: ctx, cancel: cancel, cfg: cfg, cfgPath: path, pace: pace, ready: map[string]bool{},
		dev: &shaddiy.ADB{Bin: cfg.ADB, Serial: serial}, codes: shaddiy.Codes{API: cfg.API, QAKey: cfg.QAKey}}
	s.restore = s.dev.Prepare(ctx)
	startMirror(serial)

	s.ctl = shaddiy.NewControl()
	s.ctl.OnState = func(st string) { fmt.Printf("\n   ⏯  %s\n", strings.ToUpper(st)) }
	go s.ctl.Keyboard(os.Stdin)
	go s.ctl.PhoneKeys(ctx, cfg.ADB, serial)

	out := filepath.Join(cfg.Output(), time.Now().Format("2006-01-02_150405"))
	if err := os.MkdirAll(out, 0o750); err != nil {
		s.close()
		return nil, err
	}
	s.rep = newReport(out)
	fmt.Printf("Shaddiy QA — telefon %s, hisobot %s\n", serial, out)
	fmt.Println("Boshqaruv: Enter = pauza/davom, q+Enter = to'xtatish | telefonda: ovoz− = pauza, ovoz+ ×2 = to'xtatish")
	return s, nil
}

func (s *session) close() {
	if s.restore != nil {
		s.restore()
	}
	if s.rep != nil {
		s.rep.close()
	}
	s.cancel()
}

func (s *session) finish() {
	if s.rep == nil {
		return
	}
	s.rep.summary()
	s.rep.toPlane(s.ctx)
}

func (s *session) stopped(err error) bool {
	return errors.Is(err, shaddiy.ErrStopped) || s.ctx.Err() != nil
}

func (s *session) target(key string) (shaddiy.Target, bool) {
	for _, t := range shaddiy.Targets(s.cfg) {
		if t.Key == key {
			return t, true
		}
	}
	return shaddiy.Target{}, false
}

func (s *session) explorer(t shaddiy.Target, maxSteps int) *shaddiy.Explorer {
	deny := append([]string{}, shaddiy.DefaultDeny...)
	if t.ReadOnly {
		deny = append(deny, shaddiy.ReadOnlyDeny...)
	}
	x := &shaddiy.Explorer{Dev: s.dev, App: t.App, Pace: s.pace, MaxSteps: maxSteps, Control: s.ctl, Deny: deny,
		Fill: shaddiy.DefaultFill, OnStep: s.rep.step, OnBug: s.rep.bug,
		Shot: func(n string) string { return filepath.Join(s.rep.dir, n+".png") }}
	if t.Web {
		x.SkipIDPrefix = "com.android.chrome:id/"
	}
	return x
}

// open — ilovani ochadi; shu yugurishda birinchi marta bo'lsa tozalab QA
// akkaunti bilan kiradi (egasining shaxsiy sessiyasida hech qachon ishlamaydi).
func (s *session) open(t shaddiy.Target) (*shaddiy.Explorer, error) {
	ctx := s.ctx
	if t.Win != nil {
		return s.openWindows(t)
	}
	if !s.dev.Installed(ctx, t.App.Package) {
		return nil, fmt.Errorf("telefonda %s o'rnatilmagan", t.App.Package)
	}
	x := s.explorer(t, 0)
	if s.ready[t.Key] {
		if t.App.URL != "" {
			x.Prime(ctx)
			return x, nil
		}
		return x, s.dev.Launch(ctx, t.App.Package)
	}
	acc, hasAcc := s.cfg.Accounts[t.Account]
	if t.Account != "" && (!hasAcc || !strings.HasPrefix(acc.Phone, "+998") || len(acc.Phone) != 13) {
		return nil, fmt.Errorf("%q QA akkaunti %s da sozlanmagan", t.Account, s.cfgPath)
	}
	if t.App.URL == "" && t.Account != "" {
		if !s.cfg.AcceptClearData {
			return nil, fmt.Errorf("native ilova ma'lumotini tozalashga rozilik yo'q (%s: \"accept_clear_data\": true) — "+
				"aks holda Shaddiy SIZNING shaxsiy akkauntingizda ishlab qoladi", s.cfgPath)
		}
		if err := s.dev.ClearData(ctx, t.App.Package); err != nil {
			return nil, err
		}
	}
	if t.App.URL != "" {
		x.Prime(ctx)
	} else if err := s.dev.Launch(ctx, t.App.Package); err != nil {
		return nil, err
	}
	if t.Account != "" {
		if t.Web {
			if err := x.RequireLoginForm(ctx); err != nil {
				return nil, err
			}
		}
		if err := x.Login(ctx, acc, s.codes); err != nil {
			return nil, err
		}
	}
	s.ready[t.Key] = true
	return x, nil
}

// openWindows — kompyuterdagi .exe panel (UI Automation, ONDEXECOSY-516).
// Egasining shaxsiy sessiyasi saqlangan bo'lsa (kirish formasi yo'q) to'xtaydi.
func (s *session) openWindows(t shaddiy.Target) (*shaddiy.Explorer, error) {
	ctx := s.ctx
	if _, err := os.Stat(t.Win.Exe); err != nil {
		return nil, fmt.Errorf("%s topilmadi: %w", t.Win.Exe, err)
	}
	script, err := filepath.Abs(filepath.Join("scripts", "shaddiy", "uia.ps1"))
	if err != nil {
		return nil, err
	}
	win := &shaddiy.WinDevice{Script: script, Exe: t.Win.Exe, Process: t.App.Package, Title: t.Win.Title}
	x := s.explorer(t, 0)
	x.Dev = win
	if err := win.Launch(ctx, ""); err != nil {
		return nil, err
	}
	if s.ready[t.Key] {
		return x, nil
	}
	acc, ok := s.cfg.Accounts[t.Account]
	if !ok || len(acc.Phone) != 13 {
		return nil, fmt.Errorf("%q QA akkaunti %s da sozlanmagan", t.Account, s.cfgPath)
	}
	if err := x.RequireLoginForm(ctx); err != nil {
		return nil, fmt.Errorf("%s: panelda boshqa akkaunt kirgan — avval chiqing: %w", t.App.Name, err)
	}
	if err := x.Login(ctx, acc, s.codes); err != nil {
		return nil, err
	}
	s.ready[t.Key] = true
	return x, nil
}

// runExplore — `shaddiy run`: har ilovada har tugma.
func (s *session) runExplore(only string, maxSteps int) error {
	for _, t := range shaddiy.Targets(s.cfg) {
		if !selected(only, t.Key) {
			continue
		}
		fmt.Printf("\n━━━ %s ━━━\n", t.App.Name)
		x, err := s.open(t)
		if err == nil {
			x.MaxSteps = maxSteps
			err = x.ExploreFromHere(s.ctx)
		}
		if err != nil {
			if s.stopped(err) {
				fmt.Println("\n■ sinov to'xtatildi")
				return nil
			}
			fmt.Printf("   ✖ %s: %v\n", t.App.Name, err)
			s.rep.bug(shaddiy.Bug{App: t.App.Name, Kind: "run", Severity: "high", Title: "Sinov to'liq o'tmadi: " + err.Error()})
		}
	}
	return nil
}

// runScenarios — `shaddiy ssenariy`: repo ssenariylari + Plane'dagi yangi funksiyalar.
func (s *session) runScenarios(newDays int) error {
	list, err := shaddiy.Scenarios()
	if err != nil {
		return err
	}
	if newDays > 0 {
		fresh, err := shaddiy.NewFeatureScenarios(s.ctx, newDays)
		if err != nil {
			fmt.Println("   ! yangi funksiyalar o'qilmadi:", err)
		}
		for i := range fresh {
			fresh[i].App = "ondex"
		}
		list = append(list, fresh...)
	}
	return s.runGoals(list)
}

// runGoals — AI agent bilan maqsadlar.
func (s *session) runGoals(list []shaddiy.Scenario) error {
	apps := map[string]string{}
	for _, t := range shaddiy.Targets(s.cfg) {
		if t.Win == nil { // agent telefonda; Windows panellar faqat `run` bilan
			apps[t.Key] = t.App.Name
		}
	}
	ag := &shaddiy.GoalAgent{Client: anthropic.NewClient(), Dev: s.dev, Control: s.ctl, Pace: s.pace,
		Deny: shaddiy.DefaultDeny, Apps: apps, OnStep: s.rep.step, OnBug: s.rep.bug,
		Shot: func(n string) string { return filepath.Join(s.rep.dir, n+".png") },
		OpenApp: func(_ context.Context, key string) error {
			t, ok := s.target(key)
			if !ok {
				return fmt.Errorf("noma'lum ilova: %s", key)
			}
			_, err := s.open(t)
			return err
		}}
	var results []shaddiy.GoalResult
	for _, sc := range list {
		fmt.Printf("\n━━━ 🎯 %s ━━━\n   %s\n", sc.Name, sc.Goal)
		res, err := ag.Run(s.ctx, sc.Goal, sc.App)
		if err != nil {
			if s.stopped(err) {
				fmt.Println("\n■ sinov to'xtatildi")
				break
			}
			fmt.Printf("   ✖ %v\n", err)
			s.rep.bug(shaddiy.Bug{App: sc.App, Kind: "goal", Severity: "high", Title: "Ssenariy ishlamadi: " + sc.Name, Details: []string{err.Error()}})
			continue
		}
		mark := "✅"
		if !res.Passed {
			mark = "❌"
		}
		fmt.Printf("   %s %s (%d qadam)\n", mark, res.Summary, res.Turns)
		results = append(results, res)
	}
	b, _ := json.MarshalIndent(results, "", "  ")
	return os.WriteFile(filepath.Join(s.rep.dir, "goals.json"), b, 0o600)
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
