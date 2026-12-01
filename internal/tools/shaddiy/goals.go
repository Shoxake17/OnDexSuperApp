package shaddiy

import (
	"context"
	_ "embed"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Scenario — ilovalar aro tayyor sinov ssenariysi.
type Scenario struct {
	Name string `json:"name"`
	App  string `json:"app"`
	Goal string `json:"goal"`
}

//go:embed scenarios.json
var scenariosJSON []byte

// Scenarios — repo'dagi ssenariylar (yangi funksiya qo'shilsa shu faylga ham qo'shiladi).
func Scenarios() ([]Scenario, error) {
	var s []Scenario
	if err := json.Unmarshal(scenariosJSON, &s); err != nil {
		return nil, err
	}
	return s, nil
}

const (
	planeBase    = "https://plane.ondex.uz/api/v1/workspaces/ondex"
	planeProject = "c4df293c-e86d-49c8-a4df-9e75c753a6d3"
)

// NewFeatureScenarios — Plane'da so'nggi `days` kunda Done bo'lgan vazifalar
// -> "yangi funksiyani top va sina" maqsadlari. Shaddiy shu bilan har yangi
// funksiyani kod yozmasdan o'zi sinaydi.
func NewFeatureScenarios(ctx context.Context, days int) ([]Scenario, error) {
	home, _ := os.UserHomeDir()
	b, err := os.ReadFile(filepath.Join(home, ".plane_token")) //nolint:gosec // egasining o'z kaliti
	if err != nil {
		return nil, fmt.Errorf("Plane kaliti (~/.plane_token) yo'q: %w", err)
	}
	key := strings.TrimSpace(strings.TrimPrefix(string(b), "\ufeff"))
	cl := &http.Client{Timeout: 30 * time.Second}
	get := func(path string, out any) error {
		req, _ := http.NewRequestWithContext(ctx, http.MethodGet, planeBase+"/projects/"+planeProject+path, nil)
		req.Header.Set("X-API-Key", key)
		res, err := cl.Do(req)
		if err != nil {
			return err
		}
		defer func() { _ = res.Body.Close() }()
		if res.StatusCode != http.StatusOK {
			return fmt.Errorf("Plane %s: %d", path, res.StatusCode)
		}
		return json.NewDecoder(res.Body).Decode(out)
	}
	var states struct {
		Results []struct{ ID, Name string } `json:"results"`
	}
	if err := get("/states/", &states); err != nil {
		return nil, err
	}
	done := ""
	for _, s := range states.Results {
		if s.Name == "Done" {
			done = s.ID
		}
	}
	var issues struct {
		Results []struct {
			Name        string    `json:"name"`
			SequenceID  int       `json:"sequence_id"`
			State       string    `json:"state"`
			CompletedAt time.Time `json:"completed_at"`
		} `json:"results"`
	}
	if err := get("/issues/?per_page=100&order_by=-updated_at", &issues); err != nil {
		return nil, err
	}
	since := time.Now().AddDate(0, 0, -days)
	var out []Scenario
	for _, i := range issues.Results {
		if i.State != done || i.CompletedAt.Before(since) || skipFeature(i.Name) {
			continue
		}
		out = append(out, Scenario{
			Name: fmt.Sprintf("Yangi funksiya ONDEXECOSY-%d", i.SequenceID),
			Goal: fmt.Sprintf("Yaqinda qo'shilgan funksiya: %q. Uni tegishli ilovada (open_app bilan) top va foydalanuvchi "+
				"kabi to'liq sinab ko'r: asosiy holat, bo'sh/noto'g'ri qiymat, orqaga qaytish. Topilmasa yoki ishlamasa report_bug. "+
				"Foydalanuvchi ko'rmaydigan ichki ish bo'lsa (server, CI, monitoring), tekshirish mumkin emasligini aytib done(passed=true).", i.Name),
		})
	}
	return out, nil
}

// skipFeature — foydalanuvchi interfeysiga aloqasi yo'q vazifalar.
func skipFeature(name string) bool {
	l := strings.ToLower(name)
	for _, s := range []string{"[prod xato]", "[shaddiy qa]", "ci:", "ci)", "(ci", "deploy", "backup", "zaxira", "monitoring", "planesync",
		"migratsiya", "postgres", "mongo", "redis", "caddy", "docker"} {
		if strings.Contains(l, s) {
			return true
		}
	}
	return false
}
