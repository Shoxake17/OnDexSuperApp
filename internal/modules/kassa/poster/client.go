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
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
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
	if q == nil {
		q = url.Values{}
	}
	q.Set("token", c.Token)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.BaseURL+"/"+method+"?"+q.Encode(), nil)
	if err != nil {
		return fmt.Errorf("poster %s: %w", method, err)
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
	ID           flexString  `json:"product_id"`
	Name         string      `json:"product_name"`
	CategoryName string      `json:"category_name"`
	Photo        string      `json:"photo"`
	PhotoOrigin  string      `json:"photo_origin"`
	Hidden       flexString  `json:"hidden"`
	Type         flexString  `json:"type"`
	Spots        []SpotPrice `json:"spots"`
	// Price — ba'zi mahsulotlarda filial -> narx xaritasi ham keladi.
	Price map[string]flexString `json:"price"`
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
