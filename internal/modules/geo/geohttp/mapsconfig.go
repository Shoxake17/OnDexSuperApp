package geohttp

import (
	"context"
	"errors"
	"log/slog"
	"math"
	"net/http"
	"os"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"chustapp/internal/kit/httpx"
	"chustapp/internal/modules/assistant/voice"
	"chustapp/internal/modules/geo/mapprovider"
	"chustapp/internal/modules/geo/ondexmap"
	"chustapp/internal/modules/identity/users"
	"chustapp/internal/modules/orders/tracking"
)

// `GOOGLE_MAP` bayrog'i: hamma xarita funksiyasi (manzil qidirish, manzil
// aniqlash, yo'l) qaysi manbadan olinishi shu fayldagi mantiqqa tayanadi.
//
//	GOOGLE_MAP=true  → Google (standart)
//	GOOGLE_MAP=false → OnDexMap; u javob bermasa — Google'ga qaytish
//
// Qoida: OnDexMap rejimida ham foydalanuvchi XATO ko'rmasligi kerak. Shu
// sabab har bir OnDexMap chaqiruvi muvaffaqiyatsiz bo'lsa, o'sha so'rov
// Google zanjiriga o'tadi (agar Google kaliti bor bo'lsa).

const (
	// ondexPlacePrefix — OnDexMap taklifining `place_id` si. Koordinata va
	// manzil matni ID ichida turadi, shuning uchun `/geocode/place` ga
	// qo'shimcha so'rov yoki server holati kerak emas:
	// ondex:<lat>,<lng>:<matn>
	OndexPlacePrefix = "ondex:"

	// ondexSuggestLimit — qidiruv taklifi soni (Google Autocomplete ~5).
	ondexSuggestLimit = 8

	// maxPlaceTextRunes — `place_id` ichidagi manzil matni chegarasi (kiruvchi
	// ma'lumot, shuning uchun cheklanadi).
	MaxPlaceTextRunes = 200

	// Yo'lovchi tezligi: OnDexMap marshruti faqat avtomobil uchun (OSRM
	// driving), piyoda/velosiped vaqti masofadan hisoblanadi.
	walkSpeedMS = 4.0 / 3.6
	bikeSpeedMS = 15.0 / 3.6

	// Chust markazi — qidiruvda "yaqinroq" natijani oldinga chiqarish uchun.
	biasLat, biasLng = 41.0030, 71.2360

	// Manzil koordinatasi O'zbekiston ichida bo'lishi shart.
	uzMinLat, uzMaxLat = 37.0, 45.8
	uzMinLng, uzMaxLng = 55.5, 73.5

	// sourceOndexMap — DirectionsResult.Source: yo'l OnDexMap'dan kelgan.
	sourceOndexMap = "ondexmap"
)

// mapModeRedisKey — admin panel o'zgartirgan rejim shu kalitda saqlanadi,
// FAQAT server qayta ishga tushganda tiklash uchun (`loadMapModeOverride`).
// Oddiy so'rovlar Redis'ga umuman murojaat qilmaydi — xotiradagi qiymat
// (`mapModeOverride`) darhol ishlatiladi.
const mapModeRedisKey = "config:map_mode_override"

// effectiveMapMode — hozir AMALDA bo'lgan rejim: admin panel
// o'zgartirgan bo'lsa O'SHA, aks holda `Deps.MapMode` (`GOOGLE_MAP`
// muhit o'zgaruvchisi, ishga tushish payti standarti).
func (h *HTTP) effectiveMapMode() mapprovider.Mode {
	h.mapModeMu.RLock()
	defer h.mapModeMu.RUnlock()
	if h.mapModeOverride != nil {
		return *h.mapModeOverride
	}
	return h.MapMode
}

// setMapModeOverride — admin panel rejimni o'zgartirganda chaqiriladi.
// Xotiradagi qiymat DARHOL yangilanadi — keyingi so'rovdan boshlab
// butun server shu rejimda ishlaydi, qayta ishga tushirish shart emas.
func (h *HTTP) setMapModeOverride(mode mapprovider.Mode) {
	h.mapModeMu.Lock()
	h.mapModeOverride = &mode
	h.mapModeMu.Unlock()
}

// loadMapModeOverride — server ishga tushganda Redis'dan oldingi
// admin tanlovini tiklaydi. Topilmasa (hali hech kim o'zgartirmagan
// yoki Redis ulanmagan) — `Deps.MapMode` standart sifatida qoladi,
// bu XATO emas.
func (h *HTTP) LoadMapModeOverride(ctx context.Context) {
	var mode mapprovider.Mode
	if h.Cache.GetJSON(ctx, mapModeRedisKey, &mode) && mode.Valid() {
		h.mapModeOverride = &mode
	}
}

