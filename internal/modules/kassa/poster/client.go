// Package poster — Poster POS API (v3) klienti.
//
// Hujjat: https://dev.joinposter.com/en/docs/v3/web (2026-12-12 da o'qilgan).
// Token so'rov satrida `?token=<akkaunt>:<xesh>` bo'lib uzatiladi - Poster
// API shunday ishlaydi. Shu sabab URL HECH QACHON logga yozilmaydi: xato
// matnlarida faqat metod nomi bor.
//
// Pul - "minor units" (UZS uchun tiyin), ya'ni OnDex PriceTiyin bilan bir xil.
package poster

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// DefaultBaseURL — Poster API manzili.
const DefaultBaseURL = "https://joinposter.com/api"

// PhotoBaseURL — `photo` maydoni nisbiy yo'l ("/upload/...").
const PhotoBaseURL = "https://joinposter.com"

// maxBody — javob hajmi chegarasi (katta menyu ham sig'adi, cheksiz emas).
const maxBody = 16 << 20

var (
	// ErrAuth — token rad etildi.
	ErrAuth = errors.New("poster: token rad etildi")
	// ErrUpstream — tarmoq yoki 5xx.
	ErrUpstream = errors.New("poster: javob yo'q")
)

// APIError — Poster `{"error": ...}` qaytardi.
type APIError struct {
	Method  string
	Code    int
	Message string
}

func (e *APIError) Error() string {
	return fmt.Sprintf("poster %s: xato %d: %s", e.Method, e.Code, e.Message)
}

// Client — bitta akkaunt (token) uchun klient.
type Client struct {
	BaseURL string
	Token   string
	HTTP    *http.Client
}

// New — standart sozlamalar bilan klient.
func New(baseURL, token string) *Client {
	if baseURL == "" {
		baseURL = DefaultBaseURL
	}
	return &Client{BaseURL: strings.TrimRight(baseURL, "/"), Token: token,
		HTTP: &http.Client{Timeout: 20 * time.Second}}
}

// Account — tokenning akkaunt qismi ("123456:abc" -> "123456").
func Account(token string) string {
	if i := strings.IndexByte(token, ':'); i > 0 {
		return token[:i]
	}
	return ""
}

// ValidToken — format tekshiruvi: "<raqam>:<hex>" (tarmoqqa chiqmasdan).
func ValidToken(token string) bool {
	acc := Account(token)
	if acc == "" || len(token) > 200 {
		return false
	}
	if _, err := strconv.ParseUint(acc, 10, 64); err != nil {
		return false
	}
	h := token[len(acc)+1:]
	if len(h) < 16 {
		return false
	}
	for _, c := range h {
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F') {
			return false
		}
	}
	return true
}

func (c *Client) get(ctx context.Context, method string, q url.Values, out any) error {
	return c.do(ctx, http.MethodGet, method, q, nil, out)
}

// post — JSON tanali so'rov (Poster API application/json qabul qiladi).
func (c *Client) post(ctx context.Context, method string, body, out any) error {
	b, err := json.Marshal(body)
	if err != nil {
		return fmt.Errorf("poster %s: %w", method, err)
	}
	return c.do(ctx, http.MethodPost, method, nil, b, out)
}

// postForm — forma tanali so'rov (transactions.* metodlari JSON tanani
// o'qimaydi: "processing_status is undefined", 2026-12-13 prod).
func (c *Client) postForm(ctx context.Context, method string, form url.Values, out any) error {
	return c.doType(ctx, http.MethodPost, method, nil, []byte(form.Encode()), "application/x-www-form-urlencoded", out)
}

func (c *Client) do(ctx context.Context, httpMethod, method string, q url.Values, reqBody []byte, out any) error {
	return c.doType(ctx, httpMethod, method, q, reqBody, "application/json", out)
}

func (c *Client) doType(ctx context.Context, httpMethod, method string, q url.Values, reqBody []byte, contentType string, out any) error {
	if q == nil {
		q = url.Values{}
	}
	q.Set("token", c.Token)
	var rd io.Reader
	if reqBody != nil {
		rd = bytes.NewReader(reqBody)
	}
	req, err := http.NewRequestWithContext(ctx, httpMethod, c.BaseURL+"/"+method+"?"+q.Encode(), rd)
	if err != nil {
		return fmt.Errorf("poster %s: %w", method, err)
	}
	if reqBody != nil {
		req.Header.Set("Content-Type", contentType)
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		// *url.Error ichida URL (token bilan) bor - uni tashlab yuboramiz.
		return fmt.Errorf("%w: %s", ErrUpstream, method)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxBody))
	if err != nil {
		return fmt.Errorf("%w: %s: o'qib bo'lmadi", ErrUpstream, method)
	}
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return ErrAuth
	}
	if resp.StatusCode >= 500 {
		return fmt.Errorf("%w: %s: HTTP %d", ErrUpstream, method, resp.StatusCode)
	}
	var env struct {
		Response json.RawMessage `json:"response"`
		Error    json.RawMessage `json:"error"`
	}
	if err := json.Unmarshal(body, &env); err != nil {
		return fmt.Errorf("%w: %s: JSON emas", ErrUpstream, method)
	}
	if len(env.Error) > 0 && string(env.Error) != "null" {
		return parseError(method, env.Error, body)
	}
	if resp.StatusCode >= 400 {
		return &APIError{Method: method, Code: resp.StatusCode, Message: "HTTP xato"}
	}
	if out == nil {
		return nil
	}
	if err := json.Unmarshal(env.Response, out); err != nil {
		return fmt.Errorf("%w: %s: javob tuzilishi kutilmagan", ErrUpstream, method)
	}
	return nil
}

