package httpapi

import (
	"crypto/sha256"
	"encoding/hex"
	"testing"

	"chustapp/internal/modules/identity/identityhttp"
)

func TestParseQAKeyHash(t *testing.T) {
	if h, err := identityhttp.ParseQAKeyHash(" "); h != nil || err != nil {
		t.Fatalf("bo'sh — o'chiq bo'lishi kerak: %v %v", h, err)
	}
	for _, bad := range []string{"abc", "zz" + hex.EncodeToString(make([]byte, 31))} {
		if _, err := identityhttp.ParseQAKeyHash(bad); err == nil {
			t.Errorf("%q rad etilishi kerak", bad)
		}
	}
	sum := sha256.Sum256([]byte("kalit"))
	h, err := identityhttp.ParseQAKeyHash(hex.EncodeToString(sum[:]))
	if err != nil || len(h) != sha256.Size {
		t.Fatalf("yaroqli iz: %v", err)
	}
}