// useOndexMap — OnDexMap rejimi yoqilgan VA mijoz sozlangan.
func (h *HTTP) useOndexMap() bool {
	return h.effectiveMapMode() == mapprovider.OndexMap && h.OndexMap != nil
}

// mapProvider — ilovalarga aytiladigan faol manba.
func (h *HTTP) mapProvider() mapprovider.Mode {
	if h.useOndexMap() {
		return mapprovider.OndexMap
	}
	return mapprovider.Google
}

func (h *HTTP) ondexMapBase() string {
	base := strings.TrimRight(strings.TrimSpace(h.OndexMapBase), "/")
	if base == "" {
		return ondexmap.DefaultBase
	}
	return base
}

// handleGetMapModeConfig — GET /admin/config/map-mode: admin panel
// "OnDex Map" bo'limidagi almashtirgich (toggle) joriy holatni shu
// yerdan oladi.
func (h *HTTP) handleGetMapModeConfig(w http.ResponseWriter, _ *http.Request) {
	httpx.WriteJSON(w, http.StatusOK, map[string]any{
		"mode":                string(h.effectiveMapMode()),
		"ondexmap_configured": h.OndexMap != nil,
	})
}

// handleSetMapModeConfig — POST /admin/config/map-mode {"mode":"google"|
// "ondexmap"}: almashtirgich bosilganda. Natija XOTIRADA DARHOL
// qo'llanadi (keyingi so'rovdan — serverni qayta ishga tushirish
// shart emas), Redis'ga esa faqat qayta ishga tushganda tiklash
// uchun yoziladi.
//
// ┌─ REDIS YO'Q BO'LSA — OCHIQ XATO, SOXTA "OK" EMAS ──────────────────┐
// Xotiradagi o'zgarish baribir qo'llanadi (joriy server jarayoni
// uchun ishlaydi), lekin admin buni BILISHI kerak: server qayta ishga
// tushsa tanlov yo'qoladi. Shuning uchun Redis yo'q bo'lsa jim
// qolinmaydi — javobga ogohlantirish qo'shiladi.
// └──────────────────────────────────────────────────────────────────┘
func (h *HTTP) handleSetMapModeConfig(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Mode string `json:"mode"`
	}
	if !httpx.DecodeJSON(w, r, &req) {
		return
	}
	mode := mapprovider.Mode(req.Mode)
	if !mode.Valid() {
		httpx.Error(w, http.StatusBadRequest,
			errors.New(`mode "google" yoki "ondexmap" bo'lishi kerak`))
		return
	}
	h.setMapModeOverride(mode)
	resp := map[string]any{
		"mode":                string(h.effectiveMapMode()),
		"ondexmap_configured": h.OndexMap != nil,
	}
	if h.Cache == nil {
		resp["warning"] = "Redis ulanmagan — tanlov faqat shu server jarayoni " +
			"ishlab turgunicha amal qiladi, qayta ishga tushirilsa standart qiymatga qaytadi"
	} else {
		h.Cache.SetJSON(r.Context(), mapModeRedisKey, mode, 0)
	}
	slog.Info("xarita manbasi o'zgartirildi", "rejim", mode, "by", users.ClaimsFrom(r).Subject)
	httpx.WriteJSON(w, http.StatusOK, resp)
}

// logOndexFallback — OnDexMap YIQILGANDA (ma'lumot yo'qligida emas) Google'ga
// o'tilganini yozadi: bu log "OnDexMap sog'lommi?" degan savolga javob beradi.
func logOndexFallback(surface string, err error) {
	if errors.Is(err, ondexmap.ErrUnavailable) {
		slog.Warn("ondexmap_fallback", "manba", surface, "xato", err)
	}
}

// handleMapsConfig — GET /config/maps: ilovalar qaysi xarita manbasini
// ishlatishini va kerakli kalit/manzillarni shu yerdan oladi.
//
// `maps_api_key` ESKI mijozlar uchun joyida qoldi. Kalit bo'lmasa va rejim
// Google bo'lsa — ilgarigidek 503. OnDexMap rejimida kalit bo'lmasligi
// xato emas (Google faqat zaxira).
func (h *HTTP) handleMapsConfig(w http.ResponseWriter, _ *http.Request) {
	key := os.Getenv("GOOGLE_MAPS_API_KEY")
	provider := h.mapProvider()
	if key == "" && provider == mapprovider.Google {
		httpx.Unavailable(w, "xarita kaliti sozlanmagan (.env: GOOGLE_MAPS_API_KEY)")
		return
	}
	body := map[string]any{
		"provider":         string(provider),
		"google_available": key != "",
	}
	if key != "" {
		body["maps_api_key"] = key
	}
	if h.OndexMap != nil {
		base := h.ondexMapBase()
		body["ondexmap"] = map[string]string{
			"api_base":  base,
			"style_url": base + "/tiles/style.json",
		}
	}
	httpx.WriteJSON(w, http.StatusOK, body)
}