// parseError — Poster xatosi: `"error": 10` yoki `"error": {"code":10,"message":".."}`
// va ba'zan yonida `"message"`. Token xatolari (kod 10/20 yoki matnda
// "token") ErrAuth ga aylanadi.
func parseError(method string, raw json.RawMessage, body []byte) error {
	e := &APIError{Method: method}
	var obj struct {
		Code    json.Number `json:"code"`
		Message string      `json:"message"`
	}
	if json.Unmarshal(raw, &obj) == nil && (obj.Code != "" || obj.Message != "") {
		n, _ := obj.Code.Int64()
		e.Code, e.Message = int(n), obj.Message
	} else {
		var n json.Number
		if json.Unmarshal(raw, &n) == nil {
			v, _ := n.Int64()
			e.Code = int(v)
		}
		var top struct {
			Message string `json:"message"`
		}
		_ = json.Unmarshal(body, &top)
		e.Message = top.Message
	}
	if strings.Contains(strings.ToLower(e.Message), "token") {
		return fmt.Errorf("%w (%s)", ErrAuth, e.Message)
	}
	return e
}

// Spot — filial (location).
type Spot struct {
	ID   string `json:"spot_id"`
	Name string `json:"spot_name"`
}

// Promotion — clients.getPromotions elementi (faqat ko'rsatish uchun).
type Promotion struct {
	ID        flexString `json:"promotion_id"`
	Name      string     `json:"name"`
	DateStart string     `json:"date_start"`
	DateEnd   string     `json:"date_end"`
	AutoApply flexString `json:"auto_apply"`
	// Params — shartlar va natija (promo.go: ParseParams). Xom: bitta buzuq
	// aksiya butun ro'yxatni (panel ko'rinishini) yiqitmasin.
	Params json.RawMessage `json:"params"`
}

// Promotions — clients.getPromotions.
func (c *Client) Promotions(ctx context.Context) ([]Promotion, error) {
	var out []Promotion
	if err := c.get(ctx, "clients.getPromotions", nil, &out); err != nil {
		return nil, err
	}
	return out, nil
}

// Spots — access.getSpots. Tokenni tekshirish uchun ham ishlatiladi.
func (c *Client) Spots(ctx context.Context) ([]Spot, error) {
	var out []Spot
	if err := c.get(ctx, "access.getSpots", nil, &out); err != nil {
		return nil, err
	}
	return out, nil
}

// flexString — Poster raqamlarni ba'zan "123", ba'zan 123 qilib beradi.
type flexString string

// FlexString — tashqaridan (kassa paketi) yasash uchun.
type FlexString = flexString

func (f *flexString) UnmarshalJSON(b []byte) error {
	s := strings.TrimSpace(string(b))
	if s == "null" {
		*f = ""
		return nil
	}
	if strings.HasPrefix(s, `"`) {
		var v string
		if err := json.Unmarshal(b, &v); err != nil {
			return err
		}
		*f = flexString(v)
		return nil
	}
	*f = flexString(s)
	return nil
}

// SpotPrice — mahsulotning filialdagi narxi va ko'rinishi.
type SpotPrice struct {
	SpotID  flexString `json:"spot_id"`
	Price   flexString `json:"price"`
	Visible flexString `json:"visible"`
}

// Product — menu.getProducts elementi (bizga kerakli maydonlar).
type Product struct {
	ID           flexString `json:"product_id"`
	Name         string     `json:"product_name"`
	CategoryName string     `json:"category_name"`
	CategoryID   flexString `json:"menu_category_id"`
	Photo        string     `json:"photo"`
	PhotoOrigin  string     `json:"photo_origin"`
	Hidden       flexString `json:"hidden"`
	Type         flexString `json:"type"`
	// IngredientID — tovar (type 3) ombordagi ID'si (qoldiq shu bo'yicha).
	IngredientID flexString  `json:"ingredient_id"`
	Spots        []SpotPrice `json:"spots"`
	// Price — ba'zi mahsulotlarda filial -> narx xaritasi ham keladi.
	Price map[string]flexString `json:"price"`
	// Workshop — stansiya (sex) ID'si; tahrirda saqlanadi (kafe akkauntida majburiy).
	Workshop flexString `json:"workshop"`
	// Modifications — mahsulot variantlari (o'lcham/hajm): har birining o'z
	// narxi bor; buyurtmada modificatorId bilan yuboriladi.
	Modifications []Modification `json:"modifications"`
	// GroupModifications — taom qo'shimchalari guruhlari (ONDEXECOSY-683).
	GroupModifications []DishModGroup `json:"group_modifications"`
	// Ingredients — tex.karta tarkibi (ONDEXECOSY-693).
	Ingredients TechIngredients `json:"ingredients"`
}

// DishModGroup — taom qo'shimchalari guruhi.
type DishModGroup struct {
	ID            flexString `json:"dish_modification_group_id"`
	Name          string     `json:"name"`
	NumMin        flexString `json:"num_min"`
	NumMax        flexString `json:"num_max"`
	Deleted       flexString `json:"is_deleted"`
	Modifications []DishMod  `json:"modifications"`
}

