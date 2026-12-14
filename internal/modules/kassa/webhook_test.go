package kassa

import (
	"crypto/md5" //nolint:gosec // Poster imzosi
	"encoding/hex"
	"errors"
	"testing"
)

func sign(parts string) string {
	s := md5.Sum([]byte(parts)) //nolint:gosec // Poster imzosi
	return hex.EncodeToString(s[:])
}

// ONDEXECOSY-684: Poster webhook imzosi (hujjatdagi PHP namunasi bo'yicha).
func TestParseWebhookSignature(t *testing.T) {
	// data bor (stock): imzoga data matni kiradi.
	body := `{"account":"cafe","account_number":"813932","object":"stock","object_id":7,"action":"changed",` +
		`"time":"1518794257","data":"{\"type\":2,\"value_absolute\":0}","verify":"` +
		sign(`cafe;stock;7;changed;{"type":2,"value_absolute":0};1518794257;sir`) + `"}`
	ev, err := ParseWebhook([]byte(body), "sir")
	if err != nil || ev.AccountNumber != "813932" || ev.ObjectID != "7" || ev.Data != `{"type":2,"value_absolute":0}` ||
		ev.SentAt.Unix() != 1518794257 {
		t.Fatalf("data bilan: %+v %v", ev, err)
	}
	// data yo'q, vaqt millisoniyada, account_number son.
	body = `{"account":"cafe","account_number":813932,"object":"transaction","object_id":1,"action":"added",` +
		`"time":"1518794257000","verify":"` + sign("cafe;transaction;1;added;1518794257000;sir") + `"}`
	if ev, err := ParseWebhook([]byte(body), "sir"); err != nil || ev.SentAt.Unix() != 1518794257 || ev.AccountNumber != "813932" {
		t.Fatalf("ms vaqt: %+v %v", ev, err)
	}
	if _, err := ParseWebhook([]byte(body), "boshqa"); !errors.Is(err, ErrSignature) {
		t.Fatalf("soxta sir: %v", err)
	}
	if _, err := ParseWebhook([]byte(body), ""); !errors.Is(err, ErrNoApp) {
		t.Fatalf("sozlanmagan: %v", err)
	}
	if _, err := ParseWebhook([]byte(`{`), "sir"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("buzilgan JSON: %v", err)
	}
}
