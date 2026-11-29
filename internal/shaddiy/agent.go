package shaddiy

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/anthropics/anthropic-sdk-go/v2"
)

// ┌─ SHADDIY QA — AI AGENT (ONDEXECOSY-517) ──────────────────────────────┐
// Tadqiqotchi (explore.go) har tugmani bosadi, lekin "natija TO'G'RIMI"
// degan savolga javob bermaydi. Agentga o'zbekcha MAQSAD beriladi
// ("Shaddiy Test restoranidan osh buyurtma qil, Merchant'da qabul qil,
// OnDexGO'da yetkaz"): u ekranni o'qiydi (accessibility daraxti, matn),
// keyingi qadamni o'zi tanlaydi, ilovalar orasida o'tadi va natijani
// baholaydi. Xavfsizlik chegaralari kodda: taqiqlangan tugmalar va QA
// sandbox (server) — model ularni chetlab o'ta olmaydi.
// └───────────────────────────────────────────────────────────────────────┘

// AgentModel — Shaddiy agenti modeli.
const AgentModel = "claude-opus-5-5"

// GoalAgent — maqsadga yo'naltirilgan QA agenti.
type GoalAgent struct {
	Client   anthropic.Client
	Dev      Device
	Control  *Control
	Deny     []string
	MaxTurns int
	Pace     time.Duration
	// OpenApp — ilovani ochadi (kerak bo'lsa QA akkaunti bilan kiradi).
	OpenApp func(ctx context.Context, key string) error
	// Apps — agent o'ta oladigan ilovalar: kalit -> tavsif.
	Apps   map[string]string
	OnStep func(Step)
	OnBug  func(Bug)
	Shot   func(name string) string

	screen *Screen
	steps  int
	app    string
}

// GoalResult — maqsad natijasi.
type GoalResult struct {
	Goal    string `json:"goal"`
	Passed  bool   `json:"passed"`
	Summary string `json:"summary"`
	Turns   int    `json:"turns"`
}

const agentSystem = `Sen — Shaddiy, OnDex ekotizimining QA testerisan. Egasining telefonida PROD ilovalarni QA test akkauntlari bilan, odam kabi boshqarib sinaysan.

Qoidalar:
- Senga berilgan MAQSADni bajar. Har qadamdan keyin ekran holati (elementlar ro'yxati raqamlari bilan) qaytadi; keyingi harakatni faqat shu ro'yxatdagi raqam bilan tanla.
- Faqat "Shaddiy Test" restoran/do'koni bilan ishla. Haqiqiy restoranlar QA akkauntiga ko'rinmaydi — ko'rinsa, bu xato: report_bug.
- Chiqish (logout), akkauntni o'chirish, qo'ng'iroq qilish taqiqlangan — bunday tugmalar rad etiladi.
- Biror narsa kutilgandek ishlamasa (xato xabari, noto'g'ri summa yoki holat, tugma ishlamaydi, sahifa ochilmaydi, juda sekin) — report_bug bilan aniq yoz: nima qilding, nima kutding, nima bo'ldi.
- Bir joyda aylanib qolsang, orqaga qayt yoki boshqa yo'l top. Kutish kerak bo'lsa wait.
- Maqsad bajarilganda yoki bajarib bo'lmasligi aniq bo'lganda done chaqir: passed — maqsad to'liq va to'g'ri bajarildimi, summary — 2-4 gapda nima tekshirilgani va natija.
Javoblaring qisqa bo'lsin; asosiy ishni asboblar orqali qil.`

func strProp(desc string) map[string]any {
	return map[string]any{"type": "string", "description": desc}
}
func intProp(desc string) map[string]any {
	return map[string]any{"type": "integer", "description": desc}
}
func boolProp(desc string) map[string]any {
	return map[string]any{"type": "boolean", "description": desc}
}

func agentTool(name, desc string, props map[string]any, required ...string) anthropic.BetaToolUnionParam {
	t := anthropic.BetaToolParam{
		Name:        name,
		Description: anthropic.String(desc),
		InputSchema: anthropic.BetaToolInputSchemaParam{Properties: props, Required: required},
	}
	return anthropic.BetaToolUnionParam{OfTool: &t}
}

func (g *GoalAgent) tools() []anthropic.BetaToolUnionParam {
	apps := make([]string, 0, len(g.Apps))
	for k, v := range g.Apps {
		apps = append(apps, k+" ("+v+")")
	}
	return []anthropic.BetaToolUnionParam{
		agentTool("tap", "Ekrandagi elementni bosish (raqami bo'yicha).", map[string]any{"index": intProp("element raqami")}, "index"),
		agentTool("type", "Matn maydonini bosib, matn yozish.", map[string]any{
			"index": intProp("maydon raqami"), "text": strProp("yoziladigan matn")}, "index", "text"),
		agentTool("back", "Telefonning Orqaga tugmasi.", map[string]any{}),
		agentTool("scroll", "Ekranni aylantirish.", map[string]any{"direction": strProp("down yoki up")}, "direction"),
		agentTool("wait", "Bir necha soniya kutish (yuklanish, buyurtma holati).", map[string]any{"seconds": intProp("1-20")}, "seconds"),
		agentTool("open_app", "Boshqa ilovaga o'tish (kerak bo'lsa QA akkaunti bilan avtomatik kiriladi). Mavjud: "+
			strings.Join(apps, ", "), map[string]any{"app": strProp("ilova kaliti")}, "app"),
		agentTool("report_bug", "Topilgan muammoni qayd etish (Plane'ga tushadi).", map[string]any{
			"title":    strProp("qisqa sarlavha, o'zbekcha"),
			"details":  strProp("qadamlar, kutilgan va haqiqiy natija"),
			"severity": strProp("urgent, high, medium yoki low")}, "title", "details", "severity"),
		agentTool("done", "Maqsad tugadi.", map[string]any{
			"passed": boolProp("maqsad to'liq va to'g'ri bajarildimi"), "summary": strProp("qisqa xulosa")}, "passed", "summary"),
	}
}