// DishMod — qo'shimcha; narx HISOB VALYUTASIDA (hujjat: "price":99.99).
type DishMod struct {
	ID    flexString `json:"dish_modification_id"`
	Name  string     `json:"name"`
	Price flexString `json:"price"`
}

// PriceTiyin — qo'shimcha narxi tiyinda.
func (d DishMod) PriceTiyin() int64 {
	f, err := strconv.ParseFloat(string(d.Price), 64)
	if err != nil || f < 0 {
		return 0
	}
	return int64(math.Round(f * 100))
}

// Min/Max — tanlov chegarasi (raqam emas - 0).
func (g DishModGroup) Min() int { return atoi(g.NumMin) }
func (g DishModGroup) Max() int { return atoi(g.NumMax) }

// Modification — mahsulot varianti (menu.getProducts "modifications").
type Modification struct {
	ID    flexString  `json:"modificator_id"`
	Name  string      `json:"modificator_name"`
	Spots []SpotPrice `json:"spots"`
}

// PriceAt — variantning filialdagi narxi (tiyin) va ko'rinishi.
func (m Modification) PriceAt(spotID string) (int64, bool, bool) {
	return Product{Spots: m.Spots}.PriceAt(spotID)
}

// VariantSep — variantli tashqi ID ajratuvchisi: "mahsulot:variant".
const VariantSep = ":"

// SplitExternal — "6:147" -> ("6", 147); variantsiz "6" -> ("6", 0).
func SplitExternal(ext string) (string, int) {
	base, mod, ok := strings.Cut(ext, VariantSep)
	if !ok {
		return ext, 0
	}
	n, err := strconv.Atoi(mod)
	if err != nil || n <= 0 {
		return base, 0
	}
	return base, n
}

// TechIngredient — tex.karta tarkibidagi element (menu.getProducts "ingredients").
type TechIngredient struct {
	IngredientID flexString `json:"ingredient_id"`
	// Type — 1 ingredient, 2 yarim tayyor mahsulot (polufabrikat).
	Type flexString `json:"structure_type"`
}

// TechIngredients — massiv bo'lmasa (null, {} va h.k.) bo'sh: bitta g'alati
// tex.karta butun menyu importini yiqitmasin.
type TechIngredients []TechIngredient

func (t *TechIngredients) UnmarshalJSON(b []byte) error {
	var v []TechIngredient
	b = bytes.TrimSpace(b)
	if len(b) == 0 || b[0] != '[' || json.Unmarshal(b, &v) != nil {
		v = nil
	}
	*t = v
	return nil
}

// Ombor qoldig'i turlari (storage.getStorageLeftovers "ingredients_type").
const (
	StockIngredient = "1"
	StockProduct    = "2"
)

// StockKey — qoldiq xaritasi kaliti: "tur:id" (ingredient va tovar ID'lari
// to'qnashsa ham adashmaslik uchun).
func StockKey(kind, id string) string { return kind + ":" + id }

func validID(id string) bool { return id != "" && id != "0" }

// StockID — tovar (type 3) bo'lsa ombor kaliti, aks holda "".
func (p Product) StockID() string {
	id := strings.TrimSpace(string(p.IngredientID))
	if string(p.Type) != "3" || !validID(id) {
		return ""
	}
	return StockKey(StockProduct, id)
}

// TechStockIDs — tex.karta (type 2) ingredientlarining ombor kalitlari
// (ONDEXECOSY-693). Polufabrikat o'tkazib yuboriladi: uning qoldig'i
// ishlab chiqarilgandagina yuritiladi va odatda bo'sh.
func (p Product) TechStockIDs() []string {
	if string(p.Type) != "2" {
		return nil
	}
	var out []string
	for _, in := range p.Ingredients {
		id := strings.TrimSpace(string(in.IngredientID))
		if string(in.Type) == "1" && validID(id) {
			out = append(out, StockKey(StockIngredient, id))
		}
	}
	return out
}

// Leftovers — storage.getStorageLeftovers (hamma turlar, nol qoldiqlar
// bilan): StockKey -> barcha omborlardagi jami qoldiq. Hujjat: type=1 -
// ingredient, 2 - tovar; filtr qo'yilmaydi, tur javobdagi ingredients_type'dan.
func (c *Client) Leftovers(ctx context.Context) (map[string]float64, error) {
	var rows []struct {
		IngredientID flexString `json:"ingredient_id"`
		Left         flexString `json:"ingredient_left"`
		Kind         flexString `json:"ingredients_type"`
	}
	q := url.Values{"zero_leftovers": {"true"}}
	if err := c.get(ctx, "storage.getStorageLeftovers", q, &rows); err != nil {
		return nil, err
	}
	out := make(map[string]float64, len(rows))
	for _, r := range rows {
		v, err := strconv.ParseFloat(strings.TrimSpace(string(r.Left)), 64)
		kind := strings.TrimSpace(string(r.Kind))
		if err != nil || !validID(string(r.IngredientID)) || (kind != StockIngredient && kind != StockProduct) {
			continue
		}
		out[StockKey(kind, string(r.IngredientID))] = v
	}
	return out, nil
}