// handleMapsFallback — POST /config/maps/fallback: ilova OnDexMap'dan xato
// olib Google'ga o'tganini xabar qiladi (log, 204). Ilova tomonidagi
// qulashlar serverga boshqacha ko'rinmaydi, shuning uchun shu yo'l bilan
// kuzatamiz.
func (h *HTTP) handleMapsFallback(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Surface string `json:"surface"`
		Reason  string `json:"reason"`
	}
	if !httpx.DecodeJSON(w, r, &in) {
		return
	}
	surface := in.Surface
	switch surface {
	case "address", "tracking", "courier", "admin", "web":
	default:
		surface = "other"
	}
	slog.Warn("ondexmap_client_fallback",
		"manba", surface, "sabab", CleanLogText(in.Reason, 160),
		"ref", users.ClaimsFrom(r).Subject)
	w.WriteHeader(http.StatusNoContent)
}

// cleanLogText — mijoz yuborgan matnni logga xavfsiz qiladi: nazorat
// belgilari (log qatorini buzadigan) olib tashlanadi va uzunlik cheklanadi.
func CleanLogText(s string, maxRunes int) string {
	var b strings.Builder
	n := 0
	for _, r := range s {
		if unicode.IsControl(r) || r == utf8.RuneError {
			continue
		}
		if n >= maxRunes {
			break
		}
		b.WriteRune(r)
		n++
	}
	return b.String()
}

// ondexReverse — koordinata → manzil (OnDexMap). `ok=false`: javob yo'q yoki
// OnDexMap ishlamayapti — chaqiruvchi Google zanjiriga o'tadi.
func (h *HTTP) ondexReverse(ctx context.Context, lat, lng float64) (string, bool) {
	if !h.useOndexMap() {
		return "", false
	}
	p, err := h.OndexMap.Resolve(ctx, lat, lng)
	if err != nil {
		logOndexFallback("reverse", err)
		return "", false
	}
	return strings.TrimSpace(p.Text), true
}

// ondexSuggestions — manzil qidiruvi takliflari (OnDexMap). `ok=false` —
// OnDexMap ishlamayapti (Google'ga o'tiladi). Natija bo'sh bo'lishi mumkin
// va bu XATO emas: "topilmadi".
func (h *HTTP) ondexSuggestions(ctx context.Context, input string) ([]map[string]string, bool) {
	if !h.useOndexMap() {
		return nil, false
	}
	matches, err := h.OndexMap.Search(ctx, input,
		&ondexmap.Point{Lat: biasLat, Lng: biasLng}, ondexSuggestLimit)
	if err != nil {
		logOndexFallback("autocomplete", err)
		return nil, false
	}
	out := make([]map[string]string, 0, len(matches))
	for _, m := range matches {
		lat, lng, ok := m.Center()
		if !ok || !inUzbekistan(lat, lng) || strings.TrimSpace(m.Name) == "" {
			continue
		}
		desc := strings.TrimSpace(m.Name)
		if near := strings.TrimSpace(m.Near); near != "" && near != desc {
			desc += ", " + near
		}
		out = append(out, map[string]string{
			"description": desc,
			"place_id":    makeOndexPlaceID(lat, lng, desc),
		})
	}
	return out, true
}

func inUzbekistan(lat, lng float64) bool {
	return lat >= uzMinLat && lat <= uzMaxLat && lng >= uzMinLng && lng <= uzMaxLng
}

func makeOndexPlaceID(lat, lng float64, text string) string {
	return OndexPlacePrefix +
		strconv.FormatFloat(lat, 'f', 6, 64) + "," +
		strconv.FormatFloat(lng, 'f', 6, 64) + ":" +
		CleanLogText(text, MaxPlaceTextRunes)
}

