package notify

import "testing"

// ONDEXECOSY-566: FID manzili FCM v1 `fid` maydoniga, eski token `token`
// maydoniga ketadi - ikkalasi bir xabarda bo'lmaydi (oneof).
func TestFCMMessageTargetField(t *testing.T) {
	e := Event{Module: "food", Kind: "order_status", Title: "t", Body: "b"}

	m := fcmMessage(FIDTarget("cAbCdEfGhIjKlMnOpQrStU"), e)
	if m["fid"] != "cAbCdEfGhIjKlMnOpQrStU" {
		t.Fatalf("fid maydoni: %v", m["fid"])
	}
	if _, ok := m["token"]; ok {
		t.Fatal("FID xabarida token maydoni bo'lmasligi kerak")
	}

	m = fcmMessage("legacy-token", e)
	if m["token"] != "legacy-token" {
		t.Fatalf("token maydoni: %v", m["token"])
	}
	if _, ok := m["fid"]; ok {
		t.Fatal("eski token xabarida fid maydoni bo'lmasligi kerak")
	}
}