// Products — menu.getProducts (taomlar va mahsulotlar).
func (c *Client) Products(ctx context.Context) ([]Product, error) {
	var out []Product
	if err := c.get(ctx, "menu.getProducts", nil, &out); err != nil {
		return nil, err
	}
	return out, nil
}

// PriceAt — filialdagi narx (tiyin) va ko'rinish. Narx topilmasa ok=false.
func (p Product) PriceAt(spotID string) (tiyin int64, visible bool, ok bool) {
	for _, s := range p.Spots {
		if string(s.SpotID) == spotID {
			v, err := strconv.ParseInt(string(s.Price), 10, 64)
			if err != nil {
				return 0, false, false
			}
			return v, string(s.Visible) != "0", true
		}
	}
	if raw, has := p.Price[spotID]; has {
		v, err := strconv.ParseInt(string(raw), 10, 64)
		if err != nil {
			return 0, false, false
		}
		return v, true, true
	}
	return 0, false, false
}

// PhotoURL — to'liq rasm manzili ("" - rasm yo'q).
func (p Product) PhotoURL() string {
	ph := p.PhotoOrigin
	if ph == "" {
		ph = p.Photo
	}
	if ph == "" {
		return ""
	}
	if strings.HasPrefix(ph, "https://") {
		return ph
	}
	if strings.HasPrefix(ph, "/") {
		return PhotoBaseURL + ph
	}
	return ""
}

// ── Onlayn buyurtmalar (incomingOrders) ────────────────────────────────
// Hujjat: dev.joinposter.com/docs/v3/web/incomingOrders (2026-12-13 da o'qilgan).
// Pul - tiyinda (delivery_price, products[].price, payment.sum).

// Service mode — buyurtma turi.
const (
	ServiceDineIn   = 1
	ServiceTakeaway = 2
	ServiceDelivery = 3
)

// Onlayn buyurtma holatlari.
const (
	IncomingNew      = 0
	IncomingAccepted = 1
	IncomingCanceled = 7
)

// IncomingProduct — buyurtma qatori.
type IncomingProduct struct {
	ProductID string `json:"product_id"`
	// ModificatorID — mahsulot varianti (0 - variantsiz).
	ModificatorID int `json:"modificator_id,omitempty"`
	Count         int `json:"count"`
	// Modification — taom qo'shimchalari, hujjatdagidek JSON matn:
	// [{"m":142,"a":1}] (MarshalModification). DishMods - shu ro'yxat.
	Modification string `json:"modification,omitempty"`
	DishMods     []int  `json:"-"`
	// Price — tiyinda. Berilsa Poster narxi o'rniga shu olinadi (mijoz
	// OnDex'da qancha to'lagan bo'lsa kassada ham shu).
	Price int64 `json:"price,omitempty"`
}

// ClientAddress — yetkazish manzili.
type ClientAddress struct {
	Address1 string  `json:"address1,omitempty"`
	Address2 string  `json:"address2,omitempty"`
	Comment  string  `json:"comment,omitempty"`
	Lat      float64 `json:"lat,omitempty"`
	Lng      float64 `json:"lng,omitempty"`
}

// Payment — oldindan to'lov (faqat to'langan bo'lsa yuboriladi).
type Payment struct {
	Type     int    `json:"type"`
	Sum      int64  `json:"sum"`
	Currency string `json:"currency"`
}

// IncomingOrderRequest — incomingOrders.createIncomingOrder tanasi.
type IncomingOrderRequest struct {
	SpotID        string            `json:"spot_id"`
	ClientID      int               `json:"client_id,omitempty"` // umumiy "OnDex" mijozi (clients.go)
	Phone         string            `json:"phone,omitempty"`
	FirstName     string            `json:"first_name,omitempty"`
	ClientAddress *ClientAddress    `json:"client_address,omitempty"`
	ServiceMode   int               `json:"service_mode"`
	DeliveryPrice int64             `json:"delivery_price,omitempty"`
	Comment       string            `json:"comment,omitempty"`
	Products      []IncomingProduct `json:"products"`
	Payment       *Payment          `json:"payment,omitempty"`
}

// IncomingOrder — Poster'dagi onlayn buyurtma (bizga kerakli maydonlar).
type IncomingOrder struct {
	ID            flexString `json:"incoming_order_id"`
	Status        flexString `json:"status"`
	Comment       string     `json:"comment"`
	TransactionID flexString `json:"transaction_id"`
}

// StatusCode — holat raqami (noma'lum bo'lsa -1).
func (o IncomingOrder) StatusCode() int {
	n, err := strconv.Atoi(string(o.Status))
	if err != nil {
		return -1
	}
	return n
}

// OrderID — Poster buyurtma ID'si.
func (o IncomingOrder) OrderID() string { return string(o.ID) }

// CreateIncomingOrder — Poster'da onlayn buyurtma yaratadi.
func (c *Client) CreateIncomingOrder(ctx context.Context, req IncomingOrderRequest) (*IncomingOrder, error) {
	var out IncomingOrder
	if err := c.post(ctx, "incomingOrders.createIncomingOrder", req, &out); err != nil {
		return nil, err
	}
	if out.OrderID() == "" {
		return nil, fmt.Errorf("%w: incomingOrders.createIncomingOrder: ID yo'q", ErrUpstream)
	}
	return &out, nil
}