// parseOndexPlaceID — `ondex:<lat>,<lng>:<matn>` ni ochadi. place_id —
// KIRUVCHI ma'lumot: koordinata sonli va O'zbekiston ichida bo'lishi shart.
func parseOndexPlaceID(id string) (lat, lng float64, text string, ok bool) {
	rest, found := strings.CutPrefix(id, OndexPlacePrefix)
	if !found {
		return 0, 0, "", false
	}
	// Matn oxirida va ichida ':' bo'lishi mumkin — faqat birinchisini kesamiz.
	coords, text, found := strings.Cut(rest, ":")
	if !found {
		return 0, 0, "", false
	}
	latS, lngS, found := strings.Cut(coords, ",")
	if !found {
		return 0, 0, "", false
	}
	lat, errLat := strconv.ParseFloat(latS, 64)
	lng, errLng := strconv.ParseFloat(lngS, 64)
	if errLat != nil || errLng != nil || math.IsNaN(lat) || math.IsNaN(lng) || !inUzbekistan(lat, lng) {
		return 0, 0, "", false
	}
	text = CleanLogText(text, MaxPlaceTextRunes)
	if text == "" {
		return 0, 0, "", false
	}
	return lat, lng, text, true
}

// directionsOndexThenGoogle — OnDexMap yo'li; xato bo'lsa Google.
func (h *HTTP) directionsOndexThenGoogle(ctx context.Context, from, to tracking.Point, mode string) (DirectionsResult, error) {
	res, err := ondexDirections(ctx, h.OndexMap, from, to, mode)
	if err == nil {
		return res, nil
	}
	logOndexFallback("route", err)
	if os.Getenv("GOOGLE_GEOCODING_API_KEY") == "" {
		// Zaxira ham yo'q: Google'ning "kalit yo'q" xatosi o'rniga haqiqiy
		// sababni qaytaramiz.
		if errors.Is(err, ondexmap.ErrNotCovered) {
			return DirectionsResult{}, ErrNoRoute
		}
		return DirectionsResult{}, err
	}
	return googleDirections(ctx, from, to, mode)
}

// osrmSteps — OSRM manevrlaridan aytiladiganlari. Aytilmaydigan bosqich
// (ko'cha nomi almashishi, to'g'ri davom etish) masofasi oldingi aytiladigan
// manevrga qo'shiladi: "keyingi burilishgacha" masofa to'g'ri qoladi.
func osrmSteps(in []ondexmap.Step) []RouteStep {
	out := make([]RouteStep, 0, len(in))
	for _, s := range in {
		m := voice.ManeuverFromOSRM(s.Type, s.Modifier)
		if m == "" {
			if len(out) > 0 {
				out[len(out)-1].DistanceMeters += int(math.Round(s.DistanceM))
			}
			continue
		}
		exit := 0
		if m == voice.Roundabout {
			exit = s.Exit
		}
		out = append(out, RouteStep{
			Maneuver: string(m), Lat: s.Lat, Lng: s.Lng,
			DistanceMeters: int(math.Round(s.DistanceM)), Name: s.Name, Exit: exit,
		})
	}
	return out
}

// ondexDirections — OnDexMap `/v1/route` ni `DirectionsResult` ga aylantiradi.
//
// OnDexMap marshruti faqat avtomobil (OSRM driving) uchun: piyoda va
// velosiped vaqti masofadan hisoblanadi. Burilishlar (ovozli yo'l ko'rsatish)
// OSRM `steps` dan; eski OnDexMap ularni bermasa chiziq shaklidan
// (`SynthesizeSteps`).
func ondexDirections(ctx context.Context, api ondexmap.API, from, to tracking.Point, mode string) (DirectionsResult, error) {
	r, err := api.Route(ctx,
		ondexmap.Point{Lat: from.Lat, Lng: from.Lng},
		ondexmap.Point{Lat: to.Lat, Lng: to.Lng})
	if err != nil {
		return DirectionsResult{}, err
	}
	pts := make([]tracking.Point, len(r.Points))
	for i, p := range r.Points {
		pts[i] = tracking.Point{Lat: p.Lat, Lng: p.Lng}
	}
	dur := r.DurationS
	switch mode {
	case "walking":
		dur = r.DistanceM / walkSpeedMS
	case "bicycling":
		dur = r.DistanceM / bikeSpeedMS
	}
	// OSRM'ning haqiqiy manevrlari; eski OnDexMap bermasa - chiziq shaklidan.
	steps := osrmSteps(r.Steps)
	if len(r.Steps) == 0 {
		steps = SynthesizeSteps(pts)
	}
	if len(steps) > maxRouteSteps {
		steps = steps[:maxRouteSteps]
	}
	return DirectionsResult{
		Points:          pts,
		DistanceMeters:  int(math.Round(r.DistanceM)),
		DurationSeconds: int(math.Round(dur)),
		Steps:           steps,
		Source:          sourceOndexMap,
	}, nil
}
