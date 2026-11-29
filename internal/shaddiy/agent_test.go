package shaddiy

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/anthropics/anthropic-sdk-go/v2"
	"github.com/anthropics/anthropic-sdk-go/v2/option"
)

// Soxta Claude: 1) "Chiqish"ni bosishga urinadi (rad etilishi kerak),
// 2) "Menyu"ni bosadi, 3) bug qayd etadi, 4) done.
func TestGoalAgentLoopAndSafety(t *testing.T) {
	var mu sync.Mutex
	turn := 0
	var seen []string
	reply := func(content string, stop string) string {
		return `{"id":"msg_x","type":"message","role":"assistant","model":"claude-opus-5-5","content":[` + content +
			`],"stop_reason":"` + stop + `","usage":{"input_tokens":10,"output_tokens":5}}`
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		mu.Lock()
		turn++
		n := turn
		seen = append(seen, string(body))
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		switch n {
		case 1:
			_, _ = io.WriteString(w, reply(`{"type":"tool_use","id":"t1","name":"tap","input":{"index":2}}`, "tool_use"))
		case 2:
			_, _ = io.WriteString(w, reply(`{"type":"tool_use","id":"t2","name":"tap","input":{"index":0}}`, "tool_use"))
		case 3:
			_, _ = io.WriteString(w, reply(`{"type":"tool_use","id":"t3","name":"report_bug","input":{"title":"Narx noto'g'ri","details":"kutilgan 5000","severity":"high"}}`, "tool_use"))
		default:
			_, _ = io.WriteString(w, reply(`{"type":"tool_use","id":"t4","name":"done","input":{"passed":false,"summary":"narx xato"}}`, "tool_use"))
		}
	}))
	defer srv.Close()

	f := &fakeApp{
		screens: map[string][]string{"bosh": {"Menyu", "Profil", "Chiqish"}, "menyu": {"Osh"}},
		links:   map[string]string{"bosh|Menyu": "menyu"},
	}
	_ = f.Launch(context.Background(), "")
	var bugs []Bug
	ag := &GoalAgent{
		Client: anthropic.NewClient(option.WithBaseURL(srv.URL), option.WithAPIKey("test"), option.WithMaxRetries(0)),
		Dev:    f, Control: NewControl(), Deny: DefaultDeny, Pace: time.Millisecond,
		Apps:    map[string]string{"ondex": "OnDex"},
		OpenApp: func(context.Context, string) error { return nil },
		OnBug:   func(b Bug) { bugs = append(bugs, b) },
	}
	res, err := ag.Run(context.Background(), "Menyuni och va narxni tekshir", "ondex")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(strings.Join(f.taps, ","), "Chiqish") {
		t.Fatal("taqiqlangan Chiqish bosildi")
	}
	if len(f.taps) != 1 || f.taps[0] != "Menyu" {
		t.Fatalf("bosishlar: %v", f.taps)
	}
	if res.Passed || res.Summary != "narx xato" || res.Turns != 4 {
		t.Fatalf("natija: %+v", res)
	}
	if len(bugs) != 2 { // report_bug + bajarilmagan maqsad
		t.Fatalf("buglar: %+v", bugs)
	}
	// 2-so'rovda tap(2) uchun xato natija modelga qaytgan bo'lishi kerak.
	var req struct {
		Messages []struct {
			Content json.RawMessage `json:"content"`
		} `json:"messages"`
		Model string `json:"model"`
	}
	_ = json.Unmarshal([]byte(seen[1]), &req)
	if req.Model != AgentModel || !strings.Contains(string(req.Messages[len(req.Messages)-1].Content), "taqiqlangan") {
		t.Fatalf("taqiq natijasi modelga qaytmadi: %s", seen[1])
	}
}

func TestDescribeScreen(t *testing.T) {
	s := &Screen{Package: "p", Elements: []Element{{Label: "Saqlash", Clickable: true}, {Label: "Narx", Editable: true}},
		Texts: []string{"Jami: 5 000 so'm"}}
	d := DescribeScreen(s)
	for _, want := range []string{"[0] tugma: Saqlash", "[1] maydon: Narx", "Jami: 5 000"} {
		if !strings.Contains(d, want) {
			t.Fatalf("%q yo'q:\n%s", want, d)
		}
	}
}

func TestScenariosEmbedded(t *testing.T) {
	s, err := Scenarios()
	if err != nil || len(s) < 5 {
		t.Fatalf("ssenariylar: %d %v", len(s), err)
	}
	for _, sc := range s {
		if sc.Name == "" || sc.Goal == "" || sc.App == "" {
			t.Fatalf("to'liq emas: %+v", sc)
		}
	}
	if !skipFeature("CI: lint tuzatildi") || skipFeature("Merchant: stol bandi") {
		t.Fatal("skipFeature")
	}
}