// IncomingOrders — [from, to] oralig'idagi onlayn buyurtmalar (holat
// kuzatuvi va "javob kelmay qolgan" yuborishni topish uchun).
func (c *Client) IncomingOrders(ctx context.Context, from, to time.Time) ([]IncomingOrder, error) {
	q := url.Values{}
	q.Set("date_from", from.Format("2006-01-02 15:04:05"))
	q.Set("date_to", to.Format("2006-01-02 15:04:05"))
	var out []IncomingOrder
	if err := c.get(ctx, "incomingOrders.getIncomingOrders", q, &out); err != nil {
		return nil, err
	}
	return out, nil
}

// IncomingOrder — bitta onlayn buyurtma (ro'yxatda chiqmay qolganda holatini bilish uchun).
func (c *Client) IncomingOrder(ctx context.Context, id string) (*IncomingOrder, error) {
	q := url.Values{}
	q.Set("incoming_order_id", id)
	var out IncomingOrder
	if err := c.get(ctx, "incomingOrders.getIncomingOrder", q, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// ── Cheklar (dash / transactions) ──────────────────────────────────────
// Hujjat: dev.joinposter.com/docs/v3/web/dash/getTransaction va
// transactions/updateTransaction (2026-12-13 da o'qilgan).

// Chek holatlari (status).
const (
	CheckOpen    = 1
	CheckClosed  = 2
	CheckRemoved = 3
)

// Chek bosqichlari (processing_status).
const (
	StageOpen      = 10
	StagePreparing = 20
	StageReady     = 30
	StageEnRoute   = 40
	StageDelivered = 50
	StageClosed    = 60
	StageDeleted   = 70
)

// Transaction — chek (bizga kerakli maydonlar).
type Transaction struct {
	ID               flexString `json:"transaction_id"`
	Status           flexString `json:"status"`
	ProcessingStatus flexString `json:"processing_status"`
	Comment          string     `json:"transaction_comment"`
	// Sum — chek summasi TIYINDA ("cents", dash.getTransaction hujjati).
	Sum flexString `json:"sum"`
}

// SumTiyin — chek summasi tiyinda (0 - noma'lum).
func (t Transaction) SumTiyin() int64 {
	n, err := strconv.ParseInt(string(t.Sum), 10, 64)
	if err != nil {
		return 0
	}
	return n
}

// CloseRequest — transactions.closeTransaction. Summalar TIYINDA beriladi;
// Poster'ga hisob valyutasida (so'm, 2 xona) yuboriladi - hujjat misolida
// payed_cash 1000 va acquirer amount 1660.11.
type CloseRequest struct {
	SpotID, TabletID, TransactionID string
	CashTiyin, CardTiyin            int64
}

func somString(tiyin int64) string {
	return strconv.FormatInt(tiyin/100, 10) + "." + fmt.Sprintf("%02d", tiyin%100)
}

// CloseTransaction — chekni to'lov bilan yopadi.
func (c *Client) CloseTransaction(ctx context.Context, r CloseRequest) error {
	if r.TransactionID == "" || r.CashTiyin < 0 || r.CardTiyin < 0 {
		return errors.New("poster: closeTransaction so'rovi noto'g'ri")
	}
	form := url.Values{}
	form.Set("spot_id", r.SpotID)
	form.Set("spot_tablet_id", r.TabletID)
	form.Set("transaction_id", r.TransactionID)
	form.Set("payed_cash", somString(r.CashTiyin))
	form.Set("payed_card", somString(r.CardTiyin))
	var out struct {
		ErrCode json.Number `json:"err_code"`
	}
	if err := c.postForm(ctx, "transactions.closeTransaction", form, &out); err != nil {
		return err
	}
	if code := out.ErrCode.String(); code != "" && code != "0" {
		return &APIError{Method: "transactions.closeTransaction", Message: "err_code " + code}
	}
	return nil
}

func atoi(f flexString) int {
	n, err := strconv.Atoi(string(f))
	if err != nil {
		return 0
	}
	return n
}

// StatusCode — 1 ochiq, 2 yopildi, 3 o'chirildi (0 noma'lum).
func (t Transaction) StatusCode() int { return atoi(t.Status) }

// Stage — processing_status (0 noma'lum).
func (t Transaction) Stage() int { return atoi(t.ProcessingStatus) }

// Transaction — dash.getTransaction (bitta chek).
func (c *Client) Transaction(ctx context.Context, id string) (*Transaction, error) {
	q := url.Values{}
	q.Set("transaction_id", id)
	q.Set("status", "0") // hamma holatdagi (ochiq/yopiq/o'chirilgan)
	var out []Transaction
	if err := c.get(ctx, "dash.getTransaction", q, &out); err != nil {
		return nil, err
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("%w: dash.getTransaction: chek topilmadi", ErrUpstream)
	}
	return &out[0], nil
}

// Tablet — kassa apparati.
type Tablet struct {
	ID     flexString `json:"tablet_id"`
	SpotID flexString `json:"spot_id"`
}

// TabletFor — filialning kassa apparati ID'si ("" - yo'q).
func (c *Client) TabletFor(ctx context.Context, spotID string) (string, error) {
	var out []Tablet
	if err := c.get(ctx, "access.getTablets", nil, &out); err != nil {
		return "", err
	}
	for _, t := range out {
		if string(t.SpotID) == spotID {
			return string(t.ID), nil
		}
	}
	return "", nil
}

// Employee — xodim (kuryerni topish uchun).
type Employee struct {
	ID       flexString `json:"user_id"`
	Name     string     `json:"name"`
	RoleName string     `json:"role_name"`
}

// Employees — access.getEmployees.
func (c *Client) Employees(ctx context.Context) ([]Employee, error) {
	var out []Employee
	if err := c.get(ctx, "access.getEmployees", nil, &out); err != nil {
		return nil, err
	}
	return out, nil
}

// CourierOf — kuryer xodim: lavozimi yoki ismida "kuryer"/"курьер"/"courier"
// bo'lgan birinchisi (ID bo'yicha eng kichigi). Topilmasa "".
func CourierOf(emps []Employee) string {
	best := 0
	for _, e := range emps {
		s := strings.ToLower(e.RoleName + " " + e.Name)
		if !strings.Contains(s, "kuryer") && !strings.Contains(s, "курьер") && !strings.Contains(s, "courier") {
			continue
		}
		if n := atoi(e.ID); n > 0 && (best == 0 || n < best) {
			best = n
		}
	}
	if best == 0 {
		return ""
	}
	return strconv.Itoa(best)
}

// SetDeliveryStage — transactions.updateTransaction: 40 yo'lda, 50 yetkazildi.
// Chekda kuryer bo'lishi SHART (bo'lmasa Poster rad etadi).
func (c *Client) SetDeliveryStage(ctx context.Context, spotID, tabletID, transactionID string, stage int) error {
	if stage != StageEnRoute && stage != StageDelivered {
		return fmt.Errorf("poster: yetkazish bosqichi faqat 40/50: %d", stage)
	}
	var out struct {
		ErrorCode json.Number `json:"error_code"`
	}
	form := url.Values{}
	form.Set("spot_id", spotID)
	form.Set("spot_tablet_id", tabletID)
	form.Set("transaction_id", transactionID)
	form.Set("processing_status", strconv.Itoa(stage))
	if err := c.postForm(ctx, "transactions.updateTransaction", form, &out); err != nil {
		return err
	}
	if out.ErrorCode != "" && out.ErrorCode != "0" {
		return &APIError{Method: "transactions.updateTransaction", Message: "error_code " + string(out.ErrorCode)}
	}
	return nil
}

// ── To'g'ridan-to'g'ri chek (POST /api/orders) ─────────────────────────
// Hujjat: dev.joinposter.com/docs/v3/web/transactions/createOrder
// (2026-12-13 da o'qilgan va prod'da sinalgan: chek 13). Onlayn
// buyurtmadan farqi: autoAccept=true bilan chek DARHOL qabul qilingan
// holda ochiladi - restoran OnDex panelida qabul qilganda ishlatiladi
// (onlayn buyurtmani API orqali qabul qilib bo'lmaydi).
//
// DIQQAT: bu metodda pul SO'MDA (tiyinda emas): sinovda price 18000 ->
// chek summasi 1800000 tiyin.

// OrderProduct — chek qatori.
type OrderProduct struct {
	ID            string  `json:"id"`
	ModificatorID int     `json:"modificatorId,omitempty"`
	Count         int     `json:"count"`
	Price         float64 `json:"price,omitempty"` // so'm
	// Modification — taom qo'shimchalari (createOrder: [{id, count}]).
	Modification []OrderMod `json:"modification,omitempty"`
}

// OrderMod — chekdagi taom qo'shimchasi.
type OrderMod struct {
	ID    int `json:"id"`
	Count int `json:"count"`
}

// MarshalModification — onlayn buyurtma uchun qo'shimchalar matni.
func MarshalModification(ids []int) string {
	if len(ids) == 0 {
		return ""
	}
	type ma struct {
		M int `json:"m"`
		A int `json:"a"`
	}
	list := make([]ma, 0, len(ids))
	for _, id := range ids {
		list = append(list, ma{M: id, A: 1})
	}
	b, _ := json.Marshal(list)
	return string(b)
}

// OrderAddress — yetkazish manzili.
type OrderAddress struct {
	Street         string  `json:"street,omitempty"`
	AdditionalInfo string  `json:"additionalInfo,omitempty"`
	Comment        string  `json:"comment,omitempty"`
	Lat            float64 `json:"lat,omitempty"`
	Lng            float64 `json:"lng,omitempty"`
}

// OrderClient — mijoz (Poster telefon bo'yicha topadi yoki yaratadi).
type OrderClient struct {
	FirstName string        `json:"firstName,omitempty"`
	Phone     string        `json:"phone,omitempty"`
	Address   *OrderAddress `json:"address,omitempty"`
}

// OrderDelivery — yetkazish narxi (so'm) va kuryer. Kuryersiz chekka
// Poster yetkazish bosqichini (40/50) yozdirmaydi: "processing_status is
// undefined" (prod sinovi 2026-12-13: chek 14 kuryersiz - rad, chek 15
// kuryer bilan - 40 va 50 o'tdi).
type OrderDelivery struct {
	DeliveryPrice float64 `json:"deliveryPrice"`
	CourierID     int     `json:"courierId,omitempty"`
}

// OrderRequest — POST /api/orders tanasi.
type OrderRequest struct {
	SpotID      string         `json:"spotId"`
	ServiceMode int            `json:"serviceMode"`
	AutoAccept  bool           `json:"autoAccept"`
	Client      *OrderClient   `json:"client,omitempty"`
	Comment     string         `json:"comment,omitempty"`
	Products    []OrderProduct `json:"products"`
	Delivery    *OrderDelivery `json:"delivery,omitempty"`
	// TableID — zaldagi stol (serviceMode 1); 0 - stolsiz.
	TableID int `json:"tableId,omitempty"`
}

// Table — zal stoli (spots.getTableHallTables).
type Table struct {
	ID      flexString `json:"table_id"`
	Num     flexString `json:"table_num"`
	Title   string     `json:"table_title"`
	Deleted flexString `json:"is_deleted"`
}

// TableFor — filialda raqami yoki nomi label ga teng stol ID'si (0 - yo'q).
func (c *Client) TableFor(ctx context.Context, spotID, label string) (int, error) {
	q := url.Values{}
	q.Set("spot_id", spotID)
	q.Set("without_deleted", "1")
	var out []Table
	if err := c.get(ctx, "spots.getTableHallTables", q, &out); err != nil {
		return 0, err
	}
	// OnDex stol nomi "Zal · 4" ko'rinishida bo'lishi mumkin (TableMatches).
	for _, t := range out {
		if string(t.Deleted) != "1" && TableMatches(t, label) {
			id, _ := strconv.Atoi(string(t.ID))
			return id, nil
		}
	}
	return 0, nil
}

// CreateOrder — Poster'da chek yaratadi, chek ID'sini qaytaradi.
func (c *Client) CreateOrder(ctx context.Context, req OrderRequest) (string, error) {
	var out struct {
		ID flexString `json:"id"`
	}
	if err := c.post(ctx, "orders", req, &out); err != nil {
		return "", err
	}
	if out.ID == "" || out.ID == "0" {
		return "", fmt.Errorf("%w: orders: chek ID'si yo'q", ErrUpstream)
	}
	return string(out.ID), nil
}

// Transactions — dash.getTransactions: [from, to] kunlaridagi hamma cheklar
// (javobsiz qolgan yaratishni izohdagi belgi bo'yicha topish uchun).
func (c *Client) Transactions(ctx context.Context, from, to time.Time) ([]Transaction, error) {
	q := url.Values{}
	q.Set("dateFrom", from.Format("20060102"))
	q.Set("dateTo", to.Format("20060102"))
	q.Set("status", "0")
	var out []Transaction
	if err := c.get(ctx, "dash.getTransactions", q, &out); err != nil {
		return nil, err
	}
	return out, nil
}

// RemoveTransaction — transactions.removeTransaction (chek "o'chirildi", 70).
func (c *Client) RemoveTransaction(ctx context.Context, tabletID, transactionID string) error {
	var out struct {
		ErrCode json.Number `json:"err_code"`
	}
	form := url.Values{}
	form.Set("spot_tablet_id", tabletID)
	form.Set("transaction_id", transactionID)
	if err := c.postForm(ctx, "transactions.removeTransaction", form, &out); err != nil {
		return err
	}
	if out.ErrCode != "" && out.ErrCode != "0" {
		return &APIError{Method: "transactions.removeTransaction", Message: "err_code " + string(out.ErrCode)}
	}
	return nil
}

// ── Menyuni yozish (OnDex asosiy rejimi, ONDEXECOSY-675) ───────────────
// Hujjat: dev.joinposter.com/docs/v3/web/menu/{createProduct,updateProduct,
// getCategories,createCategory,getWorkshops} (2026-12-14 da o'qilgan).
// Narx - kichik birlikda (tiyin), getProducts bilan bir xil.

// Category — menyu kategoriyasi.
type Category struct {
	ID   flexString `json:"category_id"`
	Name string     `json:"category_name"`
}

// Categories — menu.getCategories.
func (c *Client) Categories(ctx context.Context) ([]Category, error) {
	var out []Category
	if err := c.get(ctx, "menu.getCategories", nil, &out); err != nil {
		return nil, err
	}
	return out, nil
}

// CreateCategory — menu.createCategory, yangi kategoriya ID'si.
// `parent_category` SHART (0 - ildiz): busiz Poster "xato 34:
// parent_category is empty" qaytaradi (prod, 2026-12-15).
func (c *Client) CreateCategory(ctx context.Context, name string) (string, error) {
	form := url.Values{}
	form.Set("category_name", name)
	form.Set("parent_category", "0")
	var out flexString
	if err := c.postForm(ctx, "menu.createCategory", form, &out); err != nil {
		return "", err
	}
	if out == "" || out == "0" {
		return "", fmt.Errorf("%w: menu.createCategory: ID yo'q", ErrUpstream)
	}
	return string(out), nil
}

// Workshop — stansiya (sex).
type Workshop struct {
	ID      flexString `json:"workshop_id"`
	Deleted flexString `json:"delete"`
}

// FirstWorkshop — o'chirilmagan birinchi stansiya ("" - yo'q).
func (c *Client) FirstWorkshop(ctx context.Context) (string, error) {
	var out []Workshop
	if err := c.get(ctx, "menu.getWorkshops", nil, &out); err != nil {
		return "", err
	}
	for _, w := range out {
		if string(w.Deleted) != "1" && w.ID != "" {
			return string(w.ID), nil
		}
	}
	return "", nil
}

// ProductWrite — menu.createProduct / menu.updateProduct maydonlari.
// Narx va ko'rinish HAR filial uchun alohida (different_spots_prices=1):
// boshqa filiallarning qiymati chaqiruvchi tomonidan saqlab beriladi.
type ProductWrite struct {
	ID         string // bo'sh = yaratish
	Name       string
	CategoryID string
	Workshop   string
	Price      map[string]int64 // filial -> tiyin
	Visible    map[string]bool  // filial -> kassada ko'rinadimi
}

func (w ProductWrite) form() url.Values {
	f := url.Values{}
	if w.ID != "" {
		f.Set("id", w.ID)
	}
	f.Set("product_name", w.Name)
	f.Set("menu_category_id", w.CategoryID)
	if w.Workshop != "" {
		f.Set("workshop", w.Workshop)
	}
	f.Set("weight_flag", "0")
	f.Set("modifications", "0")
	f.Set("different_spots_prices", "1")
	for spot, price := range w.Price {
		f.Set("price["+spot+"]", strconv.FormatInt(price, 10))
		v := "0"
		if w.Visible[spot] {
			v = "1"
		}
		f.Set("visible["+spot+"]", v)
	}
	return f
}

// CreateProduct — menu.createProduct, yangi mahsulot ID'si.
//
// `cost` (tannarx) yaratishda SHART: busiz Poster "xato 34: cost is
// empty" qaytaradi (prod, 2026-12-15). OnDex tannarxni bilmaydi - 0
// yuboriladi, restoran uni Poster'da to'ldiradi. Yangilashda (UpdateProduct)
// ATAYLAB yuborilmaydi: aks holda Poster'da kiritilgan tannarx har
// sinxronda 0 ga qaytardi.
func (c *Client) CreateProduct(ctx context.Context, w ProductWrite) (string, error) {
	// Hujjat JS bilan chiziladi va o'qib bo'lmadi: filialga xos narxda
	// (`different_spots_prices=1`) tannarx bitta qiymatmi yoki
	// `cost[filial]` mi - noma'lum. Ikkalasi yuboriladi, ortiqchasini Poster
	// e'tiborsiz qoldiradi.
	form := w.form()
	form.Set("cost", "0")
	for spot := range w.Price {
		form.Set("cost["+spot+"]", "0")
	}
	var out flexString
	if err := c.postForm(ctx, "menu.createProduct", form, &out); err != nil {
		return "", err
	}
	if out == "" || out == "0" {
		return "", fmt.Errorf("%w: menu.createProduct: ID yo'q", ErrUpstream)
	}
	return string(out), nil
}

// UpdateProduct — menu.updateProduct.
func (c *Client) UpdateProduct(ctx context.Context, w ProductWrite) error {
	if w.ID == "" {
		return errors.New("poster: updateProduct uchun ID shart")
	}
	return c.postForm(ctx, "menu.updateProduct", w.form(), nil)
}

// SpotState — mahsulotning hamma filiallardagi narx/ko'rinishi (tahrirda
// boshqa filiallar o'zgarmasin).
func (p Product) SpotState() (map[string]int64, map[string]bool) {
	price, vis := map[string]int64{}, map[string]bool{}
	for _, s := range p.Spots {
		n, err := strconv.ParseInt(string(s.Price), 10, 64)
		if err != nil {
			continue
		}
		price[string(s.SpotID)], vis[string(s.SpotID)] = n, string(s.Visible) != "0"
	}
	return price, vis
}

// ClosedTx — yopilgan chek (dash.getTransactions status=2). Pul TIYINDA.
type ClosedTx struct {
	ID          flexString `json:"transaction_id"`
	SpotID      flexString `json:"spot_id"`
	DateClose   flexString `json:"date_close"`
	ServiceMode flexString `json:"service_mode"`
	PayedCash   flexString `json:"payed_cash"`
	PayedCard   flexString `json:"payed_card"`
	PayedThird  flexString `json:"payed_third_party"`
	PayedBonus  flexString `json:"payed_bonus"`
	Comment     string     `json:"transaction_comment"`
}

func i64(f flexString) int64 {
	n, err := strconv.ParseInt(string(f), 10, 64)
	if err != nil {
		return 0
	}
	return n
}

// Closed — yopilish vaqti (unix soniya yoki millisoniya; 0 - nol vaqt).
func (t ClosedTx) Closed() time.Time {
	n := i64(t.DateClose)
	switch {
	case n <= 0:
		return time.Time{}
	case n > 1e12:
		return time.UnixMilli(n).UTC()
	}
	return time.Unix(n, 0).UTC()
}

// Money — naqd, karta va boshqa (bonus, uchinchi tomon) to'lovlar, tiyinda.
func (t ClosedTx) Money() (cash, card, other int64) {
	return i64(t.PayedCash), i64(t.PayedCard), i64(t.PayedThird) + i64(t.PayedBonus)
}

// ClosedTransactions — [from, to] kunlaridagi yopilgan cheklar.
func (c *Client) ClosedTransactions(ctx context.Context, from, to time.Time) ([]ClosedTx, error) {
	q := url.Values{}
	q.Set("dateFrom", from.Format("20060102"))
	q.Set("dateTo", to.Format("20060102"))
	q.Set("status", "2")
	var out []ClosedTx
	if err := c.get(ctx, "dash.getTransactions", q, &out); err != nil {
		return nil, err
	}
	return out, nil
}
