package kassa

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/url"
	"regexp"
	"time"

	"chustapp/internal/modules/kassa/poster"
)

// ┌─ POSTER ILOVASINI ULASH - OAUTH (ONDEXECOSY-684) ────────────────────┐
// Restoran panelda "Poster ilovasi orqali ulash" ni bosadi:
//  1. OAuthStart - shifrlangan holat (restoran, biznes, muddat 10 daq)
//     beradi. Holat Sealer (AES-GCM) bilan muhrlangan: uni soxtalashtirib
//     boshqa restoranga ulab bo'lmaydi.
//  2. Brauzer Poster'ga boradi, egasi ruxsat beradi, Poster callback'ga
//     code + account bilan qaytaradi (holat cookie yoki state'da).
//  3. OAuthComplete - code ilova siri bilan tokenga almashtiriladi va
//     odatdagi Connect yo'li bilan saqlanadi (filial tanlovi saqlanadi).
// └──────────────────────────────────────────────────────────────────────┘

// OAuthStateTTL — ulash oynasi qancha vaqt amal qiladi.
const OAuthStateTTL = 10 * time.Minute

var codeRe = regexp.MustCompile(`^[A-Za-z0-9]{8,128}$`)

// ErrOAuthExpired — ulash oynasi eskirgan yoki holat buzilgan.
var ErrOAuthExpired = errors.New("ulash havolasi eskirgan - paneldan qaytadan boshlang")

type oauthState struct {
	R string `json:"r"`
	B string `json:"b"`
	E int64  `json:"e"`
	N string `json:"n"`
}

// OAuthStart — muhrlangan holat (callback'gacha restoranni eslab qoladi).
func (s *Service) OAuthStart(restaurantID, businessID string) (string, error) {
	if restaurantID == "" {
		return "", ErrInvalid
	}
	if !s.AppConfigured() {
		return "", ErrNoApp
	}
	if s.d.Secrets == nil {
		return "", ErrUnavailable
	}
	nonce := make([]byte, 8)
	_, _ = rand.Read(nonce)
	b, _ := json.Marshal(oauthState{R: restaurantID, B: businessID, E: s.d.Now().Add(OAuthStateTTL).Unix(), N: hex.EncodeToString(nonce)})
	return s.d.Secrets.Seal(string(b))
}

// OAuthAuthorizeURL — Poster ruxsat sahifasi.
func (s *Service) OAuthAuthorizeURL(state string) string {
	base := poster.AuthorizeURL
	if s.d.App.AuthorizeURL != "" {
		base = s.d.App.AuthorizeURL
	}
	q := url.Values{
		"application_id": {s.d.App.ID},
		"client_id":      {s.d.App.ID},
		"redirect_uri":   {s.d.App.RedirectURI},
		"response_type":  {"code"},
		"state":          {state},
	}
	return base + "?" + q.Encode()
}

func (s *Service) openState(state string) (*oauthState, error) {
	if state == "" || s.d.Secrets == nil {
		return nil, ErrOAuthExpired
	}
	plain, err := s.d.Secrets.Open(state)
	if err != nil {
		return nil, ErrOAuthExpired
	}
	var st oauthState
	if json.Unmarshal([]byte(plain), &st) != nil || st.R == "" || s.d.Now().Unix() > st.E {
		return nil, ErrOAuthExpired
	}
	return &st, nil
}

// OAuthComplete — code'ni tokenga almashtiradi va ulanishni saqlaydi.
func (s *Service) OAuthComplete(ctx context.Context, state, account, code string) (*Connection, error) {
	if !s.AppConfigured() {
		return nil, ErrNoApp
	}
	st, err := s.openState(state)
	if err != nil {
		return nil, err
	}
	if !poster.ValidAccountLogin(account) || !codeRe.MatchString(code) {
		return nil, ErrInvalid
	}
	token, err := poster.AccessToken(ctx, s.d.App.AuthBase, account, s.d.App.ID, s.d.App.Secret, s.d.App.RedirectURI, code)
	if err != nil {
		return nil, mapPosterErr(err)
	}
	spotID := ""
	if old, err := s.d.Store.GetConnection(ctx, st.R, ProviderPoster); err == nil {
		spotID = old.SpotID // restoran tanlagan filial saqlanadi
	}
	c, _, err := s.Connect(ctx, st.R, st.B, token, spotID)
	if errors.Is(err, ErrSpot) && spotID != "" {
		c, _, err = s.Connect(ctx, st.R, st.B, token, "") // eski filial bu akkauntda yo'q
	}
	if err != nil {
		return nil, err
	}
	c.AppLinked = true
	c.AccountLogin = account
	if err := s.d.Store.SaveConnection(ctx, *c); err != nil {
		return nil, err
	}
	return c, nil
}

// OAuthCheck — holat hali amal qiladimi (Poster'ga yo'naltirishdan oldin).
func (s *Service) OAuthCheck(state string) error {
	_, err := s.openState(state)
	return err
}