// Run — bitta maqsadni bajaradi.
func (g *GoalAgent) Run(ctx context.Context, goal, startApp string) (GoalResult, error) {
	res := GoalResult{Goal: goal}
	if g.MaxTurns == 0 {
		g.MaxTurns = 40
	}
	if startApp != "" {
		if err := g.OpenApp(ctx, startApp); err != nil {
			return res, err
		}
		g.app = startApp
	}
	first, err := g.observe(ctx)
	if err != nil {
		return res, err
	}
	msgs := []anthropic.BetaMessageParam{anthropic.NewBetaUserMessage(anthropic.NewBetaTextBlock(
		"MAQSAD: " + goal + "\n\nJoriy ilova: " + g.app + "\n" + first))}
	for turn := 0; turn < g.MaxTurns; turn++ {
		res.Turns = turn + 1
		if err := g.Control.Wait(ctx); err != nil {
			return res, err
		}
		resp, err := g.Client.Beta.Messages.New(ctx, anthropic.BetaMessageNewParams{
			Model:        AgentModel,
			MaxTokens:    16000,
			System:       []anthropic.BetaTextBlockParam{{Text: agentSystem, CacheControl: anthropic.NewBetaCacheControlEphemeralParam()}},
			Messages:     msgs,
			Tools:        g.tools(),
			OutputConfig: anthropic.BetaOutputConfigParam{Effort: anthropic.BetaOutputConfigEffortMedium},
			Betas:        []anthropic.AnthropicBeta{anthropic.AnthropicBetaServerSideFallback2026_07_01},
			Fallbacks:    anthropic.BetaFallbacksParamOfDefault(),
		})
		if err != nil {
			return res, fmt.Errorf("Claude: %w", err)
		}
		if resp.StopReason == anthropic.BetaStopReasonRefusal {
			return res, errors.New("model so'rovni rad etdi (refusal)")
		}
		msgs = append(msgs, resp.ToParam())
		var results []anthropic.BetaContentBlockParamUnion
		finished := false
		for _, block := range resp.Content {
			tu, ok := block.AsAny().(anthropic.BetaToolUseBlock)
			if !ok {
				continue
			}
			out, isErr, done := g.exec(ctx, tu.Name, tu.JSON.Input.Raw(), &res)
			results = append(results, anthropic.NewBetaToolResultBlock(tu.ID, out, isErr))
			finished = finished || done
		}
		if finished {
			return res, nil
		}
		if resp.StopReason != anthropic.BetaStopReasonToolUse || len(results) == 0 {
			msgs = append(msgs, anthropic.NewBetaUserMessage(anthropic.NewBetaTextBlock(
				"Davom et: asboblardan foydalan; tugagan bo'lsa done chaqir.")))
			continue
		}
		msgs = append(msgs, anthropic.NewBetaUserMessage(results...))
	}
	res.Summary = "qadamlar chegarasi tugadi"
	g.bug(ctx, Bug{Kind: "goal", Severity: "medium", Title: "Maqsad " + fmt.Sprint(g.MaxTurns) + " qadamda bajarilmadi: " + oneLine(goal)})
	return res, nil
}

