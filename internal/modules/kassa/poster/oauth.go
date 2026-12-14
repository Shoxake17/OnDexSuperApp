package poster

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
)

// AuthorizeURL — Poster OAuth birinchi qadami (hujjat: start/authApi).
const AuthorizeURL = "https://joinposter.com/api/auth"

var accountRe = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,62}$`)

// ValidAccountLogin — akkaunt logini xavfsizmi (u xost nomiga qo'yiladi).
func ValidAccountLogin(a string) bool { return accountRe.MatchString(a) }

// AccessToken — OAuth uchinchi qadami: code -> access_token.
// base bo'sh bo'lsa https://{account}.joinposter.com (testlarda soxta server).
func AccessToken(ctx context.Context, base, account, appID, secret, redirectURI, code string) (string, error) {
	if !ValidAccountLogin(account) {
		return "", errors.New("poster: akkaunt logini noto'g'ri")
	}
	if base == "" {
		base = "https://" + account + ".joinposter.com"
	}
	form := url.Values{
		"application_id":     {appID},
		"application_secret": {secret},
		"grant_type":         {"authorization_code"},
		"redirect_uri":       {redirectURI},
		"code":               {code},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(base, "/")+"/api/v2/auth/access_token",
		strings.NewReader(form.Encode()))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := (&http.Client{Timeout: 20 * time.Second}).Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	if err != nil {
		return "", err
	}
	var out struct {
		AccessToken  string `json:"access_token"`
		ErrorMessage string `json:"error_message"`
	}
	if err := json.Unmarshal(body, &out); err != nil {
		return "", fmt.Errorf("poster: OAuth javobi o'qilmadi (HTTP %d)", resp.StatusCode)
	}
	if out.AccessToken == "" {
		return "", &APIError{Code: resp.StatusCode, Message: "OAuth: " + out.ErrorMessage}
	}
	return out.AccessToken, nil
}