// exec — bitta asbob chaqiruvi; natija matni va yangi ekran.
func (g *GoalAgent) exec(ctx context.Context, name, raw string, res *GoalResult) (string, bool, bool) {
	var in struct {
		Index     int    `json:"index"`
		Text      string `json:"text"`
		Direction string `json:"direction"`
		Seconds   int    `json:"seconds"`
		App       string `json:"app"`
		Title     string `json:"title"`
		Details   string `json:"details"`
		Severity  string `json:"severity"`
		Passed    bool   `json:"passed"`
		Summary   string `json:"summary"`
	}
	if err := json.Unmarshal([]byte(raw), &in); err != nil {
		return "INVALID_JSON: " + err.Error(), true, false
	}
	el := func() (Element, error) {
		if g.screen == nil || in.Index < 0 || in.Index >= len(g.screen.Elements) {
			return Element{}, errors.New("bunday raqamli element yo'q — joriy ekrandagi raqamdan foydalan")
		}
		e := g.screen.Elements[in.Index]
		if denied(g.Deny, e.Label) {
			return Element{}, errors.New("bu tugma taqiqlangan: " + e.Label)
		}
		return e, nil
	}
	var err error
	switch name {
	case "tap":
		var e Element
		if e, err = el(); err == nil {
			x, y := e.Bounds.Center()
			err = g.Dev.Tap(ctx, x, y)
			g.step("bosish", e.Label)
		}
	case "type":
		var e Element
		if e, err = el(); err == nil {
			x, y := e.Bounds.Center()
			if err = g.Dev.Tap(ctx, x, y); err == nil {
				g.sleep(ctx, 0.4)
				err = g.Dev.Type(ctx, in.Text)
				g.step("yozish", e.Label+" = "+maskIfSecret(e, in.Text))
			}
		}
	case "back":
		err = g.Dev.Key(ctx, "KEYCODE_BACK")
		g.step("orqaga", "")
	case "scroll":
		y1, y2 := 1600, 600
		if in.Direction == "up" {
			y1, y2 = 600, 1600
		}
		err = g.Dev.Swipe(ctx, 540, y1, 540, y2, 400*time.Millisecond)
		g.step("aylantirish", in.Direction)
	case "wait":
		s := min(max(in.Seconds, 1), 20)
		g.step("kutish", fmt.Sprintf("%d s", s))
		select {
		case <-ctx.Done():
		case <-time.After(time.Duration(s) * time.Second):
		}
	case "open_app":
		if _, ok := g.Apps[in.App]; !ok {
			err = errors.New("noma'lum ilova: " + in.App)
		} else if err = g.OpenApp(ctx, in.App); err == nil {
			g.app = in.App
			g.step("ilova", in.App)
		}
	case "report_bug":
		g.bug(ctx, Bug{Kind: "goal", Severity: in.Severity, Title: in.Title, Details: strings.Split(in.Details, "\n"),
			Path: []string{oneLine(res.Goal)}})
		return "qayd etildi", false, false
	case "done":
		res.Passed, res.Summary = in.Passed, in.Summary
		if !in.Passed {
			g.bug(ctx, Bug{Kind: "goal", Severity: "high", Title: "Maqsad bajarilmadi: " + oneLine(res.Goal),
				Details: []string{in.Summary}})
		}
		return "ok", false, true
	default:
		err = errors.New("noma'lum asbob: " + name)
	}
	if err != nil {
		return err.Error(), true, false
	}
	g.sleep(ctx, 1)
	scr, oerr := g.observe(ctx)
	if oerr != nil {
		return oerr.Error(), true, false
	}
	return scr, false, false
}

func (g *GoalAgent) sleep(ctx context.Context, mult float64) {
	select {
	case <-ctx.Done():
	case <-time.After(time.Duration(float64(g.Pace) * mult)):
	}
}

// observe — joriy ekran matni (model uchun) + avtomatik xato belgilari.
func (g *GoalAgent) observe(ctx context.Context) (string, error) {
	scr, err := g.Dev.Dump(ctx)
	if err != nil {
		return "", err
	}
	g.screen = scr
	var notes []string
	if errs := g.Dev.Errors(ctx, scr.Package); len(errs) > 0 {
		notes = append(notes, "ILOVA LOGIDA XATO: "+oneLine(strings.Join(errs, " | ")))
	}
	return DescribeScreen(scr) + strings.Join(notes, "\n"), nil
}

// DescribeScreen — ekranning model uchun matn ko'rinishi.
func DescribeScreen(s *Screen) string {
	var b strings.Builder
	fmt.Fprintf(&b, "EKRAN (%s):\n", s.Package)
	for i, e := range s.Elements {
		label := e.Label
		if label == "" {
			label = "(nomsiz " + e.Class + ")"
		}
		extra := ""
		if e.Checked {
			extra = " [belgilangan]"
		}
		fmt.Fprintf(&b, "[%d] %s: %s%s\n", i, e.Kind(), label, extra)
	}
	if len(s.Texts) > 0 {
		texts := s.Texts
		if len(texts) > 80 {
			texts = texts[:80]
		}
		b.WriteString("MATNLAR: " + strings.Join(texts, " | ") + "\n")
	}
	return b.String()
}

func (g *GoalAgent) step(action, target string) {
	g.steps++
	if g.OnStep != nil {
		g.OnStep(Step{N: g.steps, App: g.app, Action: action, Target: target})
	}
}

func (g *GoalAgent) bug(ctx context.Context, b Bug) {
	b.App = g.app
	b.FoundAt = time.Now().Format(time.RFC3339)
	if b.Severity == "" {
		b.Severity = "medium"
	}
	if g.Shot != nil {
		p := g.Shot(fmt.Sprintf("agent-%d", g.steps))
		if g.Dev.Screenshot(ctx, p) == nil {
			b.Shot = p
		}
	}
	if g.OnBug != nil {
		g.OnBug(b)
	}
}

// denied — taqiq ro'yxati tekshiruvi (Explorer bilan umumiy qoida).
func denied(deny []string, label string) bool {
	l := strings.ToLower(label)
	for _, d := range deny {
		if strings.Contains(l, d) {
			return true
		}
	}
	return false
}
